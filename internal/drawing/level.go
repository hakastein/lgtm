package drawing

import (
	"slices"
	"strings"

	"github.com/hakastein/lgtm/internal/workflow"
)

// When several outcomes share a line, the smallest class wins.
type class int

const (
	classMain class = iota
	classBack
	classGate
	classPlain
	classEnd
)

// taken is one route of an outcome that a line or a tag stands for.
type taken struct {
	o   *outcome
	nth int
}

func (t taken) route() route { return t.o.routes[t.nth] }

type state struct {
	id    string
	kind  workflow.StepKind
	who   string
	ghost bool // a step of another level the main path goes on to
	leaf  string
	main  bool
	free  bool // placed by arrange
	// closing marks a step or an exit after which the task never returns to the main path.
	closing bool
	x, y    float64
	tags    []*tag
}

// tag is an outcome that leaves the level or returns to its own step.
type tag struct {
	to    string
	class class
	self  bool
	takes []taken
}

type edge struct {
	a, b    *state
	class   class
	endless bool
	takes   []taken
}

// level is one state machine: the steps directly inside box, with every nested workflow as a single state.
type level struct {
	box    string
	states []*state
	edges  []*edge
	nested bool // some state is a nested workflow
}

func (l *level) state(id string) *state {
	for _, s := range l.states {
		if s.id == id {
			return s
		}
	}
	return nil
}

func (l *level) edge(a, b *state) *edge {
	for _, e := range l.edges {
		if e.a == a && e.b == b {
			return e
		}
	}
	return nil
}

func (c *chart) level(box string) *level {
	l := &level{box: box}
	main := c.levelPath(l)
	for _, name := range c.g.StepOrder() {
		st := c.g.Steps[name]
		if st.Parent != box || st.Kind == workflow.KindExit {
			continue
		}
		l.nested = l.nested || st.Kind == workflow.KindWorkflow
		if l.state(name) != nil {
			continue
		}
		s := c.newState(name)
		s.free, s.closing = true, c.closing(s.leaf)
		l.states = append(l.states, s)
	}
	c.connect(l, main)
	l.arrange()
	return l
}

func (c *chart) newState(name string) *state {
	st := c.g.Steps[name]
	s := &state{id: name, kind: st.Kind, leaf: c.enter(name)}
	for _, slot := range st.Slots {
		role := slot.Role
		if role == "" {
			role = slot.Slot
		}
		if !slices.Contains(strings.Split(s.who, ", "), role) {
			s.who = strings.TrimPrefix(s.who+", "+role, ", ")
		}
	}
	if st.Kind == workflow.KindGate {
		s.who = "owner decides"
	}
	return s
}

// levelPath puts the main path of the level in a row and returns the outcomes that form it.
func (c *chart) levelPath(l *level) map[*outcome]bool {
	main, seen := map[*outcome]bool{}, map[string]bool{}
	step := c.g.StartStep
	if l.box != "" {
		step = c.enter(l.box)
	}
	column := 1.0
	for {
		name := c.within(l.box, step)
		if name == "" {
			// The path leaves the level: the step it goes on to stays visible at the end of the row.
			s := c.newState(c.outside(l.box, step))
			s.ghost, s.x = true, column
			l.states = append(l.states, s)
			return main
		}
		if l.state(name) == nil {
			s := c.newState(name)
			s.main, s.x = true, column
			column++
			l.states = append(l.states, s)
		}
		if c.isExit(step) {
			return main
		}
		seen[step] = true
		o := c.ahead(step, seen)
		if o == nil {
			return main
		}
		main[o] = true
		step = o.routes[0].leaf
	}
}

func (c *chart) connect(l *level, main map[*outcome]bool) {
	for _, step := range c.g.StepOrder() {
		from := c.within(l.box, step)
		if from == "" || c.out[step] == nil {
			continue
		}
		a := l.state(from)
		for _, o := range c.out[step] {
			for nth, r := range o.routes {
				t := taken{o, nth}
				k := c.classOf(t, main[o] && nth == 0)
				b := l.state(c.within(l.box, r.leaf))
				if b == nil && l.box == "" && a.kind == workflow.KindWorkflow {
					b = c.newState(r.leaf)
					b.free, b.closing = true, true
					l.states = append(l.states, b)
				}
				if b == nil && k == classMain {
					b = l.state(c.outside(l.box, r.leaf))
				}
				switch {
				case b == nil:
					a.tag(c.outside(step, r.leaf), k, t)
				case a != b:
					l.connect(a, b, k, t)
				case a.id == step:
					a.tag(step, k, t).self = true
				}
			}
		}
	}
}

func (c *chart) classOf(t taken, main bool) class {
	switch {
	case main:
		return classMain
	case c.closing(t.route().leaf):
		return classEnd
	case c.g.Steps[t.o.from].Kind == workflow.KindGate:
		return classGate
	case t.route().back:
		return classBack
	default:
		return classPlain
	}
}

func (s *state) tag(to string, k class, t taken) *tag {
	for _, g := range s.tags {
		if g.to == to {
			g.class, g.takes = min(g.class, k), append(g.takes, t)
			return g
		}
	}
	g := &tag{to: to, class: k, takes: []taken{t}}
	s.tags = append(s.tags, g)
	return g
}

func (l *level) connect(a, b *state, k class, t taken) {
	e := l.edge(a, b)
	if e == nil {
		e = &edge{a: a, b: b, class: k}
		l.edges = append(l.edges, e)
	}
	e.class, e.endless, e.takes = min(e.class, k), e.endless || t.route().endless, append(e.takes, t)
}
