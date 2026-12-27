package pipeline_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/pipeline"
)

func waiting(blockers ...string) *pipeline.Task {
	return &pipeline.Task{Blockers: blockers}
}

func at(step string) *pipeline.Task {
	return &pipeline.Task{Step: step, Visits: []pipeline.Visit{{Step: step}}}
}

func ended(exit string) *pipeline.Task {
	return &pipeline.Task{Step: exit, Visits: []pipeline.Visit{{Step: "work", Outcome: "DONE"}}}
}

func graphOf(tasks map[string]*pipeline.Task) *pipeline.BlockerGraph {
	return pipeline.NewState(tasks).BlockerGraph()
}

func TestCheckBlockers(t *testing.T) {
	g := graphOf(map[string]*pipeline.Task{
		"FIRST":  waiting(),
		"MIDDLE": waiting("FIRST"),
		"SIDE":   waiting("FIRST"),
		"LAST":   waiting("MIDDLE", "SIDE"),
	})
	for _, tc := range []struct {
		name     string
		task     string
		blockers []string
		want     []string
		err      string
	}{
		{name: "sorted without repeats", task: "NEW", blockers: []string{"SIDE", "FIRST", "SIDE"}, want: []string{"FIRST", "SIDE"}},
		{name: "two ways to one blocker are no cycle", task: "NEW", blockers: []string{"LAST"}, want: []string{"LAST"}},
		{name: "a blocker the task has", task: "MIDDLE", blockers: []string{"FIRST"}, want: []string{"FIRST"}},
		{name: "unknown blocker", task: "NEW", blockers: []string{"FIRST", "TYPO"}, err: "blocker task TYPO does not exist"},
		{name: "invalid ID", task: "NEW", blockers: []string{"../x"}, err: `task ID "../x"`},
		{name: "a new task blocks itself", task: "NEW", blockers: []string{"NEW"}, err: "dependency cycle: NEW -> NEW"},
		{name: "direct cycle", task: "FIRST", blockers: []string{"SIDE"}, err: "dependency cycle: FIRST -> SIDE -> FIRST"},
		{name: "cycle through a third task", task: "FIRST", blockers: []string{"LAST"}, err: "dependency cycle: FIRST -> LAST -> MIDDLE -> FIRST"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := g.CheckBlockers(tc.task, tc.blockers)
			if tc.err != "" {
				require.ErrorContains(t, err, tc.err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestCheckBlockTakesOnlyATaskThatHasNotStarted(t *testing.T) {
	g := graphOf(map[string]*pipeline.Task{
		"OTHER":   at("work"),
		"READY":   waiting("DONE"),
		"STARTED": at("work"),
		"DONE":    ended("done"),
	})

	got, err := g.CheckBlock("READY", []string{"OTHER"})
	require.NoError(t, err, "a task whose blockers have all ended still waits for its start")
	assert.Equal(t, []string{"OTHER"}, got)

	for task, want := range map[string]string{
		"STARTED": `cannot block task STARTED: already started at step "work"`,
		"DONE":    `cannot block task DONE: already ended at "done"`,
		"MISSING": "task MISSING does not exist",
	} {
		_, err := g.CheckBlock(task, []string{"OTHER"})
		assert.EqualError(t, err, want)
	}
}

func TestCheckStartWaitsForEveryBlockerToReachAnExit(t *testing.T) {
	g := graphOf(map[string]*pipeline.Task{
		"DONE":      ended("done"),
		"ABANDONED": ended("abandoned"),
		"REVIEW":    at("review"),
		"READY":     waiting("ABANDONED", "DONE"),
		"WAITS":     waiting("DONE", "READY", "REVIEW"),
	})

	assert.NoError(t, g.CheckStart("READY"), "any exit ends a blocker")
	assert.EqualError(t, g.CheckStart("WAITS"), `cannot start task WAITS: blocked by READY (blocked), REVIEW (step "review")`)
	assert.EqualError(t, g.CheckStart("REVIEW"), `task REVIEW has already started at step "review"`)
	assert.EqualError(t, g.CheckStart("DONE"), `task DONE has already started at step "done"`)
}

func TestCheckDelete(t *testing.T) {
	returned := &pipeline.Task{Step: "work", Visits: []pipeline.Visit{{Step: "work", Outcome: "AGAIN"}, {Step: "work"}}}
	g := graphOf(map[string]*pipeline.Task{
		"FIRST":    at("work"),
		"BLOCKER":  ended("done"),
		"A":        waiting("BLOCKER"),
		"B":        waiting("BLOCKER"),
		"RETURNED": returned,
		"DONE":     ended("done"),
	})

	assert.NoError(t, g.CheckDelete("A"), "a task that has not started")
	assert.NoError(t, g.CheckDelete("FIRST"), "a task on its first visit")
	assert.EqualError(t, g.CheckDelete("BLOCKER"), "cannot delete task BLOCKER: blocks A, B")
	assert.ErrorContains(t, g.CheckDelete("RETURNED"), "has left the step it was created at")
	assert.ErrorContains(t, g.CheckDelete("DONE"), "has left the step it was created at")
}
