package report_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/pipeline"
	"github.com/hakastein/lgtm/internal/repo"
	"github.com/hakastein/lgtm/internal/report"
	"github.com/hakastein/lgtm/internal/settings"
	"github.com/hakastein/lgtm/internal/store"
	"github.com/hakastein/lgtm/internal/usage"
)

var t0 = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

func at(minutes float64) string {
	return t0.Add(time.Duration(minutes * float64(time.Minute))).Format(time.RFC3339Nano)
}

type line map[string]any

func prompt(session string, minutes float64, text string) line {
	return line{"type": "user", "sessionId": session, "timestamp": at(minutes), "message": line{"role": "user", "content": text}}
}

func answer(session string, minutes float64, id, model string, input, output int) line {
	return line{"type": "assistant", "sessionId": session, "timestamp": at(minutes), "message": line{"id": id, "model": model,
		"usage": line{"input_tokens": input, "output_tokens": output, "cache_read_input_tokens": 100, "cache_creation_input_tokens": 10}}}
}

func spawned(session string, minutes float64, agent string) line {
	return line{"type": "user", "sessionId": session, "timestamp": at(minutes), "toolUseResult": line{"agentId": agent},
		"message": line{"role": "user", "content": []line{{"type": "tool_result"}}}}
}

func writeJournal(t *testing.T, path string, lines ...line) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(toJSON(l) + "\n")
	}
	require.NoError(t, os.WriteFile(path, []byte(b.String()), 0o644))
}

func toJSON(v any) string {
	switch v := v.(type) {
	case line:
		var parts []string
		for k, x := range v {
			parts = append(parts, fmt.Sprintf("%q:%s", k, toJSON(x)))
		}
		return "{" + strings.Join(parts, ",") + "}"
	case []line:
		var parts []string
		for _, x := range v {
			parts = append(parts, toJSON(x))
		}
		return "[" + strings.Join(parts, ",") + "]"
	case string:
		return fmt.Sprintf("%q", v)
	default:
		return fmt.Sprint(v)
	}
}

