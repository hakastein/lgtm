package pipeline_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/hakastein/lgtm/internal/pipeline"
	"github.com/hakastein/lgtm/internal/workflow"
)

func TestLoopsAndRanOut(t *testing.T) {
	g := &workflow.Graph{Transitions: map[string][]workflow.TransitionSpec{
		"work": {
			{From: "work", Idx: 0, To: "work", Outcome: "RETRY", LimitMax: 2},
			{From: "work", Idx: 1, To: "done", Outcome: "DONE", LimitMax: 1},
			{From: "work", Idx: 2, To: "stuck", Outcome: "RETRY"},
		},
	}}
	retry := pipeline.Visit{Step: "work", Outcome: "RETRY", Edges: []pipeline.VisitEdge{{From: "work", TransitionIdx: 0, To: "work"}}}
	stuck := pipeline.Visit{Step: "work", Outcome: "RETRY", Edges: []pipeline.VisitEdge{{From: "work", TransitionIdx: 2, To: "stuck"}}}

	once := &pipeline.Task{Visits: []pipeline.Visit{retry, {Step: "work"}}}
	assert.Equal(t, []string{"work --RETRY--> work: 1 of 2"}, once.Loops(g))
	assert.Empty(t, once.RanOut(g))

	out := &pipeline.Task{Visits: []pipeline.Visit{retry, retry, stuck}}
	assert.Equal(t, []string{"work --RETRY--> work: 2 of 2"}, out.Loops(g))
	assert.Equal(t, []string{"work --RETRY--> work: 2 of 2"}, out.RanOut(g))
}
