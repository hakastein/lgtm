package store_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hakastein/smith/agent"
	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/pipeline"
	"github.com/hakastein/lgtm/internal/store"
	"github.com/hakastein/lgtm/internal/workflow"
)

func open(t *testing.T) *store.DB {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "lgtm.db"))
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	return db
}

func callAt(command, task string) store.Call {
	return store.Call{Time: time.Now(), Command: command, Task: task, Driver: "claude", Session: "s1", Actor: store.ActorOrchestrator}
}

func startRun(t *testing.T, db *store.DB) int64 {
	t.Helper()
	run, err := db.StartRun("/repo", callAt("run start", ""))
	require.NoError(t, err)
	return run
}

func change(t *testing.T, db *store.DB, run int64, do func(tx *store.Tx) error) {
	t.Helper()
	require.NoError(t, db.Change(run, callAt("test", ""), do))
}

func sampleSnapshot() *workflow.Snapshot {
	return &workflow.Snapshot{
		Name:        "feature",
		EntryFile:   "lgtm/workflows/feature.js",
		Description: "sample feature workflow",
		SDKVersion:  workflow.SDKVersion,
		Digest:      "abc12345",
		Modules: map[string]string{
			"feature.js": `
const { Workflow, Step, Gate, Role } = require("lgtm");
const dev = new Role("developer");
exports.description = "sample feature workflow";
exports.workflow = () => {
  const wf = new Workflow("feature");
  wf.setWorktree(".wt/{id}");
  wf.addStep("write", new Step(dev.slot().as("dev").addOutcome("DONE", "ready")));
  wf.addStep("gate", new Gate("approve").addOutcome("PASS", "ship").addOutcome("FIX", "rework"));
  wf.addExit("done");
  wf.setStartStep("write");
  wf.addTransition("write", "gate", "DONE");
  wf.addTransition("gate", "done", "PASS");
  wf.addTransition("gate", "write", "FIX");
  return wf;
};`,
			"roles.js": "exports.dev = {};",
		},
		Graph: workflow.Graph{
			StartStep:   "write",
			Order:       []string{"build", "write", "review", "build/passed", "gate", "done"},
			HasWorktree: true,
			Steps: map[string]workflow.StepSpec{
				"build": {
					Name: "build", Kind: workflow.KindWorkflow, StartStep: "write",
				},
				"write": {
					Name: "write", Parent: "build", Kind: workflow.KindAgent,
					Slots: []workflow.SlotSpec{
						{
							Slot: "dev", Role: "developer",
							Outcomes: []workflow.OutcomeSpec{{Name: "DONE", Meaning: "ready"}},
						},
					},
				},
				"review": {
					Name: "review", Parent: "build", Kind: workflow.KindAgent,
					Slots: []workflow.SlotSpec{
						{
							Slot: "rev", Role: "reviewer",
							Outcomes: []workflow.OutcomeSpec{{Name: "PASS", Meaning: "ok"}, {Name: "FAIL", Meaning: "fix"}},
						},
					},
				},
				"build/passed": {Name: "build/passed", Parent: "build", Kind: workflow.KindExit},
				"gate": {
					Name: "gate", Kind: workflow.KindGate,
					Outcomes: []workflow.OutcomeSpec{{Name: "PASS", Meaning: "ship"}, {Name: "FIX", Meaning: "rework"}},
				},
				"done": {Name: "done", Kind: workflow.KindExit},
			},
			Transitions: map[string][]workflow.TransitionSpec{
				"write": {{From: "write", Idx: 0, To: "review", Outcome: "DONE"}},
				"review": {
					{From: "review", Idx: 0, To: "write", Label: "any(FAIL)", LimitMax: 2, HasPredicate: true},
					{From: "review", Idx: 1, To: "build/passed", Outcome: "PASS", HasPredicate: false},
				},
				"build": {{From: "build", Idx: 0, To: "gate", Outcome: "passed"}},
				"gate": {
					{From: "gate", Idx: 0, To: "done", Outcome: "PASS"},
					{From: "gate", Idx: 1, To: "build", Outcome: "FIX"},
				},
			},
		},
	}
}

func firstStep(now time.Time) *pipeline.Task {
	parent := 0
	return &pipeline.Task{
		Workflow:       "feature",
		WorkflowFile:   "lgtm/workflows/feature.js",
		WorkflowDigest: "abc12345",
		StartStep:      "write",
		Reason:         "implement #59",
		SDKVersion:     workflow.SDKVersion,
		Step:           "write",
		Round:          1,
		Visits: []pipeline.Visit{
			{
				Step: "write", Round: 1, Entered: now, Worktree: "/repo/.wt/T-1",
				Briefs: []pipeline.VisitBrief{
					{
						Seq: 0, Kind: "slot", Slot: "dev", Role: "developer", Soul: "SOUL.md",
						ResumeRole: "developer", ResumeInWorkflow: true,
						Items: []pipeline.BriefItem{{Kind: "file", Value: "developer.md"}, {Kind: "text", Value: "build it"}},
					},
					{
						Seq: 1, Kind: "helper", ParentSeq: &parent, Slot: "writer", Role: "writer",
						Items: []pipeline.BriefItem{{Kind: "file", Value: "writer.md"}},
					},
				},
			},
		},
	}
}

