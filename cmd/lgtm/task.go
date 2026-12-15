package main

import (
	"fmt"
	"time"

	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"

	"github.com/hakastein/lgtm/internal/pipeline"
	"github.com/hakastein/lgtm/internal/repo"
	"github.com/hakastein/lgtm/internal/usage"
)

func taskCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "task",
		Short: "Create a task, show where it stands, move it by the event its step ended with",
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
		Short: "Create a task at the first step of its workflow with its task values, and print the step and the roles to launch",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			c, err := writeRun("")
			if err != nil {
				return err
			}
			defer c.db.Close()
			doc, err := v.doc(nil)
			if err != nil {
				return err
			}
			if c.settings, err = c.validate(id, doc); err != nil {
				return err
			}
			task := pipeline.Start(&c.settings.Pipeline, time.Now())
			if err := c.needGit(id, task); err != nil {
				return err
			}
			if err := c.db.CreateTask(c.id, id, task, doc); err != nil {
				return err
			}
			if err := c.call("task create", id); err != nil {
				return err
			}
			readings, err := usage.Readings(c.db, c.settings)
			if err != nil {
				return err
			}
			return printTask(cmd, id, task, c.settings, c.repo, readings)
		},
	}
	c.Flags().StringArrayVarP(&v.files, "values", "f", nil, "a settings file whose settings are task values; repeat to merge several in order")
	c.Flags().StringArrayVar(&v.pairs, "set", nil, "a task value as key=value: the key a dotted path such as limits.claude.seven_day, the value YAML such as 80 or [a, b]; repeat for more")
	return c
}

func taskShowCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "show <id>",
		Short: "Print the step a task stands at, the roles to launch and the events the step takes",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			r, err := readRun(args[0])
			if err != nil {
				return err
			}
			defer r.db.Close()
			readings, err := usage.Readings(r.db, r.settings)
			if err != nil {
				return err
			}
			return printTask(cmd, args[0], r.task, r.settings, r.repo, readings)
		},
	}
}

func taskListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "Print the step of every task of the run as YAML",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			r, err := readRun("")
			if err != nil {
				return err
			}
			defer r.db.Close()
			type entry struct {
				Task  string `yaml:"task"`
				Step  string `yaml:"step"`
				Round int    `yaml:"round,omitempty"`
			}
			list := []entry{}
			for _, id := range r.state.IDs() {
				task := r.state.Tasks[id]
				list = append(list, entry{Task: id, Step: task.Step, Round: task.Round})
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
		Short: "Move a task by the event its step ended with and print the step it enters",
		Long:  "The events a step takes are the ones lgtm task show prints under events.",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, event := args[0], args[1]
			c, err := writeRun(id)
			if err != nil {
				return err
			}
			defer c.db.Close()
			prev := c.task.Step
			if event == "LANDED" && c.settings.Pipeline.Branch(prev) {
				if err := c.checkVerified(id, c.task); err != nil {
					return err
				}
			}
			task, err := c.state.Advance(id, event, &c.settings.Pipeline)
			if err != nil {
				return err
			}
			if err := c.needGit(id, task); err != nil {
				return err
			}
			if c.git {
				switch {
				case event == "PASS" && c.settings.Pipeline.Branch(prev):
					if branch, commit, err := repo.Head(c.taskDir(id)); err == nil && commit != "" {
						task.VerifiedBranch, task.VerifiedCommit = branch, commit
					}
				case !c.settings.Pipeline.Branch(task.Step) || task.Step == "development":
					task.VerifiedBranch, task.VerifiedCommit = "", ""
				}
			}
			if err := c.db.SaveTask(c.id, id, task); err != nil {
				return err
			}
			if err := c.call("task advance "+event, id); err != nil {
				return err
			}
			if err := usage.Ingest(c.db, true); err != nil {
				fmt.Fprintln(cmd.ErrOrStderr(), "usage not read:", err)
			}
			readings, err := usage.Readings(c.db, c.settings)
			if err != nil {
				return err
			}
			return printTask(cmd, id, task, c.settings, c.repo, readings)
		},
	}
}

func taskDeleteCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "delete <id>",
		Short: "Delete a task that still stands at the step it was created at, with its task values",
		Long:  "A task with history ends by the events of its workflow.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			c, err := writeRun(id)
			if err != nil {
				return err
			}
			defer c.db.Close()
			if len(c.task.Visits) != 1 || c.task.Visits[0].Outcome != "" {
				return fmt.Errorf("task %s has left the step it was created at: it ends by the events of its workflow", id)
			}
			if err := c.db.DeleteTask(c.id, id); err != nil {
				return err
			}
			return c.call("task delete", id)
		},
	}
}
