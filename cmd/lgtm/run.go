package main

import (
	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"

	"github.com/hakastein/lgtm/internal/rundir"
)

func runCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "run",
		Short: "Start or resume the repository's run",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	c.AddCommand(runStartCmd())
	return c
}

func runStartCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "start",
		Short: "Start the repository's run (or keep the existing one) and print its directory",
		Long: "Start the run of the repository when it has none, and print its directory as YAML.\n" +
			"Repeating it keeps the existing run, its stored values and its tasks.\n" +
			"It also makes the .lgtm directory with a .gitignore that keeps only .lgtm/workflows under version control.\n" +
			"Without a started run, lgtm hook records nothing and every other state-changing command refuses.",
		Args: cobra.NoArgs,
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
			if _, err := db.StartRun(main, callOf("run start", "")); err != nil {
				return err
			}
			if err := rundir.Init(rundir.Root(main)); err != nil {
				return err
			}
			enc := yaml.NewEncoder(cmd.OutOrStdout())
			enc.SetIndent(2)
			return enc.Encode(map[string]string{"run": main})
		},
	}
}