func createTask(t *testing.T, db *store.DB, run int64, id string, values []byte) {
	t.Helper()
	change(t, db, run, func(tx *store.Tx) error { return tx.CreateTask(id, firstStep(time.Now()), sampleSnapshot(), values) })
}

func setValues(t *testing.T, db *store.DB, run int64, task string, doc []byte) {
	t.Helper()
	change(t, db, run, func(tx *store.Tx) error { return tx.SetValues(task, doc) })
}

func raw(t *testing.T, db *store.DB) *sql.DB {
	t.Helper()
	conn, err := sql.Open("sqlite", "file:"+db.Path+"?_pragma=busy_timeout(10000)")
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })
	return conn
}

func dump(t *testing.T, conn *sql.DB) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	for _, table := range []string{"runs", "tasks", "visits", "settings_values", "calls"} {
		rows, err := conn.Query("SELECT * FROM " + table + " ORDER BY rowid")
		require.NoError(t, err)
		cols, err := rows.Columns()
		require.NoError(t, err)
		for rows.Next() {
			cells := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range cells {
				ptrs[i] = &cells[i]
			}
			require.NoError(t, rows.Scan(ptrs...))
			out[table] = append(out[table], fmt.Sprint(cells...))
		}
		require.NoError(t, rows.Err())
		rows.Close()
	}
	return out
}

