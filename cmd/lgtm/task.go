package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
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
		Short: "Create, inspect, list, report, relaunch, advance, or delete tasks",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	c.AddCommand(taskCreateCmd(), taskShowCmd(), taskListCmd(), taskReportCmd(), taskRelaunchCmd(), taskAdvanceCmd(), taskDeleteCmd())
	return c
}

type codeStepLog struct {
	Step     string                `yaml:"step"`
	Commands []workflow.CommandLog `yaml:"commands,omitempty"`
	Outcome  string                `yaml:"outcome,omitempty"`
	Reroute  string                `yaml:"reroute,omitempty"`
	Error    string                `yaml:"error,omitempty"`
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

type taskHelperView struct {
	Slot    string   `yaml:"slot"`
	Role    string   `yaml:"role"`
	Model   string   `yaml:"model,omitempty"`
	Command string   `yaml:"command,omitempty"`
	Harness string   `yaml:"harness,omitempty"`
	Soul    string   `yaml:"soul,omitempty"`
	Read    []string `yaml:"read,omitempty"`
	Say     []string `yaml:"say,omitempty"`
	Skills  []string `yaml:"skills,omitempty"`
	Attach  []string `yaml:"attach,omitempty"`
	Brief   string   `yaml:"brief"`
	Held    string   `yaml:"held,omitempty"`
}

type taskLaunchView struct {
	Slot        string            `yaml:"slot"`
	Role        string            `yaml:"role"`
	Model       string            `yaml:"model,omitempty"`
	Command     string            `yaml:"command,omitempty"`
	Harness     string            `yaml:"harness,omitempty"`
	Soul        string            `yaml:"soul,omitempty"`
	Read        []string          `yaml:"read,omitempty"`
	Say         []string          `yaml:"say,omitempty"`
	Skills      []string          `yaml:"skills,omitempty"`
	Attach      []string          `yaml:"attach,omitempty"`
	Keep        bool              `yaml:"keep,omitempty"`
	Continues   string            `yaml:"continues,omitempty"`
	Interactive bool              `yaml:"interactive,omitempty"`
	Outcomes    []taskOutcomeView `yaml:"outcomes,omitempty"`
	Brief       string            `yaml:"brief"`
	Answer      string            `yaml:"answer,omitempty"`
	Report      string            `yaml:"report,omitempty"`
	Attempt     int               `yaml:"attempt"`
	Status      string            `yaml:"status"`
	Outcome     string            `yaml:"outcome,omitempty"`
	Reason      string            `yaml:"reason,omitempty"`
	Held        string            `yaml:"held,omitempty"`
	Helpers     []taskHelperView  `yaml:"helpers,omitempty"`
}

type taskView struct {
	Task           string              `yaml:"task"`
	Workflow       string              `yaml:"workflow"`
	WorkflowFile   string              `yaml:"workflow-file,omitempty"`
	WorkflowDigest string              `yaml:"workflow-digest,omitempty"`
	SDKVersion     int                 `yaml:"sdk-version,omitempty"`
	Reason         string              `yaml:"reason,omitempty"`
	Step           string              `yaml:"step"`
	Round          int                 `yaml:"round,omitempty"`
	Kind           workflow.StateKind  `yaml:"kind,omitempty"`
	Soul           string              `yaml:"soul,omitempty"`
	Worktree       string              `yaml:"worktree,omitempty"`
	TaskFile       string              `yaml:"task-file,omitempty"`
	Read           []string            `yaml:"read,omitempty"`
	Say            []string            `yaml:"say,omitempty"`
	Attach         []string            `yaml:"attach,omitempty"`
	Answers        map[string][]string `yaml:"answers,omitempty"`
	Launches       []taskLaunchView    `yaml:"launches,omitempty"`
	Outcomes       []taskOutcomeView   `yaml:"outcomes,omitempty"`
	CodeSteps      []codeStepLog       `yaml:"code-steps,omitempty"`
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
	var v values
	c := &cobra.Command{
		Use:   "create <id> --workflow <name> --reason <text> [--set key=value]... [-f file]...",
		Short: "Create a task on a workflow and print its initial step as YAML",
		Args:  cobra.ExactArgs(1),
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
			configDir, err := os.UserConfigDir()
			if err != nil {
				return err
			}
			disc, err := findWorkflow(configDir, w.main, []string{wfName})
			if err != nil {
				return err
			}
			snap, err := workflow.Build(cmd.Context(), os.DirFS(disc.Dir), filepath.Base(disc.File))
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
				StartState:     snap.Graph.StartState,
				Reason:         reason,
				SDKVersion:     snap.SDKVersion,
				Step:           snap.Graph.StartState,
				Data:           map[string]string{},
			}
			codeLogs, codeErr := enterAndRunCode(cmd.Context(), id, w.main, task, snap, w.settings.AllowedPrograms)
			if codeErr != nil {
				printCodeFailure(cmd, task, codeLogs, codeErr)
				return codeErr
			}
			readings, err := usage.Readings(w.db, w.settings)
			if err != nil {
				return err
			}
			view, err := buildTaskView(id, w.main, task, snap, w.settings, readings, codeLogs)
			if err != nil {
				return err
			}
			if err := w.apply("task create", id, func(tx *store.Tx) error { return tx.CreateTask(id, task, snap, doc) }); err != nil {
				return err
			}
			return encodeYAML(cmd.OutOrStdout(), view)
		},
	}
	c.Flags().StringVar(&wfName, "workflow", "", "workflow name (from lgtm workflow list)")
	c.Flags().StringVar(&reason, "reason", "", "why this workflow was chosen for this task")
	c.Flags().StringArrayVarP(&v.files, "values", "f", nil, "a settings file whose settings are task values; repeat to merge several in order")
	c.Flags().StringArrayVar(&v.pairs, "set", nil, "a task value as key=value; repeat for more")
	return c
}

func taskShowCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "show <id>",
		Short: "Print a task at its current step as YAML",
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
			view, err := buildTaskView(id, r.main, r.task, snap, r.settings, readings, nil)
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
				Task     string `yaml:"task"`
				Workflow string `yaml:"workflow,omitempty"`
				Reason   string `yaml:"reason,omitempty"`
				Step     string `yaml:"step"`
				Round    int    `yaml:"round,omitempty"`
			}
			list := []row{}
			for _, id := range r.state.IDs() {
				task := r.state.Tasks[id]
				list = append(list, row{
					Task:     id,
					Workflow: task.Workflow,
					Reason:   task.Reason,
					Step:     task.Step,
					Round:    task.Round,
				})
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

			v := w.task.CurrentVisit()
			if v == nil {
				return fmt.Errorf("task %s is at exit %q and accepts no reports", id, w.task.Step)
			}
			st, ok := snap.Graph.State(v.Step)
			if !ok || st.Kind != workflow.KindAgent {
				return fmt.Errorf("task %s is at %s step %q, not an agent step", id, st.Kind, v.Step)
			}

			var assign *workflow.AssignmentSpec
			for i := range st.Assignments {
				if st.Assignments[i].Slot == slot {
					assign = &st.Assignments[i]
					break
				}
			}
			if assign == nil {
				valid := make([]string, len(st.Assignments))
				for i, a := range st.Assignments {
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
					configDir, err := os.UserConfigDir()
					if err != nil {
						return err
					}
					if _, err := findWorkflow(configDir, w.main, []string{wfName}); err != nil {
						return fmt.Errorf("reroute target: %w", err)
					}
				} else if wfName != "" {
					return errors.New("task report: --workflow is only allowed with outcome rerouted")
				}
			}

			isCommand := briefIsCommand(v.Briefs, slot)
			liveModels, err := liveModelsForSlot(w.task.Workflow, v.Step, slot, assign.Role, isCommand, w.settings)
			if err != nil {
				return err
			}
			effectiveModel, nameModel, err := validateModelArg(liveModels, model)
			if err != nil {
				return fmt.Errorf("slot %s: %w", slot, err)
			}

			matched := pipeline.MatchLaunchReports(v.Reports, slot, liveModels)
			var lane *pipeline.MatchedLaunch
			for i := range matched {
				if matched[i].Model == effectiveModel {
					lane = &matched[i]
					break
				}
			}
			if lane == nil && len(matched) == 1 {
				lane = &matched[0]
			}
			if lane != nil && lane.Report != nil && lane.Report.Outcome != "" {
				return fmt.Errorf("slot %q already reported %q; run lgtm task relaunch %s %s first", slot, lane.Report.Outcome, id, slot)
			}

			root := rundir.Root(w.main)
			now := time.Now()
			var answerPath string
			var attempt int

			if lane != nil && lane.Report != nil && lane.Report.Outcome == "" {
				// Update the matched open row (persisted at task relaunch), writing to its exact stored AnswerPath.
				attempt = lane.Report.Attempt
				if lane.Report.AnswerPath != "" {
					answerPath, err = writeExactAnswer(lane.Report.AnswerPath, body, attach)
				} else {
					answerPath, err = rundir.Write(root, id, v.Step, v.Round, attempt, slot, nameModel, body, attach)
				}
				if err != nil {
					return err
				}
				for i := range v.Reports {
					if v.Reports[i].Slot == slot && v.Reports[i].Seq == lane.Report.Seq {
						v.Reports[i].AnswerPath = answerPath
						v.Reports[i].Outcome = outcome
						v.Reports[i].Reason = reason
						v.Reports[i].RerouteWorkflow = wfName
						v.Reports[i].ReportedAt = now
						break
					}
				}
			} else {
				attempt = 1
				nextSeq := maxReportSeq(v.Reports, slot) + 1
				briefPath, err := rundir.Brief(root, id, v.Step, v.Round, attempt, slot, nameModel)
				if err != nil {
					return err
				}
				answerPath, err = rundir.Write(root, id, v.Step, v.Round, attempt, slot, nameModel, body, attach)
				if err != nil {
					return err
				}
				v.Reports = append(v.Reports, pipeline.LaunchReport{
					Seq:             nextSeq,
					Slot:            slot,
					Attempt:         attempt,
					Role:            assign.Role,
					Model:           effectiveModel,
					BriefPath:       briefPath,
					AnswerPath:      answerPath,
					Outcome:         outcome,
					Reason:          reason,
					RerouteWorkflow: wfName,
					ReportedAt:      now,
				})
			}

			driver, session := usage.Caller()
			call := store.Call{
				Time:    now,
				Command: "task report",
				Task:    id,
				Driver:  driver,
				Session: session,
				Actor:   store.ActorAgent,
			}
			if err := w.database.Change(w.id, call, func(tx *store.Tx) error { return tx.SaveTask(id, w.task) }); err != nil {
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
	c.Flags().StringVar(&model, "model", "", "the launch's model (required when the slot runs two or more live models)")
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

			v := w.task.CurrentVisit()
			if v == nil {
				return fmt.Errorf("task %s is at exit %q", id, w.task.Step)
			}
			st, ok := snap.Graph.State(v.Step)
			if !ok || st.Kind != workflow.KindAgent {
				return fmt.Errorf("task %s is at %s step %q, not an agent step", id, st.Kind, v.Step)
			}
			var assign *workflow.AssignmentSpec
			for i := range st.Assignments {
				if st.Assignments[i].Slot == slot {
					assign = &st.Assignments[i]
					break
				}
			}
			if assign == nil {
				return fmt.Errorf("slot %q is not seated at step %q", slot, v.Step)
			}

			isCommand := briefIsCommand(v.Briefs, slot)
			liveModels, err := liveModelsForSlot(w.task.Workflow, v.Step, slot, assign.Role, isCommand, w.settings)
			if err != nil {
				return err
			}
			effectiveModel, nameModel, err := validateModelArg(liveModels, model)
			if err != nil {
				return fmt.Errorf("slot %s: %w", slot, err)
			}

			matched := pipeline.MatchLaunchReports(v.Reports, slot, liveModels)
			for _, m := range matched {
				if m.Model != effectiveModel || m.Report == nil {
					continue
				}
				for i := range v.Reports {
					if v.Reports[i].Slot == slot && v.Reports[i].Seq == m.Report.Seq {
						v.Reports[i].Superseded = true
					}
				}
			}

			nextSeq := maxReportSeq(v.Reports, slot) + 1
			nextAttempt := nextAttemptForLane(v.Reports, slot, nameModel)
			root := rundir.Root(w.main)
			briefPath, err := rundir.Brief(root, id, v.Step, v.Round, nextAttempt, slot, nameModel)
			if err != nil {
				return err
			}
			answerPath, err := rundir.Answer(root, id, v.Step, v.Round, nextAttempt, slot, nameModel)
			if err != nil {
				return err
			}
			v.Reports = append(v.Reports, pipeline.LaunchReport{
				Seq:        nextSeq,
				Slot:       slot,
				Attempt:    nextAttempt,
				Role:       assign.Role,
				Model:      effectiveModel,
				BriefPath:  briefPath,
				AnswerPath: answerPath,
				Outcome:    "",
				Superseded: false,
			})

			readings, err := usage.Readings(w.db, w.settings)
			if err != nil {
				return err
			}
			launches, err := resolveStepLaunches(id, w.main, w.task, snap, w.settings, readings)
			if err != nil {
				return err
			}
			if err := w.apply("task relaunch", id, func(tx *store.Tx) error { return tx.SaveTask(id, w.task) }); err != nil {
				return err
			}
			for _, l := range launches {
				if l.Slot == slot && l.Model == effectiveModel {
					return encodeYAML(cmd.OutOrStdout(), l)
				}
			}
			return nil
		},
	}
	c.Flags().StringVar(&model, "model", "", "the launch's model (required when the slot runs two or more live models)")
	return c
}

