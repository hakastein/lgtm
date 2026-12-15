package store_test

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hakastein/smith/agent"
	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/machine"
	"github.com/hakastein/lgtm/internal/pipeline"
	"github.com/hakastein/lgtm/internal/settings"
	"github.com/hakastein/lgtm/internal/store"
)

func builtin(t *testing.T) *machine.Machine {
	t.Helper()
	repo := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(repo, settings.FileName), []byte("models: [m]\n"), 0o644))
	s, err := settings.Load(t.TempDir(), repo)
	require.NoError(t, err)
	return &s.Pipeline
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
	require.NoError(t, db.CreateTask(run, "T-1", pipeline.Start(m, time.Now()), nil))
	st, err := db.State(run)
	require.NoError(t, err)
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
	m := builtin(t)
	require.NoError(t, db.CreateTask(run, "T-1", pipeline.Start(m, time.Now()), nil))
	require.NoError(t, db.CreateTask(run, "T-2", pipeline.Start(m, time.Now()), nil))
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

// aDatabaseAtMigration4 holds what an LGTM that knew four migrations left: the run /repo with run values and the
// task T-1 with values, the run /other with run values and no task, and values of tasks that do not exist
// (as LGTM 0.7.0 left them when it stored a task's values and then refused the task).
func aDatabaseAtMigration4(t *testing.T) string {
	t.Helper()
	known := t.TempDir()
	files, err := filepath.Glob("migrations/0000[1-4]_*.sql")
	require.NoError(t, err)
	require.Len(t, files, 4)
	for _, f := range files {
		body, err := os.ReadFile(f)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(known, filepath.Base(f)), body, 0o644))
	}
	path := filepath.Join(t.TempDir(), "lgtm.db")
	raw, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	defer raw.Close()
	p, err := goose.NewProvider(goose.DialectSQLite3, raw, os.DirFS(known))
	require.NoError(t, err)
	_, err = p.Up(context.Background())
	require.NoError(t, err)
	_, err = raw.Exec(`
INSERT INTO runs (id, repo, started) VALUES (1, '/repo', '2026-12-01T00:00:00.000Z'), (2, '/other', '2026-12-01T00:00:00.000Z');
INSERT INTO tasks (run, id, step, round) VALUES (1, 'T-1', 'write', 1);
INSERT INTO visits (run, task, seq, step, round, entered, left_at, outcome) VALUES (1, 'T-1', 0, 'write', 1, '', '', '');
INSERT INTO settings_values (run, task, doc) VALUES
  (1, '', '{"models": ["run"]}'),
  (1, 'T-1', '{"models": ["task"]}'),
  (1, 'ghost', '{"models": ["left over"]}'),
  (2, '', '{"models": ["other run"]}'),
  (2, 'T-1', '{"models": ["a task of the other run, which has none"]}');`)
	require.NoError(t, err)
	return path
}

func TestOpeningADatabaseDropsValuesOfTasksThatDoNotExistAndKeepsTheRest(t *testing.T) {
	db, err := store.Open(aDatabaseAtMigration4(t))
	require.NoError(t, err)
	defer db.Close()

	runValues, err := db.Values(1, "")
	require.NoError(t, err)
	taskValues, err := db.Values(1, "T-1")
	require.NoError(t, err)
	ghost, err := db.Values(1, "ghost")
	require.NoError(t, err)
	otherRunValues, err := db.Values(2, "")
	require.NoError(t, err)
	otherRunTask, err := db.Values(2, "T-1")
	require.NoError(t, err)
	withValues, err := db.TasksWithValues(1)
	require.NoError(t, err)
	st, err := db.State(1)
	require.NoError(t, err)

	assert.JSONEq(t, `{"models": ["run"]}`, string(runValues), "the run's own values have no task and stay")
	assert.JSONEq(t, `{"models": ["task"]}`, string(taskValues))
	assert.Nil(t, ghost)
	assert.JSONEq(t, `{"models": ["other run"]}`, string(otherRunValues))
	assert.Nil(t, otherRunTask, "a task is looked up in its own run")
	assert.Equal(t, []string{"T-1"}, withValues)
	assert.Equal(t, []string{"T-1"}, st.IDs())
	assert.NoError(t, db.CreateTask(1, "ghost", firstStep(time.Now()), nil), "a task made later starts with no values")
	again, err := db.Values(1, "ghost")
	require.NoError(t, err)
	assert.Nil(t, again)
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

func ownPipeline(t *testing.T) *machine.Machine {
	t.Helper()
	repo := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(repo, settings.FileName), []byte(`models: [m]
roles:
  worker: {assignment: write}
  checker: {assignment: check}
pipeline:
  initial: write
  states:
    write: {meta: {roles: [worker]}, on: {DONE: check}}
    check: {meta: {roles: [checker]}, on: {PASS: done}}
    done: {type: final}
`), 0o644))
	s, err := settings.Load(t.TempDir(), repo)
	require.NoError(t, err)
	return &s.Pipeline
}

func firstStep(now time.Time) *pipeline.Task {
	return &pipeline.Task{Step: "write", Round: 1, Visits: []pipeline.Visit{{Step: "write", Round: 1, Entered: now}}}
}

