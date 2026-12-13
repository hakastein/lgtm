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
	"slices"
	"strconv"
	"strings"
	"time"

	jsonpatch "github.com/evanphx/json-patch/v5"
	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"
	"mvdan.cc/sh/v3/interp"
	"mvdan.cc/sh/v3/syntax"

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
		Short:         "Settings of the lgtm pipeline",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.AddCommand(configCmd(), setCmd(), checkCmd(), taskCmd(), advanceCmd(), statusCmd(), limitsCmd(), hookCmd(), ingestCmd(), refreshCmd(), reportCmd())
	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func configCmd() *cobra.Command {
	var task string
	c := &cobra.Command{
		Use:   "config",
		Short: "Print the merged settings as YAML, with the run's overrides and the task's",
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
			overrides, err := overridesOf(db, run, task)
			if err != nil {
				return err
			}
			s, err := load(overrides...)
			if err != nil {
				return err
			}
			enc := yaml.NewEncoder(cmd.OutOrStdout())
			enc.SetIndent(2)
			return enc.Encode(s)
		},
	}
	c.Flags().StringVar(&task, "task", "", "add the overrides of this task")
	return c
}

func setCmd() *cobra.Command {
	var task string
	var reset bool
	c := &cobra.Command{
		Use:   "set",
		Short: "Override the settings for the run, or for one task, by a YAML patch on stdin; print the override",
		Long: "The patch merges into the override set before it as a JSON Merge Patch: maps merge key by key, a list or a value replaces, null removes a key.\n" +
			"The run's override goes over the settings files, a task's over the run's. --reset removes the override.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			db, run, _, err := startRun()
			if err != nil {
				return err
			}
			defer db.Close()
			var patch []byte
			if !reset {
				doc := map[string]any{}
				data, err := io.ReadAll(cmd.InOrStdin())
				if err != nil {
					return err
				}
				if err := yaml.Unmarshal(data, &doc); err != nil {
					return fmt.Errorf("the patch: %w", err)
				}
				if patch, err = json.Marshal(doc); err != nil {
					return err
				}
				before, err := db.Override(run, task)
				if err != nil {
					return err
				}
				if before != nil {
					if patch, err = jsonpatch.MergeMergePatches(before, patch); err != nil {
						return err
					}
				}
			}
			overrides, err := overridesOf(db, run, "")
			if err != nil {
				return err
			}
			if task == "" {
				overrides = nil
			}
			if patch != nil {
				overrides = append(overrides, settings.Override{Scope: scopeOf(task), Patch: patch})
			}
			if _, err := load(overrides...); err != nil {
				return err
			}
			if err := db.SetOverride(run, task, patch); err != nil {
				return err
			}
			if patch == nil {
				return nil
			}
			var doc any
			if err := json.Unmarshal(patch, &doc); err != nil {
				return err
			}
			enc := yaml.NewEncoder(cmd.OutOrStdout())
			enc.SetIndent(2)
			return enc.Encode(doc)
		},
	}
	c.Flags().StringVar(&task, "task", "", "override for this task only")
	c.Flags().BoolVar(&reset, "reset", false, "remove the override")
	return c
}

func scopeOf(task string) string {
	if task == "" {
		return "run"
	}
	return "task " + task
}

// overridesOf returns the run's override and the task's, in the order Load applies them. With run 0 there are none;
// with no task, only the run's.
func overridesOf(db *store.DB, run int64, task string) ([]settings.Override, error) {
	var out []settings.Override
	if run == 0 {
		return nil, nil
	}
	scopes := []string{""}
	if task != "" {
		scopes = append(scopes, task)
	}
	for _, scope := range scopes {
		patch, err := db.Override(run, scope)
		if err != nil {
			return nil, err
		}
		if patch != nil {
			out = append(out, settings.Override{Scope: scopeOf(scope), Patch: patch})
		}
	}
	return out, nil
}

// report is what the orchestrator needs to know about a task at its step.
type taskReport struct {
	Task         string                   `yaml:"task"`
	Step         string                   `yaml:"step"`
	Round        int                      `yaml:"round,omitempty"`
	From         string                   `yaml:"from,omitempty"`
	Outcomes     string                   `yaml:"outcomes,omitempty"`
	Orchestrator settings.Orchestrator    `yaml:"orchestrator,omitempty"`
	Roles        map[string]settings.Role `yaml:"roles,omitempty"`
	// Helpers are the roles the step's roles hand parts of their work to.
	Helpers map[string]settings.Role `yaml:"helpers,omitempty"`
	Limits  []string                 `yaml:"limits,omitempty"`
	Held    map[string]string        `yaml:"held,omitempty"`
}

var outcomesOf = map[string]string{
	pipeline.Design:       "pass",
	pipeline.DesignReview: "pass",
	pipeline.Approval:     "pass, change",
	pipeline.Development:  "pass, change",
	pipeline.Review:       "pass, fix",
	pipeline.QA:           "pass, fix",
	pipeline.Landing:      "pass",
	pipeline.Gate:         "pass, fix, change",
}