func TestWorkflowTaskSnapshotBriefsEdgesAndReportsSurviveReloadAndUpsert(t *testing.T) {
	db := open(t)
	run := startRun(t, db)
	now := time.Now().UTC().Truncate(time.Millisecond)
	snap := sampleSnapshot()
	task := firstStep(now)

	require.NoError(t, db.Change(run, callAt("task create", "T-1"), func(tx *store.Tx) error {
		return tx.CreateTask("T-1", task, snap, []byte(`{"models": {"default": ["m"]}}`))
	}))

	// Record two parallel multi-model reports on round 1 (same visit_seq, slot, attempt=1, distinct seq).
	task.Visits[0].Reports = []pipeline.LaunchReport{
		{Seq: 1, Slot: "dev", Attempt: 1, Role: "developer", Model: "opus", BriefPath: "/b/1-dev-opus.md", AnswerPath: "/a/1-dev-opus.md", Outcome: "DONE", ReportedAt: now},
		{Seq: 2, Slot: "dev", Attempt: 1, Role: "developer", Model: "neon", BriefPath: "/b/1-dev-neon.md", AnswerPath: "/a/1-dev-neon.md", Outcome: "DONE", ReportedAt: now},
	}
	require.NoError(t, db.Change(run, store.Call{Time: now, Command: "task report", Task: "T-1", Driver: "claude", Session: "role-1", Actor: store.ActorAgent}, func(tx *store.Tx) error {
		return tx.SaveTask("T-1", task)
	}))

	// Relaunch opus: seq 1 superseded, seq 3 open with attempt 2 and persisted paths.
	task.Visits[0].Reports[0].Superseded = true
	task.Visits[0].Reports = append(task.Visits[0].Reports, pipeline.LaunchReport{
		Seq: 3, Slot: "dev", Attempt: 2, Role: "developer", Model: "opus", BriefPath: "/b/1.2-dev-opus.md", AnswerPath: "/a/1.2-dev-opus.md", Outcome: "",
	})
	require.NoError(t, db.Change(run, callAt("task relaunch", "T-1"), func(tx *store.Tx) error {
		return tx.SaveTask("T-1", task)
	}))

	// Report on seq 3 (including a live model update) and advance to gate; SaveTask must preserve visit 0's edges, briefs, and all launch_reports.
	reportedAt := now.Add(time.Minute)
	task.Visits[0].Reports[2].Model = "neon"
	task.Visits[0].Reports[2].Outcome = "DONE"
	task.Visits[0].Reports[2].ReportedAt = reportedAt
	task.Visits[0].Left = reportedAt
	task.Visits[0].Outcome = "DONE"
	task.Visits[0].Edges = []pipeline.VisitEdge{{From: "write", TransitionIdx: 0, To: "gate"}}
	task.Step, task.Round = "gate", 1
	task.Visits = append(task.Visits, pipeline.Visit{
		Step: "gate", Round: 1, Entered: reportedAt,
		Briefs: []pipeline.VisitBrief{{Seq: 0, Kind: "owner", Items: []pipeline.BriefItem{{Kind: "text", Value: "approve?"}}}},
	})
	require.NoError(t, db.Change(run, callAt("task advance", "T-1"), func(tx *store.Tx) error {
		return tx.SaveTask("T-1", task)
	}))

	reloaded, err := db.State(run)
	require.NoError(t, err)
	got := reloaded.Tasks["T-1"]
	require.NotNil(t, got)
	assert.Equal(t, "feature", got.Workflow)
	assert.Equal(t, "lgtm/workflows/feature.js", got.WorkflowFile)
	assert.Equal(t, "abc12345", got.WorkflowDigest)
	assert.Equal(t, "write", got.StartStep)
	assert.Equal(t, "implement #59", got.Reason)
	assert.Equal(t, workflow.SDKVersion, got.SDKVersion)
	assert.Equal(t, "gate", got.Step)
	require.Len(t, got.Visits, 2)
	assert.Equal(t, "/repo/.wt/T-1", got.Visits[0].Worktree)
	assert.Equal(t, []pipeline.VisitEdge{{From: "write", TransitionIdx: 0, To: "gate"}}, got.Visits[0].Edges)
	require.Len(t, got.Visits[0].Briefs, 2)
	assert.Equal(t, "SOUL.md", got.Visits[0].Briefs[0].Soul)
	assert.Equal(t, "developer", got.Visits[0].Briefs[0].ResumeRole)
	assert.True(t, got.Visits[0].Briefs[0].ResumeInWorkflow)
	assert.Equal(t, []pipeline.BriefItem{{Kind: "file", Value: "developer.md"}, {Kind: "text", Value: "build it"}}, got.Visits[0].Briefs[0].Items,
		"brief items keep their kinds and order")
	assert.Empty(t, got.Visits[0].Briefs[1].ResumeRole)
	require.NotNil(t, got.Visits[0].Briefs[1].ParentSeq)
	assert.Equal(t, 0, *got.Visits[0].Briefs[1].ParentSeq)
	require.Len(t, got.Visits[0].Reports, 3, "all three launch attempts on visit 0 survive SaveTask upsert")
	assert.True(t, got.Visits[0].Reports[0].Superseded)
	assert.Equal(t, "opus", got.Visits[0].Reports[0].Model)
	assert.Equal(t, "DONE", got.Visits[0].Reports[0].Outcome)
	assert.False(t, got.Visits[0].Reports[1].Superseded)
	assert.Equal(t, "neon", got.Visits[0].Reports[1].Model)
	assert.Equal(t, "DONE", got.Visits[0].Reports[1].Outcome)
	assert.False(t, got.Visits[0].Reports[2].Superseded)
	assert.Equal(t, 2, got.Visits[0].Reports[2].Attempt)
	assert.Equal(t, "neon", got.Visits[0].Reports[2].Model)
	assert.Equal(t, "DONE", got.Visits[0].Reports[2].Outcome)
	assert.Equal(t, "/b/1.2-dev-opus.md", got.Visits[0].Reports[2].BriefPath)
	assert.Equal(t, "/a/1.2-dev-opus.md", got.Visits[0].Reports[2].AnswerPath)
	assert.True(t, got.Visits[0].Reports[2].ReportedAt.Equal(reportedAt), "updated open row persists ReportedAt")

	gotSnap, err := db.TaskSnapshot(run, "T-1")
	require.NoError(t, err)
	assert.Equal(t, snap.Modules, gotSnap.Modules)
	assert.Equal(t, "write", gotSnap.Graph.StartStep)
	assert.Equal(t, snap.Graph.Order, gotSnap.Graph.Order)
	assert.True(t, gotSnap.Graph.HasWorktree, "TaskSnapshot must preserve HasWorktree")
	wt, err := gotSnap.Worktree(context.Background(), "/repo", workflow.TaskContext{ID: "T-1"})
	require.NoError(t, err)
	assert.Equal(t, filepath.Join("/repo", ".wt", "T-1"), wt)
	assert.Equal(t, workflow.KindWorkflow, gotSnap.Graph.Steps["build"].Kind)
	assert.Equal(t, "write", gotSnap.Graph.Steps["build"].StartStep)
	assert.Equal(t, "build", gotSnap.Graph.Steps["write"].Parent)
	assert.Equal(t, "build", gotSnap.Graph.Steps["review"].Parent)
	assert.Equal(t, "build", gotSnap.Graph.Steps["build/passed"].Parent)
	assert.True(t, gotSnap.Graph.InWorkflow("write", "build"))
	assert.Equal(t, workflow.KindGate, gotSnap.Graph.Steps["gate"].Kind)
	require.Len(t, gotSnap.Graph.Steps["write"].Slots, 1)
	assert.Equal(t, "DONE", gotSnap.Graph.Steps["write"].Slots[0].Outcomes[0].Name)
	assert.Len(t, gotSnap.Graph.Steps["gate"].Outcomes, 2)
	assert.Equal(t, snap.Graph.Transitions, gotSnap.Graph.Transitions,
		"TaskSnapshot must preserve task_transitions order, targets, outcomes, labels, predicates, and limits")
}

