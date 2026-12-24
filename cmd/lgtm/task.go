package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"
	"mvdan.cc/sh/v3/syntax"

	"github.com/hakastein/lgtm/internal/pipeline"
	"github.com/hakastein/lgtm/internal/rundir"
	"github.com/hakastein/lgtm/internal/settings"
	"github.com/hakastein/lgtm/internal/store"
	"github.com/hakastein/lgtm/internal/usage"
	"github.com/hakastein/lgtm/internal/workflow"
)

func taskCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "task",
		Short: "Create, block, inspect, list, report, relaunch, advance, or delete tasks",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	c.AddCommand(taskCreateCmd(), taskBlockCmd(), taskShowCmd(), taskListCmd(), taskReportCmd(), taskRelaunchCmd(), taskAdvanceCmd(), taskDeleteCmd())
	return c
}

type rerouteInfo struct {
	Workflow string              `yaml:"workflow"`
	Answers  map[string][]string `yaml:"answers,omitempty"`
	TaskFile string              `yaml:"task-file,omitempty"`
}

type taskOutcomeView struct {
	Name    string `yaml:"name"`
	Meaning string `yaml:"meaning"`
}

type instructionView struct {
	Text string `yaml:"text,omitempty"`
	File string `yaml:"file,omitempty"`
}

type taskHelperView struct {
	Slot               string            `yaml:"slot"`
	Role               string            `yaml:"role"`
	Model              string            `yaml:"model,omitempty"`
	Effort             string            `yaml:"effort,omitempty"`
	Harness            string            `yaml:"harness,omitempty"`
	Soul               string            `yaml:"soul,omitempty"`
	Instructions       []instructionView `yaml:"instructions,omitempty"`
	Skills             []string          `yaml:"skills,omitempty"`
	Attachments        []string          `yaml:"attachments,omitempty"`
	Commands           []string          `yaml:"commands,omitempty"`
	LaunchInstructions []string          `yaml:"launch-instructions,omitempty"`
	Brief              string            `yaml:"brief"`
	Held               string            `yaml:"held,omitempty"`
}

type taskLaunchView struct {
	Slot               string            `yaml:"slot"`
	Role               string            `yaml:"role"`
	Model              string            `yaml:"model,omitempty"`
	Effort             string            `yaml:"effort,omitempty"`
	Harness            string            `yaml:"harness,omitempty"`
	Soul               string            `yaml:"soul,omitempty"`
	Instructions       []instructionView `yaml:"instructions,omitempty"`
	Skills             []string          `yaml:"skills,omitempty"`
	Attachments        []string          `yaml:"attachments,omitempty"`
	Commands           []string          `yaml:"commands,omitempty"`
	LaunchInstructions []string          `yaml:"launch-instructions,omitempty"`
	Resume             string            `yaml:"resume,omitempty"`
	Interactive        bool              `yaml:"interactive,omitempty"`
	Outcomes           []taskOutcomeView `yaml:"outcomes,omitempty"`
	Brief              string            `yaml:"brief"`
	Answer             string            `yaml:"answer,omitempty"`
	Report             string            `yaml:"report,omitempty"`
	Attempt            int               `yaml:"attempt"`
	Status             string            `yaml:"status"`
	Outcome            string            `yaml:"outcome,omitempty"`
	Reason             string            `yaml:"reason,omitempty"`
	Held               string            `yaml:"held,omitempty"`
	Helpers            []taskHelperView  `yaml:"helpers,omitempty"`
}

type blockerView struct {
	Task  string `yaml:"task"`
	Step  string `yaml:"step,omitempty"`
	Ended bool   `yaml:"ended"`
}

type taskView struct {
	Task           string              `yaml:"task"`
	Workflow       string              `yaml:"workflow"`
	WorkflowFile   string              `yaml:"workflow-file,omitempty"`
	WorkflowDigest string              `yaml:"workflow-digest,omitempty"`
	SDKVersion     int                 `yaml:"sdk-version,omitempty"`
	Reason         string              `yaml:"reason,omitempty"`
	Step           string              `yaml:"step,omitempty"`
	Round          int                 `yaml:"round,omitempty"`
	Kind           string              `yaml:"kind,omitempty"`
	BlockedBy      []blockerView       `yaml:"blocked-by,omitempty"`
	Soul           string              `yaml:"soul,omitempty"`
	Worktree       string              `yaml:"worktree,omitempty"`
	TaskFile       string              `yaml:"task-file,omitempty"`
	Instructions   []instructionView   `yaml:"instructions,omitempty"`
	Attachments    []string            `yaml:"attachments,omitempty"`
	Commands       []string            `yaml:"commands,omitempty"`
	Answers        map[string][]string `yaml:"answers,omitempty"`
	Launches       []taskLaunchView    `yaml:"launches,omitempty"`
	Outcomes       []taskOutcomeView   `yaml:"outcomes,omitempty"`
	Reroute        *rerouteInfo        `yaml:"reroute,omitempty"`
	RanOut         []string            `yaml:"ran-out,omitempty"`
	Loops          []string            `yaml:"loops,omitempty"`
	Limits         []string            `yaml:"limits,omitempty"`
	History        []historyLine       `yaml:"history,omitempty"`
}

type historyLine pipeline.Visit

func (h historyLine) MarshalYAML() (any, error) {
	var n yaml.Node
	if err := n.Encode(struct {
		Step    string `yaml:"step"`
		Round   int    `yaml:"round"`
		Outcome string `yaml:"outcome"`
	}{h.Step, h.Round, h.Outcome}); err != nil {
		return nil, err
	}
	n.Style = yaml.FlowStyle
	return &n, nil
}

func taskCreateCmd() *cobra.Command {
	var wfName, reason string
	var blockedBy []string
	var v values
	c := &cobra.Command{
		Use:   "create <id> --workflow <name> --reason <text> [--blocked-by <id>]... [--set key=value]... [-f file]...",
		Short: "Create a task on a workflow and print its initial state as YAML",
		Long: "Create task <id> on workflow <name> and print it as YAML.\n" +
			"Without --blocked-by, the task enters the workflow's start step and runs its commands.\n" +
			"With --blocked-by (repeatable), the task is created unstarted even when every named blocker has already reached an exit; run lgtm task advance once all blockers have ended to start it.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			if err := pipeline.CheckID(id); err != nil {
				return err
			}
			if strings.TrimSpace(wfName) == "" {
				return errors.New("task create: --workflow is required")
			}
			if strings.TrimSpace(reason) == "" {
				return errors.New("task create: --reason is required")
			}
			db, err := openDB()
			if err != nil {
				return err
			}
			defer db.Close()
			w, err := writeRun(db)
			if err != nil {
				return err
			}
			if _, exists := w.state.Tasks[id]; exists {
				return fmt.Errorf("task %s exists", id)
			}
			var cleanBlockers []string
			if len(blockedBy) > 0 {
				cleanBlockers, err = w.state.BlockerGraph().CheckBlockers(id, blockedBy)
				if err != nil {
					return err
				}
			}
			personalDir, err := settings.PersonalDir()
			if err != nil {
				return err
			}
			disc, err := findWorkflow(personalDir, w.main, []string{wfName})
			if err != nil {
				return err
			}
			snap, err := workflow.BuildDir(cmd.Context(), disc.Dir, filepath.Base(disc.File))
			if err != nil {
				return err
			}
			snap.Name = disc.Name
			snap.EntryFile = disc.File

			doc, err := v.doc(nil)
			if err != nil {
				return err
			}
			stored, err := w.db.StoredValues(w.id)
			if err != nil {
				return err
			}
			if doc != nil {
				if stored.Tasks == nil {
					stored.Tasks = map[string][]byte{}
				}
				stored.Tasks[id] = doc
			}
			w.taskID = id
			if err := w.loadOver(stored); err != nil {
				return err
			}

			task := &pipeline.Task{
				Workflow:       disc.Name,
				WorkflowFile:   disc.File,
				WorkflowDigest: snap.Digest,
				StartStep:      snap.Graph.StartStep,
				Reason:         reason,
				SDKVersion:     snap.SDKVersion,
				Blockers:       cleanBlockers,
			}
			if len(cleanBlockers) == 0 {
				task.Step = snap.Graph.StartStep
				if err := enterStep(cmd.Context(), id, w.main, task, snap, w.settings.AllowedPrograms); err != nil {
					return err
				}
			}
			readings, err := usage.Readings(w.db, w.settings)
			if err != nil {
				return err
			}
			view, err := buildTaskView(id, w.main, w.state.BlockerGraph(), task, snap, w.settings, readings)
			if err != nil {
				return err
			}
			var freshGraph *pipeline.BlockerGraph
			if err := w.apply("task create", id, func(tx *store.Tx) error {
				if len(cleanBlockers) > 0 {
					g, err := tx.BlockerGraph()
					if err != nil {
						return err
					}
					freshBlockers, err := g.CheckBlockers(id, cleanBlockers)
					if err != nil {
						return err
					}
					task.Blockers = freshBlockers
					freshGraph = g
				}
				return tx.CreateTask(id, task, snap, doc)
			}); err != nil {
				return err
			}
			if freshGraph != nil {
				view.BlockedBy = buildBlockerViews(freshGraph, task.Blockers)
			}
			return encodeYAML(cmd.OutOrStdout(), view)
		},
	}
	c.Flags().StringVar(&wfName, "workflow", "", "workflow name (from lgtm workflow list)")
	c.Flags().StringVar(&reason, "reason", "", "why this workflow was chosen for this task")
	c.Flags().StringArrayVar(&blockedBy, "blocked-by", nil, "task ID that must reach an exit before this task starts; repeat for more")
	c.Flags().StringArrayVarP(&v.files, "values", "f", nil, "a settings file whose settings are task values; repeat to merge several in order")
	c.Flags().StringArrayVar(&v.pairs, "set", nil, "a task value as key=value; repeat for more")
	return c
}

