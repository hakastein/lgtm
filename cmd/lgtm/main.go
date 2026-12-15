package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"
	"mvdan.cc/sh/v3/interp"
	"mvdan.cc/sh/v3/syntax"

	"github.com/hakastein/lgtm/internal/machine"
	"github.com/hakastein/lgtm/internal/pipeline"
	"github.com/hakastein/lgtm/internal/repo"
	"github.com/hakastein/lgtm/internal/report"
	"github.com/hakastein/lgtm/internal/settings"
	"github.com/hakastein/lgtm/internal/store"
	"github.com/hakastein/lgtm/internal/usage"
)

var version = "dev"

func main() {
	root := &cobra.Command{
		Use:           "lgtm",
		Version:       version,
		Short:         "Settings of the LGTM pipeline",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.AddCommand(runCmd(), configCmd(), checkCmd(), pipelineCmd(), taskCmd(), limitsCmd(), hookCmd(), ingestCmd(), refreshCmd(), reportCmd())
	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func pipelineCmd() *cobra.Command {
	var task string
	c := &cobra.Command{
		Use:   "pipeline",
		Short: "Print the pipeline as a Mermaid flowchart, its loops with their limits; with --task, the task's step and the limited transitions it took",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !cmd.Flags().Changed("task") {
				s, err := load()
				if err != nil {
					return err
				}
				_, err = fmt.Fprint(cmd.OutOrStdout(), s.Pipeline.Mermaid("", nil))
				return err
			}
			db, err := openDB()
			if err != nil {
				return err
			}
			defer db.Close()
			r, err := readRun(db.Reader)
			if err != nil {
				return err
			}
			if err := r.find(task); err != nil {
				return err
			}
			if err := r.load(); err != nil {
				return err
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), r.settings.Pipeline.Mermaid(r.task.Step, r.task.Taken(&r.settings.Pipeline)))
			return err
		},
	}
	c.Flags().StringVar(&task, "task", "", "with the step and the counts of this task")
	return c
}

// report is what the orchestrator needs to know about a task at its step.
type taskReport struct {
	Task   string   `yaml:"task"`
	Step   string   `yaml:"step"`
	Round  int      `yaml:"round,omitempty"`
	By     string   `yaml:"by,omitempty"`
	File   string   `yaml:"file,omitempty"`
	Events []string `yaml:"events,omitempty"`
	// RanOut are the limited transitions the task passed over to reach its step.
	RanOut []string `yaml:"ran-out,omitempty"`
	// Loops are the limited transitions the task took, against their limits.
	Loops        []string                 `yaml:"loops,omitempty"`
	Orchestrator settings.Orchestrator    `yaml:"orchestrator,omitempty"`
	Roles        map[string]settings.Role `yaml:"roles,omitempty"`
	// Helpers are the roles the step's roles hand parts of their work to.
	Helpers map[string]settings.Role `yaml:"helpers,omitempty"`
	Limits  []string                 `yaml:"limits,omitempty"`
	Held    map[string]string        `yaml:"held,omitempty"`
}

