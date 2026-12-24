package store_test

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	sqlite "modernc.org/sqlite"

	"github.com/hakastein/lgtm/internal/pipeline"
	"github.com/hakastein/lgtm/internal/store"
	"github.com/hakastein/lgtm/internal/workflow"
)

func unstartedTask(blockers ...string) *pipeline.Task {
	return &pipeline.Task{
		Workflow:       "feature",
		WorkflowFile:   "lgtm/workflows/feature.js",
		WorkflowDigest: "abc12345",
		StartStep:      "write",
		Reason:         "waiting on blockers",
		SDKVersion:     workflow.SDKVersion,
		Blockers:       blockers,
	}
}

func TestTaskBlockersCreateAddReloadAndSavePreserveBlockers(t *testing.T) {
	db := open(t)
	run := startRun(t, db)
	now := time.Now().UTC().Truncate(time.Millisecond)
	createTask(t, db, run, "A", nil)
	createTask(t, db, run, "B", nil)
	createTask(t, db, run, "C", nil)

	ended := firstStep(now)
	ended.Visits[0].Left = now.Add(time.Minute)
	ended.Visits[0].Outcome = "DONE"
	ended.Step = "done"
	ended.Round = 0
	change(t, db, run, func(tx *store.Tx) error {
		return tx.SaveTask("A", ended)
	})

	revisited := firstStep(now)
	revisited.Visits[0].Left = now.Add(time.Minute)
	revisited.Visits[0].Outcome = "FIX"
	revisited.Visits = append(revisited.Visits, pipeline.Visit{Step: "write", Round: 2, Entered: now.Add(time.Minute)})
	revisited.Round = 2
	change(t, db, run, func(tx *store.Tx) error {
		return tx.SaveTask("B", revisited)
	})

	change(t, db, run, func(tx *store.Tx) error {
		return tx.CreateTask("D", unstartedTask("C", "A"), sampleSnapshot(), nil)
	})

	st, err := db.State(run)
	require.NoError(t, err)
	d := st.Tasks["D"]
	require.NotNil(t, d)
	assert.Empty(t, d.Step)
	assert.Zero(t, d.Round)
	assert.Empty(t, d.Visits)
	assert.Equal(t, []string{"A", "C"}, d.Blockers)

	change(t, db, run, func(tx *store.Tx) error {
		before, err := tx.BlockerGraph()
		if err != nil {
			return err
		}
		assert.Equal(t, &pipeline.TaskStatus{Step: "done", VisitCount: 1, HasOpen: false}, before.Tasks["A"])
		assert.Equal(t, &pipeline.TaskStatus{Step: "write", VisitCount: 2, HasOpen: true}, before.Tasks["B"])
		assert.Equal(t, &pipeline.TaskStatus{Step: "write", VisitCount: 1, HasOpen: true}, before.Tasks["C"])
		assert.Equal(t, &pipeline.TaskStatus{Step: "", VisitCount: 0, HasOpen: false, Blockers: []string{"A", "C"}}, before.Tasks["D"])

		if err := tx.AddBlockers("D", []string{"B", "A"}); err != nil {
			return err
		}
		after, err := tx.BlockerGraph()
		if err != nil {
			return err
		}
		assert.Equal(t, []string{"A", "B", "C"}, after.Tasks["D"].Blockers)
		return nil
	})

	dStarted := firstStep(now)
	dStarted.Blockers = nil
	change(t, db, run, func(tx *store.Tx) error {
		return tx.SaveTask("D", dStarted)
	})

	reloaded, err := db.State(run)
	require.NoError(t, err)
	got := reloaded.Tasks["D"]
	require.NotNil(t, got)
	assert.Equal(t, "write", got.Step)
	assert.Equal(t, 1, got.Round)
	assert.Len(t, got.Visits, 1)
	assert.Equal(t, []string{"A", "B", "C"}, got.Blockers, "SaveTask with nil Blockers must preserve stored task_blockers rows")

	dStale := firstStep(now)
	dStale.Blockers = []string{"A"}
	change(t, db, run, func(tx *store.Tx) error {
		return tx.SaveTask("D", dStale)
	})

	graph, err := db.BlockerGraph(run)
	require.NoError(t, err)
	assert.Equal(t, []string{"A", "B", "C"}, graph.Tasks["D"].Blockers, "SaveTask with stale Blockers must preserve stored task_blockers rows")
	assert.True(t, graph.Tasks["A"].Ended())
	assert.False(t, graph.Tasks["B"].Untouched())
	assert.True(t, graph.Tasks["C"].Untouched())
	assert.True(t, graph.Tasks["D"].Untouched())
}

