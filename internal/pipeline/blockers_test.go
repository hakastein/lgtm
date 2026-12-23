package pipeline_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/pipeline"
)

func TestTaskStartedEndedAndUntouchedPredicates(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	blocked := &pipeline.Task{
		StartStep: "work",
		Blockers:  []string{"A"},
	}
	assert.False(t, blocked.Started(), "unstarted blocked task has not started")
	assert.False(t, blocked.Ended(), "unstarted blocked task has not ended")
	assert.True(t, blocked.Untouched(), "unstarted blocked task is untouched and deletable when nothing depends on it")

	activeFirst := &pipeline.Task{
		StartStep: "work",
		Step:      "work",
		Round:     1,
		Visits:    []pipeline.Visit{{Step: "work", Round: 1, Entered: t0}},
	}
	assert.True(t, activeFirst.Started())
	assert.False(t, activeFirst.Ended())
	assert.True(t, activeFirst.Untouched())

	activeLater := &pipeline.Task{
		StartStep: "work",
		Step:      "review",
		Round:     1,
		Visits: []pipeline.Visit{
			{Step: "work", Round: 1, Entered: t0, Left: t0.Add(time.Minute), Outcome: "DONE"},
			{Step: "review", Round: 1, Entered: t0.Add(time.Minute)},
		},
	}
	assert.True(t, activeLater.Started())
	assert.False(t, activeLater.Ended())
	assert.False(t, activeLater.Untouched())

	for _, tc := range []struct {
		name string
		task *pipeline.Task
	}{
		{
			name: "reached done exit",
			task: &pipeline.Task{
				SDKVersion: 2,
				StartStep:  "work",
				Step:       "done",
				Round:      0,
				Visits:     []pipeline.Visit{{Step: "work", Round: 1, Entered: t0, Left: t0.Add(time.Minute), Outcome: "DONE"}},
			},
		},
		{
			name: "reached abandoned exit",
			task: &pipeline.Task{
				SDKVersion: 2,
				StartStep:  "work",
				Step:       "abandoned",
				Round:      0,
				Visits:     []pipeline.Visit{{Step: "work", Round: 1, Entered: t0, Left: t0.Add(time.Minute), Outcome: "ABANDON"}},
			},
		},
		{
			name: "migrated legacy SDK v0 task at exit without snapshot",
			task: &pipeline.Task{
				SDKVersion: 0,
				Step:       "done",
				Round:      0,
				Visits:     []pipeline.Visit{{Step: "work", Round: 1, Entered: t0, Left: t0.Add(time.Minute), Outcome: "DONE"}},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.True(t, tc.task.Started())
			assert.True(t, tc.task.Ended())
			assert.False(t, tc.task.Untouched())
		})
	}
}

func TestStateCheckBlockersDeduplicatesSortsValidatesAndRefusesCycles(t *testing.T) {
	st := pipeline.NewState(map[string]*pipeline.Task{
		"A": {Step: "work", Round: 1},
		"B": {Blockers: []string{"A"}},
		"C": {Blockers: []string{"B"}},
		"D": {Blockers: []string{"A"}},
		"E": {Step: "work", Round: 1},
	})

	t.Run("deduplicates and sorts valid blockers", func(t *testing.T) {
		got, err := st.CheckBlockers("NEW", []string{"E", "A", "E", "B"})
		require.NoError(t, err)
		assert.Equal(t, []string{"A", "B", "E"}, got)
	})

	t.Run("diamond DAG is valid and not a cycle", func(t *testing.T) {
		got, err := st.CheckBlockers("DIAMOND", []string{"D", "B"})
		require.NoError(t, err)
		assert.Equal(t, []string{"B", "D"}, got)
	})

	t.Run("adding an already-present blocker is allowed", func(t *testing.T) {
		got, err := st.CheckBlockers("B", []string{"A"})
		require.NoError(t, err)
		assert.Equal(t, []string{"A"}, got)
	})

	t.Run("refuses invalid task or blocker IDs", func(t *testing.T) {
		_, err := st.CheckBlockers("", []string{"A"})
		require.Error(t, err)
		_, err = st.CheckBlockers("NEW", []string{""})
		require.Error(t, err)
		_, err = st.CheckBlockers("NEW", []string{"../escape"})
		require.Error(t, err)
	})

	t.Run("self-block reports cycle even when task does not exist yet", func(t *testing.T) {
		_, err := st.CheckBlockers("NEW", []string{"NEW"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "cycle")
		assert.Contains(t, err.Error(), "NEW")
		assert.NotContains(t, err.Error(), "does not exist")

		_, err = st.CheckBlockers("B", []string{"B"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "cycle")
		assert.Contains(t, err.Error(), "B")
	})

	t.Run("unknown blocker is refused naming the missing task", func(t *testing.T) {
		_, err := st.CheckBlockers("NEW", []string{"A", "MISSING"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "MISSING")
	})

	t.Run("2-node cycle is refused with deterministic path", func(t *testing.T) {
		_, err := st.CheckBlockers("A", []string{"B"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "cycle")
		assert.Contains(t, err.Error(), "A")
		assert.Contains(t, err.Error(), "B")
	})

	t.Run("3-node cycle is refused even in a multi-blocker batch", func(t *testing.T) {
		_, err := st.CheckBlockers("A", []string{"E", "C"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "cycle")
		assert.Contains(t, err.Error(), "A")
		assert.Contains(t, err.Error(), "C")
		assert.Contains(t, err.Error(), "B")
	})
}

func TestStateUnfinishedBlockersAndDependents(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	st := pipeline.NewState(map[string]*pipeline.Task{
		"DONE": {
			Step:   "done",
			Visits: []pipeline.Visit{{Step: "work", Round: 1, Entered: t0, Left: t0.Add(time.Minute), Outcome: "DONE"}},
		},
		"ABANDONED": {
			Step:   "abandoned",
			Visits: []pipeline.Visit{{Step: "work", Round: 1, Entered: t0, Left: t0.Add(time.Minute), Outcome: "ABANDON"}},
		},
		"ACTIVE": {
			Step:   "work",
			Round:  1,
			Visits: []pipeline.Visit{{Step: "work", Round: 1, Entered: t0}},
		},
		"BLOCKED": {
			Blockers: []string{"ACTIVE"},
		},
		"WAIT-BOTH": {
			Blockers: []string{"ACTIVE", "DONE"},
		},
	})

	assert.Empty(t, st.UnfinishedBlockers(nil))
	assert.Empty(t, st.UnfinishedBlockers([]string{"DONE", "ABANDONED"}))
	assert.Equal(t,
		[]string{"ACTIVE", "BLOCKED", "GHOST"},
		st.UnfinishedBlockers([]string{"GHOST", "DONE", "BLOCKED", "ACTIVE", "ABANDONED", "ACTIVE"}),
		"returns sorted unique IDs for active, unstarted, and missing blockers while skipping ended ones",
	)

	assert.Equal(t, []string{"BLOCKED", "WAIT-BOTH"}, st.Dependents("ACTIVE"))
	assert.Equal(t, []string{"WAIT-BOTH"}, st.Dependents("DONE"))
	assert.Empty(t, st.Dependents("BLOCKED"))
	assert.Empty(t, st.Dependents("NO-SUCH"))
}