func taskAdvanceCmd() *cobra.Command {
	var wfName string
	c := &cobra.Command{
		Use:   "advance <id> [event] [--workflow <name>]",
		Short: "Advance a task to its next step and print the result as YAML",
		Long: "Advance task <id> using its stored workflow snapshot.\n" +
			"At an agent step, pass no event: all live launches must have reported non-CANNOT outcomes.\n" +
			"At an owner step, pass the owner's decision as <event> (and --workflow <name> for rerouted).\n" +
			"Any entered code steps run in the same call; a failure keeps the task before the step.",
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
			v := w.task.CurrentVisit()
			if v == nil {
				return fmt.Errorf("task %s has already ended at %q", id, w.task.Step)
			}
			st, ok := snap.Graph.State(v.Step)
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
					return errors.New("task advance: --workflow is only allowed at owner steps")
				}
				matchedSeqs := map[string]map[int]bool{}
				rerouteTarget := ""
				for _, a := range st.Assignments {
					isCommand := briefIsCommand(v.Briefs, a.Slot)
					liveModels, err := liveModelsForSlot(w.task.Workflow, v.Step, a.Slot, a.Role, isCommand, w.settings)
					if err != nil {
						return err
					}
					matched := pipeline.MatchLaunchReports(v.Reports, a.Slot, liveModels)
					matchedSeqs[a.Slot] = map[int]bool{}
					for _, m := range matched {
						if m.Report == nil || m.Report.Outcome == "" {
							label := a.Slot
							if m.Model != "" {
								label += " (" + m.Model + ")"
							}
							return fmt.Errorf("cannot advance task %s: %s at step %q has not reported yet", id, label, v.Step)
						}
						if m.Report.Outcome == "CANNOT" {
							return fmt.Errorf("cannot advance task %s: %s reported CANNOT: %s", id, a.Slot, m.Report.Reason)
						}
						matchedSeqs[a.Slot][m.Report.Seq] = true
						if m.Report.RerouteWorkflow != "" {
							if rerouteTarget != "" && rerouteTarget != m.Report.RerouteWorkflow {
								return fmt.Errorf("cannot advance task %s: conflicting reroute targets %q and %q", id, rerouteTarget, m.Report.RerouteWorkflow)
							}
							rerouteTarget = m.Report.RerouteWorkflow
						}
						outcomes = append(outcomes, workflow.LaunchOutcome{
							Slot:    a.Slot,
							Role:    a.Role,
							Model:   m.Report.Model,
							Outcome: m.Report.Outcome,
							Answer:  m.Report.AnswerPath,
							Reroute: m.Report.RerouteWorkflow,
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

			case workflow.KindOwner:
				if event == "" {
					var decl []string
					for _, o := range st.Outcomes {
						decl = append(decl, o.Name)
					}
					return fmt.Errorf("owner step %q requires a decision event (%s)", v.Step, strings.Join(decl, ", "))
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
					return fmt.Errorf("event %q is not declared for owner step %q; declared outcomes: %s", event, v.Step, strings.Join(decl, ", "))
				}
				if event == workflow.ReroutedOutcome {
					if strings.TrimSpace(wfName) == "" {
						return errors.New("task advance: rerouted requires --workflow <name>")
					}
					configDir, err := os.UserConfigDir()
					if err != nil {
						return err
					}
					if _, err := findWorkflow(configDir, w.main, []string{wfName}); err != nil {
						return fmt.Errorf("reroute target: %w", err)
					}
				} else if wfName != "" {
					return errors.New("task advance: --workflow is only allowed with rerouted")
				}
				outcomes = []workflow.LaunchOutcome{{Outcome: event, Reroute: wfName}}

			default:
				return fmt.Errorf("task %s is at %s step %q which cannot be advanced directly", id, st.Kind, v.Step)
			}

			tc := buildTaskContext(id, w.main, w.task, snap, v.Worktree)
			ev, err := snap.Evaluate(cmd.Context(), v.Step, tc, outcomes, w.task.Taken(&snap.Graph))
			if err != nil {
				return fmt.Errorf("task %s: %w", id, err)
			}

			if ev.Next == workflow.ReroutedOutcome {
				if ev.Reroute == "" {
					return fmt.Errorf("task %s: rerouted exit reached without a target workflow", id)
				}
				configDir, err := os.UserConfigDir()
				if err != nil {
					return err
				}
				if _, err := findWorkflow(configDir, w.main, []string{ev.Reroute}); err != nil {
					return fmt.Errorf("reroute target: %w", err)
				}
				w.task.RerouteWorkflow = ev.Reroute
			}

			v.Left = time.Now()
			v.Outcome = ev.Outcome
			v.Edges = toVisitEdges(ev.Edges)
			w.task.Step = ev.Next

			codeLogs, codeErr := enterAndRunCode(cmd.Context(), id, w.main, w.task, snap, w.settings.AllowedPrograms)
			if codeErr != nil {
				printCodeFailure(cmd, w.task, codeLogs, codeErr)
				return codeErr
			}

			readings, err := usage.Readings(w.db, w.settings)
			if err != nil {
				return err
			}
			view, err := buildTaskView(id, w.main, w.task, snap, w.settings, readings, codeLogs)
			if err != nil {
				return err
			}
			if err := w.apply("task advance", id, func(tx *store.Tx) error { return tx.SaveTask(id, w.task) }); err != nil {
				return err
			}
			if err := usage.Ingest(w.database.Cache, true); err != nil {
				fmt.Fprintln(cmd.ErrOrStderr(), "usage not read:", err)
			}
			return encodeYAML(cmd.OutOrStdout(), view)
		},
	}
	c.Flags().StringVar(&wfName, "workflow", "", "target workflow name when advancing an owner step with rerouted")
	return c
}

func taskDeleteCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "delete <id>",
		Short: "Delete an untouched task (still at its initial step), its task values and its task folder",
		Args:  cobra.ExactArgs(1),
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
			if !w.task.Untouched() {
				return fmt.Errorf("task %s has left the step it was created at: it ends by the events of its workflow", id)
			}
			return w.apply("task delete", id, func(tx *store.Tx) error {
				if err := tx.DeleteTask(id); err != nil {
					return err
				}
				return rundir.Remove(rundir.Root(w.main), id)
			})
		},
	}
}

