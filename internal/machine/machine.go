// Package machine is the pipeline as a state machine in the XState config shape; every loop passes a limited
// transition, so every task ends.
package machine

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"gonum.org/v1/gonum/graph"
	"gonum.org/v1/gonum/graph/simple"
	"gonum.org/v1/gonum/graph/topo"

	"github.com/hakastein/lgtm/internal/rundir"
)

// Who does the work of a state that has no roles.
const (
	Owner        = "owner"
	Orchestrator = "orchestrator"
)

// LimitGuard is the one guard a transition takes: it holds while the task has taken the transition fewer than
// params.max times.
const LimitGuard = "limit"

const (
	// PersistentGroup keeps the agent until the task leaves the step's innermost group, including a transition of the
	// group back into itself.
	PersistentGroup = "group"
	// PersistentTask keeps the agent until the task ends.
	PersistentTask = "task"
)

type Machine struct {
	Initial string           `json:"initial" yaml:"initial"`
	States  map[string]State `json:"states" yaml:"states"`
}

// Empty reports whether no pipeline was given: omitted, null and {} alike.
// A pipeline with only some of its keys is not empty, so Validate names what it lacks.
func (m *Machine) Empty() bool {
	return m.Initial == "" && len(m.States) == 0
}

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
	// File is a step-specific instructions file for whoever works at the step.
	File string `json:"file,omitempty" yaml:"file,omitempty"`
	// Branch: the state, or every step of a group, works on the task's branch, so it needs a git repository.
	Branch bool `json:"branch,omitempty" yaml:"branch,omitempty"`
	// Persistent is how long the agents of the step's roles are kept: PersistentGroup, PersistentTask, or nil for a
	// new agent on every launch.
	Persistent *string `json:"persistent,omitempty" yaml:"persistent,omitempty"`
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

// TransitionForms is the decode hook of the forms XState gives a transition: a target, a transition object, or a list
// of either.
func TransitionForms(from, to reflect.Type, value any) (any, error) {
	switch {
	case to == reflect.TypeFor[Transitions]() && from.Kind() != reflect.Slice:
		return []any{value}, nil
	case to == reflect.TypeFor[Transition]() && from.Kind() == reflect.String:
		return map[string]any{"target": value}, nil
	}
	return value, nil
}

// MarshalYAML writes a single unguarded transition as its target.
func (ts Transitions) MarshalYAML() (any, error) {
	if len(ts) == 1 && ts[0].Guard == nil {
		return ts[0].Target, nil
	}
	return []Transition(ts), nil
}

// Edge is a transition as the machine defines it: on an event in a state, to a target.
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

// Final states of different groups may share a name, so theirs is keyed "<group>/<name>".
func (m *Machine) index() index {
	ix := index{all: map[string]State{}, parent: map[string]string{}}
	var walk func(parent string, states map[string]State)
	walk = func(parent string, states map[string]State) {
		for _, name := range slices.Sorted(maps.Keys(states)) {
			key := name
			if states[name].Final() && parent != "" {
				key = parent + "/" + name
			}
			if _, ok := ix.all[key]; ok {
				ix.dups = append(ix.dups, name)
				continue
			}
			ix.all[key], ix.parent[key] = states[name], parent
			walk(key, states[name].States)
		}
	}
	walk("", m.States)
	return ix
}

func (ix index) key(parent, name string) string {
	if s, ok := ix.all[parent+"/"+name]; ok && parent != "" && s.Final() {
		return parent + "/" + name
	}
	return name
}

func display(key string) string {
	return key[strings.LastIndex(key, "/")+1:]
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
		name = ix.key(name, s.Initial)
	}
	return name
}

func (ix index) exit(name string) bool {
	return ix.all[name].Final() && ix.parent[name] != ""
}

type link struct {
	edge    Edge
	limited bool
	skipped []Edge
}

type path struct {
	links []link
	to    string
}

