// Package drawing draws a workflow graph as nested state machines: one level for the workflow itself and one for every
// nested workflow. It renders an interactive HTML page and a standalone animated SVG.
package drawing

import (
	"slices"
	"strings"

	"github.com/hakastein/lgtm/internal/workflow"
)

type limit struct {
	key workflow.TransitionKey
	max int
}

// route is one place an outcome leads to, with exits of nested workflows followed to the step behind them.
type route struct {
	to     string // the step or nested workflow the last transition names
	leaf   string // the agent step, gate or top-level exit the task enters
	limits []limit
	back   bool
	// endless marks a transition of a loop that has no limit and no gate.
	endless bool
}

// outcome is one labelled way out of a step. Every route after the first is taken when the limits before it ran out.
type outcome struct {
	id      int
	from    string
	label   string
	meaning string
	routes  []route
}

type chart struct {
	g    *workflow.Graph
	rank map[string]int
	out  map[string][]*outcome
	// path is the main path: from the start step along the first declared outcome that leads to a new step.
	path   []string
	onPath map[string]int
	end    string
	count  int
}

func newChart(g *workflow.Graph) *chart {
	c := &chart{g: g, rank: map[string]int{}, out: map[string][]*outcome{}, onPath: map[string]int{}}
	for i, name := range g.StepOrder() {
		c.rank[name] = i
	}
	for _, name := range g.StepOrder() {
		if k := g.Steps[name].Kind; k == workflow.KindAgent || k == workflow.KindGate {
			c.out[name] = c.outcomes(name)
		}
	}
	c.walkPath()
	c.markRoutes()
	return c
}

func (c *chart) outcomes(step string) []*outcome {
	var list []*outcome
	for _, t := range c.g.Transitions[step] {
		label := t.Label
		if label == "" {
			label = t.Outcome
		}
		routes := c.follow(t.To, limitsOf(t))
		i := slices.IndexFunc(list, func(o *outcome) bool {
			return o.label == label && len(o.routes) > 0 && len(o.routes[len(o.routes)-1].limits) > 0
		})
		if i >= 0 {
			list[i].routes = append(list[i].routes, routes...)
			continue
		}
		if len(routes) > 0 {
			c.count++
			list = append(list, &outcome{id: c.count, from: step, label: label, meaning: meaning(c.g.Steps[step], label), routes: routes})
		}
	}
	return list
}

func limitsOf(t workflow.TransitionSpec) []limit {
	if t.LimitMax == 0 {
		return nil
	}
	return []limit{{key: workflow.TransitionKey{From: t.From, Idx: t.Idx}, max: t.LimitMax}}
}

func meaning(st workflow.StepSpec, label string) string {
	for _, o := range st.Outcomes {
		if o.Name == label {
			return o.Meaning
		}
	}
	for _, s := range st.Slots {
		for _, o := range s.Outcomes {
			if o.Name == label {
				return o.Meaning
			}
		}
	}
	return ""
}

func (c *chart) follow(target string, limits []limit) []route {
	st := c.g.Steps[target]
	if st.Kind != workflow.KindExit || st.Parent == "" {
		return []route{{to: target, leaf: c.enter(target), limits: limits}}
	}
	var out []route
	exit := strings.TrimPrefix(target, st.Parent+"/")
	for _, t := range c.g.Transitions[st.Parent] {
		if t.Outcome == exit {
			out = append(out, c.follow(t.To, append(slices.Clone(limits), limitsOf(t)...))...)
		}
	}
	return out
}

func (c *chart) enter(step string) string {
	for c.g.Steps[step].Kind == workflow.KindWorkflow {
		step = c.g.Steps[step].StartStep
	}
	return step
}

func (c *chart) isExit(step string) bool { return c.g.Steps[step].Kind == workflow.KindExit }

func (c *chart) glyph(r route) string {
	switch {
	case c.isExit(r.leaf):
		return "■"
	case r.back:
		return "↩"
	default:
		return "→"
	}
}

func (c *chart) ahead(step string, seen map[string]bool) *outcome {
	for _, o := range c.out[step] {
		if !seen[o.routes[0].leaf] {
			return o
		}
	}
	return nil
}