func TestTheReportAddsUpSessionsByTaskRoleAndOrchestrator(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, ".git"), 0o755))
	repo, err := repo.Main(dir)
	require.NoError(t, err)
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	t.Setenv("APPDATA", config)
	priceList := filepath.Join(t.TempDir(), "prices.json")
	require.NoError(t, os.WriteFile(priceList, []byte(`{"claude-opus-5-5": {"litellm_provider": "anthropic", "mode": "chat",
		"input_cost_per_token": 4e-06, "output_cost_per_token": 2e-05}}`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(repo, "lgtm.yaml"), []byte("models: [m]\nprices: "+priceList+"\n"), 0o644))
	db, err := store.Open(filepath.Join(t.TempDir(), "lgtm.db"))
	require.NoError(t, err)
	defer db.Close()
	run, err := db.StartRun(repo, store.Call{Time: t0, Command: "run start", Driver: "claude", Session: "orch"})
	require.NoError(t, err)

	s, err := settings.Load(t.TempDir(), repo)
	require.NoError(t, err)
	st := pipeline.NewState(nil)
	clock := t0
	st.Now = func() time.Time { return clock }
	st.Tasks["T-1"] = pipeline.Start(&s.Pipeline, st.Now())
	clock = t0.Add(10 * time.Minute)
	_, err = st.Advance("T-1", "DONE", &s.Pipeline, nil)
	require.NoError(t, err)
	task, err := st.Advance("T-1", "DONE", &s.Pipeline, nil)
	require.NoError(t, err)
	require.NoError(t, db.Change(run, store.Call{Time: t0, Command: "task advance", Task: "T-1", Driver: "claude", Session: "orch"}, func(tx *store.Tx) error {
		return tx.SaveTask("T-1", task)
	}))

	projects := t.TempDir()
	main := filepath.Join(projects, "orch.jsonl")
	writeJournal(t, main,
		prompt("orch", 0, "run the queue"),
		answer("orch", 2, "o1", "claude-opus-5-5", 1000, 50),
		spawned("orch", 3, "r1"),
		answer("orch", 5, "o2", "claude-opus-5-5", 1000, 50),
		prompt("orch", 20, "approved"),
		answer("orch", 21, "o3", "no-such-model", 10, 1),
	)
	role := filepath.Join(projects, "orch", "subagents", "agent-r1.jsonl")
	writeJournal(t, role,
		prompt("orch", 3, "Follow the brief at "+filepath.Join(repo, ".lgtm", "briefs", "T-1-reviewer-task-opus high-2.md")),
		answer("orch", 4, "r1a", "claude-opus-5-5", 500, 20),
		spawned("orch", 4, "x1"),
	)
	writeJournal(t, filepath.Join(projects, "orch", "subagents", "agent-x1.jsonl"),
		prompt("orch", 4, "look around"),
		answer("orch", 4.5, "x1a", "claude-opus-5-5", 300, 10),
	)

	recorded, err := usage.Hook(db.Cache, "claude", []byte(toJSON(line{"hook_event_name": "UserPromptSubmit", "session_id": "orch", "transcript_path": main, "cwd": repo})), t0)
	require.NoError(t, err)
	assert.NotNil(t, recorded)
	elsewhere := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(elsewhere, ".git"), 0o755))
	recorded, err = usage.Hook(db.Cache, "claude", []byte(toJSON(line{"hook_event_name": "Stop", "session_id": "x", "transcript_path": "/x.jsonl", "cwd": elsewhere})), t0)
	require.NoError(t, err)
	assert.Nil(t, recorded, "a session outside every run is not recorded")
	require.NoError(t, usage.Ingest(db.Cache, true))

	r, err := report.Build(db.Reader, repo, []string{"reviewer-task", "reviewer-tests"}, &s.Pipeline, t0.Add(time.Hour))
	require.NoError(t, err)

	require.Len(t, r.Sessions, 3)
	kinds := map[string]report.Session{}
	for _, s := range r.Sessions {
		kinds[filepath.Base(s.Journal)] = s
	}
	orch, reviewer, helper := kinds["orch.jsonl"], kinds["agent-r1.jsonl"], kinds["agent-x1.jsonl"]
	assert.Equal(t, report.Orchestrator, orch.Kind)
	assert.Equal(t, (5+1)*time.Minute.Milliseconds(), orch.ActiveMs, "turns: 0..5 and 20..21")
	assert.Equal(t, 15*time.Minute.Milliseconds(), orch.WaitMs, "from the last answer at 5 to the prompt at 20")
	assert.Equal(t, 1, orch.Unpriced)

	assert.Equal(t, report.Role, reviewer.Kind)
	assert.Equal(t, []any{"T-1", "reviewer-task", "opus high", 2}, []any{reviewer.Task, reviewer.Role, reviewer.Model, reviewer.Round})
	assert.Equal(t, []any{report.Role, "T-1", "reviewer-task"}, []any{helper.Kind, helper.Task, helper.Role},
		"a subagent without a brief belongs to the session that started it")

	var sum report.Totals
	sum.Requests = r.Orchestrator.Requests + r.Unbriefed.Requests
	sum.Tokens.Input = r.Orchestrator.Tokens.Input + r.Unbriefed.Tokens.Input
	for _, task := range r.Tasks {
		sum.Requests += task.Requests
		sum.Tokens.Input += task.Tokens.Input
	}
	assert.Equal(t, r.Totals.Requests, sum.Requests)
	assert.Equal(t, r.Totals.Tokens.Input, sum.Tokens.Input)
	assert.Equal(t, int64(2010+800), r.Totals.Tokens.Input)
	assert.Positive(t, r.Totals.Cost)

	require.Len(t, r.Tasks, 1)
	assert.Equal(t, "approval", r.Tasks[0].Step)
	assert.Equal(t, 50*time.Minute.Milliseconds(), r.Tasks[0].OwnerMs, "approval entered at 10, the report is at 60")
	require.Len(t, r.Drivers, 1)
	assert.Equal(t, 1, r.Drivers[0].Events)
}

