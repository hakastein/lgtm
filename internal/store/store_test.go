package store_test

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hakastein/smith/agent"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/machine"
	"github.com/hakastein/lgtm/internal/settings"
	"github.com/hakastein/lgtm/internal/store"
)

func builtin(t *testing.T) *machine.Machine {
	t.Helper()
	repo := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(repo, settings.FileName), []byte("models: [m]\n"), 0o644))
	s, err := settings.Load(t.TempDir(), repo)
	require.NoError(t, err)
	return s.Machine()
}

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
	m := builtin(t)
	st, err := db.State(run)
	require.NoError(t, err)
	st.Task("T-1", m)
	task, err := st.Advance("T-1", "DONE", m)
	require.NoError(t, err)
	require.NoError(t, db.SaveTask(run, "T-1", task))

	reloaded, err := db.State(run)

	require.NoError(t, err)
	got := reloaded.Tasks["T-1"]
	assert.Equal(t, "design-review", got.Step)
	require.Len(t, got.Visits, 2)
	assert.Equal(t, "DONE", got.Visits[0].Outcome)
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

func TestARunAndEachOfItsTasksKeepTheirValues(t *testing.T) {
	db := open(t)
	run, err := db.StartRun("/repo", time.Now())
	require.NoError(t, err)
	require.NoError(t, db.SetValues(run, "", []byte(`{"models": ["sonnet high"]}`)))
	require.NoError(t, db.SetValues(run, "T-1", []byte(`{"models": ["opus high"]}`)))
	require.NoError(t, db.SetValues(run, "T-2", []byte(`{}`)))
	require.NoError(t, db.SetValues(run, "T-2", nil))

	runDoc, err := db.Values(run, "")
	require.NoError(t, err)
	tasks, err := db.TasksWithValues(run)
	require.NoError(t, err)

	assert.JSONEq(t, `{"models": ["sonnet high"]}`, string(runDoc))
	assert.Equal(t, []string{"T-1"}, tasks)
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
	assert.NoError(t, db.SetValues(run, "", []byte(`{}`)))
}

func TestATaskOfLgtm040GoesOnWithEvents(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lgtm.db")
	schema, err := os.ReadFile("migrations/00001_runs_and_usage.sql")
	require.NoError(t, err)
	old, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	_, err = old.Exec(string(schema) + `PRAGMA user_version = 1;
INSERT INTO runs (id, repo, started) VALUES (1, '/repo', '2026-12-01T00:00:00.000Z');
INSERT INTO tasks (run, id, step, round, from_step) VALUES (1, 'T-1', 'gate', 2, 'review');
INSERT INTO visits (run, task, seq, step, round, entered, left_at, outcome) VALUES
  (1, 'T-1', 0, 'design', 0, '', '', 'pass'),
  (1, 'T-1', 1, 'design-review', 0, '', '', 'pass'),
  (1, 'T-1', 2, 'approval', 0, '', '', 'pass'),
  (1, 'T-1', 3, 'development', 0, '', '', 'pass'),
  (1, 'T-1', 4, 'review', 1, '', '', 'fix'),
  (1, 'T-1', 5, 'development', 1, '', '', 'pass'),
  (1, 'T-1', 6, 'review', 2, '', '', 'fix'),
  (1, 'T-1', 7, 'gate', 2, '', '', '');`)
	require.NoError(t, err)
	require.NoError(t, old.Close())

	db, err := store.Open(path)
	require.NoError(t, err)
	defer db.Close()
	st, err := db.State(1)
	require.NoError(t, err)

	task := st.Tasks["T-1"]
	assert.Equal(t, "review-gate", task.Step)
	assert.Equal(t, 1, task.Round)
	var outcomes []string
	for _, v := range task.Visits {
		outcomes = append(outcomes, v.Step+" "+v.Outcome)
	}
	assert.Equal(t, []string{"design DONE", "design-review DONE", "approval APPROVED", "development DONE",
		"review NEEDS_FIX", "development DONE", "review NEEDS_FIX", "review-gate "}, outcomes)
	assert.Equal(t, 2, task.Visits[6].Round)
	next, err := st.Advance("T-1", "NEEDS_FIX", builtin(t))
	require.NoError(t, err)
	assert.Equal(t, "development", next.Step)
}

func TestAPipelineStoredBeforeWorkflowsComesBackAsTheTaskWorkflow(t *testing.T) {
	design := `{"initial": "design", "states": {"design": {"meta": {"roles": ["architect"]}, "on": {"DONE": "done"}}, "done": {"type": "final"}}}`
	plan := `{"initial": "plan", "states": {"plan": {"meta": {"roles": ["architect"]}, "on": {"DONE": "done"}}, "done": {"type": "final"}}}`
	stored := map[string]string{
		"":    `{"models": ["m"], "pipeline": ` + design + `}`,
		"T-1": `{"pipeline": ` + plan + `}`,
		"T-3": `{"pipeline": null, "roles": {"architect": {"models": ["a"]}}}`,
		"T-4": `{"pipeline": {}}`,
		"T-5": `{"pipeline": "design", "models": ["a"]}`,
		"T-6": `{"pipeline": ["design"]}`,
	}
	path := filepath.Join(t.TempDir(), "lgtm.db")
	db, err := store.Open(path)
	require.NoError(t, err)
	run, err := db.StartRun("/repo", time.Now())
	require.NoError(t, err)
	for task, doc := range stored {
		require.NoError(t, db.SetValues(run, task, []byte(doc)))
	}
	_, err = db.Exec("DELETE FROM goose_db_version WHERE version_id > 3")
	require.NoError(t, err)
	require.NoError(t, db.Close())

	db, err = store.Open(path)
	require.NoError(t, err)
	defer db.Close()
	docs := map[string][]byte{}
	for task := range stored {
		docs[task], err = db.Values(run, task)
		require.NoError(t, err)
	}

	assert.JSONEq(t, `{"models": ["m"], "workflows": {"task": `+design+`}}`, string(docs[""]))
	assert.JSONEq(t, `{"workflows": {"task": `+plan+`}}`, string(docs["T-1"]))
	assert.JSONEq(t, `{"roles": {"architect": {"models": ["a"]}}}`, string(docs["T-3"]), "a null pipeline is removed")
	assert.JSONEq(t, `{}`, string(docs["T-4"]), "an empty pipeline is removed")
	assert.JSONEq(t, `{"models": ["a"]}`, string(docs["T-5"]), "a pipeline that is a string is removed")
	assert.JSONEq(t, `{}`, string(docs["T-6"]), "a pipeline that is an array is removed")

	repo := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(repo, settings.FileName), []byte("models: [m]\n"), 0o644))
	s, err := settings.Load(t.TempDir(), repo, settings.Layer{Source: "run", Doc: docs[""]}, settings.Layer{Source: "task T-1", Doc: docs["T-1"]})
	require.NoError(t, err)
	assert.Equal(t, []string{"plan", "done"}, s.Workflows["task"].Order(), "the doc loads as a layer")
}

func TestADatabaseOfANewerLgtmIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lgtm.db")
	db, err := store.Open(path)
	require.NoError(t, err)
	_, err = db.Exec("INSERT INTO goose_db_version (version_id, is_applied) VALUES (99, 1)")
	require.NoError(t, err)
	require.NoError(t, db.Close())

	_, err = store.Open(path)

	assert.ErrorContains(t, err, "update LGTM")
}
