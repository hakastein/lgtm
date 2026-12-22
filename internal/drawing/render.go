package drawing

import (
	"fmt"
	"html"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/hakastein/lgtm/internal/workflow"
)

type palette struct {
	text, muted, line, box, page, main, back, gate, start, ends string
}

var (
	pageColors = palette{
		text: "var(--text)", muted: "var(--muted)", line: "var(--line)", box: "var(--box)", page: "var(--page)",
		main: "var(--main)", back: "var(--back)", gate: "var(--gate)", start: "var(--start)", ends: "var(--ends)",
	}
	darkColors = palette{
		text: "#e6edf3", muted: "#9ea8b4", line: "#4a5563", box: "#1b222c", page: "#0d1117",
		main: "#58a6ff", back: "#f0883e", gate: "#d29922", start: "#3fb950", ends: "#f85149",
	}
	lightColors = palette{
		text: "#1f2328", muted: "#59636e", line: "#afb8c1", box: "#ffffff", page: "#ffffff",
		main: "#0969da", back: "#bc4c00", gate: "#9a6700", start: "#1a7f37", ends: "#cf222e",
	}
)

func (p palette) of(k class) string {
	return [...]string{p.main, p.back, p.gate, p.muted, p.ends}[k]
}

// sheet is a rendered level with the shapes its highlights repeat.
type sheet struct {
	w, h   float64
	body   strings.Builder
	shapes map[string]string // outline of each state by its id
	lines  map[*edge]string
}

type renderer struct {
	c      *chart
	colors palette
	// counts is nil for a workflow without a task.
	counts map[workflow.TransitionKey]int
	step   string
	// at is the state to highlight on each level.
	at map[string]string
}

const (
	margin   = 20.0
	entryDot = 8.0
	twin     = 7.0 // half the distance between the two lines of a pair of states
)

func (r *renderer) level(l *level) *sheet {
	z := l.size()
	out := &sheet{shapes: map[string]string{}, lines: map[*edge]string{}}
	top, bottom, left, right := z.h/2, z.h/2, z.dx-z.w/2-entryRoom-entryDot, 0.0
	for _, s := range l.states {
		up, down := -s.y*z.dy+z.h/2, s.y*z.dy+z.h/2
		if rows := r.tagRows(l, s, z); len(rows) > 0 {
			room := tagRoom + float64(len(rows)-1)*tagStep
			if l.tagsBelow(s) {
				down += room
			} else {
				up += room
			}
			for _, row := range rows {
				left, right = min(left, s.x*z.dx-row.width/2), max(right, s.x*z.dx+row.width/2)
			}
		}
		top, bottom, right = max(top, up), max(bottom, down), max(right, s.x*z.dx+z.w/2)
	}
	for _, e := range l.edges {
		if l.curved(e) {
			reach := z.h/2 + l.lift(e)*.75
			if r.count(e.takes) != "" {
				reach += 14
			}
			top = max(top, reach)
		}
	}
	origin := point{margin - left, top + margin}
	out.w, out.h = origin.x+right+margin, top+bottom+2*margin
	at := func(s *state) point { return point{origin.x + s.x*z.dx, origin.y + s.y*z.dy} }

	entry := at(&state{x: 1})
	fmt.Fprintf(&out.body, `<path d="M%.0f %.0fh%.0f" stroke="%s" stroke-width="3"/><circle cx="%.0f" cy="%.0f" r="%.0f" fill="%s"/>`,
		entry.x-z.w/2-entryRoom, entry.y, entryRoom, r.colors.start, entry.x-z.w/2-entryRoom, entry.y, entryDot, r.colors.start)
	edges := slices.Clone(l.edges)
	slices.SortStableFunc(edges, func(a, b *edge) int { return int(b.class) - int(a.class) })
	var notes strings.Builder
	for _, e := range edges {
		r.edge(out, &notes, l, e, z, at(e.a), at(e.b))
	}
	for _, s := range l.states {
		r.state(out, l, s, z, at(s))
	}
	out.body.WriteString(notes.String())
	return out
}

type course struct {
	path        string
	arrow, note point // note is where the count of the line goes
	angle       float64
}

