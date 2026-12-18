package report_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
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

func TestReportShowsWorkflowReasonOwnerMsSlotToRoleAttributionAndExcludesAgentCallsFromOrchestrator(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, ".git"), 0o755))
	main, err := repo.Main(dir)
	require.NoError(t, err)
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	t.Setenv("APPDATA", config)
	t.Setenv("HOME", config)
	priceList := filepath.Join(t.TempDir(), "prices.json")
	require.NoError(t, os.WriteFile(priceList, []byte(`{"claude-opus-5-5": {"litellm_provider": "anthropic", "mode": "chat",
		"input_cost_per_token": 4e-06, "output_cost_per_token": 2e-05}}`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(main, "lgtm.yaml"), []byte(
		"prices: "+strconv.Quote(priceList)+"\nmodels:\n  default: [m]\n"), 0o644))

	db, err := store.Open(filepath.Join(t.TempDir(), "lgtm.db"))
	require.NoError(t, err)
	defer db.Close()
	run, err := db.StartRun(main, store.Call{Time: t0, Command: "run start", Driver: "claude", Session: "orch", Actor: store.ActorOrchestrator})
	require.NoError(t, err)

	snap := &workflow.Snapshot{
		Name:       "feature",
		EntryFile:  "lgtm/workflows/feature.js",
		SDKVersion: workflow.SDKVersion,
		Digest:     "d1",
		Modules:    map[string]string{"feature.js": "exports.description='f';"},
		Graph: workflow.Graph{
			StartState: "review",
			Order:      []string{"review", "approval", "done"},
			States: map[string]workflow.StateSpec{
				"review": {
					Name: "review", Kind: workflow.KindAgent,
					Assignments: []workflow.AssignmentSpec{
						{Slot: "task-check", Role: "reviewer", Outcomes: []workflow.OutcomeSpec{{Name: "PASS", Meaning: "ok"}}},
					},
				},
				"approval": {
					Name: "approval", Kind: workflow.KindOwner,
					Outcomes: []workflow.OutcomeSpec{{Name: "APPROVED", Meaning: "ok"}},
				},
				"done": {Name: "done", Kind: workflow.KindExit},
			},
			Transitions: map[string][]workflow.TransitionSpec{
				"review":   {{From: "review", Idx: 0, To: "approval", Outcome: "PASS"}},
				"approval": {{From: "approval", Idx: 0, To: "done", Outcome: "APPROVED"}},
			},
		},
	}

	parent := 0
	briefTaskCheck := filepath.Join(main, ".lgtm", "tasks", "T-1", "briefs", "review", "1.2-task-check-opus high.md")
	briefHelper := filepath.Join(main, ".lgtm", "tasks", "T-1", "briefs", "review", "1-helper-writer.md")
	task := &pipeline.Task{
		Workflow:       "feature",
		WorkflowFile:   "lgtm/workflows/feature.js",
		WorkflowDigest: "d1",
		StartState:     "review",
		Reason:         "add new workflow engine",
		SDKVersion:     workflow.SDKVersion,
		Step:           "approval",
		Round:          1,
		Visits: []pipeline.Visit{
			{
				Step: "review", Round: 1, Entered: t0, Left: t0.Add(10 * time.Minute), Outcome: "PASS",
				Briefs: []pipeline.VisitBrief{
					{Seq: 0, Kind: "assignment", Slot: "task-check", Role: "reviewer"},
					{Seq: 1, Kind: "helper", ParentSeq: &parent, Slot: "helper-writer", Role: "writer"},
				},
				Reports: []pipeline.LaunchReport{
					{Seq: 1, Slot: "task-check", Attempt: 2, Role: "reviewer", Model: "opus high", BriefPath: briefTaskCheck, AnswerPath: "/a/1.2.md", Outcome: "PASS", ReportedAt: t0.Add(5 * time.Minute)},
				},
			},
			{Step: "approval", Round: 1, Entered: t0.Add(10 * time.Minute)},
		},
	}
	require.NoError(t, db.Change(run, store.Call{Time: t0, Command: "task create", Task: "T-1", Driver: "claude", Session: "orch", Actor: store.ActorOrchestrator}, func(tx *store.Tx) error {
		return tx.CreateTask("T-1", task, snap, nil)
	}))

	// Record a legacy sdk_version == 0 task too to ensure report.Build tolerates it without crashing.
	require.NoError(t, db.Change(run, store.Call{Time: t0, Command: "legacy", Task: "LEGACY-1", Driver: "claude", Session: "orch", Actor: store.ActorOrchestrator}, func(tx *store.Tx) error {
		return tx.SaveTask("LEGACY-1", &pipeline.Task{
			SDKVersion: 0, Step: "old-step", Round: 1,
			Visits: []pipeline.Visit{{Step: "old-step", Round: 1, Entered: t0}},
		})
	}))

	// Role session runs task report (ActorAgent): must NOT be classified as orchestrator even without brief!
	require.NoError(t, db.Change(run, store.Call{Time: t0.Add(4 * time.Minute), Command: "task report", Task: "T-1", Driver: "claude", Session: "agent-direct", Actor: store.ActorAgent}, func(*store.Tx) error {
		return nil
	}))

	projects := t.TempDir()
	orchJournal := filepath.Join(projects, "orch.jsonl")
	writeJournal(t, orchJournal,
		prompt("orch", 0, "run the queue"),
		answer("orch", 2, "o1", "claude-opus-5-5", 1000, 50),
		spawned("orch", 3, "r1"),
		spawned("orch", 4, "h1"),
		answer("orch", 5, "o2", "claude-opus-5-5", 1000, 50),
	)
	writeJournal(t, filepath.Join(projects, "orch", "subagents", "agent-r1.jsonl"),
		prompt("orch", 3, "Follow the brief at "+briefTaskCheck),
		answer("orch", 4, "r1a", "claude-opus-5-5", 500, 20),
	)
	writeJournal(t, filepath.Join(projects, "orch", "subagents", "agent-h1.jsonl"),
		prompt("orch", 4, "Follow the brief at "+briefHelper),
		answer("orch", 4.5, "h1a", "claude-opus-5-5", 300, 10),
	)
	agentDirect := filepath.Join(projects, "agent-direct.jsonl")
	writeJournal(t, agentDirect,
		prompt("agent-direct", 3.5, "standalone role session without brief"),
		answer("agent-direct", 4, "ad1", "claude-opus-5-5", 200, 5),
	)

	for _, ev := range []line{
		{"hook_event_name": "UserPromptSubmit", "session_id": "orch", "transcript_path": orchJournal, "cwd": main},
		{"hook_event_name": "UserPromptSubmit", "session_id": "agent-direct", "transcript_path": agentDirect, "cwd": main},
	} {
		rec, err := usage.Hook(db.Cache, "claude", []byte(toJSON(ev)), t0)
		require.NoError(t, err)
		require.NotNil(t, rec)
	}
	require.NoError(t, usage.Ingest(db.Cache, true))

	r, err := report.Build(db.Reader, main, t0.Add(time.Hour))
	require.NoError(t, err)

	byFile := map[string]report.Session{}
	for _, s := range r.Sessions {
		byFile[filepath.Base(s.Journal)] = s
	}
	assert.Equal(t, report.Orchestrator, byFile["orch.jsonl"].Kind)
	assert.Equal(t, report.Role, byFile["agent-r1.jsonl"].Kind)
	assert.Equal(t, "T-1", byFile["agent-r1.jsonl"].Task, "exact brief match attributes session to T-1")
	assert.Equal(t, "reviewer", byFile["agent-r1.jsonl"].Role, "slot task-check maps back to role reviewer")
	assert.Equal(t, "opus high", byFile["agent-r1.jsonl"].Model)
	assert.Equal(t, 1, byFile["agent-r1.jsonl"].Round)

	assert.Equal(t, report.Role, byFile["agent-h1.jsonl"].Kind)
	assert.Equal(t, "T-1", byFile["agent-h1.jsonl"].Task)
	assert.Equal(t, "writer", byFile["agent-h1.jsonl"].Role, "helper slot helper-writer maps back to role writer")

	assert.Equal(t, report.Unbriefed, byFile["agent-direct.jsonl"].Kind,
		"session that only called task report with ActorAgent is not misclassified as orchestrator")

	byTask := map[string]report.Task{}
	for _, tk := range r.Tasks {
		byTask[tk.ID] = tk
	}
	require.Contains(t, byTask, "T-1")
	require.Contains(t, byTask, "LEGACY-1")
	assert.Equal(t, "feature", byTask["T-1"].Workflow)
	assert.Equal(t, "add new workflow engine", byTask["T-1"].Reason)
	assert.Equal(t, 50*time.Minute.Milliseconds(), byTask["T-1"].OwnerMs, "OwnerMs derived from stored task_states KindOwner")
	assert.Equal(t, 2, byTask["T-1"].Sessions)
	assert.Equal(t, 2, byTask["T-1"].Requests)
	assert.Equal(t, int64(800), byTask["T-1"].Tokens.Input)
	assert.Equal(t, int64(30), byTask["T-1"].Tokens.Output)
	assert.Equal(t, int64(200), byTask["T-1"].Tokens.CacheRead)
	assert.Equal(t, int64(20), byTask["T-1"].Tokens.CacheWrite)
	assert.InDelta(t, (800+200+20)*4e-6+30*2e-5, byTask["T-1"].Cost, 1e-9)

	byRole := map[string]int{}
	for _, g := range r.Roles {
		byRole[g.Name] = g.Requests
	}
	assert.Equal(t, 1, byRole["reviewer"])
	assert.Equal(t, 1, byRole["writer"])
	assert.NotContains(t, byRole, "task-check")
	assert.NotContains(t, byRole, "helper-writer")
}

