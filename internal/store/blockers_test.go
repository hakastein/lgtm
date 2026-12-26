package store_test

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	sqlite "modernc.org/sqlite"

	"github.com/hakastein/lgtm/internal/pipeline"
	"github.com/hakastein/lgtm/internal/store"
)

func createBlocked(t *testing.T, db *store.DB, run int64, id string, blockers ...string) {
	t.Helper()
	change(t, db, run, func(tx *store.Tx) error {
		return tx.CreateTask(id, &pipeline.Task{StartStep: "write", Blockers: blockers}, sampleSnapshot(), nil)
	})
}

func endedTask() *pipeline.Task {
	task := firstStep(time.Now())
	task.Step, task.Round = "done", 0
	task.Visits[0].Outcome, task.Visits[0].Left = "DONE", time.Now()
	return task
}

func endTask(t *testing.T, db *store.DB, run int64, id string) {
	t.Helper()
	change(t, db, run, func(tx *store.Tx) error { return save(tx, id, endedTask()) })
}

func blockersOf(t *testing.T, db *store.DB, run int64, id string) []string {
	t.Helper()
	st, err := db.State(run)
	require.NoError(t, err)
	return st.Tasks[id].Blockers
}

func TestBlockersStayWithTheTaskUntilItIsDeleted(t *testing.T) {
	db := open(t)
	run := startRun(t, db)
	createTask(t, db, run, "A", nil)
	createTask(t, db, run, "B", nil)
	createBlocked(t, db, run, "NEXT", "B")

	change(t, db, run, func(tx *store.Tx) error { return tx.BlockTask("NEXT", []string{"A", "B"}) })
	assert.Equal(t, []string{"A", "B"}, blockersOf(t, db, run, "NEXT"))

	endTask(t, db, run, "A")
	endTask(t, db, run, "B")
	change(t, db, run, func(tx *store.Tx) error { return save(tx, "NEXT", firstStep(time.Now())) })
	assert.Equal(t, []string{"A", "B"}, blockersOf(t, db, run, "NEXT"), "a started task keeps its blockers")

	createTask(t, db, run, "C", nil)
	createBlocked(t, db, run, "LAST", "C")
	change(t, db, run, func(tx *store.Tx) error {
		if err := tx.DeleteTask("LAST"); err != nil {
			return err
		}
		return tx.DeleteTask("C")
	})
}

func TestAWriteFollowsTheStoredStateNotTheOneItsCallerRead(t *testing.T) {
	db := open(t)
	run := startRun(t, db)
	createTask(t, db, run, "ENDED", nil)
	endTask(t, db, run, "ENDED")
	createTask(t, db, run, "ACTIVE", nil)
	createBlocked(t, db, run, "NEXT", "ENDED")
	start := func(tx *store.Tx) error {
		return tx.ChangeTask("NEXT", func(task *pipeline.Task, blockers *pipeline.BlockerGraph) error {
			if err := blockers.CheckStart("NEXT"); err != nil {
				return err
			}
			*task = *firstStep(time.Now())
			return nil
		})
	}
	refused := func(want string, do func(tx *store.Tx) error) {
		t.Helper()
		assert.ErrorContains(t, db.Change(run, callAt("test", "NEXT"), do), want)
	}

	refused("does not exist", func(tx *store.Tx) error {
		return tx.CreateTask("NEW", &pipeline.Task{Blockers: []string{"TYPO"}}, sampleSnapshot(), nil)
	})
	change(t, db, run, func(tx *store.Tx) error { return tx.BlockTask("NEXT", []string{"ACTIVE"}) })
	refused("blocked by ACTIVE", start)
	refused("blocks NEXT", func(tx *store.Tx) error { return tx.DeleteTask("ACTIVE") })

	endTask(t, db, run, "ACTIVE")
	change(t, db, run, start)
	refused("already started", start)
	refused("already started", func(tx *store.Tx) error { return tx.BlockTask("NEXT", []string{"ACTIVE"}) })
}

func TestStateReadsOneSnapshotWhileAnotherConnectionCommits(t *testing.T) {
	db := open(t)
	run := startRun(t, db)
	createTask(t, db, run, "A", nil)

	var armed atomic.Bool
	sqlite.RegisterConnectionHook(func(conn sqlite.ExecQuerierContext, dsn string) error {
		if !strings.Contains(dsn, db.Path) {
			return nil
		}
		return conn.(sqlite.AuthorizerRegisterer).RegisterAuthorizer(func(action sqlite.AuthorizerActionCode, table, _, _, _ string) sqlite.AuthorizerReturnCode {
			// State has read tasks and is about to read visits.
			if action == sqlite.AuthRead && table == "visits" && armed.CompareAndSwap(true, false) {
				endTask(t, db, run, "A")
			}
			return sqlite.AuthorizerOK
		})
	})
	reader, err := store.Open(db.Path)
	require.NoError(t, err)
	defer reader.Close()

	armed.Store(true)
	st, err := reader.State(run)

	require.NoError(t, err)
	require.False(t, armed.Load(), "the other connection committed during the read")
	assert.Equal(t, "write", st.Tasks["A"].Step)
	assert.NotNil(t, st.Tasks["A"].CurrentVisit(), "the step and the visits come from the same moment")
}

func TestOpeningADatabaseAtMigration8LetsItsTasksBlockNewOnes(t *testing.T) {
	db := openMigratedFrom(t, 8)

	createBlocked(t, db, 1, "POST-1", "PRE-1")

	st, err := db.State(1)
	require.NoError(t, err)
	assert.Equal(t, "write", st.Tasks["PRE-1"].Step)
	assert.Empty(t, st.Tasks["PRE-1"].Blockers)
	assert.Equal(t, []string{"PRE-1"}, st.Tasks["POST-1"].Blockers)
}
