// Package machine is the pipeline as a state machine in the XState config shape; every loop passes a limited
// transition, so every task ends.
package machine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"gonum.org/v1/gonum/graph"
	"gonum.org/v1/gonum/graph/simple"
	"gonum.org/v1/gonum/graph/topo"
)

// Who does the work of a state that has no roles.
const (
	Owner        = "owner"
	Orchestrator = "orchestrator"
)

// LimitGuard is the one guard a transition takes: it holds while the task has taken the transition fewer than
// params.max times.
const LimitGuard = "limit"

type Machine struct {
	Initial string           `json:"initial" yaml:"initial"`
	States  map[string]State `json:"states" yaml:"states"`
}

type State struct {
	// Type is "final" for a state a task ends at.
	Type string                 `json:"type,omitempty" yaml:"type,omitempty"`
	Meta Meta                   `json:"meta,omitzero" yaml:"meta,omitempty"`
	On   map[string]Transitions `json:"on,omitempty" yaml:"on,omitempty"`
}

// Final reports whether a task ends at the state.
func (s State) Final() bool { return s.Type == "final" }

// Meta says who works at a state: its Roles, or By the owner or the orchestrator.
type Meta struct {
	Roles []string `json:"roles,omitempty" yaml:"roles,omitempty"`
	By    string   `json:"by,omitempty" yaml:"by,omitempty"`
	// Branch: the state works on the task's branch, so it needs a git repository.
	Branch bool `json:"branch,omitempty" yaml:"branch,omitempty"`
}

// Transitions are the candidates for one event, tried in order: the first whose guard holds is taken.
type Transitions []Transition

type Transition struct {
	Target string `json:"target" yaml:"target"`
	Guard  *Guard `json:"guard,omitempty" yaml:"guard,omitempty"`
}

type Guard struct {
	Type   string `json:"type" yaml:"type"`
	Params Params `json:"params" yaml:"params"`
}

type Params struct {
	Max int `json:"max" yaml:"max"`
}

// UnmarshalJSON reads the forms XState gives a transition: a target, a transition object, or a list of either.
func (ts *Transitions) UnmarshalJSON(data []byte) error {
	var list []json.RawMessage
	if err := json.Unmarshal(data, &list); err != nil {
		list = []json.RawMessage{data}
	}
	*ts = nil
	for _, raw := range list {
		var target string
		if json.Unmarshal(raw, &target) == nil {
			*ts = append(*ts, Transition{Target: target})
			continue
		}
		var t Transition
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&t); err != nil {
			return fmt.Errorf("a transition is a target, {target, guard} or a list of them: %w", err)
		}
		*ts = append(*ts, t)
	}
	return nil
}

// MarshalYAML writes a single unguarded transition as its target.
func (ts Transitions) MarshalYAML() (any, error) {
	if len(ts) == 1 && ts[0].Guard == nil {
		return ts[0].Target, nil
	}
	return []Transition(ts), nil
}

// Edge is a transition a task can take: from a state, on an event, to a state.
type Edge struct {
	From, Event, To string
}

func (e Edge) String() string { return fmt.Sprintf("%s %s → %s", e.From, e.Event, e.To) }

// Limit returns the max of the edge's limit guard, or 0 when the edge has no limit.
func (m *Machine) Limit(e Edge) int {
	for _, t := range m.States[e.From].On[e.Event] {
		if t.Target == e.To && t.Guard != nil {
			return t.Guard.Params.Max
		}
	}
	return 0
}

// Next returns the state a task at from enters on event, given how often it took each edge.
func (m *Machine) Next(from, event string, taken map[Edge]int) (string, error) {
	state, ok := m.States[from]
	if !ok {
		return "", fmt.Errorf("%s is not a state of the pipeline", from)
	}
	if state.Final() {
		return "", fmt.Errorf("the task ended at %s", from)
	}
	ts, ok := state.On[event]
	if !ok {
		return "", fmt.Errorf("%s takes %s, not %q", from, strings.Join(m.Events(from), " or "), event)
	}
	for _, t := range ts {
		if t.Guard == nil || taken[Edge{from, event, t.Target}] < t.Guard.Params.Max {
			return t.Target, nil
		}
	}
	return "", fmt.Errorf("%s %s: every limit ran out", from, event)
}

