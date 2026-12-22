package workflow

import (
	"fmt"
	"slices"
	"strings"

	"gonum.org/v1/gonum/graph/simple"
	"gonum.org/v1/gonum/graph/topo"
)

// ValidateGraph verifies structural invariants on g: start and exit existence, reroute exit integrity across nested
// workflows, and that every agent step and gate is reachable from the start and reaches a top-level exit.
func (g *Graph) ValidateGraph() error {
	if g.StartStep == "" {
		return fmt.Errorf("workflow %q has no start step", g.Name)
	}
	if _, ok := g.Steps[g.StartStep]; !ok {
		return fmt.Errorf("start step %q does not exist", g.StartStep)
	}
	hasTopExit := false
	for _, st := range g.Steps {
		if st.Kind == KindExit && st.Parent == "" {
			hasTopExit = true
			break
		}
	}
	if !hasTopExit {
		return fmt.Errorf("workflow %q has no top-level exit", g.Name)
	}

	// Enforce the reroute exit invariant on the transitions of nested workflows too.
	for from, list := range g.Transitions {
		src, ok := g.Steps[from]
		if !ok {
			continue
		}
		if src.Kind == KindWorkflow {
			for _, t := range list {
				toState := g.Steps[t.To]
				toBase := exitLocalName(toState)
				toRerouted := toState.Kind == KindExit && toBase == ReroutedOutcome
				if toRerouted && t.Outcome != ReroutedOutcome {
					return withPlace(t.Place, fmt.Sprintf("transition from %q to %q must come from a %q exit", from, t.To, ReroutedOutcome))
				}
				if t.Outcome == ReroutedOutcome && !toRerouted {
					return withPlace(t.Place, fmt.Sprintf("transition from %q on %q must target a %q exit", from, ReroutedOutcome, ReroutedOutcome))
				}
			}
		}
	}

	// Build leaf-to-leaf/top-exit adjacency for reachability.
	adj := map[string][]string{}
	leafSteps := []string{}
	for _, name := range g.StepOrder() {
		st := g.Steps[name]
		if st.Kind == KindAgent || st.Kind == KindGate {
			leafSteps = append(leafSteps, name)
			adj[name] = g.leafTargets(name, false)
		}
	}

	// Forward BFS from StartStep.
	reached := map[string]bool{g.StartStep: true}
	queue := []string{g.StartStep}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, nxt := range adj[cur] {
			if !reached[nxt] {
				reached[nxt] = true
				queue = append(queue, nxt)
			}
		}
	}
	for _, name := range leafSteps {
		if !reached[name] {
			return withPlace(g.Steps[name].Place, fmt.Sprintf("step %q is unreachable from start step %q", name, g.StartStep))
		}
	}

	// Reverse fixed point from top-level exits.
	canExit := map[string]bool{}
	for name, st := range g.Steps {
		if st.Kind == KindExit && st.Parent == "" {
			canExit[name] = true
		}
	}
	for changed := true; changed; {
		changed = false
		for _, name := range leafSteps {
			if canExit[name] {
				continue
			}
			for _, nxt := range adj[name] {
				if canExit[nxt] {
					canExit[name] = true
					changed = true
					break
				}
			}
		}
	}
	for _, name := range leafSteps {
		if !canExit[name] {
			return withPlace(g.Steps[name].Place, fmt.Sprintf("step %q cannot reach any exit", name))
		}
	}
	return nil
}

// Unlimited returns all elementary cycles in g that contain no limited transition and no gate.
func (g *Graph) Unlimited() [][]string {
	if g == nil {
		return nil
	}
	var nodes []string
	nodeID := map[string]int64{}
	for _, name := range g.StepOrder() {
		st := g.Steps[name]
		if st.Kind == KindAgent {
			nodeID[name] = int64(len(nodes))
			nodes = append(nodes, name)
		}
	}
	dg := simple.NewDirectedGraph()
	for i := range nodes {
		dg.AddNode(simple.Node(int64(i)))
	}
	var cycles [][]string
	seenSelf := map[string]bool{}
	for _, from := range nodes {
		for _, to := range g.leafTargets(from, true) {
			if _, ok := nodeID[to]; !ok {
				continue
			}
			if to == from {
				if !seenSelf[from] {
					seenSelf[from] = true
					cycles = append(cycles, []string{from, from})
				}
				continue
			}
			if !dg.HasEdgeFromTo(nodeID[from], nodeID[to]) {
				dg.SetEdge(dg.NewEdge(simple.Node(nodeID[from]), simple.Node(nodeID[to])))
			}
		}
	}
	for _, raw := range topo.DirectedCyclesIn(dg) {
		if len(raw) < 2 {
			continue
		}
		// topo.DirectedCyclesIn returns [v0, v1, ..., v0]; normalize starting at smallest name.
		body := make([]string, len(raw)-1)
		minIdx := 0
		for i := 0; i < len(raw)-1; i++ {
			body[i] = nodes[raw[i].ID()]
			if body[i] < body[minIdx] {
				minIdx = i
			}
		}
		norm := make([]string, 0, len(body)+1)
		norm = append(norm, body[minIdx:]...)
		norm = append(norm, body[:minIdx]...)
		norm = append(norm, body[minIdx])
		cycles = append(cycles, norm)
	}
	slices.SortFunc(cycles, func(a, b []string) int {
		return strings.Compare(strings.Join(a, "\x00"), strings.Join(b, "\x00"))
	})
	return cycles
}

// leafTargets resolves all agent steps and gates (or top-level exits) reachable in one logical move from from.
// When unlimitedOnly is true, any transition with LimitMax > 0 is excluded.
func (g *Graph) leafTargets(from string, unlimitedOnly bool) []string {
	var out []string
	seen := map[string]bool{}
	var follow func(target string, depth int)
	follow = func(target string, depth int) {
		if depth > 64 {
			return
		}
		st, ok := g.Steps[target]
		if !ok {
			return
		}
		switch st.Kind {
		case KindWorkflow:
			follow(st.StartStep, depth+1)
		case KindExit:
			if st.Parent == "" {
				if !seen[target] {
					seen[target] = true
					out = append(out, target)
				}
				return
			}
			local := exitLocalName(st)
			for _, pt := range g.Transitions[st.Parent] {
				if pt.Outcome != local {
					continue
				}
				if unlimitedOnly && pt.LimitMax > 0 {
					continue
				}
				follow(pt.To, depth+1)
			}
		default:
			if !seen[target] {
				seen[target] = true
				out = append(out, target)
			}
		}
	}
	for _, t := range g.Transitions[from] {
		if unlimitedOnly && t.LimitMax > 0 {
			continue
		}
		follow(t.To, 0)
	}
	return out
}

// StepOrder returns the names of all steps, nested workflows and exits in declaration order; a graph without a
// recorded order returns them sorted.
func (g *Graph) StepOrder() []string {
	if len(g.Order) > 0 {
		return g.Order
	}
	names := make([]string, 0, len(g.Steps))
	for name := range g.Steps {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func exitLocalName(st StepSpec) string {
	if st.Parent == "" {
		return st.Name
	}
	return strings.TrimPrefix(st.Name, st.Parent+"/")
}

type locatedError struct {
	place string
	msg   string
}

func (e *locatedError) Error() string {
	return fmt.Sprintf("%s: %s", e.place, e.msg)
}

func withPlace(place, msg string) error {
	if place != "" {
		return &locatedError{place: place, msg: msg}
	}
	return fmt.Errorf("%s", msg)
}
