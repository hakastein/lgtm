package report_test

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/pipeline"
	"github.com/hakastein/lgtm/internal/repo"
	"github.com/hakastein/lgtm/internal/report"
	"github.com/hakastein/lgtm/internal/store"
	"github.com/hakastein/lgtm/internal/usage"
	"github.com/hakastein/lgtm/internal/workflow"
)

func TestReportGivesEachDriverTheTotalsOfItsOwnSessions(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, ".git"), 0o755))
	main, err := repo.Main(dir)
	require.NoError(t, err)
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	t.Setenv("APPDATA", config)
	t.Setenv("HOME", config)
	t.Setenv("USERPROFILE", config)
	priceList := filepath.Join(t.TempDir(), "prices.json")
	require.NoError(t, os.WriteFile(priceList, []byte(`{
		"claude-opus-5-5": {"litellm_provider": "anthropic", "mode": "chat", "input_cost_per_token": 4e-06, "output_cost_per_token": 2e-05},
		"gpt-5": {"litellm_provider": "openai", "mode": "chat", "input_cost_per_token": 1e-06, "output_cost_per_token": 1e-05}}`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(main, "lgtm.yaml"), []byte(
		"prices: "+strconv.Quote(priceList)+"\nmodels:\n  default: [m]\n"), 0o644))

	db, err := store.Open(filepath.Join(t.TempDir(), "lgtm.db"))
	require.NoError(t, err)
	defer db.Close()
	run, err := db.StartRun(main, store.Call{Time: t0, Command: "run start", Driver: "claude", Session: "orch", Actor: store.ActorOrchestrator})
	require.NoError(t, err)

	briefPath := filepath.Join(main, ".lgtm", "tasks", "T-1", "briefs", "review", "1-reviewer.md")
	snap := &workflow.Snapshot{
		Name: "feature", EntryFile: ".lgtm/workflows/feature.js", SDKVersion: workflow.SDKVersion, Digest: "d3",
		Modules: map[string]string{"feature.js": "exports.description='f';"},
		Graph: workflow.Graph{
			StartStep: "review",
			Order:     []string{"review", "done"},
			Steps: map[string]workflow.StepSpec{
				"review": {Name: "review", Kind: workflow.KindAgent, Slots: []workflow.SlotSpec{
					{Slot: "reviewer", Role: "reviewer", Outcomes: []workflow.OutcomeSpec{{Name: "PASS", Meaning: "ok"}}},
				}},
				"done": {Name: "done", Kind: workflow.KindExit},
			},
			Transitions: map[string][]workflow.TransitionSpec{
				"review": {{From: "review", Idx: 0, To: "done", Outcome: "PASS"}},
			},
		},
	}
	task := &pipeline.Task{
		Workflow: "feature", WorkflowFile: ".lgtm/workflows/feature.js", WorkflowDigest: "d3", StartStep: "review",
		Reason: "driver totals", SDKVersion: workflow.SDKVersion, Step: "review", Round: 1,
		Visits: []pipeline.Visit{{
			Step: "review", Round: 1, Entered: t0,
			Briefs:  []pipeline.VisitBrief{{Seq: 0, Kind: "slot", Slot: "reviewer", Role: "reviewer"}},
			Reports: []pipeline.LaunchReport{{Seq: 1, Slot: "reviewer", Attempt: 1, Role: "reviewer", Model: "gpt-5", BriefPath: briefPath}},
		}},
	}
	require.NoError(t, db.Change(run, store.Call{Time: t0, Command: "task create", Task: "T-1", Driver: "claude", Session: "orch", Actor: store.ActorOrchestrator}, func(tx *store.Tx) error {
		return tx.CreateTask("T-1", task, snap, nil)
	}))

	projects := t.TempDir()
	orchJournal := filepath.Join(projects, "orch.jsonl")
	writeJournal(t, orchJournal,
		prompt("orch", 0, "run the queue"),
		answer("orch", 2, "o1", "claude-opus-5-5", 1000, 50),
		answer("orch", 5, "o2", "claude-opus-5-5", 1000, 50),
	)
	// The role ran in codex, in two sessions: its journal is the codex rollout, and the orchestrator's harness never saw its requests.
	codexDir := filepath.Join(projects, "sessions", "2026", "12", "01")
	require.NoError(t, os.MkdirAll(codexDir, 0o755))
	rollout := func(id string, usage ...[2]int) string {
		events := []line{
			{"timestamp": "2026-12-01T10:03:00Z", "type": "session_meta", "payload": line{"id": id, "session_id": id}},
			{"timestamp": "2026-12-01T10:03:01Z", "type": "turn_context", "payload": line{"model": "gpt-5"}},
			{"timestamp": "2026-12-01T10:03:02Z", "type": "event_msg", "payload": line{"type": "item_completed", "item": line{
				"type": "UserMessage", "content": []line{{"type": "text", "text": "Follow the brief at " + briefPath}}}}},
		}
		for i, u := range usage {
			events = append(events, line{"timestamp": "2026-12-01T10:03:03Z", "type": "token_usage_record", "payload": line{
				"thread_id": id, "response_id": id + "-" + strconv.Itoa(i),
				"usage": line{"input_tokens": u[0], "output_tokens": u[1]}}})
		}
		path := filepath.Join(codexDir, "rollout-2026-12-01T10-03-00-"+id+".jsonl")
		writeJournal(t, path, events...)
		return path
	}
	codexJournal := rollout("cx1", [2]int{700, 40}, [2]int{300, 20})
	codexJournal2 := rollout("cx2", [2]int{500, 30}, [2]int{100, 10})

	for _, ev := range []struct {
		driver string
		event  line
	}{
		{"claude", line{"hook_event_name": "UserPromptSubmit", "session_id": "orch", "transcript_path": orchJournal, "cwd": main}},
		{"codex", line{"hook_event_name": "UserPromptSubmit", "session_id": "cx1", "transcript_path": codexJournal, "cwd": main}},
		{"codex", line{"hook_event_name": "UserPromptSubmit", "session_id": "cx2", "transcript_path": codexJournal2, "cwd": main}},
	} {
		rec, err := usage.Hook(db.Cache, ev.driver, []byte(toJSON(ev.event)), t0)
		require.NoError(t, err)
		require.NotNil(t, rec)
	}
	require.NoError(t, usage.Ingest(db.Cache, true))

	r, err := report.Build(db.Reader, main, t0.Add(time.Hour))
	require.NoError(t, err)

	want := map[string]report.Totals{}
	for _, s := range r.Sessions {
		if s.Driver == "codex" {
			assert.Equal(t, "reviewer", s.Role, "%s: a codex session belongs to the role whose brief it follows", s.ID)
			assert.Equal(t, "T-1", s.Task, s.ID)
		}
		sum := want[s.Driver]
		sum.Requests += s.Requests
		sum.Cost += s.Cost
		sum.Tokens.Input += s.Tokens.Input
		sum.Tokens.Output += s.Tokens.Output
		want[s.Driver] = sum
	}
	require.Contains(t, want, "claude")
	require.Contains(t, want, "codex")
	assert.Equal(t, 4, want["codex"].Requests, "the requests of both codex journals belong to the codex driver")
	assert.Greater(t, want["codex"].Cost, 0.0)

	got := map[string]report.Driver{}
	for _, d := range r.Drivers {
		got[d.Name] = d
	}
	require.Contains(t, got, "claude")
	require.Contains(t, got, "codex")
	for name, sum := range want {
		assert.Equal(t, sum.Requests, got[name].Totals.Requests, name)
		assert.Equal(t, sum.Tokens.Input, got[name].Totals.Tokens.Input, name)
		assert.Equal(t, sum.Tokens.Output, got[name].Totals.Tokens.Output, name)
		assert.InDelta(t, sum.Cost, got[name].Totals.Cost, 1e-9, name)
	}
	codex := got["codex"]
	assert.Equal(t, 2, codex.Sessions, "a driver counts every session it recorded")
	assert.Equal(t, 4, codex.Totals.Requests, "two sessions of two requests: the sum, not the last session")
	assert.EqualValues(t, 700+300+500+100, codex.Totals.Tokens.Input)
	assert.EqualValues(t, 40+20+30+10, codex.Totals.Tokens.Output)
	assert.InDelta(t, (700+300+500+100)*1e-6+(40+20+30+10)*1e-5, codex.Totals.Cost, 1e-9,
		"the cost of a role that ran in codex lands on the codex driver")
	assert.InDelta(t, r.Totals.Cost, got["claude"].Totals.Cost+got["codex"].Totals.Cost, 1e-9,
		"the drivers' costs add up to the report's total")
}
