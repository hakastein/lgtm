package main_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/pipeline"
	"github.com/hakastein/lgtm/internal/store"
	"github.com/hakastein/lgtm/internal/workflow"
)

func TestReportShowReadsTheJournalsAndPrintsTheRunOrOneTask(t *testing.T) {
	w := workspace(t, "", "")
	require.NoError(t, os.WriteFile(w.prices, []byte(`{"opus": {"litellm_provider": "anthropic", "mode": "chat", "input_cost_per_token": 0.001,
		"output_cost_per_token": 0.01, "cache_read_input_token_cost": 0.001, "cache_creation_input_token_cost": 0.001}}`), 0o644))
	w.must(t, "report", "show") // no run yet
	storeFinishedTask(t, w)

	type entry = map[string]any
	unrecorded := []any{"input", "output", "cache-read", "cache-write"}
	roles := []any{entry{"role": "dev", "sessions": 2, "unread": 1, "unpriced": 3, "cost": 1.51}}
	steps := []any{entry{"step": "work", "visits": 1, "time": "30m0s"}, entry{"step": "gate", "visits": 1, "time": "1h30m0s"}}
	assert.Equal(t, entry{
		"repo": w.repo, "started": time.Date(2026, 12, 1, 10, 5, 0, 0, time.UTC),
		"sessions": 4, "unread": 2, "unpriced": 4, "cost": 5.21, "active": "8m0s", "owner-wait": "10m0s",
		"tokens":       entry{"input": 408, "output": 42, "cache-read": 4040, "cache-write": 402},
		"unrecorded":   unrecorded,
		"orchestrator": entry{"sessions": 1, "unpriced": 1, "cost": 3.71, "active": "3m0s"},
		"unbriefed":    entry{"sessions": 1, "unread": 1, "cost": 0, "active": "0s"},
		"tasks": []any{entry{"task": "T-1", "workflow": "demo", "step": "done", "sessions": 2, "unread": 1, "unpriced": 3,
			"cost": 1.51, "active": "5m0s", "gate": "1h30m0s"}},
		"roles":  roles,
		"models": []any{entry{"model": "opus", "requests": 3, "cost": 5.21}, entry{"model": "local", "requests": 4, "unpriced": 4, "cost": 0}},
		"steps":  steps,
	}, yamlMap(t, w.must(t, "report", "show")))

	assert.Equal(t, entry{
		"task": "T-1", "workflow": "demo", "step": "done", "sessions": 2, "unread": 1, "unpriced": 3,
		"cost": 1.51, "active": "5m0s", "gate": "1h30m0s",
		"tokens":     entry{"input": 296, "output": 21, "cache-read": 1000, "cache-write": 0},
		"unrecorded": unrecorded, "roles": roles, "steps": steps,
	}, yamlMap(t, w.must(t, "report", "show", "--task", "T-1")))

	w.refused(t, "T-2", "report", "show", "--task", "T-2")
	w.refused(t, "", "report", "show", "--task", "")
}

// storeFinishedTask stores a run with a finished task and sessions whose journals the next command reads.
func storeFinishedTask(t *testing.T, w env) {
	t.Helper()
	db, err := store.Open(filepath.Join(w.data, "lgtm", "lgtm.db"))
	require.NoError(t, err)
	defer db.Close()
	started := time.Date(2026, 12, 1, 10, 5, 0, 900e6, time.UTC)
	atGate, done := started.Add(30*time.Minute), started.Add(2*time.Hour+700*time.Millisecond)
	run, err := db.StartRun(w.repo, store.Call{Time: started, Command: "run start", Driver: "claude", Session: "lgtm-test-session"})
	require.NoError(t, err)
	require.NoError(t, db.Change(run, store.Call{Time: started, Command: "task create", Task: "T-1"}, func(tx *store.Tx) error {
		return tx.CreateTask("T-1", &pipeline.Task{Workflow: "demo", Step: "done", Round: 1, Visits: []pipeline.Visit{
			{Step: "work", Round: 1, Entered: started, Left: atGate, Outcome: "DONE"},
			{Step: "gate", Round: 1, Entered: atGate, Left: done, Outcome: "PASS"},
		}}, &workflow.Snapshot{Graph: workflow.Graph{Order: []string{"work", "gate"}, Steps: map[string]workflow.StepSpec{
			"work": {Name: "work", Kind: workflow.KindAgent}, "gate": {Name: "gate", Kind: workflow.KindGate}}}}, nil)
	}))
	journals, err := filepath.Abs(filepath.Join("testdata", "journals"))
	require.NoError(t, err)
	for _, e := range []store.Event{
		{Driver: "claude", Journal: "orchestrator.jsonl", Session: "lgtm-test-session"}, {Driver: "antigravity", Journal: "role.jsonl"},
		{Driver: "claude", Journal: "lost.jsonl"}, {Driver: "claude", Journal: "lost-role.jsonl"},
	} {
		e.Time, e.Run, e.Journal, e.Payload = started, run, filepath.Join(journals, e.Journal), []byte("{}")
		require.NoError(t, db.Event(e))
	}
	// Store what an earlier ingest read, because the journal of this session no longer exists.
	_, err = db.Read(store.Session{Journal: filepath.Join(journals, "lost-role.jsonl")}, &store.Batch{
		Prompt: "/repo/.lgtm/tasks/T-1/briefs/work/1-dev.md", Unrecorded: []string{"cacheReadInputTokens", "outputTokens", "inputTokens"},
		Requests: []store.Request{{Model: "local"}, {Model: "local"}, {Model: "local"}}})
	require.NoError(t, err)
}
