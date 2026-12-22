package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"

	"github.com/hakastein/lgtm/internal/drawing"
	"github.com/hakastein/lgtm/internal/settings"
	"github.com/hakastein/lgtm/internal/workflow"
)

const workflowLocations = "Workflows are read from <repo>/.lgtm/workflows/*.js (source: repo) and ~/.lgtm/workflows/*.js (source: personal); the repository one wins a name clash."

func workflowCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "workflow",
		Short: "List, draw, inspect, and walk JavaScript workflows",
		Long:  "List, draw, inspect, and walk JavaScript workflows.\n" + workflowLocations,
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	c.AddCommand(workflowListCmd(), workflowDrawCmd(), workflowShowCmd(), workflowWalkCmd())
	return c
}

func workflowListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List discovered workflows with their descriptions as YAML",
		Long:  "List discovered workflows with their descriptions as YAML.\n" + workflowLocations,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			main, err := mainRepo()
			if err != nil {
				return err
			}
			personalDir, err := settings.PersonalDir()
			if err != nil {
				return err
			}
			found, err := workflow.Discover(personalDir, main)
			if err != nil {
				return err
			}
			type row struct {
				Name        string `yaml:"name"`
				Source      string `yaml:"source"`
				Description string `yaml:"description"`
			}
			out := make([]row, len(found))
			for i, d := range found {
				out[i] = row{Name: d.Name, Source: d.Source, Description: d.Description}
			}
			enc := yaml.NewEncoder(cmd.OutOrStdout())
			enc.SetIndent(2)
			return enc.Encode(out)
		},
	}
}

func workflowDrawCmd() *cobra.Command {
	var taskID, format, theme string
	c := &cobra.Command{
		Use:   "draw [<name>]",
		Short: "Draw a workflow as an HTML page or an SVG picture",
		Long: "Draw a workflow as nested state machines and print the drawing: every nested workflow is one state that opens as a machine of its own.\n" +
			"The html format is a self-contained page: select a step or a line to see its outcomes, or a way out of a nested workflow to follow it.\n" +
			"The svg format is a picture for a README: it animates one pass of a task.\n" +
			"The main path is the first declared outcome of every step that leads to a new step. Loops with no limit and no gate are marked.\n" +
			"With --task <id>, draws the task's stored workflow with its current step highlighted and the used part of every limit; the picture is still.",
		Example: "  lgtm workflow draw task > task.html\n  lgtm workflow draw task --format svg --theme light > task.svg",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if format != "html" && format != "svg" {
				return fmt.Errorf("workflow draw: unknown --format %q: use html or svg", format)
			}
			if theme != "dark" && theme != "light" {
				return fmt.Errorf("workflow draw: unknown --theme %q: use dark or light", theme)
			}
			if format == "html" && cmd.Flags().Changed("theme") {
				return errors.New("workflow draw: --theme needs --format svg; the page follows the theme of the browser")
			}
			snap, task, err := drawnWorkflow(cmd, args, taskID)
			if err != nil {
				return err
			}
			if format == "svg" {
				return drawing.SVG(cmd.OutOrStdout(), &snap.Graph, task, theme == "dark")
			}
			return drawing.Page(cmd.OutOrStdout(), &snap.Graph, snap.Description, task)
		},
	}
	c.Flags().StringVar(&taskID, "task", "", "draw the stored workflow of this task with its current step and counts")
	c.Flags().StringVar(&format, "format", "html", "html for an interactive page, svg for a picture")
	c.Flags().StringVar(&theme, "theme", "dark", "colours of the svg picture: dark or light")
	return c
}

func drawnWorkflow(cmd *cobra.Command, args []string, taskID string) (*workflow.Snapshot, *drawing.Task, error) {
	if !cmd.Flags().Changed("task") {
		snap, err := buildDiscoveredWorkflow(cmd.Context(), args)
		return snap, nil, err
	}
	if len(args) > 0 {
		return nil, nil, errors.New("workflow draw: pass either a workflow name or --task, not both")
	}
	db, err := openCache()
	if err != nil {
		return nil, nil, err
	}
	defer db.Close()
	r, err := readRun(db.Reader)
	if err != nil {
		return nil, nil, err
	}
	if err := r.find(taskID); err != nil {
		return nil, nil, err
	}
	if err := workflow.CheckSDKVersion(r.task.SDKVersion); err != nil {
		return nil, nil, err
	}
	snap, err := r.db.TaskSnapshot(r.id, r.taskID)
	if err != nil {
		return nil, nil, err
	}
	return snap, &drawing.Task{Step: r.task.Step, Taken: r.task.Taken(&snap.Graph)}, nil
}

