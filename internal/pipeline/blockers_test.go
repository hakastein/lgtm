package pipeline_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/pipeline"
)

func TestTaskAndTaskStatusLifecyclePredicates(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	blocked := &pipeline.Task{
		StartStep: "work",
		Blockers:  []string{"A"},
	}
	assert.False(t, blocked.Started())
	assert.False(t, blocked.Ended())
	assert.True(t, blocked.Untouched())
	blockedStatus := blocked.Status()
	assert.Equal(t, &pipeline.TaskStatus{Step: "", VisitCount: 0, HasOpen: false, Blockers: []string{"A"}}, blockedStatus)
	assert.False(t, blockedStatus.Started())
	assert.False(t, blockedStatus.Ended())
	assert.True(t, blockedStatus.Untouched())

	activeFirst := &pipeline.Task{
		StartStep: "work",
		Step:      "work",
		Round:     1,
		Visits:    []pipeline.Visit{{Step: "work", Round: 1, Entered: t0}},
	}
	assert.True(t, activeFirst.Started())
	assert.False(t, activeFirst.Ended())
	assert.True(t, activeFirst.Untouched())
	firstStatus := activeFirst.Status()
	assert.Equal(t, &pipeline.TaskStatus{Step: "work", VisitCount: 1, HasOpen: true}, firstStatus)
	assert.True(t, firstStatus.Started())
	assert.False(t, firstStatus.Ended())
	assert.True(t, firstStatus.Untouched())

	revisitedStart := &pipeline.Task{
		StartStep: "work",
		Step:      "work",
		Round:     2,
		Visits: []pipeline.Visit{
			{Step: "work", Round: 1, Entered: t0, Left: t0.Add(time.Minute), Outcome: "FIX"},
			{Step: "work", Round: 2, Entered: t0.Add(time.Minute)},
		},
	}
	assert.True(t, revisitedStart.Started())
	assert.False(t, revisitedStart.Ended())
	assert.False(t, revisitedStart.Untouched(), "a task revisiting its start step in round 2 is no longer untouched")
	revisitedStatus := revisitedStart.Status()
	assert.True(t, revisitedStatus.Started())
	assert.False(t, revisitedStatus.Ended())
	assert.False(t, revisitedStatus.Untouched())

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
	assert.False(t, activeLater.Status().Untouched())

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
			status := tc.task.Status()
			assert.True(t, status.Started())
			assert.True(t, status.Ended())
			assert.False(t, status.Untouched())
		})
	}
}

