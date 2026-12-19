package pipeline_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/hakastein/lgtm/internal/pipeline"
	"github.com/hakastein/lgtm/internal/workflow"
)

func nestedGraph() *workflow.Graph {
	return &workflow.Graph{
		StartState: "design",
		States: map[string]workflow.StateSpec{
			"plan":        {Name: "plan", Kind: workflow.KindMachine, Initial: "design"},
			"design":      {Name: "design", Parent: "plan", Kind: workflow.KindAgent},
			"plan/ok":     {Name: "plan/ok", Parent: "plan", Kind: workflow.KindExit},
			"build":       {Name: "build", Kind: workflow.KindMachine, Initial: "inner"},
			"inner":       {Name: "inner", Parent: "build", Kind: workflow.KindMachine, Initial: "code"},
			"code":        {Name: "code", Parent: "inner", Kind: workflow.KindAgent},
			"polish":      {Name: "polish", Parent: "inner", Kind: workflow.KindAgent},
			"inner/ok":    {Name: "inner/ok", Parent: "inner", Kind: workflow.KindExit},
			"inner/again": {Name: "inner/again", Parent: "inner", Kind: workflow.KindExit},
			"build/ok":    {Name: "build/ok", Parent: "build", Kind: workflow.KindExit},
			"build/redo":  {Name: "build/redo", Parent: "build", Kind: workflow.KindExit},
			"review":      {Name: "review", Kind: workflow.KindAgent},
			"triage":      {Name: "triage", Kind: workflow.KindAgent},
			"qa":          {Name: "qa", Kind: workflow.KindAgent},
			"done":        {Name: "done", Kind: workflow.KindExit},
		},
	}
}

func keptVisit(step string, round int, role, model, brief string, edges ...pipeline.VisitEdge) pipeline.Visit {
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	return pipeline.Visit{
		Step: step, Round: round, Entered: t0, Left: t0.Add(time.Minute), Outcome: "DONE",
		Edges: edges,
		Briefs: []pipeline.VisitBrief{
			{Seq: 0, Kind: "assignment", Slot: role, Role: role, Keep: true},
		},
		Reports: []pipeline.LaunchReport{
			{Seq: 1, Slot: role, Attempt: 1, Role: role, Model: model, BriefPath: brief, Outcome: "DONE"},
		},
	}
}

func TestLastBriefTaskWideSkipsFreshLaunchesAndMatchesOwnModelAndNonSuperseded(t *testing.T) {
	g := nestedGraph()
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	task := &pipeline.Task{
		Step:  "triage",
		Round: 1,
		Visits: []pipeline.Visit{
			{
				Step: "design", Round: 1, Entered: t0, Left: t0.Add(time.Minute), Outcome: "DONE",
				Briefs: []pipeline.VisitBrief{
					{Seq: 0, Kind: "assignment", Slot: "architect", Role: "architect", Keep: true},
				},
				Reports: []pipeline.LaunchReport{
					{Seq: 1, Slot: "architect", Attempt: 1, Role: "architect", Model: "opus", BriefPath: "/b/design/1-opus.md", Outcome: "DONE", Superseded: true},
					{Seq: 2, Slot: "architect", Attempt: 2, Role: "architect", Model: "opus", BriefPath: "/b/design/1.2-opus.md", Outcome: "DONE"},
					{Seq: 3, Slot: "architect", Attempt: 1, Role: "architect", Model: "neon", BriefPath: "/b/design/1-neon.md", Outcome: "DONE"},
				},
			},
			// A fresh (Keep == false) launch of architect at review must NOT hijack the persistent chain.
			{
				Step: "review", Round: 1, Entered: t0.Add(time.Minute), Left: t0.Add(2 * time.Minute), Outcome: "FOUND",
				Briefs: []pipeline.VisitBrief{
					{Seq: 0, Kind: "assignment", Slot: "architect", Role: "architect", Keep: false},
				},
				Reports: []pipeline.LaunchReport{
					{Seq: 1, Slot: "architect", Attempt: 1, Role: "architect", Model: "opus", BriefPath: "/b/review/1-fresh.md", Outcome: "FOUND"},
				},
			},
			// A kept launch where model "sonnet" was superseded and replaced by "neon" must NOT resume "sonnet" later.
			{
				Step: "design", Round: 2, Entered: t0.Add(2 * time.Minute), Left: t0.Add(3 * time.Minute), Outcome: "DONE",
				Briefs: []pipeline.VisitBrief{
					{Seq: 0, Kind: "assignment", Slot: "architect", Role: "architect", Keep: true},
				},
				Reports: []pipeline.LaunchReport{
					{Seq: 1, Slot: "architect", Attempt: 1, Role: "architect", Model: "sonnet", BriefPath: "/b/design/2-sonnet-superseded.md", Outcome: "DONE", Superseded: true},
					{Seq: 2, Slot: "architect", Attempt: 2, Role: "architect", Model: "neon", BriefPath: "/b/design/2.2-neon.md", Outcome: "DONE"},
				},
			},
			{Step: "triage", Round: 1, Entered: t0.Add(3 * time.Minute)},
		},
	}

	assert.Equal(t, "/b/design/1.2-opus.md", task.LastBrief("architect", "opus", false, g),
		"fresh launch at review is ignored and non-superseded opus brief is returned")
	assert.Equal(t, "/b/design/2.2-neon.md", task.LastBrief("architect", "neon", false, g),
		"multi-model continues its own model's newest kept brief")
	assert.Empty(t, task.LastBrief("architect", "sonnet", false, g),
		"superseded attempt of sonnet is not resumed")
	assert.Empty(t, task.LastBrief("architect", "third-model", false, g),
		"switching to an unseen model starts fresh")
}