func printTask(cmd *cobra.Command, id string, task *pipeline.Task, s *settings.Settings, repo string, readings []usage.Reading) error {
	m := &s.Pipeline
	state, _ := m.State(task.Step)
	r := taskReport{Task: id, Step: task.Step, Round: task.Round, By: state.Meta.By, Events: m.Events(task.Step),
		Orchestrator: s.Orchestrator}
	if state.Meta.File != "" {
		r.File, _ = s.File(repo, state.Meta.File)
	}
	if r.Orchestrator.Soul != "" {
		r.Orchestrator.Soul, _ = s.File(repo, r.Orchestrator.Soul)
	}
	if last, ok := task.Last(); ok {
		for _, e := range m.RanOut(last) {
			r.RanOut = append(r.RanOut, fmt.Sprintf("%s: %d of %d", e, m.Limit(e), m.Limit(e)))
		}
	}
	taken := task.Taken(m)
	for _, e := range m.Transitions() {
		if limit := m.Limit(e); limit > 0 && taken[e] > 0 {
			r.Loops = append(r.Loops, fmt.Sprintf("%s: %d of %d", e, taken[e], limit))
		}
	}
	for _, reading := range readings {
		r.Limits = append(r.Limits, reading.String())
	}
	if names := state.Meta.Roles; len(names) > 0 {
		r.Roles = map[string]settings.Role{}
		for _, name := range names {
			r.Roles[name] = withRoleFile(s, repo, name)
		}
	}
	for queue := slices.Clone(state.Meta.Roles); len(queue) > 0; queue = queue[1:] {
		for _, name := range s.Roles[queue[0]].Helpers {
			if _, ok := r.Helpers[name]; ok {
				continue
			}
			if r.Helpers == nil {
				r.Helpers = map[string]settings.Role{}
			}
			r.Helpers[name] = withRoleFile(s, repo, name)
			queue = append(queue, name)
		}
	}
	orchestrator, _ := usage.Caller()
	for name, role := range mergedRoles(r.Roles, r.Helpers) {
		harness := orchestrator
		if role.Command != "" {
			harness = role.Harness
		}
		if held := usage.Held(readings, harness); held != "" {
			if r.Held == nil {
				r.Held = map[string]string{}
			}
			r.Held[name] = held
		}
	}
	enc := yaml.NewEncoder(cmd.OutOrStdout())
	enc.SetIndent(2)
	return enc.Encode(r)
}

func mergedRoles(groups ...map[string]settings.Role) map[string]settings.Role {
	out := map[string]settings.Role{}
	for _, g := range groups {
		maps.Copy(out, g)
	}
	return out
}

func withRoleFile(s *settings.Settings, repo, name string) settings.Role {
	role := s.Roles[name]
	if role.File != "" {
		role.File, _ = s.File(repo, role.File)
	}
	return role
}

// run is the run of the working directory as a command that only reads sees it: through a Reader, so it has no
// write to make.
type run struct {
	repo string
	main string
	git  bool
	db   *store.Reader
	// id is zero while the directory has no run.
	id    int64
	state *pipeline.State
	// taskID and task are the task the command names; empty and nil when it names none.
	taskID string
	task   *pipeline.Task
	// settings are nil until load.
	settings *settings.Settings
}

// change is the run as a changing command sees it: with the database it changes the run's state in.
type change struct {
	*run
	database *store.DB
}

var errNoRun = errors.New("no run: lgtm run start")

// readRun looks up the run of the working directory and its tasks; with no run it has ID 0 and no tasks.
func readRun(db *store.Reader) (*run, error) {
	root, git, err := repoRoot()
	if err != nil {
		return nil, err
	}
	main, err := mainRepo()
	if err != nil {
		return nil, err
	}
	id, err := db.Run(main)
	if err != nil {
		return nil, err
	}
	st, err := db.State(id)
	if err != nil {
		return nil, err
	}
	return &run{repo: root, main: main, git: git, db: db, id: id, state: st}, nil
}

func writeRun(db *store.DB) (*change, error) {
	r, err := readRun(db.Reader)
	if err != nil {
		return nil, err
	}
	if r.id == 0 {
		return nil, errNoRun
	}
	return &change{run: r, database: db}, nil
}

func (r *run) find(id string) error {
	task, err := r.state.Find(id)
	if err != nil {
		return err
	}
	r.taskID, r.task = id, task
	return nil
}

// findFlag finds the task of --task when the flag is given: a given empty --task is refused, not read as no task.
func (r *run) findFlag(cmd *cobra.Command, id string) error {
	if !cmd.Flags().Changed("task") {
		return nil
	}
	return r.find(id)
}

// load loads the settings of the task found, or of the run when the command names no task.
func (r *run) load() error {
	values, err := r.db.StoredValues(r.id)
	if err != nil {
		return err
	}
	r.settings, err = load(values.Layers(r.taskID)...)
	return err
}

func (r *run) taskDir(id string) string {
	wt := filepath.Join(r.main, ".lgtm", "worktrees", id)
	if _, err := os.Lstat(filepath.Join(wt, ".git")); err == nil {
		return wt
	}
	return r.repo
}

