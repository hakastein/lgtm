package pipeline_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/pipeline"
	"github.com/hakastein/lgtm/internal/workflow"
)

func sampleGraph() *workflow.Graph {
	return &workflow.Graph{
		StartStep: "work",
		Steps: map[string]workflow.StepSpec{
			"g":       {Name: "g", Kind: workflow.KindWorkflow, StartStep: "work"},
			"work":    {Name: "work", Parent: "g", Kind: workflow.KindAgent},
			"g/reset": {Name: "g/reset", Parent: "g", Kind: workflow.KindExit},
			"gate":    {Name: "gate", Kind: workflow.KindGate},
			"done":    {Name: "done", Kind: workflow.KindExit},
		},
	}
}

func TestTakenCountsStoredEdgesSeparatelyForInGroupAndGroupExitAndResetsAtGate(t *testing.T) {
	g := sampleGraph()
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	inGroup := workflow.TransitionKey{From: "work", Idx: 0}
	toExit := workflow.TransitionKey{From: "work", Idx: 1}
	groupReenter := workflow.TransitionKey{From: "g", Idx: 0}
	groupToGate := workflow.TransitionKey{From: "g", Idx: 1}
	ownerRetry := workflow.TransitionKey{From: "gate", Idx: 0}

	task := &pipeline.Task{
		Step:  "work",
		Round: 3,
		Visits: []pipeline.Visit{
			{
				Step: "work", Round: 1, Entered: t0, Left: t0.Add(time.Minute), Outcome: "RETRY",
				Edges: []workflow.Edge{{From: "work", TransitionIdx: 0, To: "work"}},
			},
			{
				Step: "work", Round: 2, Entered: t0.Add(time.Minute), Left: t0.Add(2 * time.Minute), Outcome: "RETRY",
				Edges: []workflow.Edge{
					{From: "work", TransitionIdx: 1, To: "g/reset"},
					{From: "g", TransitionIdx: 0, To: "g"},
				},
			},
			{Step: "work", Round: 3, Entered: t0.Add(2 * time.Minute)},
		},
	}

	assert.Equal(t, map[workflow.TransitionKey]int{
		inGroup:      1,
		toExit:       1,
		groupReenter: 1,
	}, task.Taken(g), "in-group and group-exit transitions to the same target are counted apart by stored edges")

	// After exhausting both limits to gate and the owner deciding RETRY at the gate, all prior counts reset.
	task.Visits[2].Left = t0.Add(3 * time.Minute)
	task.Visits[2].Outcome = "RETRY"
	task.Visits[2].Edges = []workflow.Edge{
		{From: "work", TransitionIdx: 1, To: "g/reset"},
		{From: "g", TransitionIdx: 1, To: "gate"},
	}
	task.Visits = append(task.Visits,
		pipeline.Visit{
			Step: "gate", Round: 1, Entered: t0.Add(3 * time.Minute), Left: t0.Add(4 * time.Minute), Outcome: "RETRY",
			Edges: []workflow.Edge{{From: "gate", TransitionIdx: 0, To: "g"}},
		},
		pipeline.Visit{Step: "work", Round: 4, Entered: t0.Add(4 * time.Minute)},
	)
	task.Step, task.Round = "work", 4

	taken := task.Taken(g)
	assert.Zero(t, taken[inGroup], "gate resets earlier loop limits")
	assert.Zero(t, taken[toExit])
	assert.Zero(t, taken[groupReenter])
	assert.Zero(t, taken[groupToGate])
	assert.Equal(t, 1, taken[ownerRetry])
}

func TestTaskAnswersReturnsActiveNonSupersededReportsInOrder(t *testing.T) {
	task := &pipeline.Task{
		Step:  "qa",
		Round: 1,
		Visits: []pipeline.Visit{
			{
				Step: "design", Round: 1, Outcome: "DONE",
				Briefs: []pipeline.VisitBrief{{Seq: 0, Kind: "slot", Slot: "architect", Role: "architect"}},
				Reports: []pipeline.LaunchReport{
					{Seq: 1, Slot: "architect", Attempt: 1, Outcome: "DONE", AnswerPath: "/r/design/1-architect.md", Superseded: true},
					{Seq: 2, Slot: "architect", Attempt: 2, Outcome: "DONE", AnswerPath: "/r/design/1.2-architect.md", Superseded: false},
				},
			},
			{
				Step: "review", Round: 1, Outcome: "PASS",
				Briefs: []pipeline.VisitBrief{
					{Seq: 0, Kind: "slot", Slot: "task", Role: "reviewer"},
					{Seq: 1, Kind: "slot", Slot: "tests", Role: "reviewer"},
				},
				Reports: []pipeline.LaunchReport{
					{Seq: 1, Slot: "tests", Attempt: 1, Outcome: "PASS", AnswerPath: "/r/review/1-tests.md"},
					{Seq: 1, Slot: "task", Attempt: 1, Outcome: "PASS", AnswerPath: "/r/review/1-task.md"},
					{Seq: 2, Slot: "task", Attempt: 2, Outcome: "", AnswerPath: "/r/review/1.2-task.md"},
				},
			},
		},
	}

	assert.Equal(t, []string{"/r/design/1.2-architect.md"}, task.Answers("design"))
	assert.Equal(t, []string{"/r/review/1-task.md", "/r/review/1-tests.md"}, task.Answers("review"), "ordered by slot seq then seq, excluding unreported rows")
	assert.Equal(t, []string{
		"/r/design/1.2-architect.md",
		"/r/review/1-task.md",
		"/r/review/1-tests.md",
	}, task.Answers(""))
}

