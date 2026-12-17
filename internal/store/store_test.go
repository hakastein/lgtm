package store_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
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

func open(t *testing.T) *store.DB {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "lgtm.db"))
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	return db
}

func callAt(command, task string) store.Call {
	return store.Call{Time: time.Now(), Command: command, Task: task, Driver: "claude", Session: "s1"}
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

func createTask(t *testing.T, db *store.DB, run int64, id string, values []byte) {
	t.Helper()
	change(t, db, run, func(tx *store.Tx) error { return tx.CreateTask(id, firstStep(time.Now()), values) })
}

func setValues(t *testing.T, db *store.DB, run int64, task string, doc []byte) {
	t.Helper()
	change(t, db, run, func(tx *store.Tx) error { return tx.SetValues(task, doc) })
}

// raw opens the database file of db on a connection of its own, to read and set up what no interface of the store does.
func raw(t *testing.T, db *store.DB) *sql.DB {
	t.Helper()
	conn, err := sql.Open("sqlite", "file:"+db.Path+"?_pragma=busy_timeout(10000)")
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })
	return conn
}

// dump is every row of the tables of the domain's state, to compare before and after.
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

func TestTheStateSurvivesAReload(t *testing.T) {
	db := open(t)
	run := startRun(t, db)
	m := ownPipeline(t)
	require.NoError(t, db.Change(run, callAt("task create", "T-1"), func(tx *store.Tx) error {
		return tx.CreateTask("T-1", pipeline.Start(m, time.Now()), nil)
	}))
	st, err := db.State(run)
	require.NoError(t, err)
	task, err := st.Advance("T-1", "DONE", m, nil)
	require.NoError(t, err)
	require.NoError(t, db.Change(run, callAt("task advance", "T-1"), func(tx *store.Tx) error { return tx.SaveTask("T-1", task) }))

	reloaded, err := db.State(run)

	require.NoError(t, err)
	got := reloaded.Tasks["T-1"]
	assert.Equal(t, "check", got.Step)
	require.Len(t, got.Visits, 2)
	assert.Equal(t, "DONE", got.Visits[0].Outcome)
	assert.WithinDuration(t, task.Visits[1].Entered, got.Visits[1].Entered, time.Millisecond)
	assert.True(t, got.Visits[1].Left.IsZero())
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
	setValues(t, db, first, "", []byte(`{"models": ["x"]}`))

	again, err := db.StartRun("/repo", store.Call{Time: time.Now(), Command: "run start", Driver: "claude", Session: "s2"})

	require.NoError(t, err)
	assert.Equal(t, first, again)
	started, err := db.Started(first)
	require.NoError(t, err)
	assert.WithinDuration(t, t0, started, time.Millisecond, "the second start leaves the first one's time")
	st, err := db.State(first)
	require.NoError(t, err)
	assert.Equal(t, []string{"T-1"}, st.IDs())
	values, err := db.StoredValues(first)
	require.NoError(t, err)
	assert.JSONEq(t, `{"models": ["x"]}`, string(values.Run))
	var runs, calls int
	require.NoError(t, raw(t, db).QueryRow("SELECT (SELECT count(*) FROM runs), (SELECT count(*) FROM calls WHERE command = 'run start')").Scan(&runs, &calls))
	assert.Equal(t, 1, runs)
	assert.Equal(t, 2, calls)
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
	assert.WithinDuration(t, t0.Add(time.Minute), sub.Checked, time.Millisecond)
	assert.Equal(t, 87.0, sub.Limits.Windows["seven_day"].UsedPercent)
}

func TestARunAndEachOfItsTasksKeepTheirValues(t *testing.T) {
	db := open(t)
	run := startRun(t, db)
	other, err := db.StartRun("/other", callAt("run start", ""))
	require.NoError(t, err)
	createTask(t, db, run, "T-1", nil)
	createTask(t, db, run, "T-2", nil)
	setValues(t, db, run, "", []byte(`{"models": ["sonnet high"]}`))
	setValues(t, db, run, "T-1", []byte(`{"models": ["opus high"]}`))
	setValues(t, db, run, "T-2", []byte(`{}`))
	setValues(t, db, run, "T-2", nil)
	setValues(t, db, other, "", []byte(`{"models": ["of the other run"]}`))

	values, err := db.StoredValues(run)

	require.NoError(t, err)
	assert.JSONEq(t, `{"models": ["sonnet high"]}`, string(values.Run))
	require.Len(t, values.Tasks, 1, "T-2's values were removed")
	assert.JSONEq(t, `{"models": ["opus high"]}`, string(values.Tasks["T-1"]))
}