func TestTheReportReadsTheTaskRoleModelAndRoundFromTheBriefOfBothForms(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, ".git"), 0o755))
	main, err := repo.Main(dir)
	require.NoError(t, err)
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	t.Setenv("APPDATA", config)
	priceList := filepath.Join(t.TempDir(), "prices.json")
	require.NoError(t, os.WriteFile(priceList, []byte(`{"m": {"litellm_provider": "anthropic", "mode": "chat"}}`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(main, "lgtm.yaml"), []byte("models: [m]\nprices: "+priceList+"\n"), 0o644))
	db, err := store.Open(filepath.Join(t.TempDir(), "lgtm.db"))
	require.NoError(t, err)
	defer db.Close()
	run, err := db.StartRun(main, store.Call{Time: t0, Command: "run start", Driver: "claude", Session: "orch"})
	require.NoError(t, err)
	s, err := settings.Load(t.TempDir(), main)
	require.NoError(t, err)
	task := pipeline.Start(&s.Pipeline, t0)
	require.NoError(t, db.Change(run, store.Call{Time: t0, Command: "task create", Task: "T-1", Driver: "claude", Session: "orch"}, func(tx *store.Tx) error {
		return tx.SaveTask("T-1", task)
	}))

	brief := func(parts ...string) string { return filepath.Join(append([]string{main, ".lgtm"}, parts...)...) }
	briefs := []struct{ agent, path string }{
		{"new", brief("tasks", "T-1", "briefs", "review", "2-reviewer-task-opus high.md")},
		{"old", brief("briefs", "T-1-reviewer-task-opus high-3.md")},
		{"removed", brief("tasks", "T-7", "briefs", "design", "1-architect.md")},
	}
	projects := t.TempDir()
	orch := []line{prompt("orch", 0, "run the queue")}
	for i, b := range briefs {
		orch = append(orch, spawned("orch", float64(i+1), b.agent))
		writeJournal(t, filepath.Join(projects, "orch", "subagents", "agent-"+b.agent+".jsonl"),
			prompt("orch", float64(i+1), "Follow the brief at "+b.path+". Reply with the first line only."),
			answer("orch", float64(i+1)+0.5, b.agent+"a", "m", 10, 1),
		)
	}
	main1 := filepath.Join(projects, "orch.jsonl")
	writeJournal(t, main1, orch...)
	_, err = usage.Hook(db.Cache, "claude", []byte(toJSON(line{"hook_event_name": "UserPromptSubmit", "session_id": "orch", "transcript_path": main1, "cwd": main})), t0)
	require.NoError(t, err)
	require.NoError(t, usage.Ingest(db.Cache, true))

	r, err := report.Build(db.Reader, main, []string{"reviewer-task", "reviewer", "architect"}, &s.Pipeline, t0.Add(time.Hour))
	require.NoError(t, err)

	got := map[string]report.Session{}
	for _, s := range r.Sessions {
		got[strings.TrimSuffix(strings.TrimPrefix(filepath.Base(s.Journal), "agent-"), ".jsonl")] = s
	}
	for agent, want := range map[string][]any{
		"new":     {report.Role, "T-1", "reviewer-task", "opus high", 2},
		"old":     {report.Role, "T-1", "reviewer-task", "opus high", 3},
		"removed": {report.Role, "T-7", "architect", "", 1},
	} {
		s := got[agent]
		assert.Equal(t, want, []any{s.Kind, s.Task, s.Role, s.Model, s.Round}, agent)
	}
	assert.Equal(t, "tasks/T-1/briefs/review/2-reviewer-task-opus high", filepath.ToSlash(got["new"].Brief))
	assert.Equal(t, "briefs/T-1-reviewer-task-opus high-3", filepath.ToSlash(got["old"].Brief))
	ids := []string{}
	for _, task := range r.Tasks {
		ids = append(ids, task.ID)
	}
	assert.Equal(t, []string{"T-1", "T-7"}, ids, "a session of a task that is not in the state keeps the task's ID")
}