func TestTaskBlockersForeignKeysAndSelfBlockConstraint(t *testing.T) {
	db := open(t)
	run := startRun(t, db)
	createTask(t, db, run, "A", nil)
	change(t, db, run, func(tx *store.Tx) error {
		return tx.CreateTask("B", unstartedTask("A"), sampleSnapshot(), nil)
	})

	err := db.Change(run, callAt("task block", "A"), func(tx *store.Tx) error {
		return tx.AddBlockers("A", []string{"A"})
	})
	require.Error(t, err, "self-block must violate schema CHECK constraint")

	err = db.Change(run, callAt("task block", "B"), func(tx *store.Tx) error {
		return tx.AddBlockers("B", []string{"NO-SUCH"})
	})
	require.Error(t, err, "unknown blocker must violate schema foreign key")

	err = db.Change(run, callAt("task delete", "A"), func(tx *store.Tx) error {
		return tx.DeleteTask("A")
	})
	require.Error(t, err, "deleting a blocking task must violate ON DELETE RESTRICT")

	st, err := db.State(run)
	require.NoError(t, err)
	assert.Equal(t, []string{"A", "B"}, st.IDs())
	assert.Equal(t, []string{"A"}, st.Tasks["B"].Blockers)

	require.NoError(t, db.Change(run, callAt("task delete", "B"), func(tx *store.Tx) error {
		return tx.DeleteTask("B")
	}))

	conn := raw(t, db)
	var remaining int
	require.NoError(t, conn.QueryRow("SELECT count(*) FROM task_blockers WHERE run = ? AND task = 'B'", run).Scan(&remaining))
	assert.Zero(t, remaining, "deleting a blocked task must cascade its task_blockers rows")

	st, err = db.State(run)
	require.NoError(t, err)
	assert.Equal(t, []string{"A"}, st.IDs())
}

