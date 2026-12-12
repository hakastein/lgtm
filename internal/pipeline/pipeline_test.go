package pipeline_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/pipeline"
	"github.com/hakastein/lgtm/internal/settings"
)

func full() *settings.Settings {
	return &settings.Settings{ReviewRounds: 2, Pipeline: map[string][]string{
		"design": {"architect"}, "design-review": {"lead"}, "development": {"developer"},
		"review": {"reviewer"}, "qa": {"qa"},
	}}
}

func walk(t *testing.T, st *pipeline.State, s *settings.Settings, outcomes ...string) *pipeline.Task {
	t.Helper()
	task := st.Task("T-1", s)
	for _, outcome := range outcomes {
		var err error
		task, err = st.Advance("T-1", outcome, s)
		require.NoError(t, err)
	}
	return task
}

func open(t *testing.T) *pipeline.State {
	t.Helper()
	return pipeline.NewState(nil)
}

func TestATaskWalksEveryStepToDone(t *testing.T) {
	st, s := open(t), full()

	assert.Equal(t, "design", st.Task("T-1", s).Step)
	for _, want := range []string{"design-review", "approval", "development", "review", "qa", "landing", "done"} {
		task, err := st.Advance("T-1", "pass", s)
		require.NoError(t, err)
		assert.Equal(t, want, task.Step)
	}
	_, err := st.Advance("T-1", "pass", s)
	assert.ErrorContains(t, err, "done")
}

func TestStepsWithoutRolesAreSkipped(t *testing.T) {
	st := open(t)
	s := &settings.Settings{ReviewRounds: 2, Pipeline: map[string][]string{"development": {"developer"}}}

	assert.Equal(t, "development", st.Task("T-1", s).Step)
	assert.Equal(t, "landing", walk(t, st, s, "pass").Step)
}

func TestAChangeAtApprovalReturnsToDesign(t *testing.T) {
	st, s := open(t), full()

	assert.Equal(t, "design", walk(t, st, s, "pass", "pass", "change").Step)
}

func TestFindingsLoopThroughDevelopmentUntilTheRoundsRunOut(t *testing.T) {
	st, s := open(t), full()

	task := walk(t, st, s, "pass", "pass", "pass", "pass")
	assert.Equal(t, "review", task.Step)
	assert.Equal(t, 1, task.Round)

	task = walk(t, st, s, "fix", "pass")
	assert.Equal(t, "review", task.Step)
	assert.Equal(t, 2, task.Round)

	task = walk(t, st, s, "pass", "fix")
	assert.Equal(t, "gate", task.Step)
	assert.Equal(t, "qa", task.From)
}

func TestTheOwnerDecidesAtAGate(t *testing.T) {
	for outcome, want := range map[string]string{"pass": "landing", "fix": "development", "change": "design"} {
		st, s := open(t), full()
		walk(t, st, s, "pass", "pass", "pass", "pass", "fix", "pass", "pass", "fix")

		task, err := st.Advance("T-1", outcome, s)

		require.NoError(t, err)
		assert.Equal(t, want, task.Step, outcome)
		assert.Empty(t, task.From)
		if want == "design" {
			assert.Zero(t, task.Round)
		}
	}
}

func TestAnOutcomeTheStepDoesNotTakeIsRefused(t *testing.T) {
	st, s := open(t), full()
	st.Task("T-1", s)

	_, err := st.Advance("T-1", "fix", s)

	assert.ErrorContains(t, err, `design takes pass, not "fix"`)
	assert.Equal(t, "design", st.Tasks["T-1"].Step)
}

func TestEveryStepIsTimedFromEntryToOutcome(t *testing.T) {
	st, s := open(t), full()
	clock := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	st.Now = func() time.Time { clock = clock.Add(time.Minute); return clock }

	task := walk(t, st, s, "pass", "pass", "pass")

	require.Len(t, task.Visits, 4)
	assert.Equal(t, pipeline.Visit{Step: "design", Entered: clock.Add(-3 * time.Minute), Left: clock.Add(-2 * time.Minute), Outcome: "pass"}, task.Visits[0])
	assert.Equal(t, pipeline.Visit{Step: "development", Entered: clock}, task.Visits[3])
}

func TestAPipelineWithoutDevelopmentGoesFromApprovalToReview(t *testing.T) {
	st, s := open(t), full()
	s.Pipeline["development"] = nil

	assert.Equal(t, "review", walk(t, st, s, "pass", "pass", "pass").Step)
}