func taskBlockCmd() *cobra.Command {
	var blockedBy []string
	c := &cobra.Command{
		Use:   "block <id> --blocked-by <id>...",
		Short: "Add blockers to a task that has not started yet and print it as YAML",
		Long: "Add one or more blocker tasks to task <id> while it has not entered its start step, and print it as YAML.\n" +
			"A task whose existing blockers have all reached exits still accepts new blockers until lgtm task advance starts it.\n" +
			"Refuses tasks that have already started or ended, unknown blockers, and dependency cycles; adding an existing blocker succeeds with no change.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			if err := pipeline.CheckID(id); err != nil {
				return err
			}
			if len(blockedBy) == 0 {
				return errors.New("task block: at least one --blocked-by is required")
			}
			db, err := openDB()
			if err != nil {
				return err
			}
			defer db.Close()
			w, err := writeRun(db)
			if err != nil {
				return err
			}
			if err := w.find(id); err != nil {
				return err
			}
			if err := workflow.CheckSDKVersion(w.task.SDKVersion); err != nil {
				return err
			}
			if err := w.load(); err != nil {
				return err
			}
			snap, err := w.db.TaskSnapshot(w.id, id)
			if err != nil {
				return err
			}
			readings, err := usage.Readings(w.db, w.settings)
			if err != nil {
				return err
			}
			var freshGraph *pipeline.BlockerGraph
			if err := w.apply("task block", id, func(tx *store.Tx) error {
				g, err := tx.BlockerGraph()
				if err != nil {
					return err
				}
				fresh, err := g.Find(id)
				if err != nil {
					return err
				}
				if fresh.Ended() {
					return fmt.Errorf("cannot block task %s: already ended at %q", id, fresh.Step)
				}
				if fresh.Started() {
					return fmt.Errorf("cannot block task %s: already started at step %q", id, fresh.Step)
				}
				clean, err := g.CheckBlockers(id, blockedBy)
				if err != nil {
					return err
				}
				if err := tx.AddBlockers(id, clean); err != nil {
					return err
				}
				g.AddBlockers(id, clean)
				freshGraph = g
				return nil
			}); err != nil {
				return err
			}
			w.task.Blockers = freshGraph.Tasks[id].Blockers
			view, err := buildTaskView(id, w.main, freshGraph, w.task, snap, w.settings, readings)
			if err != nil {
				return err
			}
			return encodeYAML(cmd.OutOrStdout(), view)
		},
	}
	c.Flags().StringArrayVar(&blockedBy, "blocked-by", nil, "task ID that must reach an exit before this task starts; repeat for more")
	return c
}

func taskShowCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "show <id>",
		Short: "Print a task's current state as YAML",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			db, err := openCache()
			if err != nil {
				return err
			}
			defer db.Close()
			r, err := readRun(db.Reader)
			if err != nil {
				return err
			}
			if err := r.find(id); err != nil {
				return err
			}
			if err := workflow.CheckSDKVersion(r.task.SDKVersion); err != nil {
				return err
			}
			if err := r.load(); err != nil {
				return err
			}
			snap, err := r.db.TaskSnapshot(r.id, id)
			if err != nil {
				return err
			}
			readings, err := usage.Readings(r.db, r.settings)
			if err != nil {
				return err
			}
			view, err := buildTaskView(id, r.main, r.state.BlockerGraph(), r.task, snap, r.settings, readings)
			if err != nil {
				return err
			}
			return encodeYAML(cmd.OutOrStdout(), view)
		},
	}
}

func taskListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "Print every task of the run as YAML",
		Args:  cobra.NoArgs,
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
			type row struct {
				Task      string   `yaml:"task"`
				Workflow  string   `yaml:"workflow,omitempty"`
				Reason    string   `yaml:"reason,omitempty"`
				Step      string   `yaml:"step,omitempty"`
				Round     int      `yaml:"round,omitempty"`
				Kind      string   `yaml:"kind,omitempty"`
				BlockedBy []string `yaml:"blocked-by,omitempty"`
			}
			list := []row{}
			for _, id := range r.state.IDs() {
				task := r.state.Tasks[id]
				item := row{
					Task:      id,
					Workflow:  task.Workflow,
					Reason:    task.Reason,
					Step:      task.Step,
					Round:     task.Round,
					BlockedBy: task.Blockers,
				}
				if !task.Started() {
					item.Kind = "blocked"
				}
				list = append(list, item)
			}
			return encodeYAML(cmd.OutOrStdout(), list)
		},
	}
}

