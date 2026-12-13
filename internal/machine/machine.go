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

// State is a step a task stands at, or, with States, a group of steps: entering it enters its Initial, and its
// transitions hold for every step inside it that has none of its own for the event. State names are unique in the
// whole machine.
type State struct {
	// Type is "final" for a state a task ends at.
	Type    string                 `json:"type,omitempty" yaml:"type,omitempty"`
	Initial string                 `json:"initial,omitempty" yaml:"initial,omitempty"`
	States  map[string]State       `json:"states,omitempty" yaml:"states,omitempty"`
	Meta    Meta                   `json:"meta,omitzero" yaml:"meta,omitempty"`
	On      map[string]Transitions `json:"on,omitempty" yaml:"on,omitempty"`
}

// Final reports whether a task ends at the state.
func (s State) Final() bool { return s.Type == "final" }

// Meta says who works at a state: its Roles, or By the owner or the orchestrator.
type Meta struct {
	Roles []string `json:"roles,omitempty" yaml:"roles,omitempty"`
	By    string   `json:"by,omitempty" yaml:"by,omitempty"`
	// Branch: the state, or every step of a group, works on the task's branch, so it needs a git repository.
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

// Edge is a transition as the machine defines it: on an event in a state, to a target. A transition of a group
// is one Edge whichever of its steps the task takes it from.
type Edge struct {
	From, Event, To string
}

func (e Edge) String() string { return fmt.Sprintf("%s %s → %s", e.From, e.Event, e.To) }

// Move is what a task did: from a step, on an event, to the step it entered.
type Move struct {
	From, Event, To string
}

type index struct {
	all    map[string]State
	parent map[string]string
	dups   []string
}

func (m *Machine) index() index {
	ix := index{all: map[string]State{}, parent: map[string]string{}}
	var walk func(parent string, states map[string]State)
	walk = func(parent string, states map[string]State) {
		for _, name := range slices.Sorted(maps.Keys(states)) {
			if _, ok := ix.all[name]; ok {
				ix.dups = append(ix.dups, name)
				continue
			}
			ix.all[name], ix.parent[name] = states[name], parent
			walk(name, states[name].States)
		}
	}
	walk("", m.States)
	return ix
}

// State returns the state of the name at any depth.
func (m *Machine) State(name string) (State, bool) {
	s, ok := m.index().all[name]
	return s, ok
}

// Start returns the step a new task enters.
func (m *Machine) Start() string { return m.index().resolve(m.Initial) }

func (ix index) resolve(name string) string {
	for range len(ix.all) + 1 {
		s, ok := ix.all[name]
		if !ok || len(s.States) == 0 {
			return name
		}
		name = s.Initial
	}
	return name
}

// handler returns the state whose transitions on event a task at step takes: the step, or the nearest group
// around it.
func (ix index) handler(step, event string) (string, Transitions) {
	for name := step; name != ""; name = ix.parent[name] {
		if ts, ok := ix.all[name].On[event]; ok {
			return name, ts
		}
	}
	return "", nil
}

// Events returns the events a step takes, its groups' included, sorted.
func (m *Machine) Events(step string) []string {
	ix := m.index()
	events := map[string]bool{}
	for name := step; name != ""; name = ix.parent[name] {
		for event := range ix.all[name].On {
			events[event] = true
		}
	}
	return slices.Sorted(maps.Keys(events))
}

// Branch reports whether the step, or a group around it, works on the task's branch.
func (m *Machine) Branch(step string) bool {
	ix := m.index()
	for name := step; name != ""; name = ix.parent[name] {
		if ix.all[name].Meta.Branch {
			return true
		}
	}
	return false
}

// Limit returns the max of the edge's limit guard, or 0 when the edge has no limit.
func (m *Machine) Limit(e Edge) int {
	s, _ := m.State(e.From)
	for _, t := range s.On[e.Event] {
		if t.Target == e.To && t.Guard != nil {
			return t.Guard.Params.Max
		}
	}
	return 0
}

// Next returns the step a task at step enters on event, given how often it took each edge.
func (m *Machine) Next(step, event string, taken map[Edge]int) (string, error) {
	ix := m.index()
	state, ok := ix.all[step]
	if !ok {
		return "", fmt.Errorf("%s is not a state of the pipeline", step)
	}
	if state.Final() {
		return "", fmt.Errorf("the task ended at %s", step)
	}
	from, ts := ix.handler(step, event)
	if from == "" {
		return "", fmt.Errorf("%s takes %s, not %q", step, strings.Join(m.Events(step), " or "), event)
	}
	for _, t := range ts {
		if t.Guard == nil || taken[Edge{from, event, t.Target}] < t.Guard.Params.Max {
			return ix.resolve(t.Target), nil
		}
	}
	return "", fmt.Errorf("%s %s: every limit ran out", from, event)
}

// Edge returns the transition a move took, and false when the machine has none that leads there.
func (m *Machine) Edge(mv Move) (Edge, bool) {
	ix := m.index()
	from, ts := ix.handler(mv.From, mv.Event)
	for _, t := range ts {
		if ix.resolve(t.Target) == mv.To {
			return Edge{from, mv.Event, t.Target}, true
		}
	}
	return Edge{}, false
}

// RanOut returns the limited edges a move passed over: their limit had run out.
func (m *Machine) RanOut(mv Move) []Edge {
	ix := m.index()
	from, ts := ix.handler(mv.From, mv.Event)
	var out []Edge
	for _, t := range ts {
		if ix.resolve(t.Target) == mv.To {
			break
		}
		if t.Guard != nil {
			out = append(out, Edge{from, mv.Event, t.Target})
		}
	}
	return out
}

// step is a move a task can make between steps, with the transition that makes it.
type step struct {
	From, To string
	Edge     Edge
	Limited  bool
}

func (ix index) steps(name string) []step {
	var out []step
	events := map[string]bool{}
	for at := name; at != ""; at = ix.parent[at] {
		for event := range ix.all[at].On {
			events[event] = true
		}
	}
	for _, event := range slices.Sorted(maps.Keys(events)) {
		from, ts := ix.handler(name, event)
		for _, t := range ts {
			out = append(out, step{name, ix.resolve(t.Target), Edge{from, event, t.Target}, t.Guard != nil})
		}
	}
	return out
}

// Order returns the steps a task can stand at, breadth-first from the start, events in sorted order, then any
// step not reached; final steps come last.
func (m *Machine) Order() []string {
	ix := m.index()
	var order, finals []string
	seen := map[string]bool{}
	visit := func(name string) {
		state, ok := ix.all[name]
		if !ok || seen[name] || len(state.States) > 0 {
			return
		}
		seen[name] = true
		if state.Final() {
			finals = append(finals, name)
		} else {
			order = append(order, name)
		}
	}
	visit(ix.resolve(m.Initial))
	for i := 0; i < len(order); i++ {
		for _, s := range ix.steps(order[i]) {
			visit(s.To)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(ix.all)) {
		visit(name)
	}
	return append(order, finals...)
}

// Edges returns every transition the machine defines, by the order of the steps they leave from, then by event.
func (m *Machine) Edges() []Edge {
	ix := m.index()
	var out []Edge
	seen := map[Edge]bool{}
	for _, name := range m.Order() {
		for _, s := range ix.steps(name) {
			if !seen[s.Edge] {
				seen[s.Edge] = true
				out = append(out, s.Edge)
			}
		}
	}
	return out
}

// Loop is an elementary cycle of steps, the first one again at the end, with the limited edges on it.
type Loop struct {
	States  []string
	Limited []Edge
}

// Loops returns the elementary cycles of steps, each with the limited edges that cap it.
func (m *Machine) Loops() []Loop {
	return m.loops(func(step) bool { return true })
}

// Unlimited returns the cycles that pass no limited edge: the loops a task could run forever.
func (m *Machine) Unlimited() [][]string {
	var out [][]string
	for _, l := range m.loops(func(s step) bool { return !s.Limited }) {
		out = append(out, l.States)
	}
	return out
}

func (m *Machine) loops(keep func(step) bool) []Loop {
	ix := m.index()
	order := m.Order()
	id := map[string]int64{}
	g := simple.NewDirectedGraph()
	for i, name := range order {
		id[name] = int64(i)
		g.AddNode(simple.Node(i))
	}
	between := map[[2]string][]Edge{}
	var out []Loop
	for _, name := range order {
		for _, s := range ix.steps(name) {
			to, ok := id[s.To]
			if !ok || !keep(s) {
				continue
			}
			var limited []Edge
			if s.Limited {
				limited = []Edge{s.Edge}
			}
			if s.From == s.To {
				out = append(out, Loop{States: []string{s.From, s.To}, Limited: limited})
				continue
			}
			key := [2]string{s.From, s.To}
			between[key] = append(between[key], limited...)
			g.SetEdge(g.NewEdge(simple.Node(id[s.From]), simple.Node(to)))
		}
	}
	for _, cycle := range topo.DirectedCyclesIn(g) {
		l := Loop{}
		for i, n := range cycle {
			if i > 0 {
				for _, e := range between[[2]string{order[cycle[i-1].ID()], order[n.ID()]}] {
					if !slices.Contains(l.Limited, e) {
						l.Limited = append(l.Limited, e)
					}
				}
			}
		}
		out = append(out, rotate(l, cycle, order))
	}
	slices.SortFunc(out, func(a, b Loop) int { return slices.Compare(indexes(a.States, id), indexes(b.States, id)) })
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
	ix := m.index()
	for _, name := range ix.dups {
		add("pipeline: two states are named %s; a state's name is unique in the pipeline", name)
	}
	if _, ok := m.States[m.Initial]; !ok {
		add("pipeline.initial: %q is not a state at the top of pipeline.states", m.Initial)
	}
	path := func(name string) string {
		at := name
		for p := ix.parent[name]; p != ""; p = ix.parent[p] {
			at = p + ".states." + at
		}
		return "pipeline.states." + at
	}
	finals := 0
	for _, name := range slices.Sorted(maps.Keys(ix.all)) {
		state := ix.all[name]
		at := path(name)
		switch {
		case state.Final():
			finals++
			if len(state.On) > 0 || len(state.States) > 0 || len(state.Meta.Roles) > 0 || state.Meta.By != "" {
				add("%s is final: it has no transitions or states and nobody works at it", at)
			}
		case len(state.States) > 0:
			if _, ok := state.States[state.Initial]; !ok {
				add("%s.initial: %q is not one of its states", at, state.Initial)
			}
			if len(state.Meta.Roles) > 0 || state.Meta.By != "" {
				add("%s.meta: a group of states has no roles or by; its steps have them", at)
			}
		default:
			if state.Type != "" {
				add("%s.type: %q is not a type; a state is final or has no type", at, state.Type)
			}
			if state.Initial != "" {
				add("%s.initial is for a state with states", at)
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
			if len(m.Events(name)) == 0 {
				add("%s has no transitions: a state that ends a task is type: final", at)
			}
		}
		for _, event := range slices.Sorted(maps.Keys(state.On)) {
			ts := state.On[event]
			for i, t := range ts {
				if _, ok := ix.all[t.Target]; !ok {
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
	reached := map[string]bool{}
	for queue := []string{m.Start()}; len(queue) > 0; queue = queue[1:] {
		if !reached[queue[0]] {
			reached[queue[0]] = true
			for _, s := range ix.steps(queue[0]) {
				queue = append(queue, s.To)
			}
		}
	}
	ends := map[string]bool{}
	for changed := true; changed; {
		changed = false
		for _, name := range m.Order() {
			for _, s := range ix.steps(name) {
				if !ends[name] && (ends[s.To] || ix.all[s.To].Final()) {
					ends[name], changed = true, true
				}
			}
		}
	}
	for _, name := range m.Order() {
		if !reached[name] {
			add("%s is not reached from %s", path(name), m.Initial)
		}
		if !ends[name] && !ix.all[name].Final() {
			add("%s reaches no final state", path(name))
		}
	}
	for _, cycle := range m.Unlimited() {
		add("pipeline: the loop %s has no limit; give one of its transitions a limit guard", strings.Join(cycle, " → "))
	}
	return problems
}