func TestAChangeReplacesTheValuesItIsGivenAgain(t *testing.T) {
	db := open(t)
	run := startRun(t, db)
	setValues(t, db, run, "", []byte(`{"models": ["a"]}`))
	setValues(t, db, run, "", []byte(`{"models": ["b"]}`))

	values, err := db.StoredValues(run)

	require.NoError(t, err)
	assert.JSONEq(t, `{"models": ["b"]}`, string(values.Run))
}

func TestAnEmptyRunHasNoValues(t *testing.T) {
	db := open(t)
	run := startRun(t, db)
	createTask(t, db, run, "T-1", nil)

	values, err := db.StoredValues(run)

	require.NoError(t, err)
	assert.Nil(t, values.Run)
	assert.Empty(t, values.Tasks)
	assert.Empty(t, values.Layers("T-1"))
}

func TestARunWithValuesOnlyForATaskHasNoDocumentOfItsOwn(t *testing.T) {
	db := open(t)
	run := startRun(t, db)
	createTask(t, db, run, "T-1", []byte(`{"models": ["x"]}`))

	values, err := db.StoredValues(run)

	require.NoError(t, err)
	assert.Nil(t, values.Run)
	assert.JSONEq(t, `{"models": ["x"]}`, string(values.Tasks["T-1"]))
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
	next, err := st.Advance("T-1", "NEEDS_FIX", migratedPipeline(t), nil)
	require.NoError(t, err)
	assert.Equal(t, "development", next.Step)
}

func migratedPipeline(t *testing.T) *machine.Machine {
	t.Helper()
	repo := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(repo, settings.FileName), []byte(`models: [m]
worktree: .wt/{id}
prices: prices.json
roles:
  worker: {assignment: develop}
pipeline:
  initial: review-gate
  states:
    review-gate: {meta: {by: owner}, on: {NEEDS_FIX: development, PASS: done}}
    development: {meta: {roles: [worker]}, on: {DONE: done}}
    done: {type: final}
`), 0o644))
	s, err := settings.Load(t.TempDir(), repo)
	require.NoError(t, err)
	return &s.Pipeline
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

	values, err := db.StoredValues(1)
	require.NoError(t, err)
	other, err := db.StoredValues(2)
	require.NoError(t, err)
	st, err := db.State(1)
	require.NoError(t, err)

	assert.JSONEq(t, `{"models": ["run"]}`, string(values.Run), "the run's own values have no task and stay")
	require.Len(t, values.Tasks, 1, "the values of the task that does not exist are gone")
	assert.JSONEq(t, `{"models": ["task"]}`, string(values.Tasks["T-1"]))
	assert.JSONEq(t, `{"models": ["other run"]}`, string(other.Run))
	assert.Empty(t, other.Tasks, "a task is looked up in its own run")
	assert.Equal(t, []string{"T-1"}, st.IDs())
	change(t, db, 1, func(tx *store.Tx) error { return tx.CreateTask("ghost", firstStep(time.Now()), nil) })
	again, err := db.StoredValues(1)
	require.NoError(t, err)
	assert.NotContains(t, again.Tasks, "ghost", "a task made later starts with no values")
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