func taskReportCmd() *cobra.Command {
	var filePath, model, reason, wfName string
	var attach []string
	c := &cobra.Command{
		Use:   "report <id> <slot> <outcome> --file <path> [--model <model>] [--attach <file>]... [--reason <text>] [--workflow <name>]",
		Short: "Report a launch's outcome and answer file for a task's current step",
		Args:  cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, slot, outcome := args[0], args[1], args[2]
			if strings.TrimSpace(filePath) == "" {
				return errors.New("task report: --file is required")
			}
			body, err := os.ReadFile(filePath)
			if err != nil {
				return fmt.Errorf("read --file %s: %w", filePath, err)
			}
			if len(bytes.TrimSpace(body)) == 0 {
				return errors.New("answer file is empty")
			}

			db, err := openDB()
			if err != nil {
				return err
			}
			defer db.Close()
			w, err := writeRun(db)
			if err != nil {
				return err
			}
			if err := w.find(id); err != nil {
				return err
			}
			if err := workflow.CheckSDKVersion(w.task.SDKVersion); err != nil {
				return err
			}
			if err := w.load(); err != nil {
				return err
			}
			snap, err := w.db.TaskSnapshot(w.id, id)
			if err != nil {
				return err
			}

			if !w.task.Started() {
				return fmt.Errorf("task %s is blocked and has not entered a step yet", id)
			}
			v := w.task.CurrentVisit()
			if v == nil {
				return fmt.Errorf("task %s is at exit %q and accepts no reports", id, w.task.Step)
			}
			st, ok := snap.Graph.Step(v.Step)
			if !ok || st.Kind != workflow.KindAgent {
				return fmt.Errorf("task %s is at %s step %q, not an agent step", id, st.Kind, v.Step)
			}

			var assign *workflow.SlotSpec
			for i := range st.Slots {
				if st.Slots[i].Slot == slot {
					assign = &st.Slots[i]
					break
				}
			}
			if assign == nil {
				valid := make([]string, len(st.Slots))
				for i, a := range st.Slots {
					valid[i] = a.Slot
				}
				return fmt.Errorf("slot %q is not seated at step %q (slots: %s)", slot, v.Step, strings.Join(valid, ", "))
			}

			// Validate outcome against declared outcomes (or CANNOT).
			if outcome == "CANNOT" {
				if strings.TrimSpace(reason) == "" {
					return errors.New("task report: outcome CANNOT requires --reason")
				}
				if wfName != "" {
					return errors.New("task report: --workflow is only allowed with outcome rerouted")
				}
			} else {
				found := false
				for _, o := range assign.Outcomes {
					if o.Name == outcome {
						found = true
						break
					}
				}
				if !found {
					var decl []string
					for _, o := range assign.Outcomes {
						decl = append(decl, fmt.Sprintf("%s (%s)", o.Name, o.Meaning))
					}
					return fmt.Errorf("outcome %q is not declared for slot %q at step %q; declared outcomes: %s",
						outcome, slot, v.Step, strings.Join(decl, ", "))
				}
				if outcome == workflow.ReroutedOutcome {
					if strings.TrimSpace(wfName) == "" {
						return errors.New("task report: outcome rerouted requires --workflow <name>")
					}
					if err := validateRerouteTarget(cmd.Context(), id, w.main, wfName); err != nil {
						return err
					}
				} else if wfName != "" {
					return errors.New("task report: --workflow is only allowed with outcome rerouted")
				}
			}

			liveModels, err := liveModelsForSlot(w.task.Workflow, v.Step, slot, assign.Role, w.settings)
			if err != nil {
				return err
			}
			effectiveModel, err := validateModelArg(liveModels, model)
			if err != nil {
				return fmt.Errorf("slot %s: %w", slot, err)
			}

			root := rundir.Root(w.main)
			now := time.Now()
			driver, session := usage.Caller()
			call := store.Call{
				Time:    now,
				Command: "task report",
				Task:    id,
				Driver:  driver,
				Session: session,
				Actor:   store.ActorAgent,
			}

			var answerPath string
			var attempt int
			if err := w.database.Change(w.id, call, func(tx *store.Tx) error {
				visitSeq, fresh, err := tx.CurrentVisit(id)
				if err != nil {
					return err
				}
				if fresh == nil || fresh.Step != v.Step || fresh.Round != v.Round {
					return fmt.Errorf("task %s is no longer at step %q round %d", id, v.Step, v.Round)
				}
				if err := checkStepLaunchCollisions(id, w.main, w.task, fresh, st, w.settings); err != nil {
					return err
				}
				lanes, _, err := resolveSlotLanes(id, w.main, w.task, fresh, *assign, w.settings)
				if err != nil {
					return err
				}
				lane, err := selectSlotLane(lanes, effectiveModel)
				if err != nil {
					return fmt.Errorf("slot %s: %w", slot, err)
				}
				if lane.Report != nil && lane.Report.Outcome != "" {
					return fmt.Errorf("slot %q already reported %q; run lgtm task relaunch %s %s first", slot, lane.Report.Outcome, id, slot)
				}

				attempt = lane.Attempt
				targetAnswerPath := lane.AnswerPath
				openSeq := 0
				if lane.Report != nil && lane.Report.Outcome == "" {
					openSeq = lane.Report.Seq
					if lane.Report.AnswerPath != "" {
						targetAnswerPath = lane.Report.AnswerPath
					}
				}
				if err := checkAnswerPathCollision(fresh.Reports, slot, openSeq, targetAnswerPath); err != nil {
					return err
				}
				if lane.Report != nil && lane.Report.Outcome == "" {
					if lane.Report.AnswerPath != "" {
						answerPath, err = rundir.WriteAt(root, lane.Report.AnswerPath, body, attach)
					} else {
						answerPath, err = rundir.Write(root, id, fresh.Step, fresh.Round, attempt, slot, lane.NameModel, body, attach)
					}
					if err != nil {
						return err
					}
					updated := *lane.Report
					updated.Model = effectiveModel
					updated.AnswerPath = answerPath
					updated.Outcome = outcome
					updated.Reason = reason
					updated.RerouteWorkflow = wfName
					updated.ReportedAt = now
					_, err = tx.RecordLaunchReport(id, visitSeq, updated)
					return err
				}

				answerPath, err = rundir.Write(root, id, fresh.Step, fresh.Round, attempt, slot, lane.NameModel, body, attach)
				if err != nil {
					return err
				}
				_, err = tx.RecordLaunchReport(id, visitSeq, pipeline.LaunchReport{
					Slot:            slot,
					Attempt:         attempt,
					Role:            assign.Role,
					Model:           effectiveModel,
					BriefPath:       lane.BriefPath,
					AnswerPath:      answerPath,
					Outcome:         outcome,
					Reason:          reason,
					RerouteWorkflow: wfName,
					ReportedAt:      now,
				})
				return err
			}); err != nil {
				return err
			}
			return encodeYAML(cmd.OutOrStdout(), map[string]any{
				"task":    id,
				"step":    v.Step,
				"slot":    slot,
				"model":   effectiveModel,
				"attempt": attempt,
				"outcome": outcome,
				"answer":  answerPath,
			})
		},
	}
	c.Flags().StringVar(&filePath, "file", "", "path to the markdown answer file")
	c.Flags().StringVar(&model, "model", "", "the launch's model, followed by its effort when the slot runs the model at several ('opus high'); required when the slot runs two or more live models")
	c.Flags().StringArrayVar(&attach, "attach", nil, "attachment file to copy beside the answer; repeat for more")
	c.Flags().StringVar(&reason, "reason", "", "reason for CANNOT outcome")
	c.Flags().StringVar(&wfName, "workflow", "", "target workflow name when outcome is rerouted")
	return c
}