func (r *run) checkVerified(id string, task *pipeline.Task) error {
	if !r.git || task == nil || task.VerifiedCommit == "" {
		return nil
	}
	var got string
	var err error
	if task.VerifiedBranch != "" && task.VerifiedBranch != "HEAD" {
		got, err = repo.BranchCommit(r.repo, task.VerifiedBranch)
	} else {
		_, got, err = repo.Head(r.taskDir(id))
	}
	if err != nil || got == "" || got == task.VerifiedCommit {
		return err
	}
	return fmt.Errorf("task %s cannot land: branch %s is at %s, but PASS verified %s; run review and qa on the new commit",
		id, task.VerifiedBranch, shortSHA(got), shortSHA(task.VerifiedCommit))
}

func shortSHA(s string) string {
	if len(s) > 7 {
		return s[:7]
	}
	return s
}

func (r *run) needGit(id string, task *pipeline.Task) error {
	if r.git || !r.settings.Pipeline.Branch(task.Step) {
		return nil
	}
	return fmt.Errorf("task %s cannot enter %s: the task's branch and diff need a git repository, and %s is not in one; run git init there and repeat", id, task.Step, r.repo)
}

// apply stores the change do makes with the command's call, in one transaction.
func (w *change) apply(command, task string, do func(*store.Tx) error) error {
	return w.database.Change(w.id, callOf(command, task), do)
}

// callOf is the call of the command by the harness session lgtm runs in, now.
func callOf(command, task string) store.Call {
	driver, session := usage.Caller()
	return store.Call{Time: time.Now(), Command: command, Task: task, Driver: driver, Session: session}
}

func openDB() (*store.DB, error) {
	path, err := store.Path()
	if err != nil {
		return nil, err
	}
	return store.Open(path)
}

func mainRepo() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	return repo.Main(dir)
}

func hookCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "hook <driver>",
		Short: "Record a hook event of a harness session from stdin; the harness runs it, always exit 0",
		Long:  "Drivers: claude, codex, antigravity. A session in a directory without an LGTM run is not recorded.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			warning, err := hook(args[0], cmd.InOrStdin())
			if err != nil {
				fmt.Fprintln(cmd.ErrOrStderr(), "lgtm hook:", err)
			}
			if warning == "" {
				return nil
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(map[string]any{"hookSpecificOutput": map[string]any{
				"hookEventName": promptEvent, "additionalContext": warning}})
		},
	}
}

// promptEvent is the hook event of an arriving prompt in Claude Code and Codex. Both add the additionalContext of
// its output to the session's context; Antigravity CLI has no such event.
const promptEvent = "UserPromptSubmit"

// hook records the event on stdin, starts the background reading of journals and of subscription windows, and on
// a prompt in the orchestrator's session returns the warning on windows near their limits for its context.
func hook(driver string, stdin io.Reader) (string, error) {
	payload, err := io.ReadAll(io.LimitReader(stdin, 4<<20))
	if err != nil {
		return "", err
	}
	db, err := openDB()
	if err != nil {
		return "", err
	}
	defer db.Close()
	e, err := usage.Hook(db, driver, payload, time.Now())
	if err != nil || e == nil {
		return "", err
	}
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	for _, args := range [][]string{{"ingest"}, {"refresh", strconv.FormatInt(e.Run, 10)}} {
		background := exec.Command(self, args...)
		detach(background)
		if err := background.Start(); err != nil {
			return "", err
		}
		if err := background.Process.Release(); err != nil {
			return "", err
		}
	}
	if e.Name != promptEvent {
		return "", nil
	}
	if orchestrator, err := db.Caller(e.Run, e.Driver, e.Session); err != nil || !orchestrator {
		return "", err
	}
	s, err := runSettings(db.Reader, e.Run)
	if err != nil {
		return "", err
	}
	readings, err := usage.Readings(db.Reader, s)
	if err != nil {
		return "", err
	}
	return usage.Warning(readings), nil
}

func runSettings(db *store.Reader, run int64) (*settings.Settings, error) {
	repo, values, err := runValues(db, run)
	if err != nil {
		return nil, err
	}
	return loadAt(repo, values.Layers("")...)
}

func runValues(db *store.Reader, run int64) (string, settings.StoredValues, error) {
	repo, err := db.RunRepo(run)
	if err != nil {
		return "", settings.StoredValues{}, err
	}
	values, err := db.StoredValues(run)
	return repo, values, err
}