func (ix index) paths(state, event string) []path {
	var out []path
	var skipped []Edge
	for _, t := range ix.all[state].On[event] {
		l := link{Edge{state, event, t.Target}, t.Guard != nil, slices.Clone(skipped)}
		if target := ix.key(ix.parent[state], t.Target); ix.exit(target) {
			for _, rest := range ix.paths(ix.parent[target], t.Target) {
				out = append(out, path{append([]link{l}, rest.links...), rest.to})
			}
		} else {
			out = append(out, path{[]link{l}, ix.resolve(target)})
		}
		if t.Guard != nil {
			skipped = append(skipped, l.edge)
		}
	}
	return out
}

// Events returns the events a step takes, sorted.
func (m *Machine) Events(step string) []string {
	return slices.Sorted(maps.Keys(m.index().all[step].On))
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

// Group returns the step's immediate parent group, or "" for a top-level or unknown state.
func (m *Machine) Group(step string) string { return m.index().parent[step] }

// Leaves reports whether mv exits group, takes a transition of group or an enclosing group (including back into
// itself), or lands outside group. A non-nil taken selects the guarded path for mv; nil takes the first matching path.
func (m *Machine) Leaves(mv Move, group string, taken map[Edge]int) bool {
	ix := m.index()
	if p, ok := ix.pathWith(mv, taken); ok {
		for _, l := range p.links {
			if l.edge.From == group || ix.inside(group, l.edge.From) {
				return true
			}
		}
	}
	return !ix.inside(mv.To, group)
}

func (ix index) inside(name, group string) bool {
	for p := ix.parent[name]; p != ""; p = ix.parent[p] {
		if p == group {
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
	if _, ok := state.On[event]; !ok {
		return "", fmt.Errorf("%s takes %s, not %q", step, strings.Join(m.Events(step), " or "), event)
	}
	from := step
	for range len(ix.all) + 1 {
		var next string
		for _, t := range ix.all[from].On[event] {
			if t.Guard == nil || taken[Edge{from, event, t.Target}] < t.Guard.Params.Max {
				next = t.Target
				break
			}
		}
		if next == "" {
			return "", fmt.Errorf("%s %s: every limit ran out", from, event)
		}
		target := ix.key(ix.parent[from], next)
		if !ix.exit(target) {
			return ix.resolve(target), nil
		}
		from, event = ix.parent[target], next
	}
	return "", fmt.Errorf("%s %s: the way out of its groups loops", step, event)
}

// Edges returns the transitions mv took, out of groups included, and false when the machine has no way there. A non-nil
// taken selects the guarded path for mv; nil takes the first matching path.
func (m *Machine) Edges(mv Move, taken map[Edge]int) ([]Edge, bool) {
	p, ok := m.index().pathWith(mv, taken)
	if !ok {
		return nil, false
	}
	out := make([]Edge, len(p.links))
	for i, l := range p.links {
		out[i] = l.edge
	}
	return out, true
}

// RanOut returns the limited edges a move passed over: their limit had run out.
func (m *Machine) RanOut(mv Move) []Edge {
	p, _ := m.index().path(mv)
	var out []Edge
	for _, l := range p.links {
		out = append(out, l.skipped...)
	}
	return out
}

func (ix index) path(mv Move) (path, bool) {
	for _, p := range ix.paths(mv.From, mv.Event) {
		if p.to == mv.To {
			return p, true
		}
	}
	return path{}, false
}

func (ix index) pathWith(mv Move, taken map[Edge]int) (path, bool) {
	if taken != nil {
		if p, ok := ix.follow(mv.From, mv.Event, taken); ok && p.to == mv.To {
			return p, true
		}
	}
	return ix.path(mv)
}

func (ix index) follow(step, event string, taken map[Edge]int) (path, bool) {
	if state, ok := ix.all[step]; !ok || state.Final() {
		return path{}, false
	}
	if _, ok := ix.all[step].On[event]; !ok {
		return path{}, false
	}
	from := step
	var links []link
	for range len(ix.all) + 1 {
		var chosen *Transition
		var skipped []Edge
		for i := range ix.all[from].On[event] {
			t := &ix.all[from].On[event][i]
			e := Edge{from, event, t.Target}
			if t.Guard == nil || taken[e] < t.Guard.Params.Max {
				chosen = t
				break
			}
			skipped = append(skipped, e)
		}
		if chosen == nil {
			return path{}, false
		}
		links = append(links, link{
			edge:    Edge{from, event, chosen.Target},
			limited: chosen.Guard != nil,
			skipped: skipped,
		})
		target := ix.key(ix.parent[from], chosen.Target)
		if !ix.exit(target) {
			return path{links: links, to: ix.resolve(target)}, true
		}
		from, event = ix.parent[target], chosen.Target
	}
	return path{}, false
}

type step struct {
	From, To string
	Edges    []Edge
	Limited  []Edge
	// Plain: every transition of the step is the first one tried for its event, with no limit.
	Plain bool
}

func (ix index) steps(name string) []step {
	var out []step
	for _, event := range slices.Sorted(maps.Keys(ix.all[name].On)) {
		for _, p := range ix.paths(name, event) {
			s := step{From: name, To: p.to, Plain: true}
			for _, l := range p.links {
				s.Plain = s.Plain && !l.limited && len(l.skipped) == 0
				s.Edges = append(s.Edges, l.edge)
				if l.limited {
					s.Limited = append(s.Limited, l.edge)
				}
			}
			out = append(out, s)
		}
	}
	return out
}

// Order returns the steps a task can stand at, breadth-first from the start; the ones that end a task come last.
func (m *Machine) Order() []string {
	ix := m.index()
	var order, finals []string
	seen := map[string]bool{}
	visit := func(name string) {
		state, ok := ix.all[name]
		if !ok || seen[name] || len(state.States) > 0 || ix.exit(name) {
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

// Transitions returns every transition the machine defines, by the order of the steps that lead to them.
func (m *Machine) Transitions() []Edge {
	ix := m.index()
	var out []Edge
	seen := map[Edge]bool{}
	for _, name := range m.Order() {
		for _, s := range ix.steps(name) {
			for _, e := range s.Edges {
				if !seen[e] {
					seen[e] = true
					out = append(out, e)
				}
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

// Unlimited returns the cycles that pass no limited edge and no owner step: the loops a task could run forever.
func (m *Machine) Unlimited() [][]string {
	ix := m.index()
	byOwner := func(name string) bool { return ix.all[name].Meta.By == Owner }
	var out [][]string
	for _, l := range m.loops(func(s step) bool { return len(s.Limited) == 0 && !byOwner(s.From) && !byOwner(s.To) }) {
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
			if s.From == s.To {
				out = append(out, Loop{States: []string{s.From, s.To}, Limited: s.Limited})
				continue
			}
			key := [2]string{s.From, s.To}
			between[key] = append(between[key], s.Limited...)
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
		add("pipeline: two states are named %s; a step's or a group's name is unique in the pipeline", name)
	}
	if _, ok := m.States[m.Initial]; !ok {
		add("pipeline.initial: %q is not a state at the top of pipeline.states", m.Initial)
	}
	path := func(name string) string {
		at := name
		if ix.exit(name) {
			at = display(name)
		}
		for p := ix.parent[name]; p != ""; p = ix.parent[p] {
			at = p + ".states." + at
		}
		return "pipeline.states." + at
	}
	ends := 0
	for _, name := range slices.Sorted(maps.Keys(ix.all)) {
		state := ix.all[name]
		at := path(name)
		if state.Meta.Persistent != nil {
			switch p := *state.Meta.Persistent; {
			case p != PersistentGroup && p != PersistentTask:
				add("%s.meta.persistent: %q is not %s or %s", at, p, PersistentGroup, PersistentTask)
			case state.Final() || len(state.States) > 0 || len(state.Meta.Roles) == 0:
				add("%s.meta.persistent is for a step with roles", at)
			case p == PersistentGroup && ix.parent[name] == "":
				add("%s.meta.persistent: %s is for a step inside a group", at, PersistentGroup)
			}
		}
		switch {
		case state.Final():
			if ix.parent[name] == "" {
				ends++
			}
			if len(state.On) > 0 || len(state.States) > 0 || len(state.Meta.Roles) > 0 || state.Meta.By != "" {
				add("%s is final: it has no transitions or states and nobody works at it", at)
			}
		case len(state.States) > 0:
			if s, ok := state.States[state.Initial]; !ok || s.Final() {
				add("%s.initial: %q is not one of its steps", at, state.Initial)
			}
			if len(state.Meta.Roles) > 0 || state.Meta.By != "" {
				add("%s.meta: a group of states has no roles or by; its steps have them", at)
			}
			exits := 0
			for child, s := range state.States {
				if s.Final() {
					exits++
					if _, ok := state.On[child]; !ok {
						add("%s.on.%s: the group needs a transition for its final state %s", at, child, child)
					}
				}
			}
			if exits == 0 {
				add("%s has no final state: a group is left through its final states", at)
			}
			for event := range state.On {
				if s, ok := state.States[event]; !ok || !s.Final() {
					add("%s.on.%s: %s is not a final state of the group; a group's transitions are named by them", at, event, event)
				}
			}
		default:
			if err := rundir.Step(name); err != nil {
				add("%s: %v", at, err)
			}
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
			seenRoles := map[string]int{}
			for _, role := range state.Meta.Roles {
				seenRoles[role]++
				if seenRoles[role] == 2 {
					add("%s.meta.roles: %s is listed twice", at, role)
				}
				if seenRoles[role] > 1 {
					continue
				}
				if !roles(role) {
					add("%s.meta.roles: %s is not in roles", at, role)
				}
			}
			if len(state.On) == 0 {
				add("%s has no transitions: a state that ends a task is type: final", at)
			}
		}
		for _, event := range slices.Sorted(maps.Keys(state.On)) {
			ts := state.On[event]
			for i, t := range ts {
				siblings := m.States
				if p := ix.parent[name]; p != "" {
					siblings = ix.all[p].States
				}
				if _, ok := siblings[t.Target]; !ok {
					if _, elsewhere := ix.all[t.Target]; elsewhere {
						add("%s.on.%s: %s is not in the same group; a group is left through its final states", at, event, t.Target)
					} else {
						add("%s.on.%s: %q is not a state", at, event, t.Target)
					}
				}
				switch {
				case t.Guard == nil && i < len(ts)-1:
					add("%s.on.%s: the transition to %s has no guard, so the ones after it are never taken", at, event, t.Target)
				case t.Guard != nil && t.Guard.Type != LimitGuard:
					add("%s.on.%s: guard %q is not a guard; the guard is %s", at, event, t.Guard.Type, LimitGuard)
				case t.Guard != nil && t.Guard.Params.Max < 1:
					add("%s.on.%s: the limit to %s needs params.max of at least 1", at, event, t.Target)
				case t.Guard != nil && state.Meta.By == Owner:
					add("%s.on.%s: the owner decides at %s, so its transitions take no limit", at, event, display(name))
				case t.Guard != nil && i == len(ts)-1:
					add("%s.on.%s: the limit to %s needs a transition after it, taken once the limit runs out", at, event, t.Target)
				}
			}
		}
	}
	if ends == 0 {
		add("pipeline has no final state at the top of pipeline.states")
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
	finished := map[string]bool{}
	for changed := true; changed; {
		changed = false
		for _, name := range m.Order() {
			for _, s := range ix.steps(name) {
				if !finished[name] && (finished[s.To] || ix.all[s.To].Final()) {
					finished[name], changed = true, true
				}
			}
		}
	}
	for _, name := range m.Order() {
		if !reached[name] {
			add("%s is not reached from %s", path(name), m.Initial)
		}
		if !finished[name] && !ix.all[name].Final() {
			add("%s reaches no final state", path(name))
		}
	}
	for _, cycle := range m.Unlimited() {
		add("pipeline: the loop %s has no limit; give one of its transitions a limit guard, or lead it through an owner step", strings.Join(cycle, " → "))
	}
	return problems
}
