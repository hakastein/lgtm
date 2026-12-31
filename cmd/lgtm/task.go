package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"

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
		Short: "Create, block, inspect, list, report, relaunch, advance, move, or delete tasks",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	c.AddCommand(taskCreateCmd(), taskBlockCmd(), taskShowCmd(), taskListCmd(), taskReportCmd(), taskRelaunchCmd(), taskAdvanceCmd(), taskMoveCmd(), taskDeleteCmd())
	return c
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
			personalDir, err := settings.PersonalDir()
			if err != nil {
				return err
			}
			disc, err := workflow.Find(personalDir, w.main, wfName)
			if err != nil {
				return err
			}
			snap, err := disc.Build(cmd.Context())
			if err != nil {
				return err
			}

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
				Blockers:       blockedBy,
			}
			w.snap = snap
			return w.enter(cmd, "task create", func(tx *store.Tx) (*pipeline.Task, pipeline.StepCommands, error) {
				var cmds pipeline.StepCommands
				if len(blockedBy) == 0 {
					var err error
					if cmds, err = w.env().Start(cmd.Context(), task, time.Now()); err != nil {
						return nil, cmds, err
					}
				}
				return task, cmds, tx.CreateTask(id, task, snap, doc)
			})
		},
	}
	c.Flags().Var((*nonBlank)(&wfName), "workflow", "workflow name (from lgtm workflow list)")
	c.Flags().Var((*nonBlank)(&reason), "reason", "why this workflow was chosen for this task")
	c.Flags().StringArrayVar(&blockedBy, "blocked-by", nil, "task ID that must reach an exit before this task starts; repeat for more")
	c.Flags().StringArrayVarP(&v.files, "values", "f", nil, "a settings file whose settings are task values; repeat to merge several in order")
	c.Flags().StringArrayVar(&v.pairs, "set", nil, "a task value as key=value; repeat for more")
	required(c, "workflow", "reason")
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
			db, err := openDB()
			if err != nil {
				return err
			}
			defer db.Close()
			w, err := changeTask(db, args[0])
			if err != nil {
				return err
			}
			return w.enter(cmd, "task block", func(tx *store.Tx) (*pipeline.Task, pipeline.StepCommands, error) {
				return w.task, pipeline.StepCommands{}, tx.BlockTask(w.taskID, blockedBy)
			})
		},
	}
	c.Flags().StringArrayVar(&blockedBy, "blocked-by", nil, "task ID that must reach an exit before this task starts; repeat for more")
	required(c, "blocked-by")
	return c
}

func taskShowCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "show <id>",
		Short: "Print a task's current state as YAML",
		Long: "Print the current state of task <id> as YAML.\n" +
			"The brief of a launch that has not reported is written when it is missing, as after a change of the slot's models.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			db, err := openCache()
			if err != nil {
				return err
			}
			defer db.Close()
			r, err := readTask(db.Reader, args[0])
			if err != nil {
				return err
			}
			if err := r.load(); err != nil {
				return err
			}
			view, err := r.view(r.task, r.state.BlockerGraph())
			if err != nil {
				return err
			}
			launches, err := r.env().Launches(r.task)
			if err != nil {
				return err
			}
			if err := r.writeBriefs(r.task, launches, true); err != nil {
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
			w, err := changeTask(db, id)
			if err != nil {
				return err
			}

			var step string
			var done pipeline.LaunchReport
			call := w.call("task report")
			call.Actor = store.ActorAgent
			if err := w.database.Change(w.id, call, func(tx *store.Tx) error {
				return tx.ChangeTask(id, func(t *pipeline.Task, _ *pipeline.BlockerGraph) error {
					r := pipeline.Report{Slot: slot, Model: model, Outcome: outcome, Reason: reason, Reroute: wfName}
					if done, err = w.env().Report(cmd.Context(), t, r, call.Time); err != nil {
						return err
					}
					step = t.Step
					return rundir.Write(rundir.Root(w.main), done.AnswerPath, body, attach)
				})
			}); err != nil {
				return err
			}
			return encodeYAML(cmd.OutOrStdout(), map[string]any{
				"task":    id,
				"step":    step,
				"slot":    slot,
				"model":   done.Model,
				"attempt": done.Attempt,
				"outcome": outcome,
				"answer":  done.AnswerPath,
			})
		},
	}
	c.Flags().Var((*nonBlank)(&filePath), "file", "path to the markdown answer file")
	c.Flags().StringVar(&model, "model", "", "the launch's model, followed by its effort when the slot runs the model at several ('opus high'); required when the slot runs two or more live models")
	c.Flags().StringArrayVar(&attach, "attach", nil, "attachment file to copy beside the answer; repeat for more")
	c.Flags().StringVar(&reason, "reason", "", "reason for CANNOT outcome")
	c.Flags().StringVar(&wfName, "workflow", "", "target workflow name when outcome is rerouted")
	required(c, "file")
	return c
}

