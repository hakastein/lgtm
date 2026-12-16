package main

import (
	"fmt"
	"time"

	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"

	"github.com/hakastein/lgtm/internal/pipeline"
	"github.com/hakastein/lgtm/internal/repo"
	"github.com/hakastein/lgtm/internal/store"
	"github.com/hakastein/lgtm/internal/usage"
)

func taskCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "task",
		Short: "Create, inspect, list, advance, or delete tasks in the run",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	c.AddCommand(taskCreateCmd(), taskShowCmd(), taskListCmd(), taskAdvanceCmd(), taskDeleteCmd())
	return c
}

func taskCreateCmd() *cobra.Command {
	var v values
	c := &cobra.Command{
		Use:   "create <id> [--set key=value]... [-f file]...",
		Short: "Create a task at the workflow's initial step and print its step as YAML",
		Long: "Create a new task <id> at the workflow's initial step, optionally with task-level overrides (--set / -f), and print its step, roles and events as YAML.\n" +
			"Refuses an existing ID, invalid overrides, or entering a branch step outside a git repository.",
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
			if err := w.needGit(id, task); err != nil {
				return err
			}
			if err := w.apply("task create", id, func(tx *store.Tx) error { return tx.CreateTask(id, task, doc) }); err != nil {
				return err
			}
			readings, err := usage.Readings(w.db, w.settings)
			if err != nil {
				return err
			}
			return printTask(cmd, id, task, w.settings, w.repo, readings)
		},
	}
	c.Flags().StringArrayVarP(&v.files, "values", "f", nil, "a settings file whose settings are task values; repeat to merge several in order")
	c.Flags().StringArrayVar(&v.pairs, "set", nil, "a task value as key=value: the key a dotted path such as limits.claude.seven_day, the value YAML such as 80 or [a, b]; repeat for more")
	return c
}

func taskShowCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "show <id>",
		Short: "Print a task's current step, roles, events, loops and limits as YAML",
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
			readings, err := usage.Readings(r.db, r.settings)
			if err != nil {
				return err
			}
			return printTask(cmd, id, r.task, r.settings, r.repo, readings)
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
			"Enforces loop limits, requires git for branch steps, verifies the branch commit has not changed since PASS on LANDED, and ingests session usage.",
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
			prev := w.task.Step
			if event == "LANDED" && w.settings.Pipeline.Branch(prev) {
				if err := w.checkVerified(id, w.task); err != nil {
					return err
				}
			}
			task, err := w.state.Advance(id, event, &w.settings.Pipeline)
			if err != nil {
				return err
			}
			if err := w.needGit(id, task); err != nil {
				return err
			}
			if w.git {
				switch {
				case event == "PASS" && w.settings.Pipeline.Branch(prev):
					if branch, commit, err := repo.Head(w.taskDir(id)); err == nil && commit != "" {
						task.VerifiedBranch, task.VerifiedCommit = branch, commit
					}
				case !w.settings.Pipeline.Branch(task.Step) || task.Step == "development":
					task.VerifiedBranch, task.VerifiedCommit = "", ""
				}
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
			return printTask(cmd, id, task, w.settings, w.repo, readings)
		},
	}
}

func taskDeleteCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "delete <id>",
		Short: "Delete an untouched task (still at its initial step) and its task values",
		Long: "Delete task <id> and its task values when it has not left the step it was created at.\n" +
			"A task with history ends through the events of its workflow. Does not load settings, so a task with broken task values can still be deleted.",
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
			return w.apply("task delete", id, func(tx *store.Tx) error { return tx.DeleteTask(id) })
		},
	}
}