func TestTaskBlockersIsolatedAcrossRunsInSameDatabase(t *testing.T) {
	db := open(t)
	now := time.Now().UTC().Truncate(time.Millisecond)
	run1, err := db.StartRun("/repo-one", callAt("run start", ""))
	require.NoError(t, err)
	run2, err := db.StartRun("/repo-two", callAt("run start", ""))
	require.NoError(t, err)
	require.NotEqual(t, run1, run2)

	createTask(t, db, run1, "A1", nil)
	createTask(t, db, run1, "SHARED", nil)
	ended := firstStep(now)
	ended.Visits[0].Left = now.Add(time.Minute)
	ended.Visits[0].Outcome = "DONE"
	ended.Step = "done"
	ended.Round = 0
	change(t, db, run1, func(tx *store.Tx) error {
		if err := tx.SaveTask("SHARED", ended); err != nil {
			return err
		}
		return tx.CreateTask("DEP", unstartedTask("A1", "SHARED"), sampleSnapshot(), nil)
	})

	createTask(t, db, run2, "A2", nil)
	createTask(t, db, run2, "SHARED", nil)
	revisited := firstStep(now)
	revisited.Visits[0].Left = now.Add(time.Minute)
	revisited.Visits[0].Outcome = "FIX"
	revisited.Visits = append(revisited.Visits, pipeline.Visit{Step: "write", Round: 2, Entered: now.Add(time.Minute)})
	revisited.Round = 2
	change(t, db, run2, func(tx *store.Tx) error {
		if err := tx.SaveTask("SHARED", revisited); err != nil {
			return err
		}
		if err := tx.CreateTask("DEP", unstartedTask("A2"), sampleSnapshot(), nil); err != nil {
			return err
		}
		return tx.CreateTask("ONLY2", unstartedTask("SHARED"), sampleSnapshot(), nil)
	})

	assertGraphRun1 := func(t *testing.T, g *pipeline.BlockerGraph) {
		t.Helper()
		require.Len(t, g.Tasks, 3)
		assert.Contains(t, g.Tasks, "A1")
		assert.NotContains(t, g.Tasks, "A2")
		assert.NotContains(t, g.Tasks, "ONLY2")
		assert.Equal(t, &pipeline.TaskStatus{Step: "done", VisitCount: 1, HasOpen: false}, g.Tasks["SHARED"])
		assert.Equal(t, &pipeline.TaskStatus{Step: "", VisitCount: 0, HasOpen: false, Blockers: []string{"A1", "SHARED"}}, g.Tasks["DEP"])
	}
	assertGraphRun2 := func(t *testing.T, g *pipeline.BlockerGraph) {
		t.Helper()
		require.Len(t, g.Tasks, 4)
		assert.Contains(t, g.Tasks, "A2")
		assert.Contains(t, g.Tasks, "ONLY2")
		assert.NotContains(t, g.Tasks, "A1")
		assert.Equal(t, &pipeline.TaskStatus{Step: "write", VisitCount: 2, HasOpen: true}, g.Tasks["SHARED"])
		assert.Equal(t, &pipeline.TaskStatus{Step: "", VisitCount: 0, HasOpen: false, Blockers: []string{"A2"}}, g.Tasks["DEP"])
		assert.Equal(t, &pipeline.TaskStatus{Step: "", VisitCount: 0, HasOpen: false, Blockers: []string{"SHARED"}}, g.Tasks["ONLY2"])
	}

	g1, err := db.BlockerGraph(run1)
	require.NoError(t, err)
	assertGraphRun1(t, g1)

	g2, err := db.BlockerGraph(run2)
	require.NoError(t, err)
	assertGraphRun2(t, g2)

	change(t, db, run1, func(tx *store.Tx) error {
		g, err := tx.BlockerGraph()
		if err != nil {
			return err
		}
		assertGraphRun1(t, g)
		return nil
	})
	change(t, db, run2, func(tx *store.Tx) error {
		g, err := tx.BlockerGraph()
		if err != nil {
			return err
		}
		assertGraphRun2(t, g)
		return nil
	})

	st1, err := db.State(run1)
	require.NoError(t, err)
	assert.Equal(t, []string{"A1", "DEP", "SHARED"}, st1.IDs())
	assert.True(t, st1.Tasks["SHARED"].Ended())
	assert.Equal(t, []string{"A1", "SHARED"}, st1.Tasks["DEP"].Blockers)

	st2, err := db.State(run2)
	require.NoError(t, err)
	assert.Equal(t, []string{"A2", "DEP", "ONLY2", "SHARED"}, st2.IDs())
	assert.False(t, st2.Tasks["SHARED"].Ended())
	assert.Len(t, st2.Tasks["SHARED"].Visits, 2)
	assert.Equal(t, []string{"A2"}, st2.Tasks["DEP"].Blockers)
	assert.Equal(t, []string{"SHARED"}, st2.Tasks["ONLY2"].Blockers)
}