func taskRelaunchCmd() *cobra.Command {
	var model string
	c := &cobra.Command{
		Use:   "relaunch <id> <slot> [--model <model>]",
		Short: "Supersede a launch's report and open a new attempt for relaunch",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, slot := args[0], args[1]
			db, err := openDB()
			if err != nil {
				return err
			}
			defer db.Close()
			w, err := writeRun(db)
			if err != nil {
				return err
			}
			if err := w.find(id); err != nil {
				return err
			}
			if err := workflow.CheckSDKVersion(w.task.SDKVersion); err != nil {
				return err
			}
			if err := w.load(); err != nil {
				return err
			}
			snap, err := w.db.TaskSnapshot(w.id, id)
			if err != nil {
				return err
			}

			if !w.task.Started() {
				return fmt.Errorf("task %s is blocked and has not entered a step yet", id)
			}
			v := w.task.CurrentVisit()
			if v == nil {
				return fmt.Errorf("task %s is at exit %q", id, w.task.Step)
			}
			st, ok := snap.Graph.Step(v.Step)
			if !ok || st.Kind != workflow.KindAgent {
				return fmt.Errorf("task %s is at %s step %q, not an agent step", id, st.Kind, v.Step)
			}
			var assign *workflow.SlotSpec
			for i := range st.Slots {
				if st.Slots[i].Slot == slot {
					assign = &st.Slots[i]
					break
				}
			}
			if assign == nil {
				return fmt.Errorf("slot %q is not seated at step %q", slot, v.Step)
			}

			liveModels, err := liveModelsForSlot(w.task.Workflow, v.Step, slot, assign.Role, w.settings)
			if err != nil {
				return err
			}
			effectiveModel, err := validateModelArg(liveModels, model)
			if err != nil {
				return fmt.Errorf("slot %s: %w", slot, err)
			}

			root := rundir.Root(w.main)
			var freshVisit *pipeline.Visit
			if err := w.apply("task relaunch", id, func(tx *store.Tx) error {
				visitSeq, fresh, err := tx.CurrentVisit(id)
				if err != nil {
					return err
				}
				if fresh == nil || fresh.Step != v.Step || fresh.Round != v.Round {
					return fmt.Errorf("task %s is no longer at step %q round %d", id, v.Step, v.Round)
				}
				if err := checkStepLaunchCollisions(id, w.main, w.task, fresh, st, w.settings); err != nil {
					return err
				}
				lanes, _, err := resolveSlotLanes(id, w.main, w.task, fresh, *assign, w.settings)
				if err != nil {
					return err
				}
				lane, err := selectSlotLane(lanes, effectiveModel)
				if err != nil {
					return fmt.Errorf("slot %s: %w", slot, err)
				}
				supersededAttempt := 0
				if lane.Report != nil {
					supersededAttempt = lane.Report.Attempt
					sup := *lane.Report
					sup.Superseded = true
					if _, err := tx.RecordLaunchReport(id, visitSeq, sup); err != nil {
						return err
					}
					for i := range fresh.Reports {
						if fresh.Reports[i].Slot == slot && fresh.Reports[i].Seq == sup.Seq {
							fresh.Reports[i].Superseded = true
						}
					}
				}
				nextAttempt := nextAttemptForRelaunch(fresh.Reports, slot, lane.NameModel, supersededAttempt)
				briefPath, err := rundir.Brief(root, id, fresh.Step, fresh.Round, nextAttempt, slot, lane.NameModel)
				if err != nil {
					return err
				}
				answerPath, err := rundir.Answer(root, id, fresh.Step, fresh.Round, nextAttempt, slot, lane.NameModel)
				if err != nil {
					return err
				}
				newRow := pipeline.LaunchReport{
					Slot:       slot,
					Attempt:    nextAttempt,
					Role:       assign.Role,
					Model:      effectiveModel,
					BriefPath:  briefPath,
					AnswerPath: answerPath,
					Outcome:    "",
					Superseded: false,
				}
				seq, err := tx.RecordLaunchReport(id, visitSeq, newRow)
				if err != nil {
					return err
				}
				newRow.Seq = seq
				fresh.Reports = append(fresh.Reports, newRow)
				freshVisit = fresh
				return nil
			}); err != nil {
				return err
			}
			if freshVisit != nil && len(w.task.Visits) > 0 {
				w.task.Visits[len(w.task.Visits)-1] = *freshVisit
			}
			readings, err := usage.Readings(w.db, w.settings)
			if err != nil {
				return err
			}
			launches, err := resolveStepLaunches(id, w.main, w.task, snap, w.settings, readings)
			if err != nil {
				return err
			}
			for _, l := range launches {
				if l.Slot == slot && (settings.Model{Name: l.Model, Effort: l.Effort}).String() == effectiveModel {
					return encodeYAML(cmd.OutOrStdout(), l)
				}
			}
			return nil
		},
	}
	c.Flags().StringVar(&model, "model", "", "the launch's model, followed by its effort when the slot runs the model at several ('opus high'); required when the slot runs two or more live models")
	return c
}

func taskAdvanceCmd() *cobra.Command {
	var wfName string
	c := &cobra.Command{
		Use:   "advance <id> [event] [--workflow <name>]",
		Short: "Advance a task to its next step, or start an unblocked task, and print it as YAML",
		Long: "Advance task <id> using its stored workflow snapshot.\n" +
			"For a blocked task that has not started yet, pass no event: once every blocker has reached an exit, the task enters its start step.\n" +
			"At an agent step, pass no event: all live launches must have reported non-CANNOT outcomes.\n" +
			"At a gate, pass the owner's decision as <event> (and --workflow <name> for rerouted).\n" +
			"The commands of the entered step run in the same call; a refused command leaves the task unstarted or on its previous step.",
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			var event string
			if len(args) == 2 {
				event = args[1]
			}
			db, err := openDB()
			if err != nil {
				return err
			}
			defer db.Close()
			w, err := writeRun(db)
			if err != nil {
				return err
			}
			if err := w.find(id); err != nil {
				return err
			}
			if err := workflow.CheckSDKVersion(w.task.SDKVersion); err != nil {
				return err
			}
			if err := w.load(); err != nil {
				return err
			}
			snap, err := w.db.TaskSnapshot(w.id, id)
			if err != nil {
				return err
			}
			startingBlocked := false
			if !w.task.Started() {
				if event != "" {
					return fmt.Errorf("task advance takes no event for blocked task %s (got %q)", id, event)
				}
				if wfName != "" {
					return errors.New("task advance: --workflow is only allowed at gates")
				}
				graph := w.state.BlockerGraph()
				if unfinished := graph.UnfinishedBlockers(w.task.Blockers); len(unfinished) > 0 {
					return fmt.Errorf("cannot advance task %s: blocked by %s", id, formatUnfinishedBlockers(graph, unfinished))
				}
				w.task.Step = snap.Graph.StartStep
				startingBlocked = true
			} else {
				v := w.task.CurrentVisit()
				if v == nil {
					return fmt.Errorf("task %s has already ended at %q", id, w.task.Step)
				}
				st, ok := snap.Graph.Step(v.Step)
				if !ok {
					return fmt.Errorf("task %s: unknown step %q", id, v.Step)
				}

				var outcomes []workflow.LaunchOutcome
				switch st.Kind {
				case workflow.KindAgent:
					if event != "" {
						return fmt.Errorf("task advance takes no event at agent step %q (got %q)", v.Step, event)
					}
					if wfName != "" {
						return errors.New("task advance: --workflow is only allowed at gates")
					}
					matchedSeqs := map[string]map[int]bool{}
					rerouteTarget := ""
					for _, a := range st.Slots {
						lanes, _, err := resolveSlotLanes(id, w.main, w.task, v, a, w.settings)
						if err != nil {
							return err
						}
						matchedSeqs[a.Slot] = map[int]bool{}
						for _, lane := range lanes {
							if lane.Report == nil || lane.Report.Outcome == "" {
								return fmt.Errorf("cannot advance task %s: %s (%s) at step %q has not reported yet", id, a.Slot, lane.Model, v.Step)
							}
							if lane.Report.Outcome == "CANNOT" {
								return fmt.Errorf("cannot advance task %s: %s reported CANNOT: %s", id, a.Slot, lane.Report.Reason)
							}
							matchedSeqs[a.Slot][lane.Report.Seq] = true
							if lane.Report.RerouteWorkflow != "" {
								if rerouteTarget != "" && rerouteTarget != lane.Report.RerouteWorkflow {
									return fmt.Errorf("cannot advance task %s: conflicting reroute targets %q and %q", id, rerouteTarget, lane.Report.RerouteWorkflow)
								}
								rerouteTarget = lane.Report.RerouteWorkflow
							}
							outcomes = append(outcomes, workflow.LaunchOutcome{
								Slot:    a.Slot,
								Role:    a.Role,
								Model:   lane.Report.Model,
								Outcome: lane.Report.Outcome,
								Answer:  lane.Report.AnswerPath,
								Reroute: lane.Report.RerouteWorkflow,
							})
						}
					}
					// Mark any dropped-model rows superseded in memory before committing.
					for i := range v.Reports {
						r := &v.Reports[i]
						if !r.Superseded && !matchedSeqs[r.Slot][r.Seq] {
							r.Superseded = true
						}
					}

				case workflow.KindGate:
					if event == "" {
						var decl []string
						for _, o := range st.Outcomes {
							decl = append(decl, o.Name)
						}
						return fmt.Errorf("gate %q requires a decision event (%s)", v.Step, strings.Join(decl, ", "))
					}
					valid := false
					for _, o := range st.Outcomes {
						if o.Name == event {
							valid = true
							break
						}
					}
					if !valid {
						var decl []string
						for _, o := range st.Outcomes {
							decl = append(decl, fmt.Sprintf("%s (%s)", o.Name, o.Meaning))
						}
						return fmt.Errorf("event %q is not declared for gate %q; declared outcomes: %s", event, v.Step, strings.Join(decl, ", "))
					}
					if event == workflow.ReroutedOutcome {
						if strings.TrimSpace(wfName) == "" {
							return errors.New("task advance: rerouted requires --workflow <name>")
						}
						if err := validateRerouteTarget(cmd.Context(), id, w.main, wfName); err != nil {
							return err
						}
					} else if wfName != "" {
						return errors.New("task advance: --workflow is only allowed with rerouted")
					}
					outcomes = []workflow.LaunchOutcome{{Outcome: event, Reroute: wfName}}

				default:
					return fmt.Errorf("task %s is at %s step %q which cannot be advanced directly", id, st.Kind, v.Step)
				}

				tc := buildTaskContext(id, w.main, w.task, v.Worktree)
				ev, err := snap.Evaluate(cmd.Context(), v.Step, tc, outcomes, w.task.Taken(&snap.Graph))
				if err != nil {
					return fmt.Errorf("task %s: %w", id, err)
				}

				if snap.Graph.IsReroutedExit(ev.Next) {
					if err := validateRerouteTarget(cmd.Context(), id, w.main, ev.Reroute); err != nil {
						return err
					}
					w.task.RerouteWorkflow = ev.Reroute
				}

				v.Left = time.Now()
				v.Outcome = ev.Outcome
				v.Edges = toVisitEdges(ev.Edges)
				w.task.Step = ev.Next
			}

			if err := enterStep(cmd.Context(), id, w.main, w.task, snap, w.settings.AllowedPrograms); err != nil {
				return err
			}

			readings, err := usage.Readings(w.db, w.settings)
			if err != nil {
				return err
			}
			view, err := buildTaskView(id, w.main, w.state.BlockerGraph(), w.task, snap, w.settings, readings)
			if err != nil {
				return err
			}
			var freshGraph *pipeline.BlockerGraph
			if err := w.apply("task advance", id, func(tx *store.Tx) error {
				if startingBlocked {
					g, err := tx.BlockerGraph()
					if err != nil {
						return err
					}
					fresh, err := g.Find(id)
					if err != nil {
						return err
					}
					if fresh.Started() {
						return fmt.Errorf("task %s has already started at step %q", id, fresh.Step)
					}
					if unfinished := g.UnfinishedBlockers(fresh.Blockers); len(unfinished) > 0 {
						return fmt.Errorf("cannot advance task %s: blocked by %s", id, formatUnfinishedBlockers(g, unfinished))
					}
					w.task.Blockers = fresh.Blockers
					freshGraph = g
				}
				return tx.SaveTask(id, w.task)
			}); err != nil {
				return err
			}
			if freshGraph != nil {
				view.BlockedBy = buildBlockerViews(freshGraph, w.task.Blockers)
			}
			if err := usage.Ingest(w.database.Cache, true); err != nil {
				fmt.Fprintln(cmd.ErrOrStderr(), "usage not read:", err)
			}
			return encodeYAML(cmd.OutOrStdout(), view)
		},
	}
	c.Flags().StringVar(&wfName, "workflow", "", "target workflow name when advancing a gate with rerouted")
	return c
}

func taskDeleteCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "delete <id>",
		Short: "Delete a blocked or untouched task that blocks no other task, its task values, and its task folder",
		Long: "Delete task <id>, its task values, and its folder under .lgtm/tasks/.\n" +
			"Allowed while the task has not started yet or has not left its start step.\n" +
			"Refuses tasks that block another task, naming every dependent task.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			db, err := openDB()
			if err != nil {
				return err
			}
			defer db.Close()
			w, err := writeRun(db)
			if err != nil {
				return err
			}
			if err := w.find(id); err != nil {
				return err
			}
			return w.apply("task delete", id, func(tx *store.Tx) error {
				g, err := tx.BlockerGraph()
				if err != nil {
					return err
				}
				fresh, err := g.Find(id)
				if err != nil {
					return err
				}
				if deps := g.Dependents(id); len(deps) > 0 {
					return fmt.Errorf("cannot delete task %s: blocks %s", id, strings.Join(deps, ", "))
				}
				if !fresh.Untouched() {
					return fmt.Errorf("task %s has left the step it was created at: it ends by the events of its workflow", id)
				}
				if err := tx.DeleteTask(id); err != nil {
					return err
				}
				return rundir.Remove(rundir.Root(w.main), id)
			})
		},
	}
}

// enterStep enters task.Step: it evaluates the step's briefs, runs their commands once each and records the visit.
// A refused command returns an error before any command runs and leaves task as it was entered.
func enterStep(ctx context.Context, id, main string, task *pipeline.Task, snap *workflow.Snapshot, allowedPrograms []string) error {
	st, ok := snap.Graph.Step(task.Step)
	if !ok {
		return fmt.Errorf("unknown step %q", task.Step)
	}
	if st.Kind == workflow.KindExit {
		task.Round = 0
		return nil
	}
	round := 1
	for _, v := range task.Visits {
		if v.Step == task.Step {
			round++
		}
	}
	task.Round = round

	tc := buildTaskContext(id, main, task, "")
	wt, err := snap.Worktree(ctx, main, tc)
	if err != nil {
		return err
	}
	tc.Worktree = wt
	briefs, err := snap.Enter(ctx, task.Step, tc)
	if err != nil {
		return err
	}
	files, err := runStepCommands(ctx, id, main, task.Step, round, wt, briefs, allowedPrograms)
	if err != nil {
		return err
	}
	task.Visits = append(task.Visits, pipeline.Visit{
		Step:     task.Step,
		Round:    round,
		Entered:  time.Now(),
		Worktree: wt,
		Briefs:   convertBriefs(briefs, files),
	})
	return nil
}

// commandDir is the directory step commands run in: the worktree when it exists, the repository otherwise.
func commandDir(main, worktree string) string {
	if worktree != "" {
		if info, err := os.Stat(worktree); err == nil && info.IsDir() {
			return worktree
		}
	}
	return main
}

// runStepCommands runs the distinct commands the briefs of a step ask for, in the worktree when it exists and in the
// repository otherwise, and writes each log to its output file. It returns the file of each command.
func runStepCommands(ctx context.Context, id, main, step string, round int, worktree string, briefs []workflow.Brief, allowedPrograms []string) (map[string]string, error) {
	var cmds []workflow.Command
	for _, b := range briefs {
		cmds = append(cmds, b.Commands...)
		for _, h := range b.Helpers {
			cmds = append(cmds, h.Commands...)
		}
	}
	if len(cmds) == 0 {
		return nil, nil
	}
	logs, err := workflow.RunCommands(ctx, cmds, commandDir(main, worktree), allowedPrograms)
	if err != nil {
		return nil, fmt.Errorf("step %q: %w", step, err)
	}
	root := rundir.Root(main)
	files := map[string]string{}
	for i, log := range logs {
		file, err := rundir.Command(root, id, step, round, i+1)
		if err != nil {
			return nil, err
		}
		data, err := yaml.Marshal(log)
		if err != nil {
			return nil, err
		}
		if err := rundir.WriteCommand(file, data); err != nil {
			return nil, err
		}
		files[commandKey(workflow.Command{Program: log.Program, Args: log.Args})] = file
	}
	return files, nil
}

func commandKey(c workflow.Command) string {
	return strings.Join(append([]string{c.Program}, c.Args...), "\x00")
}

func buildTaskContext(id, main string, task *pipeline.Task, worktree string) workflow.TaskContext {
	root := rundir.Root(main)
	taskFile, _ := rundir.TaskFile(root, id)
	answersByStep := map[string][]string{}
	seenStep := map[string]bool{}
	for _, v := range task.Visits {
		if !seenStep[v.Step] {
			seenStep[v.Step] = true
			if list := task.Answers(v.Step); len(list) > 0 {
				answersByStep[v.Step] = list
			}
		}
	}
	var history []workflow.HistoryEntry
	for _, v := range task.History() {
		edges := make([]workflow.Edge, len(v.Edges))
		for i, e := range v.Edges {
			edges[i] = workflow.Edge{From: e.From, TransitionIdx: e.TransitionIdx, To: e.To}
		}
		reps := make([]workflow.HistoryReport, len(v.Reports))
		for i, r := range v.Reports {
			reps[i] = workflow.HistoryReport{
				Seq:        r.Seq,
				Slot:       r.Slot,
				Attempt:    r.Attempt,
				Role:       r.Role,
				Model:      r.Model,
				BriefPath:  r.BriefPath,
				AnswerPath: r.AnswerPath,
				Outcome:    r.Outcome,
				Reason:     r.Reason,
				Reroute:    r.RerouteWorkflow,
				Superseded: r.Superseded,
			}
		}
		history = append(history, workflow.HistoryEntry{
			Step:    v.Step,
			Round:   v.Round,
			Outcome: v.Outcome,
			Entered: store.FormatTime(v.Entered),
			Left:    store.FormatTime(v.Left),
			Edges:   edges,
			Reports: reps,
		})
	}
	return workflow.TaskContext{
		ID:         id,
		Workflow:   task.Workflow,
		Reason:     task.Reason,
		Step:       task.Step,
		Round:      task.Round,
		Repo:       main,
		RunDir:     root,
		Worktree:   worktree,
		TaskFile:   taskFile,
		History:    history,
		Answers:    answersByStep,
		AllAnswers: task.Answers(""),
	}
}

