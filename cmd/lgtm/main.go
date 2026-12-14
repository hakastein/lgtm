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
	root.AddCommand(configCmd(), checkCmd(), pipelineCmd(), taskCmd(), advanceCmd(), statusCmd(), limitsCmd(), hookCmd(), ingestCmd(), refreshCmd(), reportCmd())
	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func configCmd() *cobra.Command {
	var task string
	c := &cobra.Command{
		Use:   "config",
		Short: "Print the merged settings as YAML with the values of the run and of the task, and where each setting comes from",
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
			run, err := db.Run(main)
			if err != nil {
				return err
			}
			layers, err := layersOf(db, run, task)
			if err != nil {
				return err
			}
			s, err := load(layers...)
			if err != nil {
				return err
			}
			enc := yaml.NewEncoder(cmd.OutOrStdout())
			enc.SetIndent(2)
			return enc.Encode(s)
		},
	}
	c.Flags().StringVar(&task, "task", "", "with the values of this task")
	return c
}

type values struct {
	files, pairs []string
	reset        bool
}

func (v *values) register(c *cobra.Command, scope string) {
	c.Flags().StringArrayVarP(&v.files, "values", "f", nil, "a settings file whose settings hold for "+scope+"; repeat to merge several in order")
	c.Flags().StringArrayVar(&v.pairs, "set", nil, "a setting for "+scope+" as key=value: the key a dotted path such as limits.claude.seven_day, the value YAML such as 80 or [a, b]; repeat for more")
	c.Flags().BoolVar(&v.reset, "reset-values", false, "drop the values given before for "+scope)
}

func (v values) save(db *store.DB, run int64, task string) error {
	if len(v.files) == 0 && len(v.pairs) == 0 && !v.reset {
		return nil
	}
	var base []byte
	if !v.reset {
		var err error
		if base, err = db.Values(run, task); err != nil {
			return err
		}
	}
	var doc []byte
	if len(v.files) > 0 || len(v.pairs) > 0 {
		var err error
		if doc, err = settings.Values(base, v.files, v.pairs); err != nil {
			return err
		}
	}
	var layers []settings.Layer
	if task != "" {
		runDoc, err := db.Values(run, "")
		if err != nil {
			return err
		}
		if runDoc != nil {
			layers = append(layers, settings.Layer{Source: sourceOf(""), Doc: runDoc})
		}
	}
	if doc != nil {
		layers = append(layers, settings.Layer{Source: sourceOf(task), Doc: doc})
	}
	if _, err := load(layers...); err != nil {
		return err
	}
	return db.SetValues(run, task, doc)
}

func sourceOf(task string) string {
	if task == "" {
		return "run"
	}
	return "task " + task
}

func pipelineCmd() *cobra.Command {
	var task string
	c := &cobra.Command{
		Use:   "pipeline",
		Short: "Print the pipeline as a Mermaid flowchart, its loops with their limits; with --task, the task's step and the limited transitions it took",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if task == "" {
				s, err := load()
				if err != nil {
					return err
				}
				_, err = fmt.Fprint(cmd.OutOrStdout(), s.Pipeline.Mermaid("", nil))
				return err
			}
			r, err := openRun(task, values{})
			if err != nil {
				return err
			}
			defer r.db.Close()
			t, ok := r.state.Tasks[task]
			if !ok {
				return fmt.Errorf("task %s has not started", task)
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), r.settings.Pipeline.Mermaid(t.Step, t.Taken(&r.settings.Pipeline)))
			return err
		},
	}
	c.Flags().StringVar(&task, "task", "", "with the step and the counts of this task")
	return c
}

