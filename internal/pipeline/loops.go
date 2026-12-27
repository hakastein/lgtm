package pipeline

import (
	"fmt"
	"maps"
	"slices"

	"github.com/hakastein/lgtm/internal/workflow"
)

// Loops lists every limited transition the task has taken since the last decision at a gate, with its count.
func (t *Task) Loops(g *workflow.Graph) []string {
	taken := t.Taken(g)
	var out []string
	for _, from := range slices.Sorted(maps.Keys(g.Transitions)) {
		for _, tr := range g.Transitions[from] {
			if n := taken[workflow.TransitionKey{From: from, Idx: tr.Idx}]; tr.LimitMax > 0 && n > 0 {
				out = append(out, formatLoop(tr, n))
			}
		}
	}
	return out
}

// RanOut lists the limited transitions that the last move of the task passed over because their limit is used up.
func (t *Task) RanOut(g *workflow.Graph) []string {
	hist := t.History()
	if len(hist) == 0 {
		return nil
	}
	taken := t.Taken(g)
	seen := map[workflow.TransitionKey]bool{}
	var out []string
	for _, e := range hist[len(hist)-1].Edges {
		list := g.Transitions[e.From]
		if e.TransitionIdx < 0 || e.TransitionIdx >= len(list) {
			continue
		}
		chosen := list[e.TransitionIdx]
		for _, tr := range list {
			if tr.Idx >= e.TransitionIdx || tr.LimitMax <= 0 {
				continue
			}
			if chosen.Outcome != "" && tr.Outcome != "" && tr.Outcome != chosen.Outcome {
				continue
			}
			k := workflow.TransitionKey{From: e.From, Idx: tr.Idx}
			if taken[k] >= tr.LimitMax && !seen[k] {
				seen[k] = true
				out = append(out, formatLoop(tr, taken[k]))
			}
		}
	}
	return out
}

func formatLoop(tr workflow.TransitionSpec, taken int) string {
	label := "cond"
	switch {
	case tr.Label != "":
		label = tr.Label
	case tr.Outcome != "":
		label = tr.Outcome
	}
	return fmt.Sprintf("%s --%s--> %s: %d of %d", tr.From, label, tr.To, taken, tr.LimitMax)
}
