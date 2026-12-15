package pipeline_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/machine"
	"github.com/hakastein/lgtm/internal/pipeline"
	"github.com/hakastein/lgtm/internal/settings"
)

func builtin(t *testing.T) *machine.Machine {
	t.Helper()
	repo := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(repo, settings.FileName), []byte("models: [m]\n"), 0o644))
	s, err := settings.Load(t.TempDir(), repo)
	require.NoError(t, err)
	return &s.Pipeline
}

// begin returns the built-in pipeline and a state in which T-1 has just started.
func begin(t *testing.T) (*pipeline.State, *machine.Machine) {
	t.Helper()
	st, m := pipeline.NewState(nil), builtin(t)
	st.Tasks["T-1"] = pipeline.Start(m, st.Now())
	return st, m
}

func walk(t *testing.T, st *pipeline.State, m *machine.Machine, events ...string) *pipeline.Task {
	t.Helper()
	task := st.Tasks["T-1"]
	for _, event := range events {
		var err error
		task, err = st.Advance("T-1", event, m)
		require.NoError(t, err, event)
	}
	return task
}

var toReview = []string{"DONE", "DONE", "APPROVED", "DONE", "DONE"}

var (
	fix      = machine.Edge{From: "review-triage", Event: "FIX", To: "development"}
	fixTests = machine.Edge{From: "review-triage", Event: "FIX_TESTS", To: "tests"}
	qaFail   = machine.Edge{From: "qa", Event: "FAIL", To: "failed"}
)

func limit(t *testing.T, m *machine.Machine, e machine.Edge) int {
	t.Helper()
	n := m.Limit(e)
	require.Positive(t, n, e.String())
	return n
}

func TestATaskWalksTheBuiltInPipelineToDone(t *testing.T) {
	st, m := begin(t)

	assert.Equal(t, "design", st.Tasks["T-1"].Step)
	for _, step := range []struct{ event, want string }{
		{"DONE", "design-review"}, {"DONE", "approval"}, {"APPROVED", "tests"}, {"DONE", "development"}, {"DONE", "review"},
		{"PASS", "qa"}, {"PASS", "landing"}, {"LANDED", "done"},
	} {
		task, err := st.Advance("T-1", step.event, m)
		require.NoError(t, err)
		assert.Equal(t, step.want, task.Step)
	}
	_, err := st.Advance("T-1", "PASS", m)
	assert.ErrorContains(t, err, "the task ended at done")
}

func TestTriageSendsCodeFindingsToDevelopmentAndTestFindingsToTests(t *testing.T) {
	st, m := begin(t)

	walk(t, st, m, toReview...)
	assert.Equal(t, "development", walk(t, st, m, "NEEDS_FIX", "FIX").Step)
	assert.Equal(t, "review", walk(t, st, m, "DONE").Step)
	assert.Equal(t, "tests", walk(t, st, m, "NEEDS_FIX", "FIX_TESTS").Step)
	assert.Equal(t, "development", walk(t, st, m, "DONE").Step)
	assert.Equal(t, "review", walk(t, st, m, "DONE").Step)
}

func TestFindingsLoopUntilTheLimitStopsForTheOwnerWhoseDecisionStartsItAnew(t *testing.T) {
	st, m := begin(t)
	n := limit(t, m, fix)

	walk(t, st, m, toReview...)
	for range n {
		walk(t, st, m, "NEEDS_FIX", "FIX", "DONE")
	}
	task := walk(t, st, m, "NEEDS_FIX", "FIX")
	assert.Equal(t, "review-gate", task.Step)
	last, ok := task.Last()
	require.True(t, ok)
	assert.Equal(t, []machine.Edge{fix}, m.RanOut(last))

	task = walk(t, st, m, "NEEDS_FIX", "DONE")
	assert.Equal(t, "review", task.Step)
	assert.Zero(t, task.Taken(m)[fix], "the owner's decision starts the limit anew")
	for range n {
		task = walk(t, st, m, "NEEDS_FIX", "FIX", "DONE")
	}
	assert.Equal(t, "review-gate", walk(t, st, m, "NEEDS_FIX", "FIX").Step)
}