func (c *chart) walkPath() {
	seen := map[string]bool{}
	for step := c.g.StartStep; ; {
		if c.isExit(step) {
			c.end = step
			return
		}
		seen[step] = true
		c.onPath[step] = len(c.path)
		c.path = append(c.path, step)
		o := c.ahead(step, seen)
		if o == nil {
			return
		}
		step = o.routes[0].leaf
	}
}

func (c *chart) markRoutes() {
	endless := map[[2]string]bool{}
	for _, loop := range c.g.Unlimited() {
		for i := 0; i+1 < len(loop); i++ {
			endless[[2]string{loop[i], loop[i+1]}] = true
		}
	}
	for from, list := range c.out {
		for _, o := range list {
			for i := range o.routes {
				r := &o.routes[i]
				r.back = !c.isExit(r.leaf) && !c.before(from, r.leaf)
				r.endless = len(r.limits) == 0 && endless[[2]string{from, r.leaf}]
			}
		}
	}
}

func (c *chart) before(a, b string) bool {
	i, aOn := c.onPath[a]
	j, bOn := c.onPath[b]
	if aOn && bOn {
		return i < j
	}
	return c.rank[a] < c.rank[b]
}

// closing reports whether the task that enters step ends without returning to the main path.
func (c *chart) closing(step string) bool {
	seen := map[string]bool{}
	for {
		if _, on := c.onPath[step]; on || step == c.end {
			return false
		}
		if c.isExit(step) {
			return true
		}
		seen[step] = true
		o := c.ahead(step, seen)
		if o == nil {
			return false
		}
		step = o.routes[0].leaf
	}
}

// within returns the child of the nested workflow box that is or holds step, or "" when step is outside box.
func (c *chart) within(box, step string) string {
	for step != "" {
		parent := c.g.Steps[step].Parent
		if parent == box {
			return step
		}
		step = parent
	}
	return ""
}

// outside names the place a route out of from leads to: the largest step or nested workflow that does not hold from.
func (c *chart) outside(from, leaf string) string {
	for box := c.g.Steps[from].Parent; ; box = c.g.Steps[box].Parent {
		if name := c.within(box, leaf); name != "" || box == "" {
			return name
		}
	}
}

// boxes lists the nested workflows that hold step, outermost first.
func (c *chart) boxes(step string) []string {
	var out []string
	for box := c.g.Steps[step].Parent; box != ""; box = c.g.Steps[box].Parent {
		out = append(out, box)
	}
	slices.Reverse(out)
	return out
}

type visit struct {
	step string
	via  *outcome
}

// tour walks the main path and takes the first limited loop on it once.
func (c *chart) tour() []visit {
	var out []visit
	detour := c.detour()
	at := visit{step: c.path[0]}
	for i := 0; ; {
		out = append(out, at)
		if len(detour) > 0 && at.step == detour[0].from {
			for _, o := range detour {
				at = visit{step: o.routes[0].leaf, via: o}
				out = append(out, at)
			}
			i, detour = c.onPath[at.step], nil
		}
		o := c.ahead(c.path[i], c.passed(i))
		if o == nil || c.isExit(o.routes[0].leaf) {
			return out
		}
		at = visit{step: o.routes[0].leaf, via: o}
		i++
	}
}

func (c *chart) passed(i int) map[string]bool {
	seen := map[string]bool{}
	for _, s := range c.path[:i+1] {
		seen[s] = true
	}
	return seen
}

func (c *chart) detour() []*outcome {
	returns := func(o *outcome) bool {
		_, on := c.onPath[o.routes[0].leaf]
		return on && o.routes[0].back && len(o.routes[0].limits) > 0
	}
	for _, step := range c.path {
		for _, o := range c.out[step] {
			if returns(o) {
				return []*outcome{o}
			}
			for _, p := range c.out[o.routes[0].leaf] {
				if _, on := c.onPath[p.from]; !on && returns(p) && c.onPath[p.routes[0].leaf] <= c.onPath[step] {
					return []*outcome{o, p}
				}
			}
		}
	}
	return nil
}
