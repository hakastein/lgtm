package main

import (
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

	"github.com/hakastein/lgtm/internal/pipeline"
	"github.com/hakastein/lgtm/internal/repo"
	"github.com/hakastein/lgtm/internal/report"
	"github.com/hakastein/lgtm/internal/rundir"
	"github.com/hakastein/lgtm/internal/settings"
	"github.com/hakastein/lgtm/internal/store"
	"github.com/hakastein/lgtm/internal/usage"
	"github.com/hakastein/lgtm/internal/workflow"
)

var version = "dev"

func main() {
	root := &cobra.Command{
		Use:     "lgtm",
		Version: version,
		Short:   "Workflow engine for LGTM runs",
		Long: `Workflow engine for LGTM runs: loads JavaScript workflows built on the LGTM SDK, checks and draws them, tracks every task's state, and enforces subscription limits.

Typical orchestrator flow:
  1. lgtm run start                                 start (or resume) the repository's run
  2. lgtm workflow list                             discover workflows and their descriptions
  3. lgtm check                                     verify workflows, skills, checks, prices, hooks and limits
  4. lgtm task create <id> --workflow <w> --reason <why>  enter a task at the workflow's start step
  5. lgtm task advance <id> [event]                 advance a task once launches report or owner decides
  6. lgtm task show / task list                     inspect one task or all tasks at any time

Read commands (check, config, limits, report, workflow list/draw/show/walk, task list, task show) never change run state.
State-changing commands (run start, task create/report/relaunch/advance/delete, config set/unset) change run state; all except run start require an active run, and every refusal exits 1.
Run "lgtm <command> --help" for flags and details.`,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.AddCommand(runCmd(), configCmd(), checkCmd(), workflowCmd(), taskCmd(), limitsCmd(), hookCmd(), ingestCmd(), refreshCmd(), reportCmd())
	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// run is the run of the working directory as a command that only reads sees it: through a Reader, so it has no
// write to make.
type run struct {
	main     string
	git      bool
	db       *store.Reader
	id       int64
	state    *pipeline.State
	taskID   string
	task     *pipeline.Task
	settings *settings.Settings
}

type change struct {
	*run
	database *store.DB
}

var errNoRun = errors.New("no run: lgtm run start")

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

func (w *change) apply(command, task string, do func(*store.Tx) error) error {
	return w.database.Change(w.id, callOf(command, task), do)
}

func callOf(command, task string) store.Call {
	driver, session := usage.Caller()
	return store.Call{Time: time.Now(), Command: command, Task: task, Driver: driver, Session: session, Actor: store.ActorOrchestrator}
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

const promptEvent = "UserPromptSubmit"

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
	repoDir, values, err := runValues(db, runID)
	if err != nil {
		return nil, err
	}
	return loadAt(repoDir, values.Layers("")...)
}

func runValues(db *store.Reader, runID int64) (string, settings.StoredValues, error) {
	repoDir, err := db.RunRepo(runID)
	if err != nil {
		return "", settings.StoredValues{}, err
	}
	values, err := db.StoredValues(runID)
	return repoDir, values, err
}

func harnesses(repoDir string, values settings.StoredValues) []string {
	seen := map[string]bool{}
	for _, task := range append([]string{""}, slices.Sorted(maps.Keys(values.Tasks))...) {
		s, err := loadAt(repoDir, values.Layers(task)...)
		if err != nil {
			continue
		}
		for harness := range s.Limits {
			seen[harness] = true
		}
	}
	return slices.Sorted(maps.Keys(seen))
}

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
			repoDir, values, err := runValues(db.Reader, runID)
			if err != nil {
				return err
			}
			return usage.Refresh(db, harnesses(repoDir, values), time.Now(), limitsMaxAge, false)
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
		Short: "Serve the HTML report of run time, tokens and cost",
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
			build := func() (*report.Report, error) {
				if err := usage.Ingest(db, true); err != nil {
					return nil, err
				}
				return report.Build(db.Reader, r.main, time.Now())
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
		Use:   "check [workflow]",
		Short: "Verify workflows and settings can start; exits 1 on failure",
		Long: "Verify that discovered workflows (or the named workflow) and settings can start, and exit 1 if any check fails.\n" +
			"Builds and validates workflows, warns on unlimited loops, runs workflow tool checks through allowed-programs, checks role files, skills, command binaries, models, launch collisions, prices, hooks and subscription limits.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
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
			configDir, err := os.UserConfigDir()
			if err != nil {
				return err
			}
			root, s := r.main, r.settings
			out := cmd.OutOrStdout()
			failures := s.Preflight(root)
			for _, failure := range failures {
				fmt.Fprintf(out, "FAIL  %s\n", failure)
			}

			// Discover and validate workflows.
			var target []workflow.Discovered
			var discErr error
			if len(args) == 1 {
				var d workflow.Discovered
				d, discErr = workflow.Find(configDir, root, args[0])
				if discErr == nil {
					target = []workflow.Discovered{d}
				}
			} else {
				target, discErr = workflow.Discover(configDir, root)
			}
			if discErr != nil {
				failures = append(failures, discErr.Error())
				fmt.Fprintf(out, "FAIL  workflows: %v\n", discErr)
			} else {
				if len(target) == 0 && len(args) == 0 {
					fmt.Fprintln(out, "--    workflows: none found")
				}
				for _, d := range target {
					snap, err := workflow.Build(cmd.Context(), os.DirFS(d.Dir), filepath.Base(d.File))
					if err != nil {
						failures = append(failures, err.Error())
						fmt.Fprintf(out, "FAIL  workflow.%s: %v\n", d.Name, err)
						continue
					}
					snap.Name = d.Name
					snap.EntryFile = d.File
					fmt.Fprintf(out, "ok    workflow.%s (%s)\n", d.Name, d.Source)

					for _, cyc := range snap.Graph.Unlimited() {
						fmt.Fprintf(out, "WARN  workflow.%s: loop %s has no limit and no owner step (may not end)\n", d.Name, strings.Join(cyc, " → "))
					}

					for _, chk := range snap.Graph.Checks {
						logEntry, chkErr := workflow.RunCheck(cmd.Context(), chk, root, s.AllowedPrograms)
						if chkErr != nil {
							failures = append(failures, chkErr.Error())
							fmt.Fprintf(out, "FAIL  check.%s.%s: %v\n", d.Name, chk.Name, chkErr)
							if logEntry.Stderr != "" {
								fmt.Fprintln(out, logEntry.Stderr)
							}
						} else {
							fmt.Fprintf(out, "ok    check.%s.%s\n", d.Name, chk.Name)
						}
					}

					wfFailures := probeWorkflow(cmd.Context(), out, root, snap, s)
					failures = append(failures, wfFailures...)
				}
			}

			if catalog, err := usage.Catalog(s); err != nil {
				failures = append(failures, "prices")
				fmt.Fprintf(out, "FAIL  prices: %s: %v\n", s.Prices, err)
			} else {
				fmt.Fprintf(out, "ok    prices: %d models from %s\n", len(catalog), s.Prices)
			}
			if r.id != 0 {
				fmt.Fprintf(out, "ok    run: %s\n", r.main)
			} else {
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
			if s.Soul != "" {
				if soul, ok := s.File(root, s.Soul); ok {
					fmt.Fprintf(out, "ok    soul: %s\n", soul)
				}
			}
			if len(failures) > 0 {
				return fmt.Errorf("check failed: %d checks failed", len(failures))
			}
			return nil
		},
	}
}

func probeWorkflow(ctx context.Context, out io.Writer, root string, snap *workflow.Snapshot, s *settings.Settings) []string {
	var failures []string
	addFail := func(format string, args ...any) {
		msg := fmt.Sprintf(format, args...)
		failures = append(failures, msg)
		fmt.Fprintf(out, "FAIL  %s\n", msg)
	}

	taskFile, _ := rundir.TaskFile(rundir.Root(root), "CHECK")
	probeTC := workflow.TaskContext{
		ID:       "CHECK",
		Workflow: snap.Name,
		Reason:   "check",
		Round:    1,
		Repo:     root,
		RunDir:   rundir.Root(root),
		Worktree: root,
		TaskFile: taskFile,
		Data:     map[string]string{},
		Answers:  map[string][]string{},
	}

	checkBrief := func(step string, b workflow.Brief, parentCount int) []rundir.LaunchKey {
		var keys []rundir.LaunchKey
		where := fmt.Sprintf("%s.%s.%s", snap.Name, step, b.Slot)
		if b.Kind == "owner" {
			where = fmt.Sprintf("%s.%s", snap.Name, step)
		}
		if b.Soul != "" {
			if _, ok := s.File(root, b.Soul); !ok {
				addFail("%s: soul %s is not found", where, b.Soul)
			}
		}
		for _, it := range b.Items {
			switch it.Kind {
			case "read":
				if _, ok := s.File(root, it.Value); !ok {
					addFail("%s: file %s is not found", where, it.Value)
				}
			case "skill":
				if !s.SkillExists(root, it.Value) {
					addFail("%s: skill %s is in no skill directory", where, it.Value)
				}
			}
		}
		slots := []string{b.Slot}
		if b.Slot != "" && parentCount >= 2 {
			slots = make([]string, parentCount)
			for i := 0; i < parentCount; i++ {
				slots[i] = helperLaunchSlot(b.Slot, i, parentCount)
			}
		}
		if b.Command != "" {
			fields := strings.Fields(b.Command)
			if len(fields) > 0 {
				if _, err := exec.LookPath(fields[0]); err != nil {
					addFail("%s: command %s is not on PATH", where, fields[0])
				}
			}
			if b.Slot != "" {
				for _, sl := range slots {
					keys = append(keys, rundir.LaunchKey{Slot: sl})
				}
			}
		} else if b.Kind == "assignment" || b.Kind == "helper" {
			models := s.ResolveModels(snap.Name, step, b.Slot, b.Role)
			if len(models) == 0 {
				if !b.DynamicSkipped {
					addFail("%s: no models configured for role %s (set models.%s or models.default)", where, b.Role, b.Role)
				}
			} else if len(models) == 1 {
				for _, sl := range slots {
					keys = append(keys, rundir.LaunchKey{Slot: sl})
				}
			} else {
				for _, sl := range slots {
					for _, m := range models {
						keys = append(keys, rundir.LaunchKey{Slot: sl, Model: m})
					}
				}
			}
		}
		return keys
	}

	for _, name := range snap.Graph.Order {
		st, ok := snap.Graph.State(name)
		if !ok || (st.Kind != workflow.KindAgent && st.Kind != workflow.KindOwner) {
			continue
		}
		tc := probeTC
		tc.Step = name
		briefs, _, err := snap.ProbeEnter(ctx, name, tc)
		if err != nil {
			addFail("%s.%s: %v", snap.Name, name, err)
			continue
		}
		var keys []rundir.LaunchKey
		for _, b := range briefs {
			if b.DynamicSkipped {
				where := fmt.Sprintf("%s.%s", snap.Name, name)
				if b.Slot != "" {
					where += "." + b.Slot
				}
				if b.DynamicError != "" {
					fmt.Fprintf(out, "--    %s: dynamic brief skipped: %s\n", where, b.DynamicError)
				} else {
					fmt.Fprintf(out, "--    %s: dynamic brief skipped\n", where)
				}
			}
			bKeys := checkBrief(name, b, 1)
			keys = append(keys, bKeys...)
			parentCount := len(bKeys)
			if parentCount < 1 {
				parentCount = 1
			}
			for _, hb := range b.Helpers {
				if hb.DynamicSkipped {
					if hb.DynamicError != "" {
						fmt.Fprintf(out, "--    %s.%s.%s: dynamic brief skipped: %s\n", snap.Name, name, hb.Slot, hb.DynamicError)
					} else {
						fmt.Fprintf(out, "--    %s.%s.%s: dynamic brief skipped\n", snap.Name, name, hb.Slot)
					}
				}
				keys = append(keys, checkBrief(name, hb, parentCount)...)
			}
		}
		if len(keys) > 0 {
			if err := rundir.CheckStepLaunches(keys); err != nil {
				addFail("%s.%s: %v", snap.Name, name, err)
			}
		}
	}
	return failures
}

func loadAt(root string, layers ...settings.Layer) (*settings.Settings, error) {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return nil, err
	}
	_, inGit := repo.Root(root)
	trustLocal := true
	if inGit {
		tracked, err := repo.Tracked(root, settings.LocalFileName)
		trustLocal = err == nil && !tracked
	}
	s, err := settings.LoadWithLocalTrust(configDir, root, trustLocal, layers...)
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
	for sel, name := range s.Harnesses {
		harness("harnesses."+sel, name)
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