func (l *level) arc(e *edge, z size, a, b point) course {
	lift, forward, angle := l.lift(e), 1.0, 0.0
	if b.x < a.x {
		forward, angle = -1, 180
	}
	spread := (math.Abs(e.a.x-e.b.x) - 1) * 12
	p, q := point{a.x + forward*(22+spread/2), a.y - z.h/2}, point{b.x - forward*(18+spread), b.y - z.h/2}
	top := point{(p.x + q.x) / 2, p.y - lift*.75}
	return course{
		path:  fmt.Sprintf("M%.1f %.1fC%.1f %.1f %.1f %.1f %.1f %.1f", p.x, p.y, p.x+forward*10, p.y-lift, q.x-forward*10, q.y-lift, q.x, q.y),
		arrow: top, note: point{top.x, top.y - 15}, angle: angle,
	}
}

func (r *renderer) straight(l *level, e *edge, z size, a, b point) course {
	length := math.Hypot(b.x-a.x, b.y-a.y)
	u := point{(b.x - a.x) / length, (b.y - a.y) / length}
	var off point
	pair := l.edge(e.b, e.a)
	if pair != nil && !l.curved(pair) {
		off = point{-u.y * twin, u.x * twin}
	}
	p, q := border(a, u, off, r.width(e.a, z), z.h), border(b, point{-u.x, -u.y}, off, r.width(e.b, z), z.h)
	arrow := p.to(q, arrowAt(e, pair != nil))
	note := point{arrow.x, arrow.y - 15}
	if math.Abs(u.x) < .8 {
		note = point{arrow.x + 24, arrow.y}
		if off.x < 0 {
			note.x = arrow.x - 24
		}
	}
	return course{path: fmt.Sprintf("M%.1f %.1fL%.1f %.1f", p.x, p.y, q.x, q.y), arrow: arrow, note: note, angle: math.Atan2(u.y, u.x) * 180 / math.Pi}
}

func arrowAt(e *edge, paired bool) float64 {
	switch {
	case paired || e.a.y == 0 && e.b.y == 0:
		return .5
	case e.a.y*e.b.y < 0: // the middle of the line is on the main path
		return .3
	default:
		return .4
	}
}

func (r *renderer) edge(out *sheet, notes *strings.Builder, l *level, e *edge, z size, a, b point) {
	color := r.colors.of(e.class)
	var line course
	if l.curved(e) {
		line = l.arc(e, z, a, b)
	} else {
		line = r.straight(l, e, z, a, b)
	}
	width, dash := 2.0, ""
	if e.class == classMain {
		width = 3.5
	}
	if e.endless {
		color, dash = r.colors.ends, ` stroke-dasharray="6 5"`
	}
	out.lines[e] = line.path
	fmt.Fprintf(&out.body, `<g class="line" data-a="%s" data-b="%s" data-takes="%s"><path d="%s" fill="none" stroke="transparent" stroke-width="16"/>`+
		`<path class="stroke" d="%s" fill="none" stroke="%s" stroke-width="%.1f"%s/><path class="head" d="M-7 -6L7 0L-7 6Z" transform="translate(%.1f %.1f) rotate(%.0f)" fill="%s"/></g>`,
		esc(e.a.id), esc(e.b.id), takes(e.takes), line.path, line.path, color, width, dash, line.arrow.x, line.arrow.y, line.angle, color)
	if count := r.count(e.takes); count != "" {
		r.note(notes, "count", takes(e.takes), line.note, count, color, false)
	}
	r.note(notes, "names", takes(e.takes), line.arrow, r.names(e.takes), color, true)
}

func border(from, u, off point, w, h float64) point {
	t := min((w/2-sign(u.x)*off.x)/max(math.Abs(u.x), 1e-9), (h/2-sign(u.y)*off.y)/max(math.Abs(u.y), 1e-9))
	return point{from.x + off.x + u.x*t, from.y + off.y + u.y*t}
}

func sign(v float64) float64 {
	if v < 0 {
		return -1
	}
	return 1
}