const maxConsecutiveCodeSteps = 64

func enterAndRunCode(ctx context.Context, id, main string, task *pipeline.Task, snap *workflow.Snapshot, allowedPrograms []string) ([]codeStepLog, error) {
	var logs []codeStepLog
	for stepCount := 0; stepCount < maxConsecutiveCodeSteps; stepCount++ {
		st, ok := snap.Graph.State(task.Step)
		if !ok {
			return logs, fmt.Errorf("unknown step %q", task.Step)
		}
		if st.Kind == workflow.KindExit {
			task.Round = 0
			return logs, nil
		}
		round := 1
		for _, v := range task.Visits {
			if v.Step == task.Step {
				round++
			}
		}
		task.Round = round

		tc := buildTaskContext(id, main, task, snap, "")
		wt, err := snap.Worktree(ctx, main, tc)
		if err != nil {
			return logs, err
		}
		tc.Worktree = wt

		if st.Kind == workflow.KindCode {
			entered := time.Now()
			codeRes, runErr := snap.RunCode(ctx, task.Step, tc, allowedPrograms)
			entry := codeStepLog{Step: task.Step}
			if codeRes != nil {
				entry.Commands = codeRes.Commands
			}
			if runErr != nil {
				entry.Error = runErr.Error()
				logs = append(logs, entry)
				return logs, runErr
			}
			entry.Outcome = codeRes.Outcome
			entry.Reroute = codeRes.Reroute
			logs = append(logs, entry)

			if codeRes.Data != nil {
				task.Data = maps.Clone(codeRes.Data)
			}
			tc.Data = maps.Clone(task.Data)
			ev, err := snap.Evaluate(ctx, task.Step, tc, []workflow.LaunchOutcome{{Outcome: codeRes.Outcome, Reroute: codeRes.Reroute}}, task.Taken(&snap.Graph))
			if err != nil {
				return logs, err
			}
			if ev.Reroute != "" {
				task.RerouteWorkflow = ev.Reroute
			}
			task.Visits = append(task.Visits, pipeline.Visit{
				Step:     task.Step,
				Round:    round,
				Entered:  entered,
				Left:     time.Now(),
				Outcome:  ev.Outcome,
				Worktree: wt,
				Edges:    toVisitEdges(ev.Edges),
			})
			task.Step = ev.Next
			continue
		}

		briefs, err := snap.Enter(ctx, task.Step, tc)
		if err != nil {
			return logs, err
		}
		task.Visits = append(task.Visits, pipeline.Visit{
			Step:     task.Step,
			Round:    round,
			Entered:  time.Now(),
			Worktree: wt,
			Briefs:   convertBriefs(briefs),
		})
		return logs, nil
	}
	return logs, fmt.Errorf("exceeded %d consecutive code steps", maxConsecutiveCodeSteps)
}