func TestCreateTaskStoresTheTaskItsFirstVisitAndItsValuesTogether(t *testing.T) {
	db := open(t)
	run, err := db.StartRun("/repo", time.Now())
	require.NoError(t, err)
	now := time.Now()

	require.NoError(t, db.CreateTask(run, "T-1", firstStep(now), []byte(`{"models": ["x"]}`)))

	st, err := db.State(run)
	require.NoError(t, err)
	task := st.Tasks["T-1"]
	require.NotNil(t, task)
	assert.Equal(t, "write", task.Step)
	assert.Equal(t, 1, task.Round)
	require.Len(t, task.Visits, 1)
	assert.Equal(t, "write", task.Visits[0].Step)
	assert.WithinDuration(t, now, task.Visits[0].Entered, time.Millisecond)
	assert.Empty(t, task.Visits[0].Outcome)
	doc, err := db.Values(run, "T-1")
	require.NoError(t, err)
	assert.JSONEq(t, `{"models": ["x"]}`, string(doc))
}

func TestCreateTaskWithoutValuesStoresNone(t *testing.T) {
	db := open(t)
	run, err := db.StartRun("/repo", time.Now())
	require.NoError(t, err)

	require.NoError(t, db.CreateTask(run, "T-1", firstStep(time.Now()), nil))

	tasks, err := db.TasksWithValues(run)
	require.NoError(t, err)
	assert.Empty(t, tasks)
	doc, err := db.Values(run, "T-1")
	require.NoError(t, err)
	assert.Nil(t, doc)
}

func TestCreateTaskRefusesAnExistingIDAndChangesNothing(t *testing.T) {
	db := open(t)
	run, err := db.StartRun("/repo", time.Now())
	require.NoError(t, err)
	require.NoError(t, db.CreateTask(run, "T-1", firstStep(time.Now()), []byte(`{"models": ["x"]}`)))
	st, err := db.State(run)
	require.NoError(t, err)
	task, err := st.Advance("T-1", "DONE", ownPipeline(t))
	require.NoError(t, err)
	require.NoError(t, db.SaveTask(run, "T-1", task))

	err = db.CreateTask(run, "T-1", firstStep(time.Now()), []byte(`{"models": ["y"]}`))

	assert.EqualError(t, err, "task T-1 exists")
	st, err = db.State(run)
	require.NoError(t, err)
	assert.Equal(t, "check", st.Tasks["T-1"].Step)
	assert.Len(t, st.Tasks["T-1"].Visits, 2)
	doc, err := db.Values(run, "T-1")
	require.NoError(t, err)
	assert.JSONEq(t, `{"models": ["x"]}`, string(doc))
}

func TestTheSameIDIsAFreshTaskInAnotherRun(t *testing.T) {
	db := open(t)
	first, err := db.StartRun("/repo", time.Now())
	require.NoError(t, err)
	other, err := db.StartRun("/other", time.Now())
	require.NoError(t, err)
	require.NoError(t, db.CreateTask(first, "T-1", firstStep(time.Now()), nil))

	assert.NoError(t, db.CreateTask(other, "T-1", firstStep(time.Now()), nil))
}

func TestDeleteTaskRemovesTheTaskItsVisitsAndItsValuesAndNoOther(t *testing.T) {
	db := open(t)
	run, err := db.StartRun("/repo", time.Now())
	require.NoError(t, err)
	require.NoError(t, db.SetValues(run, "", []byte(`{"models": ["run"]}`)))
	require.NoError(t, db.CreateTask(run, "T-1", firstStep(time.Now()), []byte(`{"models": ["x"]}`)))
	require.NoError(t, db.CreateTask(run, "T-2", firstStep(time.Now()), []byte(`{"models": ["y"]}`)))

	require.NoError(t, db.DeleteTask(run, "T-1"))

	st, err := db.State(run)
	require.NoError(t, err)
	assert.Equal(t, []string{"T-2"}, st.IDs())
	assert.Len(t, st.Tasks["T-2"].Visits, 1)
	tasks, err := db.TasksWithValues(run)
	require.NoError(t, err)
	assert.Equal(t, []string{"T-2"}, tasks)
	doc, err := db.Values(run, "T-1")
	require.NoError(t, err)
	assert.Nil(t, doc)
	runDoc, err := db.Values(run, "")
	require.NoError(t, err)
	assert.JSONEq(t, `{"models": ["run"]}`, string(runDoc))
	assert.NoError(t, db.CreateTask(run, "T-1", firstStep(time.Now()), nil), "the ID is free again")
}

func TestTheReaderSeesWhatTheWritesStored(t *testing.T) {
	db := open(t)
	run, err := db.StartRun("/repo", time.Now())
	require.NoError(t, err)
	require.NoError(t, db.SetValues(run, "", []byte(`{"models": ["run"]}`)))
	require.NoError(t, db.CreateTask(run, "T-1", firstStep(time.Now()), []byte(`{"models": ["x"]}`)))
	require.NoError(t, db.Call(run, time.Now(), "task create", "T-1", "claude", "s1"))
	var reader *store.Reader = db.Reader

	found, err := reader.Run("/repo")
	require.NoError(t, err)
	repo, err := reader.RunRepo(run)
	require.NoError(t, err)
	st, err := reader.State(run)
	require.NoError(t, err)
	doc, err := reader.Values(run, "")
	require.NoError(t, err)
	tasks, err := reader.TasksWithValues(run)
	require.NoError(t, err)
	caller, err := reader.Caller(run, "claude", "s1")
	require.NoError(t, err)
	stranger, err := reader.Caller(run, "claude", "s2")
	require.NoError(t, err)

	assert.Equal(t, run, found)
	assert.Equal(t, "/repo", repo)
	assert.Equal(t, []string{"T-1"}, st.IDs())
	assert.JSONEq(t, `{"models": ["run"]}`, string(doc))
	assert.Equal(t, []string{"T-1"}, tasks)
	assert.True(t, caller)
	assert.False(t, stranger)
}