func convertBriefs(briefs []workflow.Brief, files map[string]string) []pipeline.VisitBrief {
	var out []pipeline.VisitBrief
	for _, b := range briefs {
		parentSeq := len(out)
		out = append(out, toVisitBrief(parentSeq, nil, b, files))
		for _, h := range b.Helpers {
			p := parentSeq
			out = append(out, toVisitBrief(len(out), &p, h, files))
		}
	}
	return out
}

// toVisitBrief stores b with one item of kind command per distinct command it asked for, naming its output file.
func toVisitBrief(seq int, parentSeq *int, b workflow.Brief, files map[string]string) pipeline.VisitBrief {
	items := make([]pipeline.BriefItem, 0, len(b.Items)+len(b.Commands))
	for _, it := range b.Items {
		items = append(items, pipeline.BriefItem{Kind: it.Kind, Value: it.Value})
	}
	for _, c := range workflow.DistinctCommands(b.Commands) {
		items = append(items, pipeline.BriefItem{Kind: "command", Value: files[commandKey(c)]})
	}
	return pipeline.VisitBrief{
		Seq:              seq,
		Kind:             b.Kind,
		ParentSeq:        parentSeq,
		Slot:             b.Slot,
		Role:             b.Role,
		Soul:             b.Soul,
		ResumeRole:       b.ResumeRole,
		ResumeInWorkflow: b.ResumeInWorkflow,
		Interactive:      b.Interactive,
		Items:            items,
	}
}

func toVisitEdges(edges []workflow.Edge) []pipeline.VisitEdge {
	out := make([]pipeline.VisitEdge, len(edges))
	for i, e := range edges {
		out[i] = pipeline.VisitEdge{From: e.From, TransitionIdx: e.TransitionIdx, To: e.To}
	}
	return out
}

func buildBlockerViews(graph *pipeline.BlockerGraph, blockers []string) []blockerView {
	if len(blockers) == 0 {
		return nil
	}
	out := make([]blockerView, 0, len(blockers))
	for _, bid := range blockers {
		bv := blockerView{Task: bid}
		if graph != nil {
			if bt := graph.Tasks[bid]; bt != nil {
				bv.Step = bt.Step
				bv.Ended = bt.Ended()
			}
		}
		out = append(out, bv)
	}
	return out
}

func formatUnfinishedBlockers(graph *pipeline.BlockerGraph, ids []string) string {
	parts := make([]string, 0, len(ids))
	for _, bid := range ids {
		bt := graph.Tasks[bid]
		switch {
		case bt == nil:
			parts = append(parts, fmt.Sprintf("%s (missing)", bid))
		case !bt.Started():
			parts = append(parts, fmt.Sprintf("%s (blocked)", bid))
		default:
			parts = append(parts, fmt.Sprintf("%s (step %q)", bid, bt.Step))
		}
	}
	return strings.Join(parts, ", ")
}

func buildTaskView(id, main string, graph *pipeline.BlockerGraph, task *pipeline.Task, snap *workflow.Snapshot, s *settings.Settings, readings []usage.Reading) (taskView, error) {
	root := rundir.Root(main)
	taskFile, err := rundir.TaskFile(root, id)
	if err != nil {
		return taskView{}, err
	}
	view := taskView{
		Task:           id,
		Workflow:       task.Workflow,
		WorkflowFile:   task.WorkflowFile,
		WorkflowDigest: task.WorkflowDigest,
		SDKVersion:     task.SDKVersion,
		Reason:         task.Reason,
		Step:           task.Step,
		Round:          task.Round,
		BlockedBy:      buildBlockerViews(graph, task.Blockers),
		TaskFile:       taskFile,
	}
	if s.Soul != "" {
		view.Soul, _ = s.File(main, s.Soul)
	}
	for _, r := range readings {
		view.Limits = append(view.Limits, r.String())
	}
	if !task.Started() {
		view.Kind = "blocked"
		return view, nil
	}

	st, _ := snap.Graph.Step(task.Step)
	view.Kind = string(st.Kind)
	if v := task.CurrentVisit(); v != nil {
		view.Worktree = v.Worktree
	}

	// Active answers by step from DB launch_reports.
	answers := map[string][]string{}
	seenStep := map[string]bool{}
	for _, v := range task.Visits {
		if !seenStep[v.Step] {
			seenStep[v.Step] = true
			if list := task.Answers(v.Step); len(list) > 0 {
				answers[v.Step] = list
			}
		}
	}
	if len(answers) > 0 {
		view.Answers = answers
	}

	for _, v := range task.History() {
		view.History = append(view.History, historyLine(v))
	}
	taken := task.Taken(&snap.Graph)
	view.RanOut = ranOutTransitions(task, &snap.Graph, taken)
	for _, from := range slices.Sorted(maps.Keys(snap.Graph.Transitions)) {
		for _, tr := range snap.Graph.Transitions[from] {
			k := workflow.TransitionKey{From: from, Idx: tr.Idx}
			if tr.LimitMax > 0 && taken[k] > 0 {
				view.Loops = append(view.Loops, fmt.Sprintf("%s --%s--> %s: %d of %d", from, formatTransitionLabel(tr), tr.To, taken[k], tr.LimitMax))
			}
		}
	}

	switch st.Kind {
	case workflow.KindAgent:
		launches, err := resolveStepLaunches(id, main, task, snap, s, readings)
		if err != nil {
			return taskView{}, err
		}
		view.Launches = launches

	case workflow.KindGate:
		if v := task.CurrentVisit(); v != nil {
			for _, b := range v.Briefs {
				if b.Kind == "gate" {
					items := splitBriefItems(b.Items, s, main)
					view.Instructions, view.Attachments, view.Commands = items.instructions, items.attachments, items.commands
				}
			}
		}
		for _, o := range st.Outcomes {
			view.Outcomes = append(view.Outcomes, taskOutcomeView{Name: o.Name, Meaning: o.Meaning})
		}

	case workflow.KindExit:
		if snap.Graph.IsReroutedExit(task.Step) && task.RerouteWorkflow != "" {
			view.Reroute = &rerouteInfo{
				Workflow: task.RerouteWorkflow,
				Answers:  answers,
				TaskFile: taskFile,
			}
		}
	}

	return view, nil
}