func taskRelaunchCmd() *cobra.Command {
	var model string
	c := &cobra.Command{
		Use:   "relaunch <id> <slot> [--model <model>]",
		Short: "Supersede a launch's report, open a new attempt and write its brief",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, slot := args[0], args[1]
			db, err := openDB()
			if err != nil {
				return err
			}
			defer db.Close()
			w, err := changeTask(db, id)
			if err != nil {
				return err
			}

			readings, err := usage.Readings(w.db, w.settings)
			if err != nil {
				return err
			}
			var view taskLaunchView
			if err := w.apply("task relaunch", func(tx *store.Tx) error {
				return tx.ChangeTask(id, func(t *pipeline.Task, _ *pipeline.BlockerGraph) error {
					l, err := w.env().Relaunch(t, slot, model)
					if err != nil {
						return err
					}
					view = w.launchView(t, l, readings)
					return w.writeBriefs(t, []pipeline.Launch{l}, false)
				})
			}); err != nil {
				return err
			}
			return encodeYAML(cmd.OutOrStdout(), view)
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
		Long: "Advance task <id> using its stored workflow snapshot, and write the brief of every agent of the step it enters.\n" +
			"For a blocked task that has not started yet, pass no event: once every blocker has reached an exit, the task enters its start step.\n" +
			"At an agent step, pass no event: all live launches must have reported non-CANNOT outcomes.\n" +
			"At a gate, pass the owner's decision as <event> (and --workflow <name> for rerouted).\n" +
			"The task stands on the new step before the commands of that step run. A command that could not run is listed under unfinished-commands and does not take the task back: run it yourself and go on.\n" +
			"A program that is not allowed or not found, or a missing model, leaves the task unstarted or on its previous step.",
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
			w, err := changeTask(db, id)
			if err != nil {
				return err
			}
			d := pipeline.Decision{Event: event, Reroute: wfName}
			if err := w.changeStep(cmd, "task advance", func(t *pipeline.Task, g *pipeline.BlockerGraph) (pipeline.StepCommands, error) {
				return w.env().Advance(cmd.Context(), t, d, g, time.Now())
			}); err != nil {
				return err
			}
			if err := usage.Ingest(w.database.Cache, true); err != nil {
				fmt.Fprintln(cmd.ErrOrStderr(), "usage not read:", err)
			}
			return nil
		},
	}
	c.Flags().StringVar(&wfName, "workflow", "", "target workflow name when advancing a gate with rerouted")
	return c
}

func taskMoveCmd() *cobra.Command {
	var m pipeline.Move
	c := &cobra.Command{
		Use:   "move <id> <step> --reason <text> [--confirm <code>]",
		Short: "Put a task that stands on the wrong step on another one by hand; lgtm task advance is the ordinary way on",
		Long: "Put task <id> on step <step> of its workflow, forward or back, past the transitions, loop limits and gates of the workflow.\n" +
			"This is not the way a task goes on: use lgtm task advance for that. Move only a task that stands on the wrong step.\n" +
			"The first call changes nothing and prints a code; the same call with --confirm <code> moves the task. A code holds for one move.\n" +
			"The reason stays in the task's history. Loop counts stay as they are. The commands of the entered step run as with lgtm task advance.",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			db, err := openDB()
			if err != nil {
				return err
			}
			defer db.Close()
			w, err := changeTask(db, args[0])
			if err != nil {
				return err
			}
			m.To = args[1]
			return w.changeStep(cmd, "task move", func(t *pipeline.Task, _ *pipeline.BlockerGraph) (pipeline.StepCommands, error) {
				return w.env().Move(cmd.Context(), t, m, time.Now())
			})
		},
	}
	c.Flags().Var((*nonBlank)(&m.Reason), "reason", "why the task has to be moved by hand")
	c.Flags().StringVar(&m.Confirm, "confirm", "", "the code the first call of this move printed")
	required(c, "reason")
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
			return w.apply("task delete", func(tx *store.Tx) error {
				if err := tx.DeleteTask(id); err != nil {
					return err
				}
				return rundir.Remove(rundir.Root(w.main), id)
			})
		},
	}
}

func (w *change) changeStep(cmd *cobra.Command, command string, do func(*pipeline.Task, *pipeline.BlockerGraph) (pipeline.StepCommands, error)) error {
	return w.enter(cmd, command, func(tx *store.Tx) (*pipeline.Task, pipeline.StepCommands, error) {
		var cmds pipeline.StepCommands
		var changed *pipeline.Task
		err := tx.ChangeTask(w.taskID, func(t *pipeline.Task, g *pipeline.BlockerGraph) error {
			var err error
			changed = t
			cmds, err = do(t, g)
			return err
		})
		return changed, cmds, err
	})
}

// A task that cannot be shown is not stored.
func (w *change) enter(cmd *cobra.Command, command string, write func(*store.Tx) (*pipeline.Task, pipeline.StepCommands, error)) error {
	var view taskView
	var cmds pipeline.StepCommands
	if err := w.apply(command, func(tx *store.Tx) error {
		var err error
		if w.task, cmds, err = write(tx); err != nil {
			return err
		}
		g, err := tx.BlockerGraph()
		if err != nil {
			return err
		}
		if view, err = w.view(w.task, g); err != nil {
			return err
		}
		launches, err := w.env().Launches(w.task)
		if err != nil {
			return err
		}
		if err := w.writeBriefs(w.task, launches, false); err != nil {
			return err
		}
		return cmds.Prepare()
	}); err != nil {
		return err
	}
	if err := cmds.Run(cmd.Context()); err != nil {
		fmt.Fprintln(cmd.ErrOrStderr(), "outputs of the step's commands not written:", err)
	}
	view.UnfinishedCommands = w.task.UnfinishedCommands()
	if len(view.UnfinishedCommands) > 0 {
		fmt.Fprintf(cmd.ErrOrStderr(), "task %s is on step %q, but not all commands of the step ran: see unfinished-commands, run them yourself and go on\n", w.taskID, w.task.Step)
	}
	return encodeYAML(cmd.OutOrStdout(), view)
}