func printTask(cmd *cobra.Command, id string, task *pipeline.Task, s *settings.Settings, repo string, readings []usage.Reading) error {
	r := taskReport{Task: id, Step: task.Step, Round: task.Round, From: task.From,
		Outcomes: outcomesOf[task.Step], Orchestrator: s.Orchestrator}
	for _, reading := range readings {
		r.Limits = append(r.Limits, reading.String())
	}
	if names := s.Pipeline[task.Step]; len(names) > 0 {
		r.Roles = map[string]settings.Role{}
		for _, name := range names {
			r.Roles[name] = withRoleFile(s, repo, name)
		}
	}
	for queue := slices.Clone(s.Pipeline[task.Step]); len(queue) > 0; queue = queue[1:] {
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
		role.File, _ = s.RoleFile(repo, role.File)
	}
	return role
}

func taskCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "task <id>",
		Short: "Print the step a task stands at and the roles to launch; a new task enters its first step",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			r, err := openRun(args[0])
			if err != nil {
				return err
			}
			defer r.db.Close()
			task := r.state.Task(args[0], r.settings)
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
}

func advanceCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "advance <id> <outcome>",
		Short: "Move a task by the outcome of its step and print the step it enters",
		Long:  "Outcomes: pass — the step is finished; fix — review or qa found something for the developer; change — the design has to change.",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			r, err := openRun(args[0])
			if err != nil {
				return err
			}
			defer r.db.Close()
			task, err := r.state.Advance(args[0], args[1], r.settings)
			if err != nil {
				return err
			}
			if err := r.needGit(args[0], task); err != nil {
				return err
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
			r, err := openRun("")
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
				if task.From != "" {
					line += "\tfrom " + task.From
				}
				fmt.Fprintln(cmd.OutOrStdout(), line)
			}
			return nil
		},
	}
}

type run struct {
	repo     string
	git      bool
	settings *settings.Settings
	db       *store.DB
	id       int64
	state    *pipeline.State
}

// openRun starts the run of the working directory, or opens it, with the settings that hold for task: the files
// with the run's override, and the task's when task is set.
func openRun(task string) (*run, error) {
	root, git, err := repoRoot()
	if err != nil {
		return nil, err
	}
	db, id, _, err := startRun()
	if err != nil {
		return nil, err
	}
	overrides, err := overridesOf(db, id, task)
	if err != nil {
		db.Close()
		return nil, err
	}
	s, err := load(overrides...)
	if err != nil {
		db.Close()
		return nil, err
	}
	st, err := db.State(id)
	if err != nil {
		db.Close()
		return nil, err
	}
	return &run{repo: root, git: git, settings: s, db: db, id: id, state: st}, nil
}

func (r *run) needGit(id string, task *pipeline.Task) error {
	if r.git || !pipeline.NeedsGit(task.Step) {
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
		Long:  "Drivers: claude, codex, antigravity. A session in a directory without an lgtm run is not recorded.",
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
	overrides, err := overridesOf(db, run, task)
	if err != nil {
		return nil, err
	}
	return loadAt(repo, overrides...)
}

// harnesses returns the harnesses whose windows the run watches: those the run's settings limit and those any
// task's override adds.
func harnesses(db *store.DB, run int64) ([]string, error) {
	tasks, err := db.OverriddenTasks(run)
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
			r, err := openRun(task)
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
			if s, err := load(); err == nil {
				for name := range s.Roles {
					roles = append(roles, name)
				}
			}
			build := func() (*report.Report, error) {
				if err := usage.Ingest(db, true); err != nil {
					return nil, err
				}
				return report.Build(db, main, roles, time.Now())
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
	return &cobra.Command{
		Use:   "check",
		Short: "Check that the pipeline can start: role files, skills, commands, tools, hooks; exit 1 on a failed check",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, git, err := repoRoot()
			if err != nil {
				return err
			}
			s, err := load()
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
			db, _, main, err := startRun()
			if err != nil {
				return err
			}
			defer db.Close()
			if git {
				fmt.Fprintf(out, "ok    run: %s\n", main)
			} else {
				fmt.Fprintf(out, "--    run: %s, not in a git repository: a task stops before %s\n", main, pipeline.Development)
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
			return nil
		},
	}
}

func load(overrides ...settings.Override) (*settings.Settings, error) {
	root, _, err := repoRoot()
	if err != nil {
		return nil, err
	}
	return loadAt(root, overrides...)
}

// loadAt loads the settings of the repository root with the overrides and checks every harness they name against
// the drivers lgtm has.
func loadAt(root string, overrides ...settings.Override) (*settings.Settings, error) {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return nil, err
	}
	s, err := settings.Load(configDir, root, overrides...)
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