func TestReaderSnapshotsStayConsistentAndDoNotBlockOnWriteLock(t *testing.T) {
	t.Run("reads complete without blocking while a writer holds SQLite write lock", func(t *testing.T) {
		db := open(t)
		run := startRun(t, db)
		now := time.Now().UTC().Truncate(time.Millisecond)
		createTask(t, db, run, "A", nil)

		db2, err := store.Open(db.Path)
		require.NoError(t, err)
		defer db2.Close()

		inTx := make(chan struct{})
		release := make(chan struct{})
		var releaseOnce sync.Once
		releaseTx := func() { releaseOnce.Do(func() { close(release) }) }
		defer releaseTx()

		var writeErr error
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			writeErr = db.Change(run, callAt("task advance", "A"), func(tx *store.Tx) error {
				ended := firstStep(now)
				ended.Visits[0].Left = now.Add(time.Minute)
				ended.Visits[0].Outcome = "DONE"
				ended.Step = "done"
				ended.Round = 0
				if err := tx.SaveTask("A", ended); err != nil {
					return err
				}
				close(inTx)
				<-release
				return nil
			})
		}()

		<-inTx

		st, err := db2.State(run)
		require.NoError(t, err)
		assert.Equal(t, "write", st.Tasks["A"].Step)
		assert.False(t, st.Tasks["A"].Ended())

		g, err := db2.BlockerGraph(run)
		require.NoError(t, err)
		assert.Equal(t, "write", g.Tasks["A"].Step)
		assert.False(t, g.Tasks["A"].Ended())

		releaseTx()
		wg.Wait()
		require.NoError(t, writeErr)

		stAfter, err := db2.State(run)
		require.NoError(t, err)
		assert.Equal(t, "done", stAfter.Tasks["A"].Step)
		assert.True(t, stAfter.Tasks["A"].Ended())

		gAfter, err := db2.BlockerGraph(run)
		require.NoError(t, err)
		assert.Equal(t, "done", gAfter.Tasks["A"].Step)
		assert.True(t, gAfter.Tasks["A"].Ended())
	})

	pauseOnTableRead := func(t *testing.T, dbPath, table string) (arm func(), paused <-chan struct{}, release func()) {
		t.Helper()
		var armed atomic.Bool
		pausedCh := make(chan struct{})
		var pausedOnce sync.Once
		releaseCh := make(chan struct{})
		var releaseOnce sync.Once
		releaseFn := func() { releaseOnce.Do(func() { close(releaseCh) }) }
		t.Cleanup(func() {
			armed.Store(false)
			releaseFn()
		})

		sqlite.RegisterConnectionHook(func(conn sqlite.ExecQuerierContext, dsn string) error {
			if !strings.Contains(dsn, dbPath) {
				return nil
			}
			reg, ok := conn.(sqlite.AuthorizerRegisterer)
			if !ok {
				return nil
			}
			return reg.RegisterAuthorizer(func(action sqlite.AuthorizerActionCode, arg1, _, _, _ string) sqlite.AuthorizerReturnCode {
				if action == sqlite.AuthRead && arg1 == table && armed.CompareAndSwap(true, false) {
					pausedOnce.Do(func() { close(pausedCh) })
					<-releaseCh
				}
				return sqlite.AuthorizerOK
			})
		})

		return func() { armed.Store(true) }, pausedCh, releaseFn
	}

	commitMidReadChanges := func(t *testing.T, db *store.DB, run int64, now time.Time) {
		t.Helper()
		change(t, db, run, func(tx *store.Tx) error {
			ended := firstStep(now)
			ended.Visits[0].Left = now.Add(time.Minute)
			ended.Visits[0].Outcome = "DONE"
			ended.Step = "done"
			ended.Round = 0
			if err := tx.SaveTask("A", ended); err != nil {
				return err
			}
			return tx.AddBlockers("B", []string{"C"})
		})
	}

	t.Run("Reader.State returns one consistent WAL snapshot when a writer commits mid-read", func(t *testing.T) {
		db := open(t)
		run := startRun(t, db)
		now := time.Now().UTC().Truncate(time.Millisecond)
		createTask(t, db, run, "A", nil)
		createTask(t, db, run, "C", nil)
		change(t, db, run, func(tx *store.Tx) error {
			return tx.CreateTask("B", unstartedTask("A"), sampleSnapshot(), nil)
		})

		arm, paused, releaseReader := pauseOnTableRead(t, db.Path, "visits")
		db2, err := store.Open(db.Path)
		require.NoError(t, err)
		defer db2.Close()

		var st *pipeline.State
		var stateErr error
		var wg sync.WaitGroup
		defer func() {
			releaseReader()
			wg.Wait()
		}()

		arm()
		wg.Add(1)
		go func() {
			defer wg.Done()
			st, stateErr = db2.State(run)
		}()

		select {
		case <-paused:
		case <-time.After(10 * time.Second):
			require.Fail(t, "timed out waiting for Reader.State to pause between tasks and visits")
		}

		commitMidReadChanges(t, db, run, now)
		releaseReader()
		wg.Wait()

		require.NoError(t, stateErr)
		assert.Equal(t, "write", st.Tasks["A"].Step)
		assert.False(t, st.Tasks["A"].Ended(), "Reader.State must not mix pre-commit tasks.step with post-commit closed visit")
		assert.Equal(t, []string{"A"}, st.Tasks["B"].Blockers, "Reader.State must not mix pre-commit tasks with post-commit task_blockers")

		stAfter, err := db2.State(run)
		require.NoError(t, err)
		assert.Equal(t, "done", stAfter.Tasks["A"].Step)
		assert.True(t, stAfter.Tasks["A"].Ended())
		assert.Equal(t, []string{"A", "C"}, stAfter.Tasks["B"].Blockers)
	})

	t.Run("Reader.BlockerGraph returns one consistent WAL snapshot when a writer commits mid-read", func(t *testing.T) {
		db := open(t)
		run := startRun(t, db)
		now := time.Now().UTC().Truncate(time.Millisecond)
		createTask(t, db, run, "A", nil)
		createTask(t, db, run, "C", nil)
		change(t, db, run, func(tx *store.Tx) error {
			return tx.CreateTask("B", unstartedTask("A"), sampleSnapshot(), nil)
		})

		arm, paused, releaseReader := pauseOnTableRead(t, db.Path, "task_blockers")
		db2, err := store.Open(db.Path)
		require.NoError(t, err)
		defer db2.Close()

		var g *pipeline.BlockerGraph
		var graphErr error
		var wg sync.WaitGroup
		defer func() {
			releaseReader()
			wg.Wait()
		}()

		arm()
		wg.Add(1)
		go func() {
			defer wg.Done()
			g, graphErr = db2.BlockerGraph(run)
		}()

		select {
		case <-paused:
		case <-time.After(10 * time.Second):
			require.Fail(t, "timed out waiting for Reader.BlockerGraph to pause between tasks and task_blockers")
		}

		commitMidReadChanges(t, db, run, now)
		releaseReader()
		wg.Wait()

		require.NoError(t, graphErr)
		assert.Equal(t, "write", g.Tasks["A"].Step)
		assert.False(t, g.Tasks["A"].Ended())
		assert.Equal(t, []string{"A"}, g.Tasks["B"].Blockers, "Reader.BlockerGraph must not mix pre-commit task status with post-commit task_blockers")

		gAfter, err := db2.BlockerGraph(run)
		require.NoError(t, err)
		assert.Equal(t, "done", gAfter.Tasks["A"].Step)
		assert.True(t, gAfter.Tasks["A"].Ended())
		assert.Equal(t, []string{"A", "C"}, gAfter.Tasks["B"].Blockers)
	})
}