func TestReportAttributesMultiModelParentHelpersWithoutInventedParentModelAndParsesLegacyBrief(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, ".git"), 0o755))
	main, err := repo.Main(dir)
	require.NoError(t, err)
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	t.Setenv("APPDATA", config)
	t.Setenv("HOME", config)
	priceList := filepath.Join(t.TempDir(), "prices.json")
	require.NoError(t, os.WriteFile(priceList, []byte(`{"claude-opus-5-5": {"litellm_provider": "anthropic", "mode": "chat",
		"input_cost_per_token": 4e-06, "output_cost_per_token": 2e-05}}`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(main, "lgtm.yaml"), []byte(
		"prices: "+strconv.Quote(priceList)+"\nmodels:\n  default: [m]\n"), 0o644))

	db, err := store.Open(filepath.Join(t.TempDir(), "lgtm.db"))
	require.NoError(t, err)
	defer db.Close()
	run, err := db.StartRun(main, store.Call{Time: t0, Command: "run start", Driver: "claude", Session: "orch", Actor: store.ActorOrchestrator})
	require.NoError(t, err)

	snap := &workflow.Snapshot{
		Name:       "feature",
		EntryFile:  "lgtm/workflows/feature.js",
		SDKVersion: workflow.SDKVersion,
		Digest:     "d2",
		Modules:    map[string]string{"feature.js": "exports.description='f';"},
		Graph: workflow.Graph{
			StartState: "work",
			Order:      []string{"work", "tests", "done"},
			States: map[string]workflow.StateSpec{
				"work": {
					Name: "work", Kind: workflow.KindAgent,
					Assignments: []workflow.AssignmentSpec{
						{Slot: "developer", Role: "developer", Outcomes: []workflow.OutcomeSpec{{Name: "DONE", Meaning: "ok"}}},
					},
				},
				"tests": {
					Name: "tests", Kind: workflow.KindAgent,
					Assignments: []workflow.AssignmentSpec{
						{Slot: "test-writer", Role: "test-writer", Outcomes: []workflow.OutcomeSpec{{Name: "DONE", Meaning: "ok"}}},
					},
				},
				"done": {Name: "done", Kind: workflow.KindExit},
			},
			Transitions: map[string][]workflow.TransitionSpec{
				"work":  {{From: "work", Idx: 0, To: "tests", Outcome: "DONE"}},
				"tests": {{From: "tests", Idx: 0, To: "done", Outcome: "DONE"}},
			},
		},
	}

	parent := 0
	briefDevA := filepath.Join(main, ".lgtm", "tasks", "T-1", "briefs", "work", "1-developer-A.md")
	briefDevB := filepath.Join(main, ".lgtm", "tasks", "T-1", "briefs", "work", "1-developer-B.md")
	briefHelper1 := filepath.Join(main, ".lgtm", "tasks", "T-1", "briefs", "work", "1-writer-1.md")
	briefHelper2 := filepath.Join(main, ".lgtm", "tasks", "T-1", "briefs", "work", "1-writer-2.md")
	briefHelperMulti := filepath.Join(main, ".lgtm", "tasks", "T-1", "briefs", "work", "1-writer-1-W.md")
	briefLegacy := filepath.Join(main, ".lgtm", "briefs", "T-1-test-writer-opus high-2.md")

	task := &pipeline.Task{
		Workflow:       "feature",
		WorkflowFile:   "lgtm/workflows/feature.js",
		WorkflowDigest: "d2",
		StartState:     "work",
		Reason:         "helpers and legacy briefs",
		SDKVersion:     workflow.SDKVersion,
		Step:           "tests",
		Round:          2,
		Visits: []pipeline.Visit{
			{
				Step: "work", Round: 1, Entered: t0, Left: t0.Add(10 * time.Minute), Outcome: "DONE",
				Briefs: []pipeline.VisitBrief{
					{Seq: 0, Kind: "assignment", Slot: "developer", Role: "developer"},
					{Seq: 1, Kind: "helper", ParentSeq: &parent, Slot: "writer", Role: "writer"},
				},
				Reports: []pipeline.LaunchReport{
					{Seq: 1, Slot: "developer", Attempt: 1, Role: "developer", Model: "A", BriefPath: briefDevA, AnswerPath: "/a/1-dev-A.md", Outcome: "DONE", ReportedAt: t0.Add(5 * time.Minute)},
					{Seq: 2, Slot: "developer", Attempt: 1, Role: "developer", Model: "B", BriefPath: briefDevB, AnswerPath: "/a/1-dev-B.md", Outcome: "DONE", ReportedAt: t0.Add(6 * time.Minute)},
				},
			},
			{
				Step: "tests", Round: 2, Entered: t0.Add(10 * time.Minute),
				Briefs: []pipeline.VisitBrief{
					{Seq: 0, Kind: "assignment", Slot: "test-writer", Role: "test-writer"},
				},
			},
		},
	}
	require.NoError(t, db.Change(run, store.Call{Time: t0, Command: "task create", Task: "T-1", Driver: "claude", Session: "orch", Actor: store.ActorOrchestrator}, func(tx *store.Tx) error {
		return tx.CreateTask("T-1", task, snap, nil)
	}))

	projects := t.TempDir()
	orchJournal := filepath.Join(projects, "orch.jsonl")
	writeJournal(t, orchJournal,
		prompt("orch", 0, "run the queue"),
		answer("orch", 1, "o1", "claude-opus-5-5", 100, 10),
		spawned("orch", 2, "h1"),
		spawned("orch", 3, "h2"),
		spawned("orch", 4, "h3"),
		spawned("orch", 5, "leg"),
	)
	writeJournal(t, filepath.Join(projects, "orch", "subagents", "agent-h1.jsonl"),
		prompt("orch", 2, "Follow the brief at "+briefHelper1),
		answer("orch", 2.5, "h1a", "claude-opus-5-5", 200, 10),
	)
	writeJournal(t, filepath.Join(projects, "orch", "subagents", "agent-h2.jsonl"),
		prompt("orch", 3, "Follow the brief at "+briefHelper2),
		answer("orch", 3.5, "h2a", "claude-opus-5-5", 250, 15),
	)
	writeJournal(t, filepath.Join(projects, "orch", "subagents", "agent-h3.jsonl"),
		prompt("orch", 4, "Follow the brief at "+briefHelperMulti),
		answer("orch", 4.5, "h3a", "claude-opus-5-5", 150, 5),
	)
	writeJournal(t, filepath.Join(projects, "orch", "subagents", "agent-leg.jsonl"),
		prompt("orch", 5, "Follow the brief at "+briefLegacy),
		answer("orch", 5.5, "lega", "claude-opus-5-5", 400, 20),
	)

	rec, err := usage.Hook(db.Cache, "claude", []byte(toJSON(line{
		"hook_event_name": "UserPromptSubmit", "session_id": "orch", "transcript_path": orchJournal, "cwd": main,
	})), t0)
	require.NoError(t, err)
	require.NotNil(t, rec)
	require.NoError(t, usage.Ingest(db.Cache, true))

	r, err := report.Build(db.Reader, main, t0.Add(time.Hour))
	require.NoError(t, err)

	byFile := map[string]report.Session{}
	for _, s := range r.Sessions {
		byFile[filepath.Base(s.Journal)] = s
	}

	for _, name := range []string{"agent-h1.jsonl", "agent-h2.jsonl"} {
		s := byFile[name]
		assert.Equal(t, report.Role, s.Kind, name)
		assert.Equal(t, "T-1", s.Task, name)
		assert.Equal(t, "writer", s.Role, name)
		assert.Empty(t, s.Model, "%s must not invent parent model A/B or slot suffix as model", name)
		assert.Equal(t, 1, s.Round, name)
	}
	assert.Equal(t, "writer", byFile["agent-h3.jsonl"].Role)
	assert.Equal(t, "W", byFile["agent-h3.jsonl"].Model, "multi-model helper keeps only helper's real model, never A-W")

	leg := byFile["agent-leg.jsonl"]
	assert.Equal(t, report.Role, leg.Kind)
	assert.Equal(t, "T-1", leg.Task)
	assert.Equal(t, "test-writer", leg.Role)
	assert.Equal(t, "opus high", leg.Model)
	assert.Equal(t, 2, leg.Round)

	byRole := map[string]report.Group{}
	for _, g := range r.Roles {
		byRole[g.Name] = g
	}
	require.Contains(t, byRole, "writer")
	assert.Equal(t, 3, byRole["writer"].Requests)
	assert.NotContains(t, byRole, "writer-1")
	assert.NotContains(t, byRole, "writer-2")
	require.Contains(t, byRole, "test-writer")
	assert.Equal(t, 1, byRole["test-writer"].Requests)
	assert.Equal(t, int64(400), byRole["test-writer"].Tokens.Input)
	assert.Equal(t, int64(20), byRole["test-writer"].Tokens.Output)
}