func harnesses(db *store.Reader, run int64) ([]string, error) {
	repo, values, err := runValues(db, run)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, task := range append([]string{""}, slices.Sorted(maps.Keys(values.Tasks))...) {
		s, err := loadAt(repo, values.Layers(task)...)
		if err != nil {
			return nil, err
		}
		for harness := range s.Limits {
			seen[harness] = true
		}
	}
	return slices.Sorted(maps.Keys(seen)), nil
}

// limitsMaxAge is how old a reading of the windows may be before lgtm asks the harness again.
const limitsMaxAge = time.Minute

func refreshCmd() *cobra.Command {
	return &cobra.Command{
		Use:    "refresh <run>",
		Short:  "Read the subscription windows of the harnesses a run limits, once a minute at most",
		Args:   cobra.ExactArgs(1),
		Hidden: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			run, err := strconv.ParseInt(args[0], 10, 64)
			if err != nil {
				return err
			}
			db, err := openDB()
			if err != nil {
				return err
			}
			defer db.Close()
			hs, err := harnesses(db.Reader, run)
			if err != nil {
				return err
			}
			return usage.Refresh(db, hs, time.Now(), limitsMaxAge, false)
		},
	}
}

func limitsCmd() *cobra.Command {
	var task string
	c := &cobra.Command{
		Use:   "limits",
		Short: "Print the subscription windows the settings limit, read at most a minute ago",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			db, err := openDB()
			if err != nil {
				return err
			}
			defer db.Close()
			r, err := readRun(db.Reader)
			if err != nil {
				return err
			}
			if err := r.findFlag(cmd, task); err != nil {
				return err
			}
			if err := r.load(); err != nil {
				return err
			}
			hs := slices.Sorted(maps.Keys(r.settings.Limits))
			if r.id != 0 {
				if hs, err = harnesses(r.db, r.id); err != nil {
					return err
				}
			}
			if len(hs) > 0 {
				if err := usage.Refresh(db, hs, time.Now(), limitsMaxAge, true); err != nil {
					return err
				}
			}
			readings, err := usage.Readings(r.db, r.settings)
			if err != nil {
				return err
			}
			for _, reading := range readings {
				mark := "ok   "
				switch {
				case reading.Unread != "", reading.Reached():
					mark = "STOP "
				case reading.Near():
					mark = "NEAR "
				}
				fmt.Fprintln(cmd.OutOrStdout(), mark, reading)
			}
			return nil
		},
	}
	c.Flags().StringVar(&task, "task", "", "with the task values of this task")
	return c
}

func ingestCmd() *cobra.Command {
	return &cobra.Command{
		Use:    "ingest",
		Short:  "Read what the journals of recorded sessions gained",
		Args:   cobra.NoArgs,
		Hidden: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			db, err := openDB()
			if err != nil {
				return err
			}
			defer db.Close()
			return usage.Ingest(db, false)
		},
	}
}

func reportCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "report",
		Short: "Open the report on the run's time, tokens and cost in the browser; Ctrl+C stops it",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			main, err := mainRepo()
			if err != nil {
				return err
			}
			db, err := openDB()
			if err != nil {
				return err
			}
			defer db.Close()
			var roles []string
			var m *machine.Machine
			if s, err := load(); err == nil {
				for name := range s.Roles {
					roles = append(roles, name)
				}
				m = &s.Pipeline
			}
			build := func() (*report.Report, error) {
				if err := usage.Ingest(db, true); err != nil {
					return nil, err
				}
				return report.Build(db.Reader, main, roles, m, time.Now())
			}
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				return err
			}
			url := "http://" + ln.Addr().String() + "/"
			fmt.Fprintln(cmd.OutOrStdout(), url)
			report.Browse(url)
			return http.Serve(ln, report.Handler(build))
		},
	}
}

func checkCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "check",
		Short: "Check that the pipeline can start: role files, skills, commands, tools, hooks; exit 1 on a failed check",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			db, err := openDB()
			if err != nil {
				return err
			}
			defer db.Close()
			r, err := readRun(db.Reader)
			if err != nil {
				return err
			}
			if err := r.load(); err != nil {
				return err
			}
			root, s := r.repo, r.settings
			out := cmd.OutOrStdout()
			failures := s.Preflight(root)
			for _, failure := range failures {
				fmt.Fprintf(out, "FAIL  %s\n", failure)
			}
			for _, name := range s.ToolNames() {
				output, err := shell(s.Tools[name].Check)
				if err == nil {
					fmt.Fprintf(out, "ok    tools.%s\n", name)
					continue
				}
				failures = append(failures, name)
				fmt.Fprintf(out, "FAIL  tools.%s: %s: %v\n%s", name, s.Tools[name].Check, err, output)
			}
			if catalog, err := usage.Catalog(s); err != nil {
				failures = append(failures, "prices")
				fmt.Fprintf(out, "FAIL  prices: %s: %v\n", s.Prices, err)
			} else {
				fmt.Fprintf(out, "ok    prices: %d models from %s\n", len(catalog), s.Prices)
			}
			switch {
			case !r.git:
				fmt.Fprintf(out, "--    run: %s, not in a git repository: a task stops before a step that works on its branch\n", r.main)
			case r.id != 0:
				fmt.Fprintf(out, "ok    run: %s\n", r.main)
			}
			if r.id == 0 {
				fmt.Fprintln(out, "--    run: not started; hook events are not recorded until lgtm run start")
			}
			if err := usage.Ingest(db, true); err != nil {
				return err
			}
			if hs := slices.Sorted(maps.Keys(s.Limits)); len(hs) > 0 {
				if err := usage.Refresh(db, hs, time.Now(), 0, true); err != nil {
					return err
				}
			}
			hooks, err := usage.Hooks(r.db, s.Hooks)
			if err != nil {
				return err
			}
			for _, h := range hooks {
				fmt.Fprintf(out, "%s\n", h.Line)
				if h.Failed {
					failures = append(failures, h.Line)
				}
			}
			readings, err := usage.Readings(r.db, s)
			if err != nil {
				return err
			}
			for _, reading := range readings {
				if reading.Unread != "" {
					failures = append(failures, reading.String())
					fmt.Fprintf(out, "FAIL  limits: %s\n", reading)
					continue
				}
				fmt.Fprintf(out, "ok    limits: %s\n", reading)
			}
			if len(failures) > 0 {
				return fmt.Errorf("the pipeline cannot start: %d checks failed", len(failures))
			}
			fmt.Fprintf(out, "ok    %d roles, their files, skills and commands\n", len(s.Roles))
			if soul, ok := s.File(root, s.Orchestrator.Soul); ok {
				fmt.Fprintf(out, "ok    soul: %s\n", soul)
			}
			return nil
		},
	}
}

func load(layers ...settings.Layer) (*settings.Settings, error) {
	root, _, err := repoRoot()
	if err != nil {
		return nil, err
	}
	return loadAt(root, layers...)
}

func loadAt(root string, layers ...settings.Layer) (*settings.Settings, error) {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return nil, err
	}
	s, err := settings.Load(configDir, root, layers...)
	if err != nil {
		return nil, err
	}
	var problems []string
	harness := func(where, name string) {
		if !slices.Contains(usage.Drivers(), name) {
			problems = append(problems, fmt.Sprintf("%s: %s is not one of %v", where, name, usage.Drivers()))
		}
	}
	for _, driver := range s.Hooks {
		harness("hooks", driver)
	}
	for name := range s.Limits {
		harness("limits", name)
	}
	for name, role := range s.Roles {
		if role.Harness != "" {
			harness("roles."+name+".harness", role.Harness)
		}
	}
	if len(problems) > 0 {
		slices.Sort(problems)
		return nil, errors.New("settings:\n  " + strings.Join(problems, "\n  "))
	}
	return s, nil
}

func repoRoot() (string, bool, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", false, err
	}
	root, git := repo.Root(dir)
	return root, git, nil
}

// A built-in shell, not the system's: a check runs the same on every system, Windows without sh among them.
func shell(command string) ([]byte, error) {
	file, err := syntax.NewParser().Parse(strings.NewReader(command), "")
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	runner, err := interp.New(interp.StdIO(nil, &out, &out))
	if err != nil {
		return nil, err
	}
	err = runner.Run(context.Background(), file)
	return out.Bytes(), err
}