func TestTestFindingsLoopUnderTheirOwnLimitUntilTheOwnerSendsThemBackToTests(t *testing.T) {
	st, m := begin(t)

	walk(t, st, m, toReview...)
	walk(t, st, m, "NEEDS_FIX", "FIX", "DONE")
	for range limit(t, m, fixTests) {
		walk(t, st, m, "NEEDS_FIX", "FIX_TESTS", "DONE", "DONE")
	}
	task := walk(t, st, m, "NEEDS_FIX", "FIX_TESTS")
	assert.Equal(t, "review-gate", task.Step)
	last, ok := task.Last()
	require.True(t, ok)
	assert.Equal(t, []machine.Edge{fixTests}, m.RanOut(last))

	task = walk(t, st, m, "FIX_TESTS")
	assert.Equal(t, "tests", task.Step)
	assert.Zero(t, task.Taken(m)[fixTests], "the owner's decision starts the limit anew")
	assert.Zero(t, task.Taken(m)[fix], "the owner's decision starts the limit anew")
	assert.Equal(t, "tests", walk(t, st, m, "DONE", "DONE", "NEEDS_FIX", "FIX_TESTS").Step)
}

func TestTriageRedesignStopsForTheOwner(t *testing.T) {
	st, m := begin(t)

	walk(t, st, m, toReview...)
	assert.Equal(t, "review-triage", walk(t, st, m, "NEEDS_FIX").Step)
	assert.Equal(t, "review-gate", walk(t, st, m, "REDESIGN").Step)
	assert.Equal(t, "design", walk(t, st, m, "REDESIGN").Step)
}

func TestADesignThatDoesNotFitStopsForTheOwner(t *testing.T) {
	for _, events := range [][]string{
		{"DONE", "DONE", "APPROVED", "DESIGN_DOES_NOT_FIT"},
		{"DONE", "DONE", "APPROVED", "DONE", "DESIGN_DOES_NOT_FIT"},
	} {
		st, m := begin(t)

		assert.Equal(t, "review-gate", walk(t, st, m, events...).Step, events)
		assert.Equal(t, "design", walk(t, st, m, "REDESIGN").Step, events)
	}
}

func TestAFailedQAStartsTheTestsOverWithReview(t *testing.T) {
	st, m := begin(t)

	walk(t, st, m, toReview...)
	task := walk(t, st, m, "PASS", "FAIL")
	assert.Equal(t, "tests", task.Step)
	assert.Equal(t, "review", walk(t, st, m, "DONE", "DONE").Step)

	failsLeftAfterTheFirst := limit(t, m, qaFail) - 1
	for range failsLeftAfterTheFirst {
		walk(t, st, m, "PASS", "FAIL", "DONE", "DONE")
	}
	task = walk(t, st, m, "PASS", "FAIL")
	assert.Equal(t, "qa-gate", task.Step)

	assert.Equal(t, "tests", walk(t, st, m, "NEEDS_FIX").Step)
}

func TestEachPhaseEndsATaskItsOwnWay(t *testing.T) {
	for _, c := range []struct {
		events []string
		want   string
	}{
		{[]string{"DONE", "DONE", "REJECTED"}, "rejected"},
		{[]string{"DONE", "DONE", "APPROVED", "DESIGN_DOES_NOT_FIT", "REJECTED"}, "rejected"},
		{[]string{"DONE", "DONE", "APPROVED", "DONE", "DESIGN_DOES_NOT_FIT", "ABANDONED"}, "abandoned"},
		{[]string{"DONE", "DONE", "APPROVED", "DONE", "DONE", "PASS", "FAIL", "DONE", "DONE", "PASS", "FAIL", "DONE", "DONE", "PASS", "FAIL", "DONE", "DONE", "PASS", "FAIL", "ABANDONED"}, "abandoned"},
	} {
		st, m := begin(t)

		assert.Equal(t, c.want, walk(t, st, m, c.events...).Step, c.events)
	}
}