func TestFindCheckIDAndHistory(t *testing.T) {
	known := &pipeline.Task{
		Step:  "work",
		Round: 1,
		Visits: []pipeline.Visit{
			{Step: "work", Round: 1, Entered: time.Now()},
		},
	}
	st := pipeline.NewState(map[string]*pipeline.Task{"T-1": known})

	assert.Empty(t, known.History())

	got, err := st.Find("T-1")
	require.NoError(t, err)
	assert.Same(t, known, got)

	got, err = st.Find("T-2")
	assert.Nil(t, got)
	assert.EqualError(t, err, "task T-2 does not exist")

	assert.EqualError(t, pipeline.CheckID(""), "the task ID is empty")
	assert.NoError(t, pipeline.CheckID("T-1"))
	for _, bad := range []string{"..", ".", "-h", "../x", "a/b", `a\b`, `a"b`, "a'b", "a`b", "a\nb"} {
		assert.Error(t, pipeline.CheckID(bad), "%q", bad)
		_, err := st.Find(bad)
		assert.Error(t, err, "%q", bad)
	}

	known.Visits[0].Outcome = "DONE"
	assert.Len(t, known.History(), 1)
}

func TestTaskResumeMatchesExactAndWildcardModelsIgnoresFreshLaunchesAndStopsAtGroupBoundary(t *testing.T) {
	g := sampleGraph()
	task := &pipeline.Task{
		Step:  "work",
		Round: 3,
		Visits: []pipeline.Visit{
			{
				Step: "work", Round: 1, Outcome: "RETRY",
				Briefs: []pipeline.VisitBrief{
					{Seq: 0, Kind: "slot", Slot: "dev", Role: "developer", ResumeRole: "developer"},
				},
				Reports: []pipeline.LaunchReport{
					{Seq: 1, Slot: "dev", Attempt: 1, Role: "developer", Model: "opus", BriefPath: "/b/1-dev-opus.md", Outcome: "RETRY"},
					{Seq: 2, Slot: "dev", Attempt: 1, Role: "developer", Model: "neon", BriefPath: "/b/1-dev-neon.md", Outcome: "RETRY"},
				},
				Edges: []workflow.Edge{{From: "work", TransitionIdx: 0, To: "work"}},
			},
			{
				Step: "work", Round: 2, Outcome: "RETRY",
				Briefs: []pipeline.VisitBrief{
					{Seq: 0, Kind: "slot", Slot: "dev", Role: "developer"},
				},
				Reports: []pipeline.LaunchReport{
					{Seq: 1, Slot: "dev", Attempt: 1, Role: "developer", Model: "opus", BriefPath: "/b/2-dev-opus.md", Outcome: "RETRY"},
				},
				Edges: []workflow.Edge{{From: "work", TransitionIdx: 0, To: "work"}},
			},
			{Step: "work", Round: 3},
		},
	}

	assert.Equal(t, "/b/1-dev-opus.md", task.Resume("developer", "opus", true, g), "fresh visit 2 does not hijack resumed chain")
	assert.Equal(t, "/b/1-dev-neon.md", task.Resume("developer", "neon", true, g), "multi-model resuming role continues its own model")
	assert.Empty(t, task.Resume("developer", "sonnet", true, g), "live model switch starts fresh")
	assert.Equal(t, "/b/1-dev-neon.md", task.Resume("developer", "", true, g), "wildcard empty model returns newest resumable brief across models")

	task.Visits[0].Edges = []workflow.Edge{
		{From: "work", TransitionIdx: 1, To: "g/reset"},
		{From: "g", TransitionIdx: 0, To: "g"},
	}
	assert.Empty(t, task.Resume("developer", "opus", true, g), "group re-entry breaks inGroup continuation")
	assert.Equal(t, "/b/1-dev-opus.md", task.Resume("developer", "opus", false, g))
}