func layersOf(db *store.DB, run int64, task string) ([]settings.Layer, error) {
	if run == 0 {
		return nil, nil
	}
	scopes := []string{""}
	if task != "" {
		scopes = append(scopes, task)
	}
	var out []settings.Layer
	for _, scope := range scopes {
		doc, err := db.Values(run, scope)
		if err != nil {
			return nil, err
		}
		if doc != nil {
			out = append(out, settings.Layer{Source: sourceOf(scope), Doc: doc})
		}
	}
	return out, nil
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

func taskCmd() *cobra.Command {
	var v values
	c := &cobra.Command{
		Use:   "task <id>",
		Short: "Print the step a task stands at and the roles to launch; a new task enters its first step",
		Long:  "Settings given with -f and --set hold for this task from now on, over the run's: every later lgtm call about the task uses them.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			r, err := openRun(args[0], v)
			if err != nil {
				return err
			}
			defer r.db.Close()
			task := r.state.Task(args[0], &r.settings.Pipeline)
			if err := r.needGit(args[0], task); err != nil {
				return err
			}
			if err := r.db.SaveTask(r.id, args[0], task); err != nil {
				return err
			}
			if err := r.call("task", args[0]); err != nil {
				return err
			}
			readings, err := usage.Readings(r.db, r.settings)
			if err != nil {
				return err
			}
			return printTask(cmd, args[0], task, r.settings, r.repo, readings)
		},
	}
	v.register(c, "this task")
	return c
}

func advanceCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "advance <id> <event>",
		Short: "Move a task by the event its step ended with and print the step it enters",
		Long:  "The events a step takes are the ones lgtm task prints under events.",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			r, err := openRun(args[0], values{})
			if err != nil {
				return err
			}
			defer r.db.Close()
			prev := ""
			if cur := r.state.Tasks[args[0]]; cur != nil {
				prev = cur.Step
			}
			if args[1] == "LANDED" && r.settings.Pipeline.Branch(prev) {
				if err := r.checkVerified(args[0], r.state.Tasks[args[0]]); err != nil {
					return err
				}
			}
			task, err := r.state.Advance(args[0], args[1], &r.settings.Pipeline)
			if err != nil {
				return err
			}
			if err := r.needGit(args[0], task); err != nil {
				return err
			}
			if r.git {
				switch {
				case args[1] == "PASS" && r.settings.Pipeline.Branch(prev):
					if branch, commit, err := repo.Head(r.taskDir(args[0])); err == nil && commit != "" {
						task.VerifiedBranch, task.VerifiedCommit = branch, commit
					}
				case !r.settings.Pipeline.Branch(task.Step) || task.Step == "development":
					task.VerifiedBranch, task.VerifiedCommit = "", ""
				}
			}
			if err := r.db.SaveTask(r.id, args[0], task); err != nil {
				return err
			}
			if err := r.call("advance "+args[1], args[0]); err != nil {
				return err
			}
			if err := usage.Ingest(r.db, true); err != nil {
				fmt.Fprintln(cmd.ErrOrStderr(), "usage not read:", err)
			}
			readings, err := usage.Readings(r.db, r.settings)
			if err != nil {
				return err
			}
			return printTask(cmd, args[0], task, r.settings, r.repo, readings)
		},
	}
}

func statusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Print the step of every task of the run",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			r, err := openRun("", values{})
			if err != nil {
				return err
			}
			defer r.db.Close()
			for _, id := range r.state.IDs() {
				task := r.state.Tasks[id]
				line := fmt.Sprintf("%s\t%s", id, task.Step)
				if task.Round > 0 {
					line += fmt.Sprintf("\tround %d", task.Round)
				}
				fmt.Fprintln(cmd.OutOrStdout(), line)
			}
			return nil
		},
	}
}

type run struct {
	repo     string
	main     string
	git      bool
	settings *settings.Settings
	db       *store.DB
	id       int64
	state    *pipeline.State
}