func buildTaskContext(id, main string, task *pipeline.Task, snap *workflow.Snapshot, worktree string) workflow.TaskContext {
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
		Data:       maps.Clone(task.Data),
		Answers:    answersByStep,
		AllAnswers: task.Answers(""),
		LastBrief: func(role string, inGroup bool) string {
			return task.LastBrief(role, "", inGroup, &snap.Graph)
		},
	}
}

func convertBriefs(briefs []workflow.Brief) []pipeline.VisitBrief {
	var out []pipeline.VisitBrief
	for _, b := range briefs {
		parentSeq := len(out)
		vb := toVisitBrief(parentSeq, nil, b)
		out = append(out, vb)
		for _, h := range b.Helpers {
			p := parentSeq
			out = append(out, toVisitBrief(len(out), &p, h))
		}
	}
	return out
}

func toVisitBrief(seq int, parentSeq *int, b workflow.Brief) pipeline.VisitBrief {
	items := make([]pipeline.BriefItem, len(b.Items))
	for i, it := range b.Items {
		items[i] = pipeline.BriefItem{Kind: it.Kind, Value: it.Value}
	}
	return pipeline.VisitBrief{
		Seq:             seq,
		Kind:            b.Kind,
		ParentSeq:       parentSeq,
		Slot:            b.Slot,
		Role:            b.Role,
		Soul:            b.Soul,
		Command:         b.Command,
		Keep:            b.Keep,
		ContinueRole:    b.ContinueRole,
		ContinueInGroup: b.ContinueInGroup,
		ContinuesPath:   b.ContinuesPath,
		Interactive:     b.Interactive,
		Items:           items,
	}
}

