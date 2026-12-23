package store_test

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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
	createTask(t, db, run, "A", nil)
	createTask(t, db, run, "B", nil)
	createTask(t, db, run, "C", nil)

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

	// AddBlockers inside a transaction is idempotent on existing blockers and visible via tx.State().
	change(t, db, run, func(tx *store.Tx) error {
		before, err := tx.State()
		if err != nil {
			return err
		}
		assert.Equal(t, []string{"A", "C"}, before.Tasks["D"].Blockers)
		if err := tx.AddBlockers("D", []string{"B", "A"}); err != nil {
			return err
		}
		after, err := tx.State()
		if err != nil {
			return err
		}
		assert.Equal(t, []string{"A", "B", "C"}, after.Tasks["D"].Blockers)
		return nil
	})

	// Starting D via SaveTask preserves its stored blockers.
	now := time.Now().UTC().Truncate(time.Millisecond)
	dStarted := firstStep(now)
	dStarted.Blockers = []string{"A", "B", "C"}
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
	assert.Equal(t, []string{"A", "B", "C"}, got.Blockers, "SaveTask must preserve task_blockers rows")
}

func TestTaskBlockersForeignKeysAndSelfBlockConstraint(t *testing.T) {
	db := open(t)
	run := startRun(t, db)
	createTask(t, db, run, "A", nil)
	change(t, db, run, func(tx *store.Tx) error {
		return tx.CreateTask("B", unstartedTask("A"), sampleSnapshot(), nil)
	})

	// CHECK (task != blocker) rejects self-block at the database layer.
	err := db.Change(run, callAt("task block", "A"), func(tx *store.Tx) error {
		return tx.AddBlockers("A", []string{"A"})
	})
	require.Error(t, err, "self-block must violate schema CHECK constraint")

	// Foreign key on (run, blocker) rejects unknown blockers at the database layer.
	err = db.Change(run, callAt("task block", "B"), func(tx *store.Tx) error {
		return tx.AddBlockers("B", []string{"NO-SUCH"})
	})
	require.Error(t, err, "unknown blocker must violate schema foreign key")

	// ON DELETE RESTRICT refuses deleting a task that blocks another and rolls back cleanly.
	err = db.Change(run, callAt("task delete", "A"), func(tx *store.Tx) error {
		return tx.DeleteTask("A")
	})
	require.Error(t, err, "deleting a blocking task must violate ON DELETE RESTRICT")

	st, err := db.State(run)
	require.NoError(t, err)
	assert.Equal(t, []string{"A", "B"}, st.IDs())
	assert.Equal(t, []string{"A"}, st.Tasks["B"].Blockers)

	// ON DELETE CASCADE deletes a blocked task and cleans up its task_blockers rows.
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

func TestConcurrentTxStateSeesCommittedBlockersUnderWriteLock(t *testing.T) {
	db := open(t)
	run := startRun(t, db)
	createTask(t, db, run, "ROOT", nil)
	change(t, db, run, func(tx *store.Tx) error {
		if err := tx.CreateTask("A", unstartedTask("ROOT"), sampleSnapshot(), nil); err != nil {
			return err
		}
		return tx.CreateTask("B", unstartedTask("ROOT"), sampleSnapshot(), nil)
	})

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

	db2, err := store.Open(db.Path)
	require.NoError(t, err)
	defer db2.Close()

	g2Started := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		pre, err := db2.State(run)
		if err != nil {
			errs[1] = err
			close(g2Started)
			return
		}
		assert.Equal(t, []string{"ROOT"}, pre.Tasks["A"].Blockers)
		close(g2Started)

		errs[1] = db2.Change(run, callAt("task block", "B"), func(tx *store.Tx) error {
			if !g1Wrote.Load() {
				g2EnteredBeforeG1Commit.Store(true)
			}
			fresh, err := tx.State()
			if err != nil {
				return err
			}
			g2SawBlockers = append([]string(nil), fresh.Tasks["A"].Blockers...)
			_, g2CycleErr = fresh.CheckBlockers("B", []string{"A"})
			return g2CycleErr
		})
	}()

	<-g2Started
	time.Sleep(50 * time.Millisecond)
	releaseG1Fn()
	wg.Wait()

	require.NoError(t, errs[0])
	assert.False(t, g2EnteredBeforeG1Commit.Load(), "second transaction must serialize after first commits")
	assert.Equal(t, []string{"B", "ROOT"}, g2SawBlockers, "tx.State() inside serialized db.Change must see A's new blocker B")
	require.Error(t, g2CycleErr, "checking B --blocked-by A against fresh tx.State() must catch the concurrent cycle")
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

	// New blocked tasks can depend on pre-existing migrated tasks.
	change(t, db, 1, func(tx *store.Tx) error {
		return tx.CreateTask("POST-1", unstartedTask("PRE-1"), sampleSnapshot(), nil)
	})
	st, err = db.State(1)
	require.NoError(t, err)
	assert.Equal(t, []string{"POST-1", "PRE-1"}, st.IDs())
	assert.Equal(t, []string{"PRE-1"}, st.Tasks["POST-1"].Blockers)
}
