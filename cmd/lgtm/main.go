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

	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"
	"mvdan.cc/sh/v3/interp"
	"mvdan.cc/sh/v3/syntax"

	"github.com/hakastein/lgtm/internal/machine"
	"github.com/hakastein/lgtm/internal/pipeline"
	"github.com/hakastein/lgtm/internal/repo"
	"github.com/hakastein/lgtm/internal/report"
	"github.com/hakastein/lgtm/internal/rundir"
	"github.com/hakastein/lgtm/internal/settings"
	"github.com/hakastein/lgtm/internal/store"
	"github.com/hakastein/lgtm/internal/usage"
)

var version = "dev"

func main() {
	root := &cobra.Command{
		Use:     "lgtm",
		Version: version,
		Short:   "Workflow engine for LGTM runs",
		Long: `Workflow engine for LGTM runs: holds the merged settings, the active workflow state machine, every task's current step, and subscription limits outside agent context.

Typical orchestrator flow:
  1. lgtm run start              start (or resume) the repository's run and get its directory
  2. lgtm check                  verify roles, skills, tools, prices, hooks and limits
  3. lgtm task create <id>       enter a task at the workflow's initial step
  4. lgtm task advance <id> <ev> advance a task by the event its step ended with
  5. lgtm task show / task list  inspect one task or all tasks at any time (e.g. after compaction)

Read commands (check, config, limits, pipeline, report, task list, task show) never change run state.
State-changing commands (run start, task create/advance/delete, config set/unset) change run state; all except run start require an active run, and every refusal exits 1.
task write writes a role's answer and attachments to the run directory without changing run state or recording a call; hook records harness events.
Run "lgtm <command> --help" for flags and details.`,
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
		Short: "Print the active workflow as a Mermaid flowchart with loops and limits",
		Long: "Print the active workflow as a Mermaid flowchart.\n" +
			"Boxes are step groups, bold arrows are the passing path, dotted arrows are limited transitions (≤ n), and comments list each limit with the loops it caps.\n" +
			"With --task <id>, highlights the task's current step and prints how often it took each limited transition.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			db, err := openCache()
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
			m := &r.settings.Pipeline
			if r.task == nil {
				_, err = fmt.Fprint(cmd.OutOrStdout(), m.Mermaid("", nil))
				return err
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), m.Mermaid(r.task.Step, r.task.Taken(m)))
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
	Branch  string                   `yaml:"branch,omitempty"`
	// Worktree is where the task's working tree is, or is to be made.
	Worktree string              `yaml:"worktree,omitempty"`
	TaskFile string              `yaml:"task-file,omitempty"`
	Answers  map[string][]string `yaml:"answers,omitempty"`
	Launches []taskLaunch        `yaml:"launches,omitempty"`
	History  []historyLine       `yaml:"history,omitempty"`
}

type taskLaunch struct {
	Role   string `yaml:"role"`
	Model  string `yaml:"model,omitempty"`
	Brief  string `yaml:"brief"`
	Answer string `yaml:"answer,omitempty"`
	Write  string `yaml:"write,omitempty"`
	// Persistent is how long the agent of this launch is kept for later launches; empty is for this one only.
	Persistent string `yaml:"persistent,omitempty"`
	// Continues is the path to the newest existing brief of an earlier launch for this role and model, or empty if none exists.
	Continues string `yaml:"continues,omitempty"`
}

type taskFiles struct {
	answers  map[string][]string
	launches []taskLaunch
	taskFile string
}