func TestRelaunchUpsertKeepsSupersededAttempt1AlongsideAttempt2InHistory(t *testing.T) {
	db := open(t)
	run := startRun(t, db)
	now := time.Now().UTC().Truncate(time.Millisecond)
	createTask(t, db, run, "T-1", nil)

	require.NoError(t, db.Change(run, callAt("task report", "T-1"), func(tx *store.Tx) error {
		visitSeq, v, err := tx.CurrentVisit("T-1")
		if err != nil {
			return err
		}
		require.NotNil(t, v)
		return tx.UpsertLaunchReport("T-1", visitSeq, pipeline.LaunchReport{
			Seq: 1, Slot: "dev", Attempt: 1, Role: "developer", Model: "opus",
			BriefPath: "/b/1-dev.md", AnswerPath: "/a/1-dev.md", Outcome: "DONE", ReportedAt: now,
		})
	}))

	require.NoError(t, db.Change(run, callAt("task relaunch", "T-1"), func(tx *store.Tx) error {
		visitSeq, v, err := tx.CurrentVisit("T-1")
		if err != nil {
			return err
		}
		require.Len(t, v.Reports, 1)
		sup := v.Reports[0]
		sup.Superseded = true
		if err := tx.UpsertLaunchReport("T-1", visitSeq, sup); err != nil {
			return err
		}
		return tx.UpsertLaunchReport("T-1", visitSeq, pipeline.LaunchReport{
			Seq: 2, Slot: "dev", Attempt: 2, Role: "developer", Model: "opus",
			BriefPath: "/b/1.2-dev.md", AnswerPath: "/a/1.2-dev.md", Outcome: "",
		})
	}))

	reloaded, err := db.State(run)
	require.NoError(t, err)
	reports := reloaded.Tasks["T-1"].Visits[0].Reports
	require.Len(t, reports, 2)
	assert.Equal(t, 1, reports[0].Attempt)
	assert.True(t, reports[0].Superseded)
	assert.Equal(t, "DONE", reports[0].Outcome)
	assert.Equal(t, "/a/1-dev.md", reports[0].AnswerPath)
	assert.Equal(t, 2, reports[1].Attempt)
	assert.False(t, reports[1].Superseded)
	assert.Empty(t, reports[1].Outcome)
	assert.Equal(t, "/a/1.2-dev.md", reports[1].AnswerPath)
}

