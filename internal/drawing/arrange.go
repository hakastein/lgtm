package drawing

import (
	"math"

	"github.com/hakastein/lgtm/internal/workflow"
)

const (
	gap       = 46.0
	entryRoom = 34.0
	tagRoom   = 26.0
	arcReach  = 92.0
)

type size struct{ w, h, dx, dy float64 }

func (l *level) size() size {
	longest := 0
	for _, s := range l.states {
		if !l.nested || !s.closing {
			longest = max(longest, len([]rune(s.id)))
		}
	}
	s := size{w: min(max(150, float64(longest)*8.2+18), 240), h: 46, dy: 122}
	if l.nested {
		s = size{w: min(max(138, float64(longest)*8.2+22), 240), h: 64, dy: 146}
	}
	s.dx = s.w + gap
	if l.nested {
		s.dx = s.w + 38
	}
	return s
}

type point struct{ x, y float64 }

func (p point) to(q point, t float64) point { return point{p.x + (q.x-p.x)*t, p.y + (q.y-p.y)*t} }

func (l *level) center(s *state, z size) point { return point{s.x * z.dx, s.y * z.dy} }

// On a level with nested workflows even a return to the neighbour is an arc, like the longer returns around it.
func (l *level) curved(e *edge) bool {
	return e.a.y == 0 && e.b.y == 0 && (math.Abs(e.a.x-e.b.x) > 1.01 || l.nested && e.b.x < e.a.x)
}

func (l *level) lift(e *edge) float64 {
	longest := 0.0
	for _, o := range l.edges {
		if l.curved(o) {
			longest = max(longest, math.Abs(o.a.x-o.b.x))
		}
	}
	step := 28.0
	if 20+step*longest > arcReach+20 {
		step = arcReach / longest
	}
	return 20 + step*math.Abs(e.a.x-e.b.x)
}

// tagsBelow keeps the tags of a step of the row off the returns, which curve above it.
func (l *level) tagsBelow(s *state) bool {
	if s.y != 0 {
		return s.y > 0
	}
	for _, e := range l.edges {
		if e.a == s && e.b.y > 0 || e.b == s && e.a.y > 0 {
			return false
		}
	}
	return true
}

type slot struct{ x, y float64 }

const exhaustive = 20000

func (l *level) arrange() {
	var free []*state
	columns := 0
	for _, s := range l.states {
		if s.free {
			free = append(free, s)
		} else {
			columns++
		}
	}
	if len(free) == 0 {
		return
	}
	var slots []slot
	for x := 1.0; x <= float64(max(columns, len(free)))+.5; x += .5 {
		slots = append(slots, slot{x, -1}, slot{x, 1})
	}
	put := func(i, at int) { free[i].x, free[i].y = slots[at].x, slots[at].y }
	best, bestAt := math.Inf(1), make([]int, len(free))
	keep := func(cost float64, at []int) {
		if cost < best-1e-9 {
			best = cost
			copy(bestAt, at)
		}
	}
	at := make([]int, len(free))
	if math.Pow(float64(len(slots)), float64(len(free))) <= exhaustive {
		for done := false; !done; {
			for i := range free {
				put(i, at[i])
			}
			keep(l.cost(), at)
			done = true
			for i := range at {
				if at[i]++; at[i] < len(slots) {
					done = false
					break
				}
				at[i] = 0
			}
		}
	} else {
		for start := range slots {
			for i := range free {
				at[i] = (start + i*5) % len(slots)
				put(i, at[i])
			}
			cost := l.cost()
			for better := true; better; {
				better = false
				for i := range free {
					for k := range slots {
						put(i, k)
						if c := l.cost(); c < cost-1e-9 {
							cost, at[i], better = c, k, true
						}
					}
					put(i, at[i])
				}
			}
			keep(cost, at)
		}
	}
	for i := range free {
		put(i, bestAt[i])
	}
}

const (
	forbidden    = 5000.0
	throughState = 600.0
	throughTags  = 300.0
	underArc     = 200.0
	crossing     = 110.0
	fromTags     = 90.0
	wrongSide    = 25.0
	perPixel     = .1
)

func (l *level) cost() float64 {
	z := l.size()
	total := 0.0
	for i, s := range l.states {
		for _, o := range l.states[:i] {
			if math.Abs(s.x-o.x)*z.dx < z.w+20 && math.Abs(s.y-o.y)*z.dy < z.h+12 {
				total += forbidden
			}
		}
		// Decisions read above the row and side steps below it.
		if s.free && (s.kind == workflow.KindGate) != (s.y < 0) {
			total += wrongSide
		}
		// Returns curve above the row, endings stay below it.
		if s.closing && s.y < 0 {
			total += forbidden
		}
	}
	for i, e := range l.edges {
		a, b := l.center(e.a, z), l.center(e.b, z)
		if l.curved(e) {
			reach := z.h/2 + l.lift(e)*.75
			for _, s := range l.states {
				if c := l.center(s, z); s.free && c.y < 0 && c.y+z.h/2 > -reach && c.x > min(a.x, b.x) && c.x < max(a.x, b.x) {
					total += underArc
				}
			}
			continue
		}
		if e.a.free || e.b.free {
			total += math.Hypot(a.x-b.x, a.y-b.y) * perPixel
		}
		for _, s := range l.states {
			c := l.center(s, z)
			if s != e.a && s != e.b && hits(a, b, c, z.w/2+8, z.h/2+8) {
				total += throughState
			}
			if len(s.tags) == 0 || s.y != 0 {
				continue
			}
			below, side := l.tagsBelow(s), -1.0
			if below {
				side = 1
			}
			if s != e.a && s != e.b && hits(a, b, point{c.x, c.y + side*(z.h+tagRoom)/2}, z.w/2, tagRoom/2) {
				total += throughTags
			}
			if !below && (s == e.a && e.b.y < 0 || s == e.b && e.a.y < 0) {
				total += fromTags
			}
		}
		for _, o := range l.edges[:i] {
			if l.curved(o) || o.a == e.a || o.a == e.b || o.b == e.a || o.b == e.b {
				continue
			}
			if crosses(a, b, l.center(o.a, z), l.center(o.b, z)) {
				total += crossing
			}
		}
	}
	return total
}

func hits(a, b, c point, dx, dy float64) bool {
	for t := .04; t < 1; t += .04 {
		if p := a.to(b, t); math.Abs(p.x-c.x) < dx && math.Abs(p.y-c.y) < dy {
			return true
		}
	}
	return false
}

func crosses(a, b, p, q point) bool {
	side := func(o, u, v point) bool { return (u.x-o.x)*(v.y-o.y)-(u.y-o.y)*(v.x-o.x) > 0 }
	return side(a, b, p) != side(a, b, q) && side(p, q, a) != side(p, q, b)
}