func buildTaskFiles(main, id string, task *pipeline.Task, s *settings.Settings) (taskFiles, error) {
	root := rundir.Root(main)
	taskFile, err := rundir.TaskFile(root, id)
	if err != nil {
		return taskFiles{}, err
	}
	var steps []string
	for _, name := range s.Pipeline.Order() {
		if st, _ := s.Pipeline.State(name); !st.Final() {
			steps = append(steps, name)
		}
	}
	answers, err := rundir.TaskAnswers(root, id, steps)
	if err != nil {
		return taskFiles{}, err
	}
	out := taskFiles{taskFile: taskFile, answers: answers}
	state, _ := s.Pipeline.State(task.Step)
	if state.Final() || len(state.Meta.Roles) == 0 {
		return out, nil
	}
	addLaunch := func(name string, seated bool) error {
		role := s.Roles[name]
		models := role.Models
		if len(models) == 0 {
			models = []string{""}
		}
		for _, model := range models {
			var nameModel string
			var err error
			if seated {
				nameModel, err = s.Seat(task.Step, name, model)
			} else {
				nameModel, err = role.NameModel(model)
			}
			if err != nil {
				return err
			}
			brief, err := rundir.Brief(root, id, task.Step, task.Round, name, nameModel)
			if err != nil {
				return err
			}
			entry := taskLaunch{Role: name, Model: model, Brief: brief}
			if seated {
				if entry.Answer, err = rundir.Answer(root, id, task.Step, task.Round, name, nameModel); err != nil {
					return err
				}
				if entry.Write, err = writeCommand(id, name, nameModel); err != nil {
					return err
				}
				if state.Meta.Persistent != nil {
					entry.Persistent = *state.Meta.Persistent
				}
				for _, v := range task.Continues(&s.Pipeline, name) {
					earlier, err := rundir.Brief(root, id, v.Step, v.Round, name, nameModel)
					if err != nil {
						return err
					}
					if info, err := os.Stat(earlier); err == nil && info.Mode().IsRegular() {
						entry.Continues = earlier
						break
					}
				}
			}
			out.launches = append(out.launches, entry)
		}
		return nil
	}
	for _, name := range state.Meta.Roles {
		if err := addLaunch(name, true); err != nil {
			return taskFiles{}, err
		}
	}
	for _, name := range s.StepHelpers(task.Step) {
		if err := addLaunch(name, false); err != nil {
			return taskFiles{}, err
		}
	}
	return out, nil
}

func writeCommand(id, role, nameModel string) (string, error) {
	args := []string{"lgtm", "task", "write", id, role}
	if nameModel != "" {
		args = append(args, "--model", nameModel)
	}
	quoted := make([]string, len(args))
	for i, arg := range args {
		q, err := syntax.Quote(arg, syntax.LangPOSIX)
		if err != nil {
			return "", err
		}
		quoted[i] = q
	}
	return strings.Join(quoted, " "), nil
}

type historyLine pipeline.Visit

// MarshalYAML prints a visit as one line: its step, round, outcome and commit.
func (h historyLine) MarshalYAML() (any, error) {
	var n yaml.Node
	if err := n.Encode(struct {
		Step    string `yaml:"step"`
		Round   int    `yaml:"round"`
		Outcome string `yaml:"outcome"`
		Commit  string `yaml:"commit,omitempty"`
	}{h.Step, h.Round, h.Outcome, h.Commit}); err != nil {
		return nil, err
	}
	n.Style = yaml.FlowStyle
	return &n, nil
}