func TestConcurrentTwoModelReportsForSameSlotPersistWithDistinctSeqs(t *testing.T) {
	db := open(t)
	run := startRun(t, db)
	now := time.Now().UTC().Truncate(time.Millisecond)
	createTask(t, db, run, "T-1", nil)

	g1InTx := make(chan struct{})
	var g1InTxOnce sync.Once
	signalG1InTx := func() { g1InTxOnce.Do(func() { close(g1InTx) }) }

	releaseG1 := make(chan struct{})
	var releaseG1Once sync.Once
	releaseG1Fn := func() { releaseG1Once.Do(func() { close(releaseG1) }) }

	g2InTx := make(chan struct{})
	var g2InTxOnce sync.Once
	signalG2InTx := func() { g2InTxOnce.Do(func() { close(g2InTx) }) }

	var g1Acquired atomic.Bool
	var g1Wrote atomic.Bool
	var g1AllocatedSeq int
	var g2PreTxCount int
	var g2SawCount int
	var g2AllocatedSeq int
	var g2EnteredBeforeG1Commit atomic.Bool

	var wg sync.WaitGroup
	defer wg.Wait()
	defer releaseG1Fn()

	errs := make([]error, 2)

	wg.Add(1)
	go func() {
		defer wg.Done()
		defer signalG1InTx()
		errs[0] = db.Change(run, callAt("task report", "T-1"), func(tx *store.Tx) error {
			visitSeq, _, err := tx.CurrentVisit("T-1")
			if err != nil {
				return err
			}
			g1Acquired.Store(true)
			signalG1InTx()
			<-releaseG1
			seq, err := tx.RecordLaunchReport("T-1", visitSeq, pipeline.LaunchReport{
				Slot: "dev", Attempt: 1, Role: "developer", Model: "opus",
				BriefPath: "/b/1-dev-opus.md", AnswerPath: "/a/1-dev-opus.md", Outcome: "DONE", ReportedAt: now,
			})
			if err != nil {
				return err
			}
			g1AllocatedSeq = seq
			g1Wrote.Store(true)
			return nil
		})
	}()

	<-g1InTx
	if !g1Acquired.Load() {
		wg.Wait()
		require.NoError(t, errs[0])
		require.Fail(t, "first db.Change exited without entering transaction callback")
	}

	probe, err := sql.Open("sqlite", "file:"+db.Path+"?_pragma=busy_timeout(0)&_txlock=immediate")
	require.NoError(t, err)
	defer probe.Close()
	probeTx, probeErr := probe.Begin()
	if probeTx != nil {
		_ = probeTx.Rollback()
	}
	require.Error(t, probeErr, "db.Change must hold SQLite BEGIN IMMEDIATE write lock before writing")

	db2, err := store.Open(db.Path)
	require.NoError(t, err)
	defer db2.Close()

	g2Started := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		preState, err := db2.State(run)
		if err != nil {
			errs[1] = err
			close(g2Started)
			return
		}
		g2PreTxCount = len(preState.Tasks["T-1"].Visits[0].Reports)
		close(g2Started)
		errs[1] = db2.Change(run, callAt("task report", "T-1"), func(tx *store.Tx) error {
			if !g1Wrote.Load() {
				g2EnteredBeforeG1Commit.Store(true)
			}
			signalG2InTx()
			visitSeq, v, err := tx.CurrentVisit("T-1")
			if err != nil {
				return err
			}
			g2SawCount = len(v.Reports)
			seq, err := tx.RecordLaunchReport("T-1", visitSeq, pipeline.LaunchReport{
				Slot: "dev", Attempt: 1, Role: "developer", Model: "neon",
				BriefPath: "/b/1-dev-neon.md", AnswerPath: "/a/1-dev-neon.md", Outcome: "DONE", ReportedAt: now,
			})
			if err != nil {
				return err
			}
			g2AllocatedSeq = seq
			return nil
		})
	}()

	<-g2Started
	select {
	case <-g2InTx:
		require.Fail(t, "second db.Change entered callback while first transaction still held write lock")
	case <-time.After(50 * time.Millisecond):
	}
	releaseG1Fn()
	wg.Wait()

	require.NoError(t, errs[0])
	require.NoError(t, errs[1])
	assert.Equal(t, 0, g2PreTxCount, "concurrent WAL reader sees 0 reports before first transaction commits")
	assert.False(t, g2EnteredBeforeG1Commit.Load(), "second transaction must serialize after first commits")
	assert.Equal(t, 1, g1AllocatedSeq)
	assert.Equal(t, 1, g2SawCount, "second CurrentVisit inside db.Change must see first transaction's committed report")
	assert.Equal(t, 2, g2AllocatedSeq)

	reloaded, err := db.State(run)
	require.NoError(t, err)
	reports := reloaded.Tasks["T-1"].Visits[0].Reports
	require.Len(t, reports, 2)
	assert.Equal(t, []int{1, 2}, []int{reports[0].Seq, reports[1].Seq})
	assert.ElementsMatch(t, []string{"opus", "neon"}, []string{reports[0].Model, reports[1].Model})
	assert.Equal(t, "DONE", reports[0].Outcome)
	assert.Equal(t, "DONE", reports[1].Outcome)
}

func TestActorFiltersAgentCallsOutOfCallerAndCallerSessions(t *testing.T) {
	db := open(t)
	run := startRun(t, db)
	now := time.Now()

	require.NoError(t, db.Change(run, store.Call{
		Time: now, Command: "task report", Task: "T-1", Driver: "claude", Session: "role-session", Actor: store.ActorAgent,
	}, func(*store.Tx) error { return nil }))

	isAgentCaller, err := db.Caller(run, "claude", "role-session")
	require.NoError(t, err)
	assert.False(t, isAgentCaller, "agent task report must not trigger orchestrator Caller")

	isOrchCaller, err := db.Caller(run, "claude", "s1")
	require.NoError(t, err)
	assert.True(t, isOrchCaller)

	sessions, err := db.CallerSessions(run)
	require.NoError(t, err)
	assert.Equal(t, []store.HarnessSession{{Driver: "claude", Session: "s1"}}, sessions,
		"agent sessions must not appear in CallerSessions")
}