func resolveStepLaunches(id, main string, task *pipeline.Task, snap *workflow.Snapshot, s *settings.Settings, readings []usage.Reading) ([]taskLaunchView, error) {
	v := task.CurrentVisit()
	if v == nil {
		return nil, nil
	}
	st, ok := snap.Graph.Step(v.Step)
	if !ok || st.Kind != workflow.KindAgent {
		return nil, nil
	}
	root := rundir.Root(main)
	orchestrator, _ := usage.Caller()

	outcomesBySlot := map[string][]taskOutcomeView{}
	for _, a := range st.Slots {
		list := make([]taskOutcomeView, len(a.Outcomes))
		for i, o := range a.Outcomes {
			list[i] = taskOutcomeView{Name: o.Name, Meaning: o.Meaning}
		}
		outcomesBySlot[a.Slot] = list
	}

	helpersByParent := map[int][]pipeline.VisitBrief{}
	for _, b := range v.Briefs {
		if b.Kind == "helper" && b.ParentSeq != nil {
			helpersByParent[*b.ParentSeq] = append(helpersByParent[*b.ParentSeq], b)
		}
	}

	var launches []taskLaunchView
	var keys []rundir.LaunchKey

	assignBySlot := map[string]workflow.SlotSpec{}
	for _, a := range st.Slots {
		assignBySlot[a.Slot] = a
	}

	for _, b := range v.Briefs {
		if b.Kind != "slot" {
			continue
		}
		assign, ok := assignBySlot[b.Slot]
		if !ok {
			assign = workflow.SlotSpec{Slot: b.Slot, Role: b.Role}
		}
		lanes, _, err := resolveSlotLanes(id, main, task, v, assign, s)
		if err != nil {
			return nil, err
		}
		harness := performerHarness(s, orchestrator, task.Workflow, v.Step, b.Slot, b.Role)
		items := splitBriefItems(b.Items, s, main)
		soulPath := ""
		if b.Soul != "" {
			soulPath, _ = s.File(main, b.Soul)
		}

		for _, hb := range helpersByParent[b.Seq] {
			hModels, err := liveModelsForSlot(task.Workflow, v.Step, hb.Slot, hb.Role, s)
			if err != nil {
				return nil, err
			}
			if len(hModels) >= 2 {
				for _, hm := range hModels {
					keys = append(keys, rundir.LaunchKey{Slot: hb.Slot, Model: hm.String()})
				}
			} else {
				keys = append(keys, rundir.LaunchKey{Slot: hb.Slot})
			}
		}

		for _, lane := range lanes {
			keys = append(keys, rundir.LaunchKey{Slot: b.Slot, Model: lane.NameModel})

			var status, outStr, reasonStr string
			if lane.Report != nil && lane.Report.Outcome != "" {
				status = "reported"
				outStr = lane.Report.Outcome
				reasonStr = lane.Report.Reason
			} else {
				status = "pending"
			}

			var helperViews []taskHelperView
			for _, hb := range helpersByParent[b.Seq] {
				hModels, err := liveModelsForSlot(task.Workflow, v.Step, hb.Slot, hb.Role, s)
				if err != nil {
					return nil, err
				}
				hHarness := performerHarness(s, orchestrator, task.Workflow, v.Step, hb.Slot, hb.Role)
				hItems := splitBriefItems(hb.Items, s, main)
				hSoul := ""
				if hb.Soul != "" {
					hSoul, _ = s.File(main, hb.Soul)
				}
				parentModel := briefParentModel(lane.BriefPath, b.Slot, lane.NameModel)
				for _, hm := range hModels {
					hNameModel := ""
					if len(hModels) >= 2 {
						hNameModel = hm.String()
					}
					hBrief, err := rundir.HelperBrief(root, id, v.Step, b.Slot, parentModel, v.Round, lane.Attempt, hb.Slot, hNameModel)
					if err != nil {
						return nil, err
					}
					helperViews = append(helperViews, taskHelperView{
						Slot:               hb.Slot,
						Role:               hb.Role,
						Model:              hm.Name,
						Effort:             hm.Effort,
						Harness:            hHarness,
						Soul:               hSoul,
						Instructions:       hItems.instructions,
						Skills:             hItems.skills,
						Attachments:        hItems.attachments,
						Commands:           hItems.commands,
						LaunchInstructions: hItems.launchInstructions,
						Brief:              hBrief,
						Held:               usage.Held(readings, hHarness),
					})
				}
			}

			reportCmd, err := reportCommand(id, b.Slot, lane.NameModel)
			if err != nil {
				return nil, err
			}
			resume := ""
			if b.ResumeRole != "" {
				resume = task.Resume(b.ResumeRole, lane.Model.String(), b.ResumeInWorkflow, &snap.Graph)
				if resume == "" {
					resume = "new"
				}
			}

			launches = append(launches, taskLaunchView{
				Slot:               b.Slot,
				Role:               b.Role,
				Model:              lane.Model.Name,
				Effort:             lane.Model.Effort,
				Harness:            harness,
				Soul:               soulPath,
				Instructions:       items.instructions,
				Skills:             items.skills,
				Attachments:        items.attachments,
				Commands:           items.commands,
				LaunchInstructions: items.launchInstructions,
				Resume:             resume,
				Interactive:        b.Interactive,
				Outcomes:           outcomesBySlot[b.Slot],
				Brief:              lane.BriefPath,
				Answer:             lane.AnswerPath,
				Report:             reportCmd,
				Attempt:            lane.Attempt,
				Status:             status,
				Outcome:            outStr,
				Reason:             reasonStr,
				Held:               usage.Held(readings, harness),
				Helpers:            helperViews,
			})
		}
	}

	if err := rundir.CheckStepLaunches(keys); err != nil {
		return nil, err
	}
	return launches, nil
}

type resolvedLane struct {
	Slot       string
	Role       string
	Model      settings.Model
	NameModel  string
	Attempt    int
	BriefPath  string
	AnswerPath string
	Report     *pipeline.LaunchReport
}

func resolveSlotLanes(id, main string, task *pipeline.Task, v *pipeline.Visit, assign workflow.SlotSpec, s *settings.Settings) ([]resolvedLane, []settings.Model, error) {
	liveModels, err := liveModelsForSlot(task.Workflow, v.Step, assign.Slot, assign.Role, s)
	if err != nil {
		return nil, nil, err
	}
	matched := pipeline.MatchLaunchReports(v.Reports, assign.Slot, launchModels(liveModels))
	root := rundir.Root(main)
	out := make([]resolvedLane, 0, len(matched))
	for i, m := range matched {
		nameModel := ""
		if len(liveModels) >= 2 {
			nameModel = m.Model
		}
		var attempt int
		var briefPath, answerPath string
		if m.Report != nil {
			attempt = m.Report.Attempt
			briefPath = m.Report.BriefPath
			answerPath = m.Report.AnswerPath
		} else {
			attempt = maxAttemptForStem(v.Reports, assign.Slot, nameModel) + 1
		}
		if briefPath == "" {
			briefPath, err = rundir.Brief(root, id, v.Step, v.Round, attempt, assign.Slot, nameModel)
			if err != nil {
				return nil, nil, err
			}
		}
		if answerPath == "" {
			answerPath, err = rundir.Answer(root, id, v.Step, v.Round, attempt, assign.Slot, nameModel)
			if err != nil {
				return nil, nil, err
			}
		}
		out = append(out, resolvedLane{
			Slot:       assign.Slot,
			Role:       assign.Role,
			Model:      liveModels[i],
			NameModel:  nameModel,
			Attempt:    attempt,
			BriefPath:  briefPath,
			AnswerPath: answerPath,
			Report:     m.Report,
		})
	}
	return out, liveModels, nil
}

func selectSlotLane(lanes []resolvedLane, effectiveModel string) (resolvedLane, error) {
	for _, l := range lanes {
		if l.Model.String() == effectiveModel {
			return l, nil
		}
	}
	if len(lanes) == 1 {
		return lanes[0], nil
	}
	return resolvedLane{}, fmt.Errorf("model %q is not an active launch", effectiveModel)
}

func checkStepLaunchCollisions(id, main string, task *pipeline.Task, v *pipeline.Visit, st workflow.StepSpec, s *settings.Settings) error {
	helpersByParent := map[int][]pipeline.VisitBrief{}
	for _, b := range v.Briefs {
		if b.Kind == "helper" && b.ParentSeq != nil {
			helpersByParent[*b.ParentSeq] = append(helpersByParent[*b.ParentSeq], b)
		}
	}
	assignBySlot := map[string]workflow.SlotSpec{}
	for _, a := range st.Slots {
		assignBySlot[a.Slot] = a
	}
	var keys []rundir.LaunchKey
	for _, b := range v.Briefs {
		if b.Kind != "slot" {
			continue
		}
		assign, ok := assignBySlot[b.Slot]
		if !ok {
			assign = workflow.SlotSpec{Slot: b.Slot, Role: b.Role}
		}
		lanes, _, err := resolveSlotLanes(id, main, task, v, assign, s)
		if err != nil {
			return err
		}
		for _, lane := range lanes {
			keys = append(keys, rundir.LaunchKey{Slot: b.Slot, Model: lane.NameModel})
		}
		for _, hb := range helpersByParent[b.Seq] {
			hModels, err := liveModelsForSlot(task.Workflow, v.Step, hb.Slot, hb.Role, s)
			if err != nil {
				return err
			}
			if len(hModels) >= 2 {
				for _, hm := range hModels {
					keys = append(keys, rundir.LaunchKey{Slot: hb.Slot, Model: hm.String()})
				}
			} else {
				keys = append(keys, rundir.LaunchKey{Slot: hb.Slot})
			}
		}
	}
	return rundir.CheckStepLaunches(keys)
}