func TestConcurrentTxBlockerGraphSeesCommittedBlockersUnderWriteLock(t *testing.T) {
	db := open(t)
	run := startRun(t, db)
	createTask(t, db, run, "ROOT", nil)
	change(t, db, run, func(tx *store.Tx) error {
		if err := tx.CreateTask("A", unstartedTask("ROOT"), sampleSnapshot(), nil); err != nil {
			return err
		}
		return tx.CreateTask("B", unstartedTask("ROOT"), sampleSnapshot(), nil)
	})

	// Observe db2's BEGIN IMMEDIATE directly at SQLite's connection authorizer boundary.
	var watchBegin atomic.Bool
	g2AtBegin := make(chan struct{})
	var g2AtBeginOnce sync.Once
	signalG2AtBegin := func() { g2AtBeginOnce.Do(func() { close(g2AtBegin) }) }
	t.Cleanup(func() { watchBegin.Store(false) })

	dbPath := db.Path
	sqlite.RegisterConnectionHook(func(conn sqlite.ExecQuerierContext, dsn string) error {
		if !strings.Contains(dsn, dbPath) {
			return nil
		}
		reg, ok := conn.(sqlite.AuthorizerRegisterer)
		if !ok {
			return nil
		}
		return reg.RegisterAuthorizer(func(action sqlite.AuthorizerActionCode, arg1, _, _, _ string) sqlite.AuthorizerReturnCode {
			if watchBegin.Load() && action == sqlite.AuthTransaction && arg1 == "BEGIN" {
				signalG2AtBegin()
			}
			return sqlite.AuthorizerOK
		})
	})

	db2, err := store.Open(db.Path)
	require.NoError(t, err)
	defer db2.Close()

	g1InTx := make(chan struct{})
	var g1InTxOnce sync.Once
	signalG1InTx := func() { g1InTxOnce.Do(func() { close(g1InTx) }) }

	releaseG1 := make(chan struct{})
	var releaseG1Once sync.Once
	releaseG1Fn := func() { releaseG1Once.Do(func() { close(releaseG1) }) }

	var g1Acquired atomic.Bool
	var g1Wrote atomic.Bool
	var g2SawBlockers []string
	var g2CycleErr error
	var g2EnteredBeforeG1Commit atomic.Bool

	var wg sync.WaitGroup
	defer wg.Wait()
	defer releaseG1Fn()

	errs := make([]error, 2)

	wg.Add(1)
	go func() {
		defer wg.Done()
		defer signalG1InTx()
		errs[0] = db.Change(run, callAt("task block", "A"), func(tx *store.Tx) error {
			g1Acquired.Store(true)
			signalG1InTx()
			<-releaseG1
			if err := tx.AddBlockers("A", []string{"B"}); err != nil {
				return err
			}
			g1Wrote.Store(true)
			return nil
		})
	}()

	<-g1InTx
	require.True(t, g1Acquired.Load(), "first transaction failed before acquiring write lock: %v", errs[0])

	probeConn, err := sql.Open("sqlite", "file:"+db.Path+"?_pragma=busy_timeout(0)&_txlock=immediate")
	require.NoError(t, err)
	defer probeConn.Close()
	probeTx, probeErr := probeConn.Begin()
	if probeTx != nil {
		_ = probeTx.Rollback()
	}
	require.Error(t, probeErr, "db.Change must hold SQLite's write lock until commit")

	pre, err := db2.BlockerGraph(run)
	require.NoError(t, err)
	assert.Equal(t, []string{"ROOT"}, pre.Tasks["A"].Blockers)

	watchBegin.Store(true)
	wg.Add(1)
	go func() {
		defer wg.Done()
		errs[1] = db2.Change(run, callAt("task block", "B"), func(tx *store.Tx) error {
			if !g1Wrote.Load() {
				g2EnteredBeforeG1Commit.Store(true)
			}
			fresh, err := tx.BlockerGraph()
			if err != nil {
				return err
			}
			g2SawBlockers = append([]string(nil), fresh.Tasks["A"].Blockers...)
			_, g2CycleErr = fresh.CheckBlockers("B", []string{"A"})
			return g2CycleErr
		})
	}()

	select {
	case <-g2AtBegin:
	case <-time.After(10 * time.Second):
		require.Fail(t, "timed out waiting for second writer to attempt BEGIN IMMEDIATE")
	}
	watchBegin.Store(false)
	releaseG1Fn()
	wg.Wait()

	require.NoError(t, errs[0])
	assert.False(t, g2EnteredBeforeG1Commit.Load(), "second transaction must serialize after first commits")
	assert.Equal(t, []string{"B", "ROOT"}, g2SawBlockers, "tx.BlockerGraph() inside serialized db.Change must see A's new blocker B")
	require.Error(t, g2CycleErr, "checking B --blocked-by A against fresh tx.BlockerGraph() must catch the concurrent cycle")
	assert.Contains(t, g2CycleErr.Error(), "cycle")
}