func TestDeleteTaskCascadesHelpersOutcomesModulesAndReportsUnderForeignKeys(t *testing.T) {
	db := open(t)
	run := startRun(t, db)
	now := time.Now().UTC().Truncate(time.Millisecond)
	setValues(t, db, run, "", []byte(`{"models": {"default": ["run"]}}`))
	t1 := firstStep(now)
	t1.Visits[0].Edges = []pipeline.VisitEdge{{From: "write", TransitionIdx: 0, To: "gate"}}
	t1.Visits[0].Reports = []pipeline.LaunchReport{
		{Seq: 1, Slot: "dev", Attempt: 1, Role: "developer", Model: "opus", BriefPath: "/b/1-dev.md", AnswerPath: "/a/1-dev.md", Outcome: "DONE", ReportedAt: now},
	}
	change(t, db, run, func(tx *store.Tx) error {
		return tx.CreateTask("T-1", t1, sampleSnapshot(), []byte(`{"models": {"default": ["x"]}}`))
	})
	createTask(t, db, run, "T-2", []byte(`{"models": {"default": ["y"]}}`))

	conn := raw(t, db)
	for _, seeded := range []string{"settings_values", "launch_reports", "visit_edges"} {
		var n int
		require.NoError(t, conn.QueryRow("SELECT count(*) FROM "+seeded+" WHERE task = 'T-1'").Scan(&n), seeded)
		require.Greater(t, n, 0, "%s must be seeded before DeleteTask", seeded)
	}

	require.NoError(t, db.Change(run, callAt("task delete", "T-1"), func(tx *store.Tx) error {
		return tx.DeleteTask("T-1")
	}))

	st, err := db.State(run)
	require.NoError(t, err)
	assert.Equal(t, []string{"T-2"}, st.IDs())

	for _, table := range []string{
		"visits", "visit_briefs", "visit_brief_items", "visit_edges", "launch_reports",
		"task_workflow_modules", "task_states", "task_assignments", "task_outcomes", "task_transitions",
		"settings_values",
	} {
		var n int
		require.NoError(t, conn.QueryRow("SELECT count(*) FROM "+table+" WHERE task = 'T-1'").Scan(&n), table)
		assert.Zero(t, n, "all child rows of deleted task removed from %s", table)
	}

	vals, err := db.StoredValues(run)
	require.NoError(t, err)
	assert.JSONEq(t, `{"models": {"default": ["run"]}}`, string(vals.Run), "run values survive sibling task deletion")
	assert.NotContains(t, vals.Tasks, "T-1")
	require.Contains(t, vals.Tasks, "T-2")
	assert.JSONEq(t, `{"models": {"default": ["y"]}}`, string(vals.Tasks["T-2"]), "sibling task values survive")

	createTask(t, db, run, "T-1", nil)
	valsAfter, err := db.StoredValues(run)
	require.NoError(t, err)
	assert.NotContains(t, valsAfter.Tasks, "T-1", "recreating T-1 with nil values must not inherit stale settings")
}

func TestARunBelongsToOneRepository(t *testing.T) {
	db := open(t)
	first := startRun(t, db)
	other, err := db.Run("/other")
	require.NoError(t, err)

	assert.NotZero(t, first)
	assert.Zero(t, other)
}

func TestStartingARunTwiceKeepsOneRunItsStartAndRecordsBothCalls(t *testing.T) {
	db := open(t)
	t0 := time.Now().Add(-time.Hour)
	first, err := db.StartRun("/repo", store.Call{Time: t0, Command: "run start", Driver: "claude", Session: "s1"})
	require.NoError(t, err)
	createTask(t, db, first, "T-1", nil)
	setValues(t, db, first, "", []byte(`{"models": {"default": ["x"]}}`))

	again, err := db.StartRun("/repo", store.Call{Time: time.Now(), Command: "run start", Driver: "claude", Session: "s2"})

	require.NoError(t, err)
	assert.Equal(t, first, again)
	started, err := db.Started(first)
	require.NoError(t, err)
	assert.WithinDuration(t, t0, started, time.Millisecond)
	for _, session := range []string{"s1", "s2"} {
		caller, err := db.Caller(first, "claude", session)
		require.NoError(t, err)
		assert.True(t, caller, session)
	}
}

func TestAFailedReadingKeepsTheWindowsReadBefore(t *testing.T) {
	db := open(t)
	t0 := time.Now()
	read := &agent.Limits{Windows: map[string]agent.Window{"seven_day": {UsedPercent: 87}}}
	require.NoError(t, db.SaveSubscription("claude", t0, read, nil))
	require.NoError(t, db.SaveSubscription("claude", t0.Add(time.Minute), nil, errors.New("offline")))

	sub, err := db.Subscription("claude")

	require.NoError(t, err)
	assert.Equal(t, "offline", sub.Error)
	assert.Equal(t, 87.0, sub.Limits.Windows["seven_day"].UsedPercent)
}

