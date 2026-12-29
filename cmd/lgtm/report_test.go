package main_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/store"
)

func TestReportShowReadsTheJournalsAndPrintsTheRunOrOneTask(t *testing.T) {
	w := workspace(t, "", "")
	require.NoError(t, os.WriteFile(w.prices, []byte(`{"opus": {"litellm_provider": "anthropic", "mode": "chat", "input_cost_per_token": 0.001,
		"output_cost_per_token": 0.01, "cache_read_input_token_cost": 0.001, "cache_creation_input_token_cost": 0.001}}`), 0o644))
	w.must(t, "report", "show") // no run yet
	out, err := w.runAs("claude", w.repo, "run", "start")
	require.NoError(t, err, out)
	writeTestdataWorkflow(t, w.repo, "demo", "demo")
	w.must(t, "task", "create", "T-1", "--workflow", "demo", "--reason", "report")
	recordSession(t, w, "claude", "lgtm-test-session", "orchestrator.jsonl")
	recordSession(t, w, "antigravity", "role", "role.jsonl")
	recordSession(t, w, "claude", "lost", "no-such-journal.jsonl")

	type entry = map[string]any
	run := yamlMap(t, w.must(t, "report", "show"))
	started, _ := run["started"].(time.Time)
	assert.WithinDuration(t, time.Now(), started, time.Minute, "the start of the run, not of its first session")
	assert.Zero(t, started.Nanosecond(), "started is cut to whole seconds")
	delete(run, "started")
	assert.Equal(t, entry{
		"repo": w.repo, "sessions": 3, "unread": 1, "unpriced": 1, "cost": 5.21, "active": "8m0s", "owner-wait": "10m0s",
		"tokens":       entry{"input": 408, "output": 42, "cache-read": 4040, "cache-write": 402},
		"unrecorded":   []any{"cache-write"},
		"orchestrator": entry{"sessions": 1, "unpriced": 1, "cost": 3.71, "active": "3m0s"},
		"unbriefed":    entry{"sessions": 1, "unread": 1, "cost": 0, "active": "0s"},
		"tasks":        []any{entry{"task": "T-1", "workflow": "demo", "step": "work", "sessions": 1, "cost": 1.51, "active": "5m0s", "gate": "0s"}},
		"roles":        []any{entry{"role": "dev", "sessions": 1, "cost": 1.51}},
		"models":       []any{entry{"model": "opus", "requests": 3, "cost": 5.21}, entry{"model": "local", "requests": 1, "unpriced": 1, "cost": 0}},
		"steps":        []any{entry{"step": "work", "visits": 1, "time": openVisit}},
	}, maskOpenVisits(run))

	assert.Equal(t, entry{
		"task": "T-1", "workflow": "demo", "step": "work", "sessions": 1, "cost": 1.51, "active": "5m0s", "gate": "0s",
		"tokens":     entry{"input": 296, "output": 21, "cache-read": 1000, "cache-write": 0},
		"unrecorded": []any{"cache-write"},
		"roles":      []any{entry{"role": "dev", "sessions": 1, "cost": 1.51}},
		"steps":      []any{entry{"step": "work", "visits": 1, "time": openVisit}},
	}, maskOpenVisits(yamlMap(t, w.must(t, "report", "show", "--task", "T-1"))))

	w.refused(t, "T-2", "report", "show", "--task", "T-2")
	w.refused(t, "", "report", "show", "--task", "")
}

const openVisit = "whole seconds, growing until the task leaves the step"

func maskOpenVisits(summary map[string]any) map[string]any {
	steps, _ := summary["steps"].([]any)
	for _, s := range steps {
		step, _ := s.(map[string]any)
		text, _ := step["time"].(string)
		if d, err := time.ParseDuration(text); err == nil && d%time.Second == 0 {
			step["time"] = openVisit
		}
	}
	return summary
}

// recordSession stores what a hook of the session records, without the ingest that lgtm hook starts in the background.
func recordSession(t *testing.T, w env, driver, session, journal string) {
	t.Helper()
	journal, err := filepath.Abs(filepath.Join("testdata", "journals", journal))
	require.NoError(t, err)
	db, err := store.Open(filepath.Join(w.data, "lgtm", "lgtm.db"))
	require.NoError(t, err)
	defer db.Close()
	run, err := db.Run(w.repo)
	require.NoError(t, err)
	require.NoError(t, db.Event(store.Event{Time: time.Now(), Driver: driver, Run: run, Name: "Stop", Session: session,
		Journal: journal, Cwd: w.repo, Payload: []byte("{}")}))
}