func openRun(task string, v values) (*run, error) {
	root, git, err := repoRoot()
	if err != nil {
		return nil, err
	}
	db, id, main, err := startRun()
	if err != nil {
		return nil, err
	}
	if err := v.save(db, id, task); err != nil {
		db.Close()
		return nil, err
	}
	layers, err := layersOf(db, id, task)
	if err != nil {
		db.Close()
		return nil, err
	}
	s, err := load(layers...)
	if err != nil {
		db.Close()
		return nil, err
	}
	st, err := db.State(id)
	if err != nil {
		db.Close()
		return nil, err
	}
	return &run{repo: root, main: main, git: git, settings: s, db: db, id: id, state: st}, nil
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

func (r *run) call(command, task string) error {
	driver, session := usage.Caller()
	return r.db.Call(r.id, time.Now(), command, task, driver, session)
}

func openDB() (*store.DB, error) {
	path, err := store.Path()
	if err != nil {
		return nil, err
	}
	return store.Open(path)
}

func startRun() (*store.DB, int64, string, error) {
	main, err := mainRepo()
	if err != nil {
		return nil, 0, "", err
	}
	db, err := openDB()
	if err != nil {
		return nil, 0, "", err
	}
	id, err := db.StartRun(main, time.Now())
	if err != nil {
		db.Close()
		return nil, 0, "", err
	}
	return db, id, main, nil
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
	s, err := runSettings(db, e.Run, "")
	if err != nil {
		return "", err
	}
	readings, err := usage.Readings(db, s)
	if err != nil {
		return "", err
	}
	return usage.Warning(readings), nil
}

func runSettings(db *store.DB, run int64, task string) (*settings.Settings, error) {
	repo, err := db.RunRepo(run)
	if err != nil {
		return nil, err
	}
	layers, err := layersOf(db, run, task)
	if err != nil {
		return nil, err
	}
	return loadAt(repo, layers...)
}

func harnesses(db *store.DB, run int64) ([]string, error) {
	tasks, err := db.TasksWithValues(run)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, task := range append([]string{""}, tasks...) {
		s, err := runSettings(db, run, task)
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
			hs, err := harnesses(db, run)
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
			r, err := openRun(task, values{})
			if err != nil {
				return err
			}
			defer r.db.Close()
			hs, err := harnesses(r.db, r.id)
			if err != nil {
				return err
			}
			if err := usage.Refresh(r.db, hs, time.Now(), limitsMaxAge, true); err != nil {
				return err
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
	c.Flags().StringVar(&task, "task", "", "with the overrides of this task")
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
	var asJSON bool
	c := &cobra.Command{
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
				return report.Build(db, main, roles, m, time.Now())
			}
			if asJSON {
				r, err := build()
				if err != nil {
					return err
				}
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				return enc.Encode(r)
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
	c.Flags().BoolVar(&asJSON, "json", false, "print the report as JSON instead")
	return c
}

func checkCmd() *cobra.Command {
	var v values
	c := &cobra.Command{
		Use:   "check",
		Short: "Check that the pipeline can start: role files, skills, commands, tools, hooks; exit 1 on a failed check",
		Long:  "Settings given with -f and --set hold for the run from now on, over the settings files: every later lgtm call in the run uses them.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, git, err := repoRoot()
			if err != nil {
				return err
			}
			db, run, main, err := startRun()
			if err != nil {
				return err
			}
			defer db.Close()
			if err := v.save(db, run, ""); err != nil {
				return err
			}
			layers, err := layersOf(db, run, "")
			if err != nil {
				return err
			}
			s, err := load(layers...)
			if err != nil {
				return err
			}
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
			if git {
				fmt.Fprintf(out, "ok    run: %s\n", main)
			} else {
				fmt.Fprintf(out, "--    run: %s, not in a git repository: a task stops before a step that works on its branch\n", main)
			}
			if err := usage.Ingest(db, true); err != nil {
				return err
			}
			hooks, err := usage.Hooks(db, s.Hooks)
			if err != nil {
				return err
			}
			for _, h := range hooks {
				fmt.Fprintf(out, "%s\n", h.Line)
				if h.Failed {
					failures = append(failures, h.Line)
				}
			}
			if err := usage.Refresh(db, slices.Sorted(maps.Keys(s.Limits)), time.Now(), 0, true); err != nil {
				return err
			}
			readings, err := usage.Readings(db, s)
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
	v.register(c, "the run")
	return c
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