func TestOpeningADatabaseAtMigration6MigratesCleanlyAndPreservesLegacyTasksAndOrchestratorCalls(t *testing.T) {
	known := t.TempDir()
	files, err := filepath.Glob("migrations/0000[1-6]_*.sql")
	require.NoError(t, err)
	require.Len(t, files, 6)
	for _, f := range files {
		body, err := os.ReadFile(f)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(known, filepath.Base(f)), body, 0o644))
	}
	path := filepath.Join(t.TempDir(), "lgtm.db")
	conn, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	p, err := goose.NewProvider(goose.DialectSQLite3, conn, os.DirFS(known))
	require.NoError(t, err)
	_, err = p.Up(context.Background())
	require.NoError(t, err)
	_, err = conn.Exec(`
INSERT INTO runs (id, repo, started) VALUES (1, '/repo', '2026-12-01T00:00:00.000Z');
INSERT INTO calls (run, time, command, task, driver, session) VALUES (1, '2026-12-01T00:00:00.000Z', 'run start', '', 'claude', 'old-orch');
INSERT INTO tasks (run, id, step, round) VALUES (1, 'OLD-1', 'review', 2);
INSERT INTO visits (run, task, seq, step, round, entered, left_at, outcome, commit_sha) VALUES
  (1, 'OLD-1', 0, 'write', 1, '2026-12-01T00:01:00.000Z', '2026-12-01T00:02:00.000Z', 'DONE', 'abc'),
  (1, 'OLD-1', 1, 'review', 2, '2026-12-01T00:02:00.000Z', '', '', '');`)
	require.NoError(t, err)
	require.NoError(t, conn.Close())

	db, err := store.Open(path)
	require.NoError(t, err)
	defer db.Close()

	st, err := db.State(1)
	require.NoError(t, err)
	old := st.Tasks["OLD-1"]
	require.NotNil(t, old)
	assert.Zero(t, old.SDKVersion, "legacy YAML task has sdk_version 0")
	assert.Equal(t, "review", old.Step)
	assert.Len(t, old.Visits, 2)

	caller, err := db.Caller(1, "claude", "old-orch")
	require.NoError(t, err)
	assert.True(t, caller, "migrated calls default to orchestrator actor")

	// New SDK tasks can be created alongside migrated legacy tasks.
	createTask(t, db, 1, "NEW-1", nil)
	st, err = db.State(1)
	require.NoError(t, err)
	assert.Equal(t, []string{"NEW-1", "OLD-1"}, st.IDs())
	assert.Equal(t, workflow.SDKVersion, st.Tasks["NEW-1"].SDKVersion)
}

func TestOpeningADatabaseAtMigration7KeepsAV1TaskReadableAndDropsTaskDataAndChecks(t *testing.T) {
	known := t.TempDir()
	files, err := filepath.Glob("migrations/0000[1-7]_*.sql")
	require.NoError(t, err)
	require.Len(t, files, 7)
	for _, f := range files {
		body, err := os.ReadFile(f)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(known, filepath.Base(f)), body, 0o644))
	}
	path := filepath.Join(t.TempDir(), "lgtm.db")
	conn, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	p, err := goose.NewProvider(goose.DialectSQLite3, conn, os.DirFS(known))
	require.NoError(t, err)
	_, err = p.Up(context.Background())
	require.NoError(t, err)
	_, err = conn.Exec(`
INSERT INTO runs (id, repo, started) VALUES (1, '/repo', '2026-12-01T00:00:00.000Z');
INSERT INTO tasks (run, id, step, round, workflow, start_state, sdk_version) VALUES (1, 'V1-1', 'review', 1, 'feature', 'write', 1);
INSERT INTO visits (run, task, seq, step, round, entered, left_at, outcome, commit_sha) VALUES
  (1, 'V1-1', 0, 'write', 1, '2026-12-01T00:01:00.000Z', '2026-12-01T00:02:00.000Z', 'DONE', ''),
  (1, 'V1-1', 1, 'review', 1, '2026-12-01T00:02:00.000Z', '', '', '');
INSERT INTO visit_briefs (run, task, visit_seq, seq, kind, slot, role, command, keep, continue_role, continue_in_group, continues_path) VALUES
  (1, 'V1-1', 0, 0, 'assignment', 'dev', 'developer', 'codex exec {brief}', 1, 'developer', 1, '/old/brief.md');
INSERT INTO visit_brief_items (run, task, visit_seq, brief_seq, seq, kind, value) VALUES
  (1, 'V1-1', 0, 0, 0, 'say', 'build it');
INSERT INTO launch_reports (run, task, visit_seq, slot, seq, attempt, role, model, brief_path, outcome) VALUES
  (1, 'V1-1', 0, 'dev', 1, 1, 'developer', 'm', '/b/1-dev.md', 'DONE');
INSERT INTO task_data (run, task, key, value) VALUES (1, 'V1-1', 'branch', 'feat');
INSERT INTO task_checks (run, task, seq, name, program) VALUES (1, 'V1-1', 0, 'git', 'git');
INSERT INTO task_check_args (run, task, check_seq, arg_seq, arg) VALUES (1, 'V1-1', 0, 0, '--version');`)
	require.NoError(t, err)
	require.NoError(t, conn.Close())

	db, err := store.Open(path)
	require.NoError(t, err, "a database at migration 7 holding a v1 task must open")
	defer db.Close()

	st, err := db.State(1)
	require.NoError(t, err)
	old := st.Tasks["V1-1"]
	require.NotNil(t, old)
	assert.Equal(t, 1, old.SDKVersion, "the v1 task keeps its SDK version so that it is refused by version, not lost")
	assert.Equal(t, "review", old.Step)
	require.Len(t, old.Visits, 2)
	require.Len(t, old.Visits[0].Briefs, 1)
	brief := old.Visits[0].Briefs[0]
	assert.Equal(t, "slot", brief.Kind, "the brief kind assignment is renamed to slot")
	assert.Equal(t, "developer", brief.ResumeRole, "continue_role is carried over as the resume role")
	assert.True(t, brief.ResumeInWorkflow, "continue_in_group is carried over as resume_in_workflow")
	assert.Equal(t, []pipeline.BriefItem{{Kind: "say", Value: "build it"}}, brief.Items)
	require.Len(t, old.Visits[0].Reports, 1)
	assert.Equal(t, "/b/1-dev.md", old.Visits[0].Reports[0].BriefPath)

	schema := raw(t, db)
	for _, gone := range []string{"task_data", "task_checks", "task_check_args"} {
		var n int
		require.NoError(t, schema.QueryRow("SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = ?", gone).Scan(&n))
		assert.Zero(t, n, "table %s is dropped", gone)
	}
	cols := map[string]bool{}
	rows, err := schema.Query("SELECT name FROM pragma_table_info('visit_briefs')")
	require.NoError(t, err)
	for rows.Next() {
		var name string
		require.NoError(t, rows.Scan(&name))
		cols[name] = true
	}
	require.NoError(t, rows.Err())
	rows.Close()
	for _, gone := range []string{"command", "keep", "continues_path", "continue_role", "continue_in_group"} {
		assert.False(t, cols[gone], "column %s is gone from visit_briefs", gone)
	}
	assert.True(t, cols["resume_role"])
	assert.True(t, cols["resume_in_workflow"])

	createTask(t, db, 1, "V2-1", nil)
	st, err = db.State(1)
	require.NoError(t, err)
	assert.Equal(t, []string{"V1-1", "V2-1"}, st.IDs(), "v2 tasks are created next to the migrated v1 task")
}

