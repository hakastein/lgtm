package main

import (
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/spf13/cobra"

	"github.com/hakastein/lgtm/internal/report"
	"github.com/hakastein/lgtm/internal/store"
	"github.com/hakastein/lgtm/internal/usage"
)

func reportCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "report",
		Short: "Report the time, tokens and cost of the repository's run",
		Long: "Report the time, tokens and cost of the repository's run from the journals of its recorded sessions.\n" +
			"lgtm report show prints a summary and exits. lgtm report serve serves the full report, down to single sessions, as a page.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	c.AddCommand(reportShowCmd(), reportServeCmd())
	return c
}

func reportShowCmd() *cobra.Command {
	var task string
	c := &cobra.Command{
		Use:   "show",
		Short: "Print the time, tokens and cost of the run or of one task as YAML",
		Long: "Ingest recorded session journals, print a summary of time, tokens and cost as YAML, and exit.\n" +
			"The run's summary has the orchestrator, the sessions with no brief (unbriefed), and rows by task, role, model and step.\n" +
			"With --task, print the summary of that task, with its roles and steps.\n" +
			"cost is in US dollars. active is the time the sessions worked, and parallel sessions add up.\n" +
			"owner-wait is the time the orchestrator waited for the owner's next prompt. gate is the time a task stood at gates.\n" +
			"The numbers are a lower bound when the summary has unread, unpriced or unrecorded: unread counts the sessions whose journal\n" +
			"could not be read to its end, unpriced counts the requests with no price, and unrecorded names the token kinds some journal does not record.\n" +
			"Single sessions are on the page of lgtm report serve.",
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
			built, err := buildReport(db, r.main)
			if err != nil {
				return err
			}
			if r.taskID == "" {
				return encodeYAML(cmd.OutOrStdout(), newRunSummaryView(built))
			}
			summary, ok := built.TaskSummary(r.taskID)
			if !ok {
				return fmt.Errorf("task %s was deleted while its report was built", r.taskID)
			}
			return encodeYAML(cmd.OutOrStdout(), newTaskSummaryView(summary))
		},
	}
	c.Flags().StringVar(&task, "task", "", "print the summary of this task")
	return c
}

func reportServeCmd() *cobra.Command {
	var open bool
	c := &cobra.Command{
		Use:   "serve",
		Short: "Serve the HTML report of run time, tokens and cost",
		Long: "Ingest recorded session journals and serve an HTML report of time, tokens, cache, cost and owner waiting by task, role, model, harness and session.\n" +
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
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				return err
			}
			url := "http://" + ln.Addr().String() + "/"
			fmt.Fprintln(cmd.OutOrStdout(), url)
			if open {
				report.Browse(url)
			}
			return http.Serve(ln, report.Handler(func() (*report.Report, error) { return buildReport(db, r.main) }))
		},
	}
	c.Flags().BoolVar(&open, "open", false, "open the address in the browser")
	return c
}

func buildReport(db *store.Cache, main string) (*report.Report, error) {
	if err := usage.Ingest(db, true); err != nil {
		return nil, err
	}
	return report.Build(db.Reader, main, time.Now())
}
