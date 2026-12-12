package store_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/settings"
	"github.com/hakastein/lgtm/internal/store"
)

func open(t *testing.T) *store.DB {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "lgtm.db"))
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	return db
}

func TestTheStateSurvivesAReload(t *testing.T) {
	db := open(t)
	run, err := db.StartRun("/repo", time.Now())
	require.NoError(t, err)
	s := &settings.Settings{ReviewRounds: 2, Pipeline: map[string][]string{"design": {"architect"}, "development": {"developer"}}}
	st, err := db.State(run)
	require.NoError(t, err)
	st.Task("T-1", s)
	task, err := st.Advance("T-1", "pass", s)
	require.NoError(t, err)
	require.NoError(t, db.SaveTask(run, "T-1", task))

	reloaded, err := db.State(run)

	require.NoError(t, err)
	got := reloaded.Tasks["T-1"]
	assert.Equal(t, "approval", got.Step)
	require.Len(t, got.Visits, 2)
	assert.Equal(t, "pass", got.Visits[0].Outcome)
	assert.WithinDuration(t, task.Visits[1].Entered, got.Visits[1].Entered, time.Millisecond)
	assert.True(t, got.Visits[1].Left.IsZero())
}

func TestARunBelongsToOneRepository(t *testing.T) {
	db := open(t)
	first, err := db.StartRun("/repo", time.Now())
	require.NoError(t, err)
	again, err := db.StartRun("/repo", time.Now())
	require.NoError(t, err)
	other, err := db.Run("/other")
	require.NoError(t, err)

	assert.Equal(t, first, again)
	assert.Zero(t, other)
}