func TestOpeningADatabaseAtMigration8MigratesCleanlyAndSupportsBlockers(t *testing.T) {
	known := t.TempDir()
	files, err := filepath.Glob("migrations/0000[1-8]_*.sql")
	require.NoError(t, err)
	require.Len(t, files, 8)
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
INSERT INTO tasks (run, id, step, round, workflow, workflow_file, workflow_digest, start_state, reason, sdk_version, has_worktree, entry_key)
  VALUES (1, 'PRE-1', 'write', 1, 'feature', '.lgtm/workflows/feature.js', 'abc12345', 'write', 'existing task', 2, 0, '');
INSERT INTO visits (run, task, seq, step, round, entered, left_at, outcome, commit_sha, worktree)
  VALUES (1, 'PRE-1', 0, 'write', 1, '2026-12-01T00:01:00.000Z', '', '', '', '');
INSERT INTO visit_briefs (run, task, visit_seq, seq, kind, slot, role)
  VALUES (1, 'PRE-1', 0, 0, 'slot', 'dev', 'developer');
INSERT INTO task_workflow_modules (run, task, path, content)
  VALUES (1, 'PRE-1', 'feature.js', 'exports.description = "pre";');
INSERT INTO task_states (run, task, name, parent, kind, initial_state, seq) VALUES
  (1, 'PRE-1', 'write', '', 'agent', '', 0),
  (1, 'PRE-1', 'done', '', 'exit', '', 1);
INSERT INTO task_assignments (run, task, state, seq, slot, role)
  VALUES (1, 'PRE-1', 'write', 0, 'dev', 'developer');
INSERT INTO task_outcomes (run, task, state, seq, assignment_seq, name, meaning)
  VALUES (1, 'PRE-1', 'write', 0, 0, 'DONE', 'ready');
INSERT INTO task_transitions (run, task, from_state, idx, to_state, outcome)
  VALUES (1, 'PRE-1', 'write', 0, 'done', 'DONE');`)
	require.NoError(t, err)
	require.NoError(t, conn.Close())

	db, err := store.Open(path)
	require.NoError(t, err, "database at migration 8 must open cleanly under migration 9")
	defer db.Close()

	st, err := db.State(1)
	require.NoError(t, err)
	pre := st.Tasks["PRE-1"]
	require.NotNil(t, pre)
	assert.Equal(t, "write", pre.Step)
	assert.Equal(t, 1, pre.Round)
	assert.Empty(t, pre.Blockers)
	require.Len(t, pre.Visits, 1)
	require.Len(t, pre.Visits[0].Briefs, 1)

	snap, err := db.TaskSnapshot(1, "PRE-1")
	require.NoError(t, err)
	assert.Equal(t, "write", snap.Graph.StartStep)

	change(t, db, 1, func(tx *store.Tx) error {
		return tx.CreateTask("POST-1", unstartedTask("PRE-1"), sampleSnapshot(), nil)
	})
	st, err = db.State(1)
	require.NoError(t, err)
	assert.Equal(t, []string{"POST-1", "PRE-1"}, st.IDs())
	assert.Equal(t, []string{"PRE-1"}, st.Tasks["POST-1"].Blockers)
}