func checkAnswerPathCollision(reports []pipeline.LaunchReport, slot string, openSeq int, targetPath string) error {
	if targetPath == "" {
		return nil
	}
	cleanTarget := filepath.Clean(targetPath)
	for _, r := range reports {
		if r.Slot == slot && openSeq > 0 && r.Seq == openSeq {
			continue
		}
		if r.AnswerPath != "" && strings.EqualFold(filepath.Clean(r.AnswerPath), cleanTarget) {
			return fmt.Errorf("answer path %s collides with slot %q", targetPath, r.Slot)
		}
	}
	return nil
}

func briefParentModel(briefPath, slot, fallback string) string {
	if briefPath == "" {
		return fallback
	}
	base := path.Base(strings.ReplaceAll(briefPath, `\`, "/"))
	stem, ok := strings.CutSuffix(base, ".md")
	if !ok {
		return fallback
	}
	_, rest, ok := strings.Cut(stem, "-")
	if !ok {
		return fallback
	}
	if rest == slot {
		return ""
	}
	if model, ok := strings.CutPrefix(rest, slot+"-"); ok && model != "" {
		return model
	}
	return fallback
}

func validateRerouteTarget(ctx context.Context, id, main, target string) error {
	if strings.TrimSpace(target) == "" {
		return fmt.Errorf("task %s: rerouted exit reached without a target workflow", id)
	}
	personalDir, err := settings.PersonalDir()
	if err != nil {
		return err
	}
	d, err := findWorkflow(personalDir, main, []string{target})
	if err != nil {
		return fmt.Errorf("reroute target: %w", err)
	}
	if _, err := workflow.BuildDir(ctx, d.Dir, filepath.Base(d.File)); err != nil {
		return fmt.Errorf("reroute target %q: %w", target, err)
	}
	return nil
}

func formatTransitionLabel(tr workflow.TransitionSpec) string {
	if tr.Label != "" {
		return tr.Label
	}
	if tr.Outcome != "" {
		return tr.Outcome
	}
	return "cond"
}

func ranOutTransitions(task *pipeline.Task, g *workflow.Graph, taken map[workflow.TransitionKey]int) []string {
	hist := task.History()
	if len(hist) == 0 {
		return nil
	}
	prev := hist[len(hist)-1]
	seen := map[workflow.TransitionKey]bool{}
	var out []string
	for _, e := range prev.Edges {
		list := g.Transitions[e.From]
		if e.TransitionIdx < 0 || e.TransitionIdx >= len(list) {
			continue
		}
		chosen := list[e.TransitionIdx]
		for _, tr := range list {
			if tr.Idx >= e.TransitionIdx || tr.LimitMax <= 0 {
				continue
			}
			if chosen.Outcome != "" && tr.Outcome != "" && tr.Outcome != chosen.Outcome {
				continue
			}
			k := workflow.TransitionKey{From: e.From, Idx: tr.Idx}
			if taken[k] >= tr.LimitMax && !seen[k] {
				seen[k] = true
				out = append(out, fmt.Sprintf("%s --%s--> %s: %d of %d", e.From, formatTransitionLabel(tr), tr.To, taken[k], tr.LimitMax))
			}
		}
	}
	return out
}

// briefItems are the stored items of a brief, split into the fields of a printed launch.
type briefItems struct {
	instructions       []instructionView
	skills             []string
	attachments        []string
	commands           []string
	launchInstructions []string
}

// splitBriefItems keeps text and file instructions in one list in their order; a file is resolved to its absolute path.
func splitBriefItems(items []pipeline.BriefItem, s *settings.Settings, main string) briefItems {
	var out briefItems
	for _, it := range items {
		switch it.Kind {
		case "text":
			out.instructions = append(out.instructions, instructionView{Text: it.Value})
		case "file":
			p, _ := s.File(main, it.Value)
			out.instructions = append(out.instructions, instructionView{File: p})
		case "skill":
			out.skills = append(out.skills, it.Value)
		case "attachment":
			out.attachments = append(out.attachments, it.Value)
		case "command":
			out.commands = append(out.commands, it.Value)
		case "launch-instruction":
			out.launchInstructions = append(out.launchInstructions, it.Value)
		}
	}
	return out
}

// performerHarness is the harness of the harnesses setting for a launch, or the orchestrator's when none is set.
func performerHarness(s *settings.Settings, orchestrator, wf, step, slot, role string) string {
	if h := s.ResolveHarness(wf, step, slot, role); h != "" {
		return h
	}
	return orchestrator
}

func liveModelsForSlot(wf, step, slot, role string, s *settings.Settings) ([]settings.Model, error) {
	models := s.ResolveModels(wf, step, slot, role)
	if len(models) == 0 {
		return nil, fmt.Errorf("no models configured for role %q (slot %q) at step %q; set models.%s or models.default", role, slot, step, role)
	}
	return models, nil
}

// launchModels are the names the launches of models have in file names, stored reports and --model.
func launchModels(models []settings.Model) []string {
	out := make([]string, len(models))
	for i, m := range models {
		out[i] = m.String()
	}
	return out
}

// validateModelArg returns the launch of liveModels that --model names: by the model with its effort, or by the model
// alone when only one launch runs it.
func validateModelArg(liveModels []settings.Model, model string) (string, error) {
	launches := launchModels(liveModels)
	if model == "" {
		if len(launches) == 1 {
			return launches[0], nil
		}
		return "", fmt.Errorf("--model is required: choose one of %s", strings.Join(launches, ", "))
	}
	if slices.Contains(launches, model) {
		return model, nil
	}
	var named []string
	for i, m := range liveModels {
		if m.Name == model {
			named = append(named, launches[i])
		}
	}
	if len(named) == 1 {
		return named[0], nil
	}
	return "", fmt.Errorf("model %q is not one of %s", model, strings.Join(launches, ", "))
}

func maxAttemptForStem(reports []pipeline.LaunchReport, slot, nameModel string) int {
	maxAttempt := 0
	for _, r := range reports {
		if r.Slot != slot {
			continue
		}
		if stemMatches(r, slot, nameModel) && r.Attempt > maxAttempt {
			maxAttempt = r.Attempt
		}
	}
	return maxAttempt
}

func nextAttemptForRelaunch(reports []pipeline.LaunchReport, slot, nameModel string, supersededAttempt int) int {
	maxAttempt := 1
	if n := maxAttemptForStem(reports, slot, nameModel); n > maxAttempt {
		maxAttempt = n
	}
	if supersededAttempt > maxAttempt {
		maxAttempt = supersededAttempt
	}
	return maxAttempt + 1
}

func stemMatches(r pipeline.LaunchReport, slot, nameModel string) bool {
	want := slot + ".md"
	if nameModel != "" {
		want = slot + "-" + nameModel + ".md"
	}
	p := r.BriefPath
	if p == "" {
		p = r.AnswerPath
	}
	if p == "" {
		return (nameModel == "" && r.Model == "") || strings.EqualFold(r.Model, nameModel)
	}
	base := path.Base(strings.ReplaceAll(p, `\`, "/"))
	_, rest, ok := strings.Cut(base, "-")
	return ok && strings.EqualFold(rest, want)
}

func reportCommand(id, slot, nameModel string) (string, error) {
	args := []string{"lgtm", "task", "report", id, slot, "<outcome>", "--file", "<path>"}
	if nameModel != "" {
		args = append(args, "--model", nameModel)
	}
	quoted := make([]string, len(args))
	for i, arg := range args {
		if arg == "<outcome>" || arg == "<path>" {
			quoted[i] = arg
			continue
		}
		q, err := syntax.Quote(arg, syntax.LangPOSIX)
		if err != nil {
			return "", err
		}
		quoted[i] = q
	}
	return strings.Join(quoted, " "), nil
}

func encodeYAML(w interface{ Write([]byte) (int, error) }, v any) error {
	enc := yaml.NewEncoder(w)
	enc.SetIndent(2)
	return enc.Encode(v)
}
