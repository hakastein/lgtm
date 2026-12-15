package main

import (
	"time"

	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"
)

func runCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "run",
		Short: "Start the run of the repository",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	c.AddCommand(runStartCmd())
	return c
}

func runStartCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "start",
		Short: "Start the run of the repository when it has none, and print the run's directory",
		Long:  "Repeating it keeps the run, its values and its tasks. Without a run, lgtm hook records nothing and every other changing command refuses.",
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
			id, err := db.StartRun(main, time.Now())
			if err != nil {
				return err
			}
			if err := record(db, id, "run start", ""); err != nil {
				return err
			}
			enc := yaml.NewEncoder(cmd.OutOrStdout())
			enc.SetIndent(2)
			return enc.Encode(map[string]string{"run": main})
		},
	}
}