func workflowShowCmd() *cobra.Command {
	var taskID string
	c := &cobra.Command{
		Use:   "show [<name>]",
		Short: "Print a workflow's built graph as YAML",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			type view struct {
				Workflow    string         `yaml:"workflow"`
				Description string         `yaml:"description,omitempty"`
				Step        string         `yaml:"step,omitempty"`
				Round       int            `yaml:"round,omitempty"`
				Graph       workflow.Graph `yaml:"graph"`
				Taken       map[string]int `yaml:"taken,omitempty"`
				Unlimited   [][]string     `yaml:"unlimited,omitempty"`
			}
			if cmd.Flags().Changed("task") {
				if len(args) > 0 {
					return errors.New("workflow show: pass either a workflow name or --task, not both")
				}
				db, err := openCache()
				if err != nil {
					return err
				}
				defer db.Close()
				r, err := readRun(db.Reader)
				if err != nil {
					return err
				}
				if err := r.find(taskID); err != nil {
					return err
				}
				if err := workflow.CheckSDKVersion(r.task.SDKVersion); err != nil {
					return err
				}
				snap, err := r.db.TaskSnapshot(r.id, r.taskID)
				if err != nil {
					return err
				}
				takenMap := map[string]int{}
				for k, n := range r.task.Taken(&snap.Graph) {
					takenMap[fmt.Sprintf("%s[%d]", k.From, k.Idx)] = n
				}
				v := view{
					Workflow:  snap.Name,
					Step:      r.task.Step,
					Round:     r.task.Round,
					Graph:     snap.Graph,
					Taken:     takenMap,
					Unlimited: snap.Graph.Unlimited(),
				}
				enc := yaml.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent(2)
				return enc.Encode(v)
			}
			snap, err := buildDiscoveredWorkflow(cmd.Context(), args)
			if err != nil {
				return err
			}
			v := view{
				Workflow:    snap.Name,
				Description: snap.Description,
				Graph:       snap.Graph,
				Unlimited:   snap.Graph.Unlimited(),
			}
			enc := yaml.NewEncoder(cmd.OutOrStdout())
			enc.SetIndent(2)
			return enc.Encode(v)
		},
	}
	c.Flags().StringVar(&taskID, "task", "", "show the stored workflow of this task")
	return c
}

func workflowWalkCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "walk <name> [step-outcome]...",
		Short: "Walk a workflow by given outcomes without agents or commands",
		Long: "Walk workflow <name> in memory by supplying step outcomes (OUTCOME, slot=OUTCOME,slot=OUTCOME, OUTCOME,OUTCOME, or OUTCOME:targetWorkflow).\n" +
			"Prints each step's briefs with the commands they ask for, declared outcomes and fired transitions; it runs no command and writes no file.",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			snap, err := buildDiscoveredWorkflow(cmd.Context(), args[:1])
			if err != nil {
				return err
			}
			inputs := make([]workflow.WalkInput, 0, len(args)-1)
			for _, raw := range args[1:] {
				in, err := workflow.ParseWalkInput(raw)
				if err != nil {
					return err
				}
				inputs = append(inputs, in)
			}
			res, walkErr := workflow.Walk(cmd.Context(), snap, inputs)
			if res != nil {
				enc := yaml.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent(2)
				_ = enc.Encode(res)
			}
			return walkErr
		},
	}
}

func buildDiscoveredWorkflow(ctx context.Context, args []string) (*workflow.Snapshot, error) {
	main, err := mainRepo()
	if err != nil {
		return nil, err
	}
	personalDir, err := settings.PersonalDir()
	if err != nil {
		return nil, err
	}
	d, err := findWorkflow(personalDir, main, args)
	if err != nil {
		return nil, err
	}
	snap, err := workflow.BuildDir(ctx, d.Dir, filepath.Base(d.File))
	if err != nil {
		return nil, err
	}
	snap.EntryFile = d.File
	return snap, nil
}

func findWorkflow(personalDir, main string, args []string) (workflow.Discovered, error) {
	if len(args) > 0 {
		return workflow.Find(personalDir, main, args[0])
	}
	found, err := workflow.Discover(personalDir, main)
	if err != nil {
		return workflow.Discovered{}, err
	}
	if len(found) == 0 {
		return workflow.Discovered{}, errors.New("no workflows found in .lgtm/workflows or ~/.lgtm/workflows")
	}
	if len(found) == 1 {
		return found[0], nil
	}
	names := make([]string, len(found))
	for i, d := range found {
		names[i] = d.Name
	}
	return workflow.Discovered{}, fmt.Errorf("specify a workflow name: %v", names)
}
