package usage_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/repo"
	"github.com/hakastein/lgtm/internal/store"
	"github.com/hakastein/lgtm/internal/usage"
)

const model = "claude-opus-5-5"

const minimalWorkflow = `models: [m]
worktree: .wt/{id}
roles:
  worker: {assignment: work}
pipeline:
  initial: work
  states:
    work: {meta: {roles: [worker]}, on: {DONE: done}}
    done: {type: final}
`

func priceList(t *testing.T, input, output string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "prices.json")
	doc := `{"` + model + `": {"litellm_provider": "anthropic", "mode": "chat", "input_cost_per_token": ` + input + `, "output_cost_per_token": ` + output + `}}`
	require.NoError(t, os.WriteFile(path, []byte(doc), 0o644))
	return path
}

// pricesValue is the stored settings value that names a price list, escaped as JSON on every OS.
func pricesValue(t *testing.T, list string) string {
	t.Helper()
	values, err := json.Marshal(map[string]string{"prices": list})
	require.NoError(t, err)
	return string(values)
}

// ingested prices its one answer by the model in `model`.
func ingested(t *testing.T, files, values string) (store.Session, []store.Request) {
	t.Helper()
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	t.Setenv("APPDATA", config)
	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, ".git"), 0o755))
	main, err := repo.Main(dir)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(main, "lgtm.yaml"), []byte(files), 0o644))
	db, err := store.Open(filepath.Join(t.TempDir(), "lgtm.db"))
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	call := store.Call{Time: now, Command: "run start", Driver: "claude", Session: "orch"}
	run, err := db.StartRun(main, call)
	require.NoError(t, err)
	if values != "" {
		call.Command = "config set"
		require.NoError(t, db.Change(run, call, func(tx *store.Tx) error { return tx.SetValues("", []byte(values)) }))
	}
	journal := filepath.Join(t.TempDir(), "orch.jsonl")
	answer := `{"type": "assistant", "sessionId": "orch", "timestamp": "` + now.Format(time.RFC3339Nano) + `", "message": {"id": "a1", "model": "` + model +
		`", "usage": {"input_tokens": 1000, "output_tokens": 50}}}`
	require.NoError(t, os.WriteFile(journal, []byte(answer+"\n"), 0o644))
	hook, err := json.Marshal(map[string]string{"hook_event_name": "Stop", "session_id": "orch", "transcript_path": journal, "cwd": main})
	require.NoError(t, err)
	recorded, err := usage.Hook(db.Cache, "claude", hook, now)
	require.NoError(t, err)
	require.NotNil(t, recorded)

	require.NoError(t, usage.Ingest(db.Cache, true))

	sessions, err := db.Sessions(run)
	require.NoError(t, err)
	require.Len(t, sessions, 1)
	requests, err := db.Requests(run)
	require.NoError(t, err)
	return sessions[0], requests[journal]
}

func TestIngestPricesAJournalFromThePriceListOfTheRunValuesWhenTheFilesNameNone(t *testing.T) {
	list := priceList(t, "4e-06", "2e-05")

	session, requests := ingested(t, minimalWorkflow+"prices: \"\"\n", pricesValue(t, list))

	assert.Empty(t, session.Error, "the settings of the run load with its stored values")
	require.Len(t, requests, 1)
	require.NotNil(t, requests[0].Cost)
	assert.InDelta(t, 1000*4e-06+50*2e-05, *requests[0].Cost, 1e-9)
}

func TestIngestPricesAJournalFromThePriceListOfTheRunValuesOverTheFiles(t *testing.T) {
	files := priceList(t, "1e-06", "1e-06")
	run := priceList(t, "4e-06", "2e-05")

	session, requests := ingested(t, minimalWorkflow+"prices: "+strconv.Quote(files)+"\n", pricesValue(t, run))

	assert.Empty(t, session.Error)
	require.Len(t, requests, 1)
	require.NotNil(t, requests[0].Cost)
	assert.InDelta(t, 1000*4e-06+50*2e-05, *requests[0].Cost, 1e-9, "the run's price list wins over the files'")
}