func TestADatabaseOfLgtm040OpensWithItsRuns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lgtm.db")
	schema, err := os.ReadFile("migrations/00001_runs_and_usage.sql")
	require.NoError(t, err)
	old, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	_, err = old.Exec(string(schema) + "PRAGMA user_version = 1; INSERT INTO runs (id, repo, started) VALUES (7, '/repo', '2026-12-01T00:00:00.000Z');")
	require.NoError(t, err)
	require.NoError(t, old.Close())

	db, err := store.Open(path)

	require.NoError(t, err)
	defer db.Close()
	run, err := db.Run("/repo")
	require.NoError(t, err)
	assert.Equal(t, int64(7), run)
	assert.NoError(t, db.Change(run, callAt("config set", ""), func(tx *store.Tx) error { return tx.SetValues("", []byte(`{}`)) }))
}

func TestADatabaseOfANewerLgtmIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lgtm.db")
	db, err := store.Open(path)
	require.NoError(t, err)
	_, err = raw(t, db).Exec("INSERT INTO goose_db_version (version_id, is_applied) VALUES (99, 1)")
	require.NoError(t, err)
	require.NoError(t, db.Close())

	_, err = store.Open(path)

	assert.ErrorContains(t, err, "update LGTM")
}

func TestCreateTaskRefusesAnExistingIDAndRollsBackAtomically(t *testing.T) {
	db := open(t)
	run := startRun(t, db)
	createTask(t, db, run, "T-1", []byte(`{"models": {"default": ["x"]}}`))
	before := dump(t, raw(t, db))

	err := db.Change(run, callAt("task create", "T-1"), func(tx *store.Tx) error {
		return tx.CreateTask("T-1", firstStep(time.Now()), sampleSnapshot(), []byte(`{"models": {"default": ["y"]}}`))
	})

	assert.EqualError(t, err, "task T-1 exists")
	assert.Equal(t, before, dump(t, raw(t, db)))
}

func TestAnErrorOrBlockedCallRollsBackChangeAtomically(t *testing.T) {
	db := open(t)
	run := startRun(t, db)
	createTask(t, db, run, "T-1", nil)
	conn := raw(t, db)
	before := dump(t, conn)
	boom := errors.New("boom")

	err := db.Change(run, callAt("test", "T-2"), func(tx *store.Tx) error {
		if err := tx.CreateTask("T-2", firstStep(time.Now()), sampleSnapshot(), nil); err != nil {
			return err
		}
		return boom
	})
	assert.ErrorIs(t, err, boom)
	assert.Equal(t, before, dump(t, conn))

	_, err = conn.Exec("CREATE TRIGGER no_calls BEFORE INSERT ON calls BEGIN SELECT RAISE(ABORT, 'no calls'); END")
	require.NoError(t, err)
	err = db.Change(run, callAt("test", "T-2"), func(tx *store.Tx) error {
		return tx.CreateTask("T-2", firstStep(time.Now()), sampleSnapshot(), nil)
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no calls")
	assert.Equal(t, before, dump(t, conn))
}