func ownPipeline(t *testing.T) *machine.Machine {
	t.Helper()
	repo := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(repo, settings.FileName), []byte(`models: [m]
worktree: .wt/{id}
prices: prices.json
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
	run := startRun(t, db)
	now := time.Now()

	change(t, db, run, func(tx *store.Tx) error { return tx.CreateTask("T-1", firstStep(now), []byte(`{"models": ["x"]}`)) })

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
	values, err := db.StoredValues(run)
	require.NoError(t, err)
	assert.JSONEq(t, `{"models": ["x"]}`, string(values.Tasks["T-1"]))
}

func TestCreateTaskWithoutValuesStoresNone(t *testing.T) {
	db := open(t)
	run := startRun(t, db)

	createTask(t, db, run, "T-1", nil)

	values, err := db.StoredValues(run)
	require.NoError(t, err)
	assert.Empty(t, values.Tasks)
}

func TestCreateTaskRefusesAnExistingIDAndChangesNothing(t *testing.T) {
	db := open(t)
	run := startRun(t, db)
	createTask(t, db, run, "T-1", []byte(`{"models": ["x"]}`))
	st, err := db.State(run)
	require.NoError(t, err)
	task, err := st.Advance("T-1", "DONE", ownPipeline(t), nil)
	require.NoError(t, err)
	change(t, db, run, func(tx *store.Tx) error { return tx.SaveTask("T-1", task) })
	before := dump(t, raw(t, db))

	err = db.Change(run, callAt("task create", "T-1"), func(tx *store.Tx) error {
		return tx.CreateTask("T-1", firstStep(time.Now()), []byte(`{"models": ["y"]}`))
	})

	assert.EqualError(t, err, "task T-1 exists")
	assert.Equal(t, before, dump(t, raw(t, db)), "the task, its visits, its values and the calls are as they were")
	st, err = db.State(run)
	require.NoError(t, err)
	assert.Equal(t, "check", st.Tasks["T-1"].Step)
	assert.Len(t, st.Tasks["T-1"].Visits, 2)
	values, err := db.StoredValues(run)
	require.NoError(t, err)
	assert.JSONEq(t, `{"models": ["x"]}`, string(values.Tasks["T-1"]))
}

func TestTheSameIDIsAFreshTaskInAnotherRun(t *testing.T) {
	db := open(t)
	first := startRun(t, db)
	other, err := db.StartRun("/other", callAt("run start", ""))
	require.NoError(t, err)
	createTask(t, db, first, "T-1", nil)

	assert.NoError(t, db.Change(other, callAt("task create", "T-1"), func(tx *store.Tx) error {
		return tx.CreateTask("T-1", firstStep(time.Now()), nil)
	}))
}

func TestDeleteTaskRemovesTheTaskItsVisitsAndItsValuesAndNoOther(t *testing.T) {
	db := open(t)
	run := startRun(t, db)
	setValues(t, db, run, "", []byte(`{"models": ["run"]}`))
	createTask(t, db, run, "T-1", []byte(`{"models": ["x"]}`))
	createTask(t, db, run, "T-2", []byte(`{"models": ["y"]}`))

	change(t, db, run, func(tx *store.Tx) error { return tx.DeleteTask("T-1") })

	st, err := db.State(run)
	require.NoError(t, err)
	assert.Equal(t, []string{"T-2"}, st.IDs())
	assert.Len(t, st.Tasks["T-2"].Visits, 1)
	values, err := db.StoredValues(run)
	require.NoError(t, err)
	assert.JSONEq(t, `{"models": ["run"]}`, string(values.Run))
	require.Len(t, values.Tasks, 1)
	assert.JSONEq(t, `{"models": ["y"]}`, string(values.Tasks["T-2"]))
	var visits int
	require.NoError(t, raw(t, db).QueryRow("SELECT count(*) FROM visits WHERE task = 'T-1'").Scan(&visits))
	assert.Zero(t, visits)
	createTask(t, db, run, "T-1", nil)
}

func TestAChangeStoresItsWritesAndItsCallTogether(t *testing.T) {
	db := open(t)
	run := startRun(t, db)
	at := time.Now().Add(time.Minute)

	err := db.Change(run, store.Call{Time: at, Command: "task create", Task: "T-1", Driver: "codex", Session: "s9"}, func(tx *store.Tx) error {
		if err := tx.CreateTask("T-1", firstStep(at), nil); err != nil {
			return err
		}
		return tx.SetValues("", []byte(`{"models": ["x"]}`))
	})

	require.NoError(t, err)
	st, err := db.State(run)
	require.NoError(t, err)
	assert.Equal(t, []string{"T-1"}, st.IDs())
	values, err := db.StoredValues(run)
	require.NoError(t, err)
	assert.JSONEq(t, `{"models": ["x"]}`, string(values.Run))
	var command, task, driver, session, stamp string
	require.NoError(t, raw(t, db).QueryRow("SELECT command, task, driver, session, time FROM calls WHERE session = 's9'").Scan(&command, &task, &driver, &session, &stamp))
	assert.Equal(t, []string{"task create", "T-1", "codex", "s9", store.FormatTime(at)}, []string{command, task, driver, session, stamp})
	caller, err := db.Caller(run, "codex", "s9")
	require.NoError(t, err)
	assert.True(t, caller)
}

func TestAChangeThatWritesNothingStillRecordsItsCall(t *testing.T) {
	db := open(t)
	run := startRun(t, db)

	require.NoError(t, db.Change(run, store.Call{Time: time.Now(), Command: "config unset", Driver: "codex", Session: "s9"}, func(*store.Tx) error { return nil }))

	caller, err := db.Caller(run, "codex", "s9")
	require.NoError(t, err)
	assert.True(t, caller)
}

// aRunWithTwoTasks is a database with run values, T-1 with values and T-2 without.
func aRunWithTwoTasks(t *testing.T) (*store.DB, int64) {
	t.Helper()
	db := open(t)
	run := startRun(t, db)
	setValues(t, db, run, "", []byte(`{"models": ["run"]}`))
	createTask(t, db, run, "T-1", []byte(`{"models": ["one"]}`))
	createTask(t, db, run, "T-2", nil)
	return db, run
}

func refuseCalls(t *testing.T, conn *sql.DB) {
	t.Helper()
	_, err := conn.Exec("CREATE TRIGGER no_calls BEFORE INSERT ON calls BEGIN SELECT RAISE(ABORT, 'no calls'); END")
	require.NoError(t, err)
}

func TestAChangeWhoseCallCannotBeRecordedLeavesNothingBehindAndCanBeRepeated(t *testing.T) {
	m := ownPipeline(t)
	writes := map[string]func(t *testing.T, tx *store.Tx, advanced *pipeline.Task) error{
		"CreateTask": func(t *testing.T, tx *store.Tx, _ *pipeline.Task) error {
			return tx.CreateTask("T-3", firstStep(time.Now()), []byte(`{"models": ["three"]}`))
		},
		"SaveTask": func(t *testing.T, tx *store.Tx, advanced *pipeline.Task) error { return tx.SaveTask("T-2", advanced) },
		"DeleteTask": func(t *testing.T, tx *store.Tx, _ *pipeline.Task) error {
			return tx.DeleteTask("T-1")
		},
		"SetValues": func(t *testing.T, tx *store.Tx, _ *pipeline.Task) error {
			return tx.SetValues("", []byte(`{"models": ["changed"]}`))
		},
		"SetValues of a task": func(t *testing.T, tx *store.Tx, _ *pipeline.Task) error { return tx.SetValues("T-1", nil) },
	}
	for name, write := range writes {
		t.Run(name, func(t *testing.T) {
			db, run := aRunWithTwoTasks(t)
			st, err := db.State(run)
			require.NoError(t, err)
			advanced, err := st.Advance("T-2", "DONE", m, nil)
			require.NoError(t, err)
			conn := raw(t, db)
			before := dump(t, conn)
			refuseCalls(t, conn)
			do := func(tx *store.Tx) error { return write(t, tx, advanced) }

			err = db.Change(run, callAt("test", ""), do)

			require.Error(t, err)
			assert.Contains(t, err.Error(), "no calls")
			assert.Equal(t, before, dump(t, conn))

			_, err = conn.Exec("DROP TRIGGER no_calls")
			require.NoError(t, err)
			assert.NoError(t, db.Change(run, callAt("test", ""), do), "the command can be repeated")
			assert.NotEqual(t, before, dump(t, conn))
		})
	}
}

func TestAnErrorOfTheChangeRollsBackEveryWriteAndItsCall(t *testing.T) {
	db, run := aRunWithTwoTasks(t)
	conn := raw(t, db)
	before := dump(t, conn)
	boom := errors.New("boom")

	err := db.Change(run, callAt("test", "T-3"), func(tx *store.Tx) error {
		if err := tx.CreateTask("T-3", firstStep(time.Now()), []byte(`{"models": ["three"]}`)); err != nil {
			return err
		}
		if err := tx.SetValues("", []byte(`{"models": ["changed"]}`)); err != nil {
			return err
		}
		if err := tx.DeleteTask("T-1"); err != nil {
			return err
		}
		return boom
	})

	assert.ErrorIs(t, err, boom)
	assert.Equal(t, before, dump(t, conn))
}

func TestAWriteThatFailsRollsBackTheWritesBeforeIt(t *testing.T) {
	db, run := aRunWithTwoTasks(t)
	conn := raw(t, db)
	before := dump(t, conn)

	err := db.Change(run, callAt("test", "T-2"), func(tx *store.Tx) error {
		if err := tx.SetValues("", []byte(`{"models": ["changed"]}`)); err != nil {
			return err
		}
		return tx.CreateTask("T-2", firstStep(time.Now()), nil)
	})

	assert.EqualError(t, err, "task T-2 exists")
	assert.Equal(t, before, dump(t, conn))
}

func TestStartingARunWhoseCallCannotBeRecordedLeavesNoRun(t *testing.T) {
	db := open(t)
	conn := raw(t, db)
	before := dump(t, conn)
	refuseCalls(t, conn)

	_, err := db.StartRun("/repo", callAt("run start", ""))

	require.Error(t, err)
	assert.Contains(t, err.Error(), "no calls")
	assert.Equal(t, before, dump(t, conn))
	run, err := db.Run("/repo")
	require.NoError(t, err)
	assert.Zero(t, run)

	_, err = conn.Exec("DROP TRIGGER no_calls")
	require.NoError(t, err)
	started, err := db.StartRun("/repo", callAt("run start", ""))
	require.NoError(t, err)
	assert.NotZero(t, started, "the command can be repeated")
}

func TestTheReaderSeesWhatTheChangesStored(t *testing.T) {
	db := open(t)
	run := startRun(t, db)
	setValues(t, db, run, "", []byte(`{"models": ["run"]}`))
	createTask(t, db, run, "T-1", []byte(`{"models": ["x"]}`))
	var reader *store.Reader = db.Reader

	found, err := reader.Run("/repo")
	require.NoError(t, err)
	repo, err := reader.RunRepo(run)
	require.NoError(t, err)
	st, err := reader.State(run)
	require.NoError(t, err)
	values, err := reader.StoredValues(run)
	require.NoError(t, err)
	caller, err := reader.Caller(run, "claude", "s1")
	require.NoError(t, err)
	stranger, err := reader.Caller(run, "claude", "s2")
	require.NoError(t, err)

	assert.Equal(t, run, found)
	assert.Equal(t, "/repo", repo)
	assert.Equal(t, []string{"T-1"}, st.IDs())
	assert.JSONEq(t, `{"models": ["run"]}`, string(values.Run))
	assert.JSONEq(t, `{"models": ["x"]}`, string(values.Tasks["T-1"]))
	assert.True(t, caller)
	assert.False(t, stranger)
}

func TestTheCommitOfAVisitSurvivesSavingAndAReload(t *testing.T) {
	db := open(t)
	run := startRun(t, db)
	now := time.Now()
	commit := "0123456789abcdef0123456789abcdef01234567"
	task := &pipeline.Task{Step: "check", Round: 1, Visits: []pipeline.Visit{
		{Step: "write", Round: 1, Entered: now, Left: now, Outcome: "DONE", Commit: commit},
		{Step: "check", Round: 1, Entered: now},
	}}

	change(t, db, run, func(tx *store.Tx) error { return tx.CreateTask("T-1", task, nil) })
	created, err := db.State(run)
	require.NoError(t, err)
	task.Visits[1].Left, task.Visits[1].Outcome, task.Visits[1].Commit = now, "FAIL", "fedcba9876543210fedcba9876543210fedcba98"
	change(t, db, run, func(tx *store.Tx) error { return tx.SaveTask("T-1", task) })
	saved, err := db.State(run)
	require.NoError(t, err)

	require.Len(t, created.Tasks["T-1"].Visits, 2)
	assert.Equal(t, commit, created.Tasks["T-1"].Visits[0].Commit)
	assert.Empty(t, created.Tasks["T-1"].Visits[1].Commit, "a visit without a commit reads back without one")
	require.Len(t, saved.Tasks["T-1"].Visits, 2)
	assert.Equal(t, commit, saved.Tasks["T-1"].Visits[0].Commit)
	assert.Equal(t, "fedcba9876543210fedcba9876543210fedcba98", saved.Tasks["T-1"].Visits[1].Commit)
}

// aDatabaseAtMigration5 holds what LGTM 0.8.0 left: a task at its check whose branch was pinned at a commit.
func aDatabaseAtMigration5(t *testing.T) string {
	t.Helper()
	known := t.TempDir()
	files, err := filepath.Glob("migrations/0000[1-5]_*.sql")
	require.NoError(t, err)
	require.Len(t, files, 5)
	for _, f := range files {
		body, err := os.ReadFile(f)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(known, filepath.Base(f)), body, 0o644))
	}
	path := filepath.Join(t.TempDir(), "lgtm.db")
	conn, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	defer conn.Close()
	p, err := goose.NewProvider(goose.DialectSQLite3, conn, os.DirFS(known))
	require.NoError(t, err)
	_, err = p.Up(context.Background())
	require.NoError(t, err)
	_, err = conn.Exec(`
INSERT INTO runs (id, repo, started) VALUES (1, '/repo', '2026-12-01T00:00:00.000Z');
INSERT INTO tasks (run, id, step, round, verified_branch, verified_commit) VALUES (1, 'T-1', 'check', 2, 'feat', 'f7d9a10');
INSERT INTO visits (run, task, seq, step, round, entered, left_at, outcome) VALUES
  (1, 'T-1', 0, 'write', 1, '', '', 'DONE'),
  (1, 'T-1', 1, 'check', 1, '', '', 'FAIL'),
  (1, 'T-1', 2, 'write', 2, '', '', 'DONE'),
  (1, 'T-1', 3, 'check', 2, '', '', '');`)
	require.NoError(t, err)
	return path
}

func columns(t *testing.T, conn *sql.DB, table string) []string {
	t.Helper()
	rows, err := conn.Query("SELECT name FROM pragma_table_info(?)", table)
	require.NoError(t, err)
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		require.NoError(t, rows.Scan(&name))
		names = append(names, name)
	}
	require.NoError(t, rows.Err())
	return names
}

func TestOpeningADatabaseOfLgtm080MovesTheCommitToTheVisitsAndLeavesTheTaskItsHistory(t *testing.T) {
	db, err := store.Open(aDatabaseAtMigration5(t))
	require.NoError(t, err)
	defer db.Close()
	conn := raw(t, db)

	assert.NotContains(t, columns(t, conn, "tasks"), "verified_branch")
	assert.NotContains(t, columns(t, conn, "tasks"), "verified_commit")
	assert.Contains(t, columns(t, conn, "visits"), "commit_sha")
	st, err := db.State(1)
	require.NoError(t, err)
	task := st.Tasks["T-1"]
	assert.Equal(t, "check", task.Step)
	assert.Equal(t, 2, task.Round)
	require.Len(t, task.Visits, 4)
	for _, v := range task.Visits {
		assert.Empty(t, v.Commit, "an old pin is not carried over: %s round %d", v.Step, v.Round)
	}
	assert.Equal(t, "DONE", task.Visits[2].Outcome)

	task.Visits[3].Left, task.Visits[3].Outcome, task.Visits[3].Commit = time.Now(), "PASS", "0123456789abcdef0123456789abcdef01234567"
	require.NoError(t, db.Change(1, callAt("task advance", "T-1"), func(tx *store.Tx) error { return tx.SaveTask("T-1", task) }))
	again, err := db.State(1)
	require.NoError(t, err)
	assert.Equal(t, "0123456789abcdef0123456789abcdef01234567", again.Tasks["T-1"].Visits[3].Commit, "the migrated database stores a commit")
}
