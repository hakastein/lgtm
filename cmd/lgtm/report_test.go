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
	writeTestdataWorkflow(t, w.repo, "demo", "demo")
	startRun(t, w)
	w.must(t, "task", "create", "T-1", "--workflow", "demo", "--reason", "report")
	journal := filepath.Join(t.TempDir(), "s1.jsonl")
	require.NoError(t, os.WriteFile(journal, []byte(`{"type":"assistant","sessionId":"s1","timestamp":"2026-12-01T10:00:00Z",`+
		`"message":{"id":"msg-1","model":"m","content":[],"usage":{"input_tokens":700,"output_tokens":1}}}`+"\n"), 0o644))
	recordEvent(t, w, store.Event{Time: time.Now(), Driver: "claude", Name: "Stop", Session: "s1", Journal: journal, Cwd: w.repo, Payload: []byte("{}")})

	run := yamlMap(t, w.must(t, "report", "show"))
	assert.Equal(t, w.repo, run["repo"])
	assert.Equal(t, 700, run["tokens"].(map[string]any)["input"])

	assert.Equal(t, "T-1", yamlMap(t, w.must(t, "report", "show", "--task", "T-1"))["task"])

	w.refused(t, "T-2", "report", "show", "--task", "T-2")
	w.refused(t, "ID is empty", "report", "show", "--task", "")
}

// recordEvent stores an event of a hook without the ingest that lgtm hook starts in the background.
func recordEvent(t *testing.T, w env, e store.Event) {
	t.Helper()
	db, err := store.Open(filepath.Join(w.data, "lgtm", "lgtm.db"))
	require.NoError(t, err)
	defer db.Close()
	e.Run, err = db.Run(w.repo)
	require.NoError(t, err)
	require.NoError(t, db.Event(e))
}