func (r *renderer) note(w *strings.Builder, kind, key string, p point, text, color string, framed bool) {
	width, frame := textWidth(text, 6.6)+12, "none"
	if framed {
		frame = color
	}
	fmt.Fprintf(w, `<g class="%s" data-takes="%s" pointer-events="none"><rect x="%.1f" y="%.1f" width="%.1f" height="18" rx="9" fill="%s" stroke="%s"/>`+
		`<text x="%.1f" y="%.1f" text-anchor="middle" font-size="11.5" font-weight="600" fill="%s">%s</text></g>`,
		kind, key, p.x-width/2, p.y-9, width, r.colors.page, frame, p.x, p.y+4, color, esc(text))
}

func (r *renderer) width(s *state, z size) float64 {
	if s.kind == workflow.KindExit {
		return min(z.w, max(64, textWidth(s.id, 8.2)+28))
	}
	return z.w
}

func (r *renderer) state(out *sheet, l *level, s *state, z size, p point) {
	w, h, col := r.width(s, z), z.h, r.colors
	stroke, thick := col.line, 1.6
	attrs := ""
	switch {
	case s.ghost:
		stroke, attrs = col.muted, ` stroke-dasharray="5 4"`
	case s.closing:
		stroke = col.ends
	case s.kind == workflow.KindWorkflow:
		stroke, thick = col.main, 2.2
	case s.kind == workflow.KindGate:
		stroke, thick = col.gate, 2.2
	case s.kind == workflow.KindExit:
		stroke = col.start
	}
	radius := 6.0
	if s.kind == workflow.KindExit {
		radius = h / 2
	}
	shape := fmt.Sprintf(`<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="%.0f"`, p.x-w/2, p.y-h/2, w, h, radius)
	if s.kind == workflow.KindWorkflow {
		shape = fmt.Sprintf(`<path d="M%.1f %.1fh%.1fl14 %.1fl-14 %.1fh-%.1fl-14 -%.1fZ"`, p.x-w/2+14, p.y-h/2, w-28, h/2, h/2, w-28, h/2)
	}
	out.shapes[s.id] = shape
	css := "state"
	if r.at[l.box] == s.id {
		css += " current"
	}
	fmt.Fprintf(&out.body, `<g class="%s" data-state="%s" data-kind="%s"%s><title>%s</title>%s class="shape" fill="%s" stroke="%s" stroke-width="%.1f"%s/>`,
		css, esc(s.id), s.kind, leads(s.ghost, s.leaf), esc(title(s)), shape, col.box, stroke, thick, attrs)
	room := w - 20
	name := clip(s.id, int(room/6))
	nameSize, nameColor := min(13.5, room/textWidth(name, .6)), col.text
	if s.ghost {
		nameColor = col.muted
	}
	y := p.y + 5
	if s.who != "" {
		y = p.y - 2
		whoColor := col.muted
		if s.kind == workflow.KindGate {
			whoColor = col.gate
		}
		fmt.Fprintf(&out.body, `<text x="%.1f" y="%.1f" text-anchor="middle" font-size="11" fill="%s">%s</text>`, p.x, p.y+14, whoColor, esc(clip(s.who, int((w-12)/6))))
	} else if s.kind == workflow.KindWorkflow && l.nested {
		nameSize = 16
	}
	fmt.Fprintf(&out.body, `<text x="%.1f" y="%.1f" text-anchor="middle" font-size="%.1f" font-weight="650" fill="%s">%s</text>`, p.x, y, nameSize, nameColor, esc(name))
	r.tags(&out.body, l, s, z, p)
	out.body.WriteString(`</g>`)
}

// leads is the attribute that makes a click open the level of the step the task goes on to.
func leads(on bool, leaf string) string {
	if !on {
		return ""
	}
	return ` data-leads="` + esc(leaf) + `"`
}

type tagRow struct {
	tags  []*tag
	width float64
}

const (
	tagStep = 22.0
	tagGap  = 5.0
)

func (r *renderer) tagText(t *tag) string {
	glyph := "→"
	if t.self {
		glyph = "↻"
	} else if r.c.isExit(t.takes[0].route().leaf) {
		glyph = "■"
	} else if t.takes[0].route().back {
		glyph = "↩"
	}
	return strings.TrimSpace(glyph + " " + t.to + " " + r.count(t.takes))
}

func tagWidth(text string) float64 { return textWidth(text, 6.9) + 18 }

