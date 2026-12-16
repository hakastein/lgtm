package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"

	"github.com/hakastein/lgtm/internal/pipeline"
	"github.com/hakastein/lgtm/internal/rundir"
	"github.com/hakastein/lgtm/internal/store"
	"github.com/hakastein/lgtm/internal/usage"
)

func taskCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "task",
		Short: "Create, inspect, list, advance, delete tasks, or write a role's answer",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	c.AddCommand(taskCreateCmd(), taskShowCmd(), taskListCmd(), taskAdvanceCmd(), taskDeleteCmd(), taskWriteCmd())
	return c
}

func taskCreateCmd() *cobra.Command {
	var v values
	c := &cobra.Command{
		Use:   "create <id> [--set key=value]... [-f file]...",
		Short: "Create a task at the workflow's initial step and print its step as YAML",
		Long: "Create a new task <id> at the workflow's initial step, optionally with task-level overrides (--set / -f), and print its step, roles, events, branch, worktree, task-file, inputs and launches as YAML.\n" +
			"Refuses an existing ID, an ID that is not one path segment, or invalid overrides.\n" +
			"An initial step on the task's branch is refused outside git, with no branch pinned (--set branch=<name>), or with the working tree at worktree missing, of another repository or on another branch.",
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
			doc, err := v.doc(nil)
			if err != nil {
				return err
			}
			values, err := w.db.StoredValues(w.id)
			if err != nil {
				return err
			}
			values.Tasks = map[string][]byte{id: doc}
			w.taskID = id
			if err := w.loadOver(values); err != nil {
				return err
			}
			task := pipeline.Start(&w.settings.Pipeline, time.Now())
			if err := w.needWorktree(id, task); err != nil {
				return err
			}
			files, err := buildTaskFiles(w.main, id, task, w.settings)
			if err != nil {
				return err
			}
			if err := w.apply("task create", id, func(tx *store.Tx) error { return tx.CreateTask(id, task, doc) }); err != nil {
				return err
			}
			readings, err := usage.Readings(w.db, w.settings)
			if err != nil {
				return err
			}
			return w.printTask(cmd, id, task, files, readings)
		},
	}
	c.Flags().StringArrayVarP(&v.files, "values", "f", nil, "a settings file whose settings are task values; repeat to merge several in order")
	c.Flags().StringArrayVar(&v.pairs, "set", nil, "a task value as key=value: the key a dotted path such as limits.claude.seven_day, the value YAML such as 80 or [a, b]; repeat for more")
	return c
}

func taskShowCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "show <id>",
		Short: "Print a task's current step, roles, events, loops, limits, branch, worktree, task-file, inputs, launches and history as YAML",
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
			if err := r.load(); err != nil {
				return err
			}
			files, err := buildTaskFiles(r.main, id, r.task, r.settings)
			if err != nil {
				return err
			}
			readings, err := usage.Readings(r.db, r.settings)
			if err != nil {
				return err
			}
			return r.printTask(cmd, id, r.task, files, readings)
		},
	}
}

func taskListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "Print the step and round of every task in the run as YAML",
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
				Task  string `yaml:"task"`
				Step  string `yaml:"step"`
				Round int    `yaml:"round,omitempty"`
			}
			list := []row{}
			for _, id := range r.state.IDs() {
				task := r.state.Tasks[id]
				list = append(list, row{Task: id, Step: task.Step, Round: task.Round})
			}
			enc := yaml.NewEncoder(cmd.OutOrStdout())
			enc.SetIndent(2)
			return enc.Encode(list)
		},
	}
}

func taskAdvanceCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "advance <id> <event>",
		Short: "Advance a task by an event and print the step it enters",
		Long: "Advance task <id> by <event> (one of the current step's events) and print the entered step as YAML.\n" +
			"Enforces loop limits and ingests session usage.\n" +
			"A step on the task's branch needs git, the branch pinned and the working tree at worktree of this repository and on that branch, and it records the tree's commit.\n" +
			"There PASS is refused when the commit differs from the one the nearest earlier step on the branch verified with PASS.",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, event := args[0], args[1]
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
			if err := w.load(); err != nil {
				return err
			}
			task, err := w.state.Advance(id, event, &w.settings.Pipeline, w.head(id))
			if err != nil {
				return err
			}
			if err := w.needWorktree(id, task); err != nil {
				return err
			}
			files, err := buildTaskFiles(w.main, id, task, w.settings)
			if err != nil {
				return err
			}
			if err := w.apply("task advance "+event, id, func(tx *store.Tx) error { return tx.SaveTask(id, task) }); err != nil {
				return err
			}
			if err := usage.Ingest(w.database.Cache, true); err != nil {
				fmt.Fprintln(cmd.ErrOrStderr(), "usage not read:", err)
			}
			readings, err := usage.Readings(w.db, w.settings)
			if err != nil {
				return err
			}
			return w.printTask(cmd, id, task, files, readings)
		},
	}
}

func taskDeleteCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "delete <id>",
		Short: "Delete an untouched task (still at its initial step), its task values and its task folder",
		Long: "Delete task <id>, its task values and its folder .lgtm/tasks/<id>/ when it has not left the step it was created at.\n" +
			"A task with history ends through the events of its workflow. It loads no settings, so a task whose values no longer load can still be deleted.",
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
			if !w.task.Untouched() {
				return fmt.Errorf("task %s has left the step it was created at: it ends by the events of its workflow", id)
			}
			return w.apply("task delete", id, func(tx *store.Tx) error {
				if err := tx.DeleteTask(id); err != nil {
					return err
				}
				return rundir.Remove(filepath.Join(w.main, ".lgtm"), id)
			})
		},
	}
}

func taskWriteCmd() *cobra.Command {
	var model string
	var attach []string
	c := &cobra.Command{
		Use:   "write <id> <role> [--model <model>] [--attach <file>]...",
		Short: "Write a role's answer from stdin to the run directory",
		Long: "Write a role's answer from stdin to .lgtm/tasks/<id>/<step>/<round>-<role>[-<model>].md under the run's main tree and print its path.\n" +
			"It overwrites the answer within the current round and copies each --attach file into the folder beside the answer.\n" +
			"It loads settings from the run's main tree and writes no domain state or call record.\n" +
			"Before writing anything, it refuses an unknown task, a role not seated at the current step, a missing or invalid --model, empty stdin, unreadable or invalid attachments, or duplicate attachment names.",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, role := args[0], args[1]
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
			if err := r.load(); err != nil {
				return err
			}
			nameModel, err := r.settings.Seat(r.task.Step, role, model)
			if err != nil {
				return err
			}
			answerPath, err := rundir.Answer(filepath.Join(r.main, ".lgtm"), id, r.task.Step, r.task.Round, role, nameModel)
			if err != nil {
				return err
			}
			type attachment struct {
				name string
				data []byte
			}
			seen := map[string]bool{}
			attachments := make([]attachment, 0, len(attach))
			for _, src := range attach {
				if src == "" {
					return errors.New("attachment path is empty")
				}
				base := filepath.Base(src)
				if err := rundir.Segment(base); err != nil {
					return fmt.Errorf("attachment %s: %w", src, err)
				}
				if seen[base] {
					return fmt.Errorf("duplicate attachment name %q", base)
				}
				seen[base] = true
				data, err := os.ReadFile(src)
				if err != nil {
					return fmt.Errorf("attachment %s: %w", src, err)
				}
				attachments = append(attachments, attachment{name: base, data: data})
			}
			body, err := io.ReadAll(cmd.InOrStdin())
			if err != nil {
				return err
			}
			if len(bytes.TrimSpace(body)) == 0 {
				return errors.New("answer on stdin is empty")
			}
			if err := os.MkdirAll(filepath.Dir(answerPath), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(answerPath, body, 0o644); err != nil {
				return err
			}
			if len(attachments) > 0 {
				attachDir := strings.TrimSuffix(answerPath, ".md")
				if err := os.MkdirAll(attachDir, 0o755); err != nil {
					return err
				}
				for _, a := range attachments {
					if err := os.WriteFile(filepath.Join(attachDir, a.name), a.data, 0o644); err != nil {
						return err
					}
				}
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), answerPath)
			return err
		},
	}
	c.Flags().StringVar(&model, "model", "", "the role's model (required when the role lists two or more models)")
	c.Flags().StringArrayVar(&attach, "attach", nil, "file to copy into the attachment folder beside the answer; repeat for more")
	return c
}