func TestLastBriefInGroupContinuesInsideMachineAndStopsOnExitSelfTransitionOrAncestorReentry(t *testing.T) {
	g := nestedGraph()
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	t.Run("continues across sibling steps inside the same machine", func(t *testing.T) {
		task := &pipeline.Task{
			Step: "polish", Round: 1,
			Visits: []pipeline.Visit{
				keptVisit("code", 1, "dev", "neon", "/b/code/1.md",
					pipeline.VisitEdge{From: "code", TransitionIdx: 0, To: "polish"}),
				{Step: "polish", Round: 1, Entered: t0},
			},
		}
		assert.Equal(t, "/b/code/1.md", task.LastBrief("dev", "neon", true, g))
	})

	t.Run("stops on self-transition of the group", func(t *testing.T) {
		task := &pipeline.Task{
			Step: "code", Round: 2,
			Visits: []pipeline.Visit{
				keptVisit("code", 1, "dev", "neon", "/b/code/1.md",
					pipeline.VisitEdge{From: "code", TransitionIdx: 1, To: "inner/again"},
					pipeline.VisitEdge{From: "inner", TransitionIdx: 1, To: "inner"}),
				{Step: "code", Round: 2, Entered: t0},
			},
		}
		assert.Empty(t, task.LastBrief("dev", "neon", true, g))
	})

	t.Run("stops when an intervening visit was outside the group (ancestor re-entry qa -> build -> inner)", func(t *testing.T) {
		task := &pipeline.Task{
			Step: "code", Round: 2,
			Visits: []pipeline.Visit{
				keptVisit("code", 1, "dev", "neon", "/b/code/1.md",
					pipeline.VisitEdge{From: "code", TransitionIdx: 0, To: "inner/ok"},
					pipeline.VisitEdge{From: "inner", TransitionIdx: 0, To: "build/ok"},
					pipeline.VisitEdge{From: "build", TransitionIdx: 0, To: "qa"}),
				{
					Step: "qa", Round: 1, Entered: t0, Left: t0.Add(time.Minute), Outcome: "FAIL",
					Edges: []pipeline.VisitEdge{{From: "qa", TransitionIdx: 0, To: "build"}},
				},
				{Step: "code", Round: 2, Entered: t0.Add(time.Minute)},
			},
		}
		assert.Empty(t, task.LastBrief("dev", "neon", true, g),
			"!g.InMachine(qa, inner) stops in-group continuation even though qa transitioned directly to ancestor build")
	})
}