// tagRows wraps the tags of s so that they stay clear of the tags of its neighbours.
func (r *renderer) tagRows(l *level, s *state, z size) []tagRow {
	room := 2 * z.dx
	for _, o := range l.states {
		if o != s && len(o.tags) > 0 && o.y == s.y && math.Abs(o.x-s.x) < 2 {
			room = z.dx
		}
	}
	var rows []tagRow
	for _, t := range s.tags {
		width := tagWidth(r.tagText(t))
		if n := len(rows); n > 0 && rows[n-1].width+tagGap+width <= room-tagGap {
			rows[n-1].tags = append(rows[n-1].tags, t)
			rows[n-1].width += tagGap + width
			continue
		}
		rows = append(rows, tagRow{[]*tag{t}, width})
	}
	return rows
}

func (r *renderer) tags(w *strings.Builder, l *level, s *state, z size, p point) {
	rows := r.tagRows(l, s, z)
	for i, row := range rows {
		x, y := p.x-row.width/2, p.y-z.h/2-14-float64(len(rows)-1-i)*tagStep
		if l.tagsBelow(s) {
			y = p.y + z.h/2 + 14 + float64(i)*tagStep
		}
		for _, t := range row.tags {
			text, leaf := r.tagText(t), t.takes[0].route().leaf
			width, color := tagWidth(text), r.colors.of(t.class)
			if slices.ContainsFunc(t.takes, func(k taken) bool { return k.route().endless }) {
				color = r.colors.ends
			}
			fill, ink := r.colors.page, color
			if leaf == r.step && r.c.isExit(leaf) {
				fill, ink, color = r.colors.start, r.colors.page, r.colors.start
			}
			fmt.Fprintf(w, `<g class="tag" data-takes="%s"%s><title>%s</title><rect class="shape" x="%.1f" y="%.1f" width="%.1f" height="18" rx="9" fill="%s" stroke="%s" stroke-width="1.3"/>`+
				`<text x="%.1f" y="%.1f" text-anchor="middle" font-size="11" font-weight="600" fill="%s">%s</text></g>`,
				takes(t.takes), leads(!t.self && !r.c.isExit(leaf), leaf), esc(r.names(t.takes)), x, y-9, width, fill, color, x+width/2, y+4, ink, esc(text))
			x += width + tagGap
		}
	}
}

func (r *renderer) count(list []taken) string {
	for _, t := range list {
		if t.route().endless {
			return "no limit"
		}
	}
	text := r.limit(list[0].route())
	for _, t := range list[1:] {
		if r.limit(t.route()) != text {
			return ""
		}
	}
	return text
}

func (r *renderer) limit(rt route) string {
	if len(rt.limits) == 0 {
		return ""
	}
	l := slices.MinFunc(rt.limits, func(a, b limit) int { return a.max - b.max })
	if r.counts == nil {
		return fmt.Sprintf("≤ %d", l.max)
	}
	return fmt.Sprintf("%d/%d", r.counts[l.key], l.max)
}

func (r *renderer) names(list []taken) string {
	var out []string
	ranOut := false
	for _, t := range list {
		if t.nth > 0 {
			ranOut = true
			continue
		}
		if text := strings.TrimSpace(plain(t.o.label) + " " + r.limit(t.route())); !slices.Contains(out, text) {
			out = append(out, text)
		}
	}
	if ranOut {
		out = append(out, "limit reached")
	}
	return strings.Join(out, ", ")
}

// plain turns an outcome name such as FIX_TESTS into words and leaves a condition such as any(FIX) as it is.
func plain(label string) string {
	if strings.ToUpper(label) != label || strings.ContainsAny(label, "()") {
		return label
	}
	return strings.ToLower(strings.ReplaceAll(label, "_", " "))
}

func takes(list []taken) string {
	out := make([]string, len(list))
	for i, t := range list {
		out[i] = fmt.Sprintf("%d.%d", t.o.id, t.nth)
	}
	return strings.Join(out, " ")
}

func title(s *state) string {
	if s.who == "" {
		return s.id
	}
	return s.id + ": " + s.who
}

func textWidth(s string, perRune float64) float64 {
	return float64(utf8.RuneCountInString(s)) * perRune
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

func esc(s string) string { return html.EscapeString(s) }
