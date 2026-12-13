package store_test

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/hakastein/smith/agent"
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

func TestAFailedReadingKeepsTheWindowsReadBefore(t *testing.T) {
	db := open(t)
	t0 := time.Now()
	read := &agent.Limits{Windows: map[string]agent.Window{"seven_day": {UsedPercent: 87}}}
	require.NoError(t, db.SaveSubscription("claude", t0, read, nil))
	require.NoError(t, db.SaveSubscription("claude", t0.Add(time.Minute), nil, errors.New("offline")))

	sub, err := db.Subscription("claude")

	require.NoError(t, err)
	assert.Equal(t, "offline", sub.Error)
	assert.WithinDuration(t, t0.Add(time.Minute), sub.Checked, time.Millisecond)
	assert.Equal(t, 87.0, sub.Limits.Windows["seven_day"].UsedPercent)
}

func TestARunAndEachOfItsTasksKeepAnOverride(t *testing.T) {
	db := open(t)
	run, err := db.StartRun("/repo", time.Now())
	require.NoError(t, err)
	require.NoError(t, db.SetOverride(run, "", []byte(`{"review-rounds": 3}`)))
	require.NoError(t, db.SetOverride(run, "T-1", []byte(`{"models": ["opus high"]}`)))
	require.NoError(t, db.SetOverride(run, "T-2", []byte(`{}`)))
	require.NoError(t, db.SetOverride(run, "T-2", nil))

	runPatch, err := db.Override(run, "")
	require.NoError(t, err)
	tasks, err := db.OverriddenTasks(run)
	require.NoError(t, err)

	assert.JSONEq(t, `{"review-rounds": 3}`, string(runPatch))
	assert.Equal(t, []string{"T-1"}, tasks)
}