func TestAnEventTheStepDoesNotTakeIsRefused(t *testing.T) {
	st, m := begin(t)

	_, err := st.Advance("T-1", "PASS", m)

	assert.ErrorContains(t, err, `design takes DONE, not "PASS"`)
	assert.Equal(t, "design", st.Tasks["T-1"].Step)
}

func TestEveryStepIsTimedFromEntryToEvent(t *testing.T) {
	st, m := pipeline.NewState(nil), builtin(t)
	clock := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	st.Now = func() time.Time { clock = clock.Add(time.Minute); return clock }
	st.Tasks["T-1"] = pipeline.Start(m, st.Now())

	task := walk(t, st, m, "DONE", "DONE", "APPROVED")

	require.Len(t, task.Visits, 4)
	assert.Equal(t, pipeline.Visit{Step: "design", Round: 1, Entered: clock.Add(-3 * time.Minute), Left: clock.Add(-2 * time.Minute), Outcome: "DONE"}, task.Visits[0])
	assert.Equal(t, pipeline.Visit{Step: "tests", Round: 1, Entered: clock}, task.Visits[3])
}

func TestFindReturnsTheTaskAndRefusesAnUnknownOne(t *testing.T) {
	known := &pipeline.Task{Step: "design", Round: 1}
	st := pipeline.NewState(map[string]*pipeline.Task{"T-1": known})

	got, err := st.Find("T-1")
	require.NoError(t, err)
	assert.Same(t, known, got)

	got, err = st.Find("T1")
	assert.Nil(t, got)
	assert.EqualError(t, err, "task T1 does not exist")
	assert.Len(t, st.Tasks, 1, "a lookup brings no task into being")
}

func TestAdvanceRefusesAnUnknownTaskLikeFind(t *testing.T) {
	st := pipeline.NewState(nil)

	_, err := st.Advance("T-1", "DONE", builtin(t))

	assert.EqualError(t, err, "task T-1 does not exist")
	assert.Empty(t, st.Tasks)
}

func TestAnEmptyTaskIDIsRefusedWhateverTheStateHolds(t *testing.T) {
	st := pipeline.NewState(map[string]*pipeline.Task{"": {Step: "design", Round: 1}})

	assert.EqualError(t, pipeline.CheckID(""), "the task ID is empty")
	assert.NoError(t, pipeline.CheckID("T-1"))
	got, err := st.Find("")
	assert.Nil(t, got)
	assert.EqualError(t, err, "the task ID is empty")
	_, err = st.Advance("", "DONE", builtin(t))
	assert.EqualError(t, err, "the task ID is empty")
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
    check:
      meta: {roles: [checker]}
      on:
        PASS: done
        FAIL:
          - {target: write, guard: {type: limit, params: {max: 3}}}
          - done
    done: {type: final}
`), 0o644))
	s, err := settings.Load(t.TempDir(), repo)
	require.NoError(t, err)
	return &s.Pipeline
}

func TestATaskIsUntouchedWhileItStandsAtTheStepItWasCreatedAt(t *testing.T) {
	m := ownPipeline(t)
	st := pipeline.NewState(map[string]*pipeline.Task{"T-1": pipeline.Start(m, time.Now())})

	assert.True(t, st.Tasks["T-1"].Untouched())

	task, err := st.Advance("T-1", "DONE", m)
	require.NoError(t, err)
	assert.False(t, task.Untouched(), "an event moved it")

	task, err = st.Advance("T-1", "FAIL", m)
	require.NoError(t, err)
	require.Equal(t, st.Tasks["T-1"].Visits[0].Step, task.Step, "back at the first step")
	assert.False(t, task.Untouched(), "its history is longer than one visit")

	ended := &pipeline.Task{Step: "done", Visits: []pipeline.Visit{{Step: "write", Round: 1, Outcome: "DONE"}}}
	assert.False(t, ended.Untouched(), "its one visit has an outcome")
}