func (r *run) printTask(cmd *cobra.Command, id string, task *pipeline.Task, files taskFiles, readings []usage.Reading) error {
	s := r.settings
	m := &s.Pipeline
	state, _ := m.State(task.Step)
	view := taskReport{Task: id, Step: task.Step, Round: task.Round, By: state.Meta.By, Events: m.Events(task.Step),
		Orchestrator: s.Orchestrator, Branch: s.Branch,
		TaskFile: files.taskFile, Answers: files.answers, Launches: files.launches}
	if r.git && !state.Final() {
		view.Worktree = s.TaskWorktree(r.main, id)
	}
	for _, v := range task.History() {
		view.History = append(view.History, historyLine(v))
	}
	if state.Meta.File != "" {
		view.File, _ = s.File(r.main, state.Meta.File)
	}
	if view.Orchestrator.Soul != "" {
		view.Orchestrator.Soul, _ = s.File(r.main, view.Orchestrator.Soul)
	}
	if last, ok := task.Last(); ok {
		for _, e := range m.RanOut(last) {
			view.RanOut = append(view.RanOut, fmt.Sprintf("%s: %d of %d", e, m.Limit(e), m.Limit(e)))
		}
	}
	taken := task.Taken(m)
	for _, e := range m.Transitions() {
		if limit := m.Limit(e); limit > 0 && taken[e] > 0 {
			view.Loops = append(view.Loops, fmt.Sprintf("%s: %d of %d", e, taken[e], limit))
		}
	}
	for _, reading := range readings {
		view.Limits = append(view.Limits, reading.String())
	}
	if names := state.Meta.Roles; len(names) > 0 {
		view.Roles = map[string]settings.Role{}
		for _, name := range names {
			view.Roles[name] = withRoleFile(s, r.main, name)
		}
	}
	if helpers := s.StepHelpers(task.Step); len(helpers) > 0 {
		view.Helpers = make(map[string]settings.Role, len(helpers))
		for _, name := range helpers {
			view.Helpers[name] = withRoleFile(s, r.main, name)
		}
	}
	orchestrator, _ := usage.Caller()
	for name, role := range mergedRoles(view.Roles, view.Helpers) {
		harness := orchestrator
		if role.Command != "" {
			harness = role.Harness
		}
		if held := usage.Held(readings, harness); held != "" {
			if view.Held == nil {
				view.Held = map[string]string{}
			}
			view.Held[name] = held
		}
	}
	enc := yaml.NewEncoder(cmd.OutOrStdout())
	enc.SetIndent(2)
	return enc.Encode(view)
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
	// main is the main tree of the repository the working directory is in; the run and its settings belong to it.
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

type change struct {
	*run
	database *store.DB
}

var errNoRun = errors.New("no run: lgtm run start")

// readRun looks up the run of the working directory and its tasks; with no run it has ID 0 and no tasks.
func readRun(db *store.Reader) (*run, error) {
	git, err := inGit()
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
	return &run{main: main, git: git, db: db, id: id, state: st}, nil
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

func (r *run) load() error {
	values, err := r.db.StoredValues(r.id)
	if err != nil {
		return err
	}
	return r.loadOver(values)
}

func (r *run) loadOver(values settings.StoredValues) error {
	var err error
	r.settings, err = loadAt(r.main, values.Layers(r.taskID)...)
	return err
}

// worktree returns the working tree of task id and refuses a task with no branch pinned, or a tree that is not this
// run's working tree on that branch.
func (r *run) worktree(id string) (string, error) {
	dir := r.settings.TaskWorktree(r.main, id)
	if r.settings.Branch == "" {
		// A task being created has no values to set yet: it takes its branch with its creation.
		pin := "lgtm config set --task " + id + " branch=<name>"
		if r.task == nil {
			pin = "lgtm task create " + id + " --set branch=<name>"
		}
		return "", fmt.Errorf("the task has no branch: create it with its working tree at %s and pin it with %s", dir, pin)
	}
	return dir, repo.CheckWorktree(dir, r.main, r.settings.Branch)
}

// head reads the commit of the task's working tree for Advance; nil outside git.
func (r *run) head(id string) func() (string, error) {
	if !r.git {
		return nil
	}
	return func() (string, error) {
		dir, err := r.worktree(id)
		if err != nil {
			return "", err
		}
		return repo.Head(dir)
	}
}

func (r *run) needWorktree(id string, task *pipeline.Task) error {
	if !r.settings.Pipeline.Branch(task.Step) {
		return nil
	}
	if !r.git {
		return fmt.Errorf("task %s cannot enter %s: the task's branch and diff need a git repository, and %s is not in one; run git init there and repeat", id, task.Step, r.main)
	}
	if _, err := r.worktree(id); err != nil {
		return fmt.Errorf("task %s cannot enter %s: %w", id, task.Step, err)
	}
	return nil
}

func (w *change) apply(command, task string, do func(*store.Tx) error) error {
	return w.database.Change(w.id, callOf(command, task), do)
}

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

func openCache() (*store.Cache, error) {
	db, err := openDB()
	if err != nil {
		return nil, err
	}
	return db.Cache, nil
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
		Short: "Record a harness hook event from stdin; invoked by harnesses, always exits 0",
		Long: "Record a harness hook event from stdin; invoked by the harness, always exits 0.\n" +
			"Drivers: claude, codex, antigravity. Events outside a directory with a started run are ignored.\n" +
			"On UserPromptSubmit in the orchestrator session, emits near-limit warnings as additionalContext.",
		Args: cobra.ExactArgs(1),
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
	db, err := openCache()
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

func runSettings(db *store.Reader, runID int64) (*settings.Settings, error) {
	repo, values, err := runValues(db, runID)
	if err != nil {
		return nil, err
	}
	return loadAt(repo, values.Layers("")...)
}

func runValues(db *store.Reader, runID int64) (string, settings.StoredValues, error) {
	repo, err := db.RunRepo(runID)
	if err != nil {
		return "", settings.StoredValues{}, err
	}
	values, err := db.StoredValues(runID)
	return repo, values, err
}

// harnesses lists the harnesses the run or any of its tasks limits. A scope that does not load is skipped: it holds
// no roles, and its own commands name what is wrong with it.
func harnesses(repo string, values settings.StoredValues) []string {
	seen := map[string]bool{}
	for _, task := range append([]string{""}, slices.Sorted(maps.Keys(values.Tasks))...) {
		s, err := loadAt(repo, values.Layers(task)...)
		if err != nil {
			continue
		}
		for harness := range s.Limits {
			seen[harness] = true
		}
	}
	return slices.Sorted(maps.Keys(seen))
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
			runID, err := strconv.ParseInt(args[0], 10, 64)
			if err != nil {
				return err
			}
			db, err := openCache()
			if err != nil {
				return err
			}
			defer db.Close()
			repo, values, err := runValues(db.Reader, runID)
			if err != nil {
				return err
			}
			return usage.Refresh(db, harnesses(repo, values), time.Now(), limitsMaxAge, false)
		},
	}
}

func limitsCmd() *cobra.Command {
	var task string
	c := &cobra.Command{
		Use:   "limits",
		Short: "Print configured subscription windows against their limits",
		Long: "Print configured subscription windows against their limits (refreshed at most once a minute).\n" +
			"Each line is prefixed with ok, NEAR (within 10% of limit), or STOP (limit reached or unread). Use --task to include task overrides.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			db, err := openCache()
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
			if err := usage.Refresh(db, slices.Sorted(maps.Keys(r.settings.Limits)), time.Now(), limitsMaxAge, true); err != nil {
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
			db, err := openCache()
			if err != nil {
				return err
			}
			defer db.Close()
			return usage.Ingest(db, false)
		},
	}
}

func reportCmd() *cobra.Command {
	var open bool
	c := &cobra.Command{
		Use:   "report",
		Short: "Serve the HTML report of run time, tokens and cost; prints URL until stopped",
		Long: "Ingest recorded session journals and serve an HTML report of time, tokens, cache, cost and owner waiting by task, role, model and session.\n" +
			"Prints the local URL to stdout and serves until stopped (Ctrl+C). Use --open to open the URL in a browser.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			db, err := openCache()
			if err != nil {
				return err
			}
			defer db.Close()
			r, err := readRun(db.Reader)
			if err != nil {
				return err
			}
			var roles []string
			var m *machine.Machine
			if err := r.load(); err == nil {
				for name := range r.settings.Roles {
					roles = append(roles, name)
				}
				m = &r.settings.Pipeline
			}
			build := func() (*report.Report, error) {
				if err := usage.Ingest(db, true); err != nil {
					return nil, err
				}
				return report.Build(db.Reader, r.main, roles, m, time.Now())
			}
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				return err
			}
			url := "http://" + ln.Addr().String() + "/"
			fmt.Fprintln(cmd.OutOrStdout(), url)
			if open {
				report.Browse(url)
			}
			return http.Serve(ln, report.Handler(build))
		},
	}
	c.Flags().BoolVar(&open, "open", false, "open the address in the browser")
	return c
}

func checkCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "check",
		Short: "Verify the workflow can start; exits 1 on failure",
		Long: "Verify that the configured workflow can start and exit 1 if any check fails.\n" +
			"Checks role files, step files, skills, orchestrator soul, command role binaries on PATH, tool check commands, the prices catalog, hooks for harnesses in hooks, and subscription windows in limits.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			db, err := openCache()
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
			root, s := r.main, r.settings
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
			if err := usage.Refresh(db, slices.Sorted(maps.Keys(s.Limits)), time.Now(), 0, true); err != nil {
				return err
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
			if s.Orchestrator.Soul != "" {
				if soul, ok := s.File(root, s.Orchestrator.Soul); ok {
					fmt.Fprintf(out, "ok    soul: %s\n", soul)
				}
			}
			return nil
		},
	}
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

func inGit() (bool, error) {
	dir, err := os.Getwd()
	if err != nil {
		return false, err
	}
	_, git := repo.Root(dir)
	return git, nil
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