func toVisitEdges(edges []workflow.Edge) []pipeline.VisitEdge {
	out := make([]pipeline.VisitEdge, len(edges))
	for i, e := range edges {
		out[i] = pipeline.VisitEdge{From: e.From, TransitionIdx: e.TransitionIdx, To: e.To}
	}
	return out
}

func buildTaskView(id, main string, task *pipeline.Task, snap *workflow.Snapshot, s *settings.Settings, readings []usage.Reading, codeLogs []codeStepLog) (taskView, error) {
	root := rundir.Root(main)
	taskFile, err := rundir.TaskFile(root, id)
	if err != nil {
		return taskView{}, err
	}
	st, _ := snap.Graph.State(task.Step)
	view := taskView{
		Task:           id,
		Workflow:       task.Workflow,
		WorkflowFile:   task.WorkflowFile,
		WorkflowDigest: task.WorkflowDigest,
		SDKVersion:     task.SDKVersion,
		Reason:         task.Reason,
		Step:           task.Step,
		Round:          task.Round,
		Kind:           st.Kind,
		TaskFile:       taskFile,
		CodeSteps:      codeLogs,
	}
	if s.Soul != "" {
		view.Soul, _ = s.File(main, s.Soul)
	}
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

	// History, loops, limits.
	for _, v := range task.History() {
		view.History = append(view.History, historyLine(v))
	}
	taken := task.Taken(&snap.Graph)
	for _, from := range slices.Sorted(maps.Keys(snap.Graph.Transitions)) {
		for _, tr := range snap.Graph.Transitions[from] {
			k := workflow.TransitionKey{From: from, Idx: tr.Idx}
			if tr.LimitMax > 0 && taken[k] > 0 {
				label := tr.Label
				if label == "" {
					label = tr.Outcome
				}
				if label == "" {
					label = "cond"
				}
				view.Loops = append(view.Loops, fmt.Sprintf("%s --%s--> %s: %d of %d", from, label, tr.To, taken[k], tr.LimitMax))
			}
		}
	}
	for _, r := range readings {
		view.Limits = append(view.Limits, r.String())
	}

	switch st.Kind {
	case workflow.KindAgent:
		launches, err := resolveStepLaunches(id, main, task, snap, s, readings)
		if err != nil {
			return taskView{}, err
		}
		view.Launches = launches

	case workflow.KindOwner:
		if v := task.CurrentVisit(); v != nil {
			for _, b := range v.Briefs {
				if b.Kind == "owner" {
					read, say, _, attach := splitBriefItems(b.Items, s, main)
					view.Read, view.Say, view.Attach = read, say, attach
				}
			}
		}
		for _, o := range st.Outcomes {
			view.Outcomes = append(view.Outcomes, taskOutcomeView{Name: o.Name, Meaning: o.Meaning})
		}

	case workflow.KindExit:
		if task.Step == workflow.ReroutedOutcome && task.RerouteWorkflow != "" {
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
	st, ok := snap.Graph.State(v.Step)
	if !ok || st.Kind != workflow.KindAgent {
		return nil, nil
	}
	root := rundir.Root(main)
	orchestrator, _ := usage.Caller()

	outcomesBySlot := map[string][]taskOutcomeView{}
	for _, a := range st.Assignments {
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

	for _, b := range v.Briefs {
		if b.Kind != "assignment" {
			continue
		}
		isCommand := b.Command != ""
		liveModels, err := liveModelsForSlot(task.Workflow, v.Step, b.Slot, b.Role, isCommand, s)
		if err != nil {
			return nil, err
		}
		harness := orchestrator
		if isCommand {
			harness = s.ResolveHarness(task.Workflow, v.Step, b.Slot, b.Role)
		}
		matched := pipeline.MatchLaunchReports(v.Reports, b.Slot, liveModels)
		read, say, skills, attach := splitBriefItems(b.Items, s, main)
		soulPath := ""
		if b.Soul != "" {
			soulPath, _ = s.File(main, b.Soul)
		}

		// Build helpers once for this assignment (also collecting their LaunchKeys).
		var helperViews []taskHelperView
		for _, hb := range helpersByParent[b.Seq] {
			hCmd := hb.Command != ""
			hModels, err := liveModelsForSlot(task.Workflow, v.Step, hb.Slot, hb.Role, hCmd, s)
			if err != nil {
				return nil, err
			}
			hHarness := orchestrator
			if hCmd {
				hHarness = s.ResolveHarness(task.Workflow, v.Step, hb.Slot, hb.Role)
			}
			hRead, hSay, hSkills, hAttach := splitBriefItems(hb.Items, s, main)
			hSoul := ""
			if hb.Soul != "" {
				hSoul, _ = s.File(main, hb.Soul)
			}
			hLoop := hModels
			if len(hLoop) == 0 {
				hLoop = []string{""}
			}
			for _, hm := range hLoop {
				hNameModel := ""
				if len(hModels) >= 2 {
					hNameModel = hm
				}
				keys = append(keys, rundir.LaunchKey{Slot: hb.Slot, Model: hNameModel})
				hBrief, err := rundir.Brief(root, id, v.Step, v.Round, 1, hb.Slot, hNameModel)
				if err != nil {
					return nil, err
				}
				hCmdText := hb.Command
				if hCmdText != "" {
					hCmdText = strings.ReplaceAll(hCmdText, "{brief}", hBrief)
				}
				helperViews = append(helperViews, taskHelperView{
					Slot:    hb.Slot,
					Role:    hb.Role,
					Model:   hm,
					Command: hCmdText,
					Harness: hHarness,
					Soul:    hSoul,
					Read:    hRead,
					Say:     hSay,
					Skills:  hSkills,
					Attach:  hAttach,
					Brief:   hBrief,
					Held:    usage.Held(readings, hHarness),
				})
			}
		}

		for _, m := range matched {
			nameModel := ""
			if len(liveModels) >= 2 {
				nameModel = m.Model
			}
			keys = append(keys, rundir.LaunchKey{Slot: b.Slot, Model: nameModel})

			attempt := 1
			var briefPath, answerPath, status, outStr, reasonStr string
			if m.Report != nil {
				attempt = m.Report.Attempt
				briefPath = m.Report.BriefPath
				answerPath = m.Report.AnswerPath
				if m.Report.Outcome != "" {
					status = "reported"
					outStr = m.Report.Outcome
					reasonStr = m.Report.Reason
				} else {
					status = "pending"
				}
			} else {
				status = "pending"
			}
			if briefPath == "" {
				briefPath, err = rundir.Brief(root, id, v.Step, v.Round, attempt, b.Slot, nameModel)
				if err != nil {
					return nil, err
				}
			}
			if answerPath == "" {
				answerPath, err = rundir.Answer(root, id, v.Step, v.Round, attempt, b.Slot, nameModel)
				if err != nil {
					return nil, err
				}
			}
			reportCmd, err := reportCommand(id, b.Slot, nameModel)
			if err != nil {
				return nil, err
			}
			cmdText := b.Command
			if cmdText != "" {
				cmdText = strings.ReplaceAll(cmdText, "{brief}", briefPath)
			}
			continues := ""
			if b.ContinueRole != "" {
				continues = task.LastBrief(b.ContinueRole, m.Model, b.ContinueInGroup, &snap.Graph)
			}
			if continues == "" && b.ContinuesPath != "" {
				continues = b.ContinuesPath
			}

			launches = append(launches, taskLaunchView{
				Slot:        b.Slot,
				Role:        b.Role,
				Model:       m.Model,
				Command:     cmdText,
				Harness:     harness,
				Soul:        soulPath,
				Read:        read,
				Say:         say,
				Skills:      skills,
				Attach:      attach,
				Keep:        b.Keep,
				Continues:   continues,
				Interactive: b.Interactive,
				Outcomes:    outcomesBySlot[b.Slot],
				Brief:       briefPath,
				Answer:      answerPath,
				Report:      reportCmd,
				Attempt:     attempt,
				Status:      status,
				Outcome:     outStr,
				Reason:      reasonStr,
				Held:        usage.Held(readings, harness),
				Helpers:     helperViews,
			})
		}
	}

	if err := rundir.CheckStepLaunches(keys); err != nil {
		return nil, err
	}
	return launches, nil
}

func splitBriefItems(items []pipeline.BriefItem, s *settings.Settings, main string) (read, say, skills, attach []string) {
	for _, it := range items {
		switch it.Kind {
		case "read":
			p, _ := s.File(main, it.Value)
			read = append(read, p)
		case "say":
			say = append(say, it.Value)
		case "skill":
			skills = append(skills, it.Value)
		case "attach":
			attach = append(attach, it.Value)
		}
	}
	return
}

func liveModelsForSlot(wf, step, slot, role string, isCommand bool, s *settings.Settings) ([]string, error) {
	if isCommand {
		return nil, nil
	}
	models := s.ResolveModels(wf, step, slot, role)
	if len(models) == 0 {
		return nil, fmt.Errorf("no models configured for role %q (slot %q) at step %q; set models.%s or models.default", role, slot, step, role)
	}
	return models, nil
}

func validateModelArg(liveModels []string, model string) (effectiveModel, nameModel string, err error) {
	if len(liveModels) == 0 {
		if model != "" {
			return "", "", fmt.Errorf("command role takes no --model, got %q", model)
		}
		return "", "", nil
	}
	if len(liveModels) == 1 {
		if model != "" && model != liveModels[0] {
			return "", "", fmt.Errorf("model %q is not %q", model, liveModels[0])
		}
		return liveModels[0], "", nil
	}
	if model == "" {
		return "", "", fmt.Errorf("--model is required: choose one of %s", strings.Join(liveModels, ", "))
	}
	if !slices.Contains(liveModels, model) {
		return "", "", fmt.Errorf("model %q is not one of %s", model, strings.Join(liveModels, ", "))
	}
	return model, model, nil
}

func briefIsCommand(briefs []pipeline.VisitBrief, slot string) bool {
	for _, b := range briefs {
		if b.Kind == "assignment" && b.Slot == slot {
			return b.Command != ""
		}
	}
	return false
}

func maxReportSeq(reports []pipeline.LaunchReport, slot string) int {
	maxSeq := 0
	for _, r := range reports {
		if r.Slot == slot && r.Seq > maxSeq {
			maxSeq = r.Seq
		}
	}
	return maxSeq
}

func nextAttemptForLane(reports []pipeline.LaunchReport, slot, nameModel string) int {
	suffix := "-" + slot + ".md"
	if nameModel != "" {
		suffix = "-" + slot + "-" + nameModel + ".md"
	}
	maxAttempt := 0
	for _, r := range reports {
		if r.Slot != slot {
			continue
		}
		norm := strings.ReplaceAll(r.BriefPath, `\`, "/")
		if norm == "" || strings.HasSuffix(norm, suffix) {
			if r.Attempt > maxAttempt {
				maxAttempt = r.Attempt
			}
		}
	}
	return maxAttempt + 1
}

func writeExactAnswer(answerPath string, body []byte, attachments []string) (string, error) {
	type fileData struct {
		name string
		data []byte
	}
	seen := make(map[string]bool, len(attachments))
	files := make([]fileData, 0, len(attachments))
	for _, src := range attachments {
		if src == "" {
			return "", errors.New("attachment path is empty")
		}
		base := filepath.Base(src)
		if err := rundir.Segment(base); err != nil {
			return "", fmt.Errorf("attachment %s: %w", src, err)
		}
		if seen[base] {
			return "", fmt.Errorf("duplicate attachment name %q", base)
		}
		seen[base] = true
		data, err := os.ReadFile(src)
		if err != nil {
			return "", fmt.Errorf("attachment %s: %w", src, err)
		}
		files = append(files, fileData{name: base, data: data})
	}
	attachDir := strings.TrimSuffix(answerPath, ".md")
	if err := os.MkdirAll(filepath.Dir(answerPath), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(answerPath, body, 0o644); err != nil {
		return "", err
	}
	if err := os.RemoveAll(attachDir); err != nil {
		return "", err
	}
	if len(files) > 0 {
		if err := os.MkdirAll(attachDir, 0o755); err != nil {
			return "", err
		}
		for _, f := range files {
			if err := os.WriteFile(filepath.Join(attachDir, f.name), f.data, 0o644); err != nil {
				return "", err
			}
		}
	}
	return answerPath, nil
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

func printCodeFailure(cmd *cobra.Command, task *pipeline.Task, logs []codeStepLog, err error) {
	_ = encodeYAML(cmd.OutOrStdout(), map[string]any{
		"workflow":        task.Workflow,
		"workflow-file":   task.WorkflowFile,
		"workflow-digest": task.WorkflowDigest,
		"sdk-version":     task.SDKVersion,
		"code-steps":      logs,
		"error":           err.Error(),
	})
}

func encodeYAML(w interface{ Write([]byte) (int, error) }, v any) error {
	enc := yaml.NewEncoder(w)
	enc.SetIndent(2)
	return enc.Encode(v)
}