// RanOut returns the limited edges a task passed over on its way from one state to the next: their limit had run out.
func (m *Machine) RanOut(from, event, to string) []Edge {
	var out []Edge
	for _, t := range m.States[from].On[event] {
		if t.Target == to {
			break
		}
		if t.Guard != nil {
			out = append(out, Edge{from, event, t.Target})
		}
	}
	return out
}

// Events returns the events a state takes, sorted.
func (m *Machine) Events(state string) []string {
	return slices.Sorted(maps.Keys(m.States[state].On))
}

// Order returns the states breadth-first from the initial state, events in sorted order, then any state not
// reached; final states come last.
func (m *Machine) Order() []string {
	var order, finals []string
	seen := map[string]bool{}
	visit := func(name string) {
		state, ok := m.States[name]
		if !ok || seen[name] {
			return
		}
		seen[name] = true
		if state.Final() {
			finals = append(finals, name)
		} else {
			order = append(order, name)
		}
	}
	visit(m.Initial)
	for i := 0; i < len(order); i++ {
		for _, e := range m.edgesFrom(order[i]) {
			visit(e.To)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(m.States)) {
		visit(name)
	}
	return append(order, finals...)
}

// Edges returns every transition of the machine in Order, then by event.
func (m *Machine) Edges() []Edge {
	var out []Edge
	for _, name := range m.Order() {
		out = append(out, m.edgesFrom(name)...)
	}
	return out
}

func (m *Machine) edgesFrom(name string) []Edge {
	var out []Edge
	for _, event := range m.Events(name) {
		for _, t := range m.States[name].On[event] {
			out = append(out, Edge{name, event, t.Target})
		}
	}
	return out
}

// Loop is an elementary cycle of the machine: its states in order, the first one again at the end, and the
// limited edges on it.
type Loop struct {
	States  []string
	Limited []Edge
}

// Loops returns the elementary cycles of the machine, each with the limited edges that cap it.
func (m *Machine) Loops() []Loop {
	return m.loops(func(Edge) bool { return true })
}

// Unlimited returns the cycles that pass no limited edge: the loops a task could run forever.
func (m *Machine) Unlimited() [][]string {
	var out [][]string
	for _, l := range m.loops(func(e Edge) bool { return m.Limit(e) == 0 }) {
		out = append(out, l.States)
	}
	return out
}

func (m *Machine) loops(keep func(Edge) bool) []Loop {
	order := m.Order()
	id := map[string]int64{}
	for i, name := range order {
		id[name] = int64(i)
	}
	g := simple.NewDirectedGraph()
	for i := range order {
		g.AddNode(simple.Node(i))
	}
	between := map[[2]string][]Edge{}
	var out []Loop
	for _, e := range m.Edges() {
		to, ok := id[e.To]
		if !ok || !keep(e) {
			continue
		}
		if e.From == e.To {
			out = append(out, Loop{States: []string{e.From, e.To}, Limited: limited(m, []Edge{e})})
			continue
		}
		between[[2]string{e.From, e.To}] = append(between[[2]string{e.From, e.To}], e)
		g.SetEdge(g.NewEdge(simple.Node(id[e.From]), simple.Node(to)))
	}
	for _, cycle := range topo.DirectedCyclesIn(g) {
		l := Loop{}
		for i, n := range cycle {
			l.States = append(l.States, order[n.ID()])
			if i > 0 {
				l.Limited = append(l.Limited, limited(m, between[[2]string{order[cycle[i-1].ID()], order[n.ID()]}])...)
			}
		}
		out = append(out, rotate(l, cycle, order))
	}
	slices.SortFunc(out, func(a, b Loop) int { return slices.Compare(indexes(a.States, id), indexes(b.States, id)) })
	return out
}

func limited(m *Machine, edges []Edge) []Edge {
	var out []Edge
	for _, e := range edges {
		if m.Limit(e) > 0 {
			out = append(out, e)
		}
	}
	return out
}

func rotate(l Loop, cycle []graph.Node, order []string) Loop {
	n := len(cycle) - 1
	start := 0
	for i := 1; i < n; i++ {
		if cycle[i].ID() < cycle[start].ID() {
			start = i
		}
	}
	states := make([]string, 0, n+1)
	for i := range n {
		states = append(states, order[cycle[(start+i)%n].ID()])
	}
	l.States = append(states, states[0])
	return l
}

func indexes(states []string, id map[string]int64) []int64 {
	out := make([]int64, len(states))
	for i, s := range states {
		out[i] = id[s]
	}
	return out
}

// Validate lists what is wrong with the machine; roles names the roles a state may seat.
func (m *Machine) Validate(roles func(string) bool) []string {
	var problems []string
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }

	if len(m.States) == 0 {
		return []string{"pipeline.states is empty"}
	}
	if _, ok := m.States[m.Initial]; !ok {
		add("pipeline.initial: %q is not a state", m.Initial)
	}
	finals := 0
	for _, name := range slices.Sorted(maps.Keys(m.States)) {
		state := m.States[name]
		at := "pipeline.states." + name
		if state.Final() {
			finals++
			if len(state.On) > 0 || len(state.Meta.Roles) > 0 || state.Meta.By != "" {
				add("%s is final: it has no transitions and nobody works at it", at)
			}
			continue
		}
		if state.Type != "" {
			add("%s.type: %q is not a type; a state is final or has no type", at, state.Type)
		}
		switch {
		case len(state.Meta.Roles) > 0 && state.Meta.By != "":
			add("%s.meta has both roles and by", at)
		case len(state.Meta.Roles) == 0 && state.Meta.By != Owner && state.Meta.By != Orchestrator:
			add("%s.meta needs roles, or by: owner or orchestrator", at)
		}
		for _, role := range state.Meta.Roles {
			if !roles(role) {
				add("%s.meta.roles: %s is not in roles", at, role)
			}
		}
		if len(state.On) == 0 {
			add("%s has no transitions: a state that ends a task is type: final", at)
		}
		for _, event := range m.Events(name) {
			ts := state.On[event]
			for i, t := range ts {
				if _, ok := m.States[t.Target]; !ok {
					add("%s.on.%s: %q is not a state", at, event, t.Target)
				}
				switch {
				case t.Guard == nil && i < len(ts)-1:
					add("%s.on.%s: the transition to %s has no guard, so the ones after it are never taken", at, event, t.Target)
				case t.Guard != nil && t.Guard.Type != LimitGuard:
					add("%s.on.%s: guard %q is not a guard; the guard is %s", at, event, t.Guard.Type, LimitGuard)
				case t.Guard != nil && t.Guard.Params.Max < 1:
					add("%s.on.%s: the limit to %s needs params.max of at least 1", at, event, t.Target)
				case t.Guard != nil && i == len(ts)-1:
					add("%s.on.%s: the limit to %s needs a transition after it, taken once the limit runs out", at, event, t.Target)
				}
			}
		}
	}
	if finals == 0 {
		add("pipeline has no final state")
	}
	if len(problems) > 0 {
		return problems
	}
	reached := m.Order()
	ends := m.reachingFinal()
	for _, name := range reached {
		if name != m.Initial && !m.reachable(name) {
			add("pipeline.states.%s is not reached from %s", name, m.Initial)
		}
		if !ends[name] {
			add("pipeline.states.%s reaches no final state", name)
		}
	}
	for _, cycle := range m.Unlimited() {
		add("pipeline: the loop %s has no limit; give one of its transitions a limit guard", strings.Join(cycle, " → "))
	}
	return problems
}

func (m *Machine) reachable(name string) bool {
	seen := map[string]bool{m.Initial: true}
	queue := []string{m.Initial}
	for len(queue) > 0 {
		for _, e := range m.edgesFrom(queue[0]) {
			if !seen[e.To] {
				seen[e.To] = true
				queue = append(queue, e.To)
			}
		}
		queue = queue[1:]
	}
	return seen[name]
}

func (m *Machine) reachingFinal() map[string]bool {
	ends := map[string]bool{}
	for name, state := range m.States {
		ends[name] = state.Final()
	}
	for changed := true; changed; {
		changed = false
		for _, e := range m.Edges() {
			if ends[e.To] && !ends[e.From] {
				ends[e.From], changed = true, true
			}
		}
	}
	return ends
}