func TestBlockerGraphFindCheckAddAndCycles(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	st := pipeline.NewState(map[string]*pipeline.Task{
		"A": {Step: "work", Round: 1, Visits: []pipeline.Visit{{Step: "work", Round: 1, Entered: t0}}},
		"B": {Blockers: []string{"A"}},
		"C": {Blockers: []string{"B"}},
		"D": {Blockers: []string{"A"}},
		"E": {Step: "work", Round: 1, Visits: []pipeline.Visit{{Step: "work", Round: 1, Entered: t0}}},
	})
	g := st.BlockerGraph()

	t.Run("Find validates ID syntax and locates existing tasks", func(t *testing.T) {
		got, err := g.Find("A")
		require.NoError(t, err)
		assert.Equal(t, "work", got.Step)
		assert.True(t, got.Started())

		_, err = g.Find("MISSING")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "MISSING")

		withBadKey := pipeline.NewBlockerGraph(map[string]*pipeline.TaskStatus{
			"../escape": {Step: "work", VisitCount: 1, HasOpen: true},
		})
		_, err = withBadKey.Find("../escape")
		require.Error(t, err)
		assert.NotContains(t, err.Error(), "does not exist")
	})

	t.Run("NewBlockerGraph handles nil map", func(t *testing.T) {
		empty := pipeline.NewBlockerGraph(nil)
		_, err := empty.Find("A")
		require.Error(t, err)
		empty.AddBlockers("A", []string{"B"})
	})

	t.Run("deduplicates and sorts valid blockers", func(t *testing.T) {
		got, err := g.CheckBlockers("NEW", []string{"E", "A", "E", "B"})
		require.NoError(t, err)
		assert.Equal(t, []string{"A", "B", "E"}, got)
	})

	t.Run("diamond DAG is valid and not a cycle", func(t *testing.T) {
		got, err := g.CheckBlockers("DIAMOND", []string{"D", "B"})
		require.NoError(t, err)
		assert.Equal(t, []string{"B", "D"}, got)
	})

	t.Run("adding an already-present blocker is allowed", func(t *testing.T) {
		got, err := g.CheckBlockers("B", []string{"A"})
		require.NoError(t, err)
		assert.Equal(t, []string{"A"}, got)
	})

	t.Run("refuses invalid task or blocker IDs even when invalid keys exist in Tasks", func(t *testing.T) {
		withBadKeys := pipeline.NewBlockerGraph(map[string]*pipeline.TaskStatus{
			"A":         {Step: "work", VisitCount: 1, HasOpen: true},
			"":          {Step: "work", VisitCount: 1, HasOpen: true},
			"../escape": {Step: "work", VisitCount: 1, HasOpen: true},
		})
		_, err := withBadKeys.CheckBlockers("", []string{"A"})
		require.Error(t, err)
		assert.NotContains(t, err.Error(), "does not exist")

		_, err = withBadKeys.CheckBlockers("NEW", []string{""})
		require.Error(t, err)
		assert.NotContains(t, err.Error(), "does not exist")

		_, err = withBadKeys.CheckBlockers("NEW", []string{"../escape"})
		require.Error(t, err)
		assert.NotContains(t, err.Error(), "does not exist")
	})

	t.Run("self-block reports cycle even when task does not exist yet", func(t *testing.T) {
		_, err := g.CheckBlockers("NEW", []string{"NEW"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "cycle")
		assert.Contains(t, err.Error(), "NEW")
		assert.NotContains(t, err.Error(), "does not exist")

		_, err = g.CheckBlockers("B", []string{"B"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "cycle")
		assert.Contains(t, err.Error(), "B")
	})

	t.Run("unknown blocker is refused naming the missing task", func(t *testing.T) {
		_, err := g.CheckBlockers("NEW", []string{"A", "MISSING"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "MISSING")
	})

	t.Run("2-node cycle is refused with deterministic path", func(t *testing.T) {
		_, err := g.CheckBlockers("A", []string{"B"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "cycle")
		assert.Contains(t, err.Error(), "A -> B -> A")
	})

	t.Run("3-node cycle is refused even in a multi-blocker batch", func(t *testing.T) {
		_, err := g.CheckBlockers("A", []string{"E", "C"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "cycle")
		assert.Contains(t, err.Error(), "A -> C -> B -> A")
	})

	t.Run("AddBlockers merges sorted unique blockers and updates graph edges", func(t *testing.T) {
		mut := pipeline.NewBlockerGraph(map[string]*pipeline.TaskStatus{
			"A": {Blockers: []string{"ROOT"}},
			"B": {Blockers: []string{"ROOT"}},
			"C": {Blockers: []string{"ROOT"}},
			"ROOT": {
				Step:       "work",
				VisitCount: 1,
				HasOpen:    true,
			},
		})
		mut.AddBlockers("A", []string{"C", "ROOT", "B", "C"})
		assert.Equal(t, []string{"B", "C", "ROOT"}, mut.Tasks["A"].Blockers)

		mut.AddBlockers("NO-SUCH", []string{"A"})
		assert.Nil(t, mut.Tasks["NO-SUCH"])

		_, err := mut.CheckBlockers("B", []string{"A"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "cycle")
	})
}

func TestBlockerGraphUnfinishedBlockersAndDependents(t *testing.T) {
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
	g := st.BlockerGraph()

	assert.Empty(t, g.UnfinishedBlockers(nil))
	assert.Empty(t, g.UnfinishedBlockers([]string{"DONE", "ABANDONED"}))
	assert.Equal(t,
		[]string{"ACTIVE", "BLOCKED", "GHOST"},
		g.UnfinishedBlockers([]string{"GHOST", "DONE", "BLOCKED", "ACTIVE", "ABANDONED", "ACTIVE"}),
		"returns sorted unique IDs for active, unstarted, and missing blockers while skipping ended ones",
	)

	assert.Equal(t, []string{"BLOCKED", "WAIT-BOTH"}, g.Dependents("ACTIVE"))
	assert.Equal(t, []string{"WAIT-BOTH"}, g.Dependents("DONE"))
	assert.Empty(t, g.Dependents("BLOCKED"))
	assert.Empty(t, g.Dependents("NO-SUCH"))
}
