package workflow_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/machine"
	"github.com/hakastein/lgtm/internal/settings"
	"github.com/hakastein/lgtm/internal/workflow"
)

func builtin(t *testing.T) *machine.Machine {
	t.Helper()
	repo := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(repo, settings.FileName), []byte("models: [m]\n"), 0o644))
	s, err := settings.Load(t.TempDir(), repo)
	require.NoError(t, err)
	return s.Workflows[s.Workflow]
}

func walk(t *testing.T, st *workflow.State, m *machine.Machine, events ...string) *workflow.Task {
	t.Helper()
	task := st.Task("T-1", m)
	for _, event := range events {
		var err error
		task, err = st.Advance("T-1", event, m)
		require.NoError(t, err, event)
	}
	return task
}

var toReview = []string{"DONE", "DONE", "APPROVED", "DONE"}

func TestATaskWalksTheBuiltInWorkflowToDone(t *testing.T) {
	st, m := workflow.NewState(nil), builtin(t)

	assert.Equal(t, "design", st.Task("T-1", m).Step)
	for _, step := range []struct{ event, want string }{
		{"DONE", "design-review"}, {"DONE", "approval"}, {"APPROVED", "development"}, {"DONE", "review"},
		{"PASS", "qa"}, {"PASS", "landing"}, {"LANDED", "done"},
	} {
		task, err := st.Advance("T-1", step.event, m)
		require.NoError(t, err)
		assert.Equal(t, step.want, task.Step)
	}
	_, err := st.Advance("T-1", "PASS", m)
	assert.ErrorContains(t, err, "the task ended at done")
}

func TestFindingsLoopUntilTheLimitStopsForTheOwnerWhoseDecisionStartsItAnew(t *testing.T) {
	st, m := workflow.NewState(nil), builtin(t)
	back := machine.Edge{From: "review", Event: "NEEDS_FIX", To: "development"}

	walk(t, st, m, toReview...)
	for range 3 {
		walk(t, st, m, "NEEDS_FIX", "DONE")
	}
	task := walk(t, st, m, "NEEDS_FIX")
	assert.Equal(t, "review-gate", task.Step)
	last, ok := task.Last()
	require.True(t, ok)
	assert.Equal(t, []machine.Edge{back}, m.RanOut(last))

	task = walk(t, st, m, "NEEDS_FIX", "DONE")
	assert.Equal(t, "review", task.Step)
	assert.Zero(t, task.Taken(m)[back], "the owner's decision starts the limit anew")
	for range 3 {
		task = walk(t, st, m, "NEEDS_FIX", "DONE")
	}
	assert.Equal(t, "review-gate", walk(t, st, m, "NEEDS_FIX").Step)
}

func TestADesignThatDoesNotFitStopsForTheOwner(t *testing.T) {
	st, m := workflow.NewState(nil), builtin(t)

	task := walk(t, st, m, "DONE", "DONE", "APPROVED", "DESIGN_DOES_NOT_FIT")
	assert.Equal(t, "review-gate", task.Step)

	assert.Equal(t, "design", walk(t, st, m, "REDESIGN").Step)
}

func TestAFailedQAStartsDevelopmentOverWithReview(t *testing.T) {
	st, m := workflow.NewState(nil), builtin(t)

	walk(t, st, m, toReview...)
	task := walk(t, st, m, "PASS", "FAIL")
	assert.Equal(t, "development", task.Step)
	assert.Equal(t, "review", walk(t, st, m, "DONE").Step)

	for range 2 {
		walk(t, st, m, "PASS", "FAIL", "DONE")
	}
	task = walk(t, st, m, "PASS", "FAIL")
	assert.Equal(t, "qa-gate", task.Step)

	assert.Equal(t, "development", walk(t, st, m, "NEEDS_FIX").Step)
}

func TestEachPhaseEndsATaskItsOwnWay(t *testing.T) {
	for _, c := range []struct {
		events []string
		want   string
	}{
		{[]string{"DONE", "DONE", "REJECTED"}, "rejected"},
		{[]string{"DONE", "DONE", "APPROVED", "DESIGN_DOES_NOT_FIT", "REJECTED"}, "rejected"},
		{[]string{"DONE", "DONE", "APPROVED", "DESIGN_DOES_NOT_FIT", "ABANDONED"}, "abandoned"},
		{[]string{"DONE", "DONE", "APPROVED", "DONE", "PASS", "FAIL", "DONE", "PASS", "FAIL", "DONE", "PASS", "FAIL", "DONE", "PASS", "FAIL", "ABANDONED"}, "abandoned"},
	} {
		st, m := workflow.NewState(nil), builtin(t)

		assert.Equal(t, c.want, walk(t, st, m, c.events...).Step, c.events)
	}
}

func TestAnEventTheStepDoesNotTakeIsRefused(t *testing.T) {
	st, m := workflow.NewState(nil), builtin(t)
	st.Task("T-1", m)

	_, err := st.Advance("T-1", "PASS", m)

	assert.ErrorContains(t, err, `design takes DONE, not "PASS"`)
	assert.Equal(t, "design", st.Tasks["T-1"].Step)
}

func TestEveryStepIsTimedFromEntryToEvent(t *testing.T) {
	st, m := workflow.NewState(nil), builtin(t)
	clock := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	st.Now = func() time.Time { clock = clock.Add(time.Minute); return clock }

	task := walk(t, st, m, "DONE", "DONE", "APPROVED")

	require.Len(t, task.Visits, 4)
	assert.Equal(t, workflow.Visit{Step: "design", Round: 1, Entered: clock.Add(-3 * time.Minute), Left: clock.Add(-2 * time.Minute), Outcome: "DONE"}, task.Visits[0])
	assert.Equal(t, workflow.Visit{Step: "development", Round: 1, Entered: clock}, task.Visits[3])
}
