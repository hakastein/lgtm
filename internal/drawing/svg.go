package drawing

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/hakastein/lgtm/internal/workflow"
)

// Task is the position of a task on its workflow: the step it is on and how often it took each transition.
type Task struct {
	Step  string
	Taken map[workflow.TransitionKey]int
}

const (
	font      = `ui-sans-serif,system-ui,-apple-system,'Segoe UI',Roboto,sans-serif`
	stepTime  = 1.1
	panelGap  = 40.0
	legendRow = 34.0
)

// SVG writes g as a standalone picture on a transparent background, coloured for a dark or a light page. Without a
// task it animates one pass along the main path, taking the first limited loop once and showing the nested workflow
// the pass is in; with a task it is still and highlights the task's step.
func SVG(w io.Writer, g *workflow.Graph, task *Task, dark bool) error {
	colors := lightColors
	if dark {
		colors = darkColors
	}
	c := newChart(g)
	r := &renderer{c: c, colors: colors}
	visits := c.tour()
	if task != nil {
		r.step, r.counts, visits = task.Step, task.counts(), nil
		if _, ok := g.Steps[task.Step]; ok {
			visits = []visit{{step: task.Step}}
		}
	}
	s := &film{r: r, visits: visits, still: task != nil}
	_, err := io.WriteString(w, s.render())
	return err
}

func (t *Task) counts() map[workflow.TransitionKey]int {
	if t.Taken == nil {
		return map[workflow.TransitionKey]int{}
	}
	return t.Taken
}

type film struct {
	r      *renderer
	visits []visit
	still  bool
	styles strings.Builder
	clips  int
}

// largest limits how much a narrow nested workflow grows to fill the width of the picture.
const largest = 1.4

type panel struct {
	box   string
	level *level
	sheet *sheet
	scale float64
}

func (p *panel) height() float64 { return p.sheet.h * p.scale }

func (f *film) panel(box string) *panel {
	l := f.r.c.level(box)
	return &panel{box: box, level: l, sheet: f.r.level(l), scale: 1}
}

func (f *film) render() string {
	root := f.panel("")
	nested := map[string]*panel{}
	var order []string
	width, below := root.sheet.w, 0.0
	for _, v := range f.visits {
		for _, box := range f.r.c.boxes(v.step) {
			if nested[box] == nil {
				nested[box] = f.panel(box)
				order = append(order, box)
				width = max(width, nested[box].sheet.w)
			}
		}
	}
	for _, box := range order {
		nested[box].scale = min(largest, width/nested[box].sheet.w)
		depth := panelGap + nested[box].height()
		for _, outer := range f.r.c.boxes(box) {
			depth += panelGap + nested[outer].height()
		}
		below = max(below, depth)
	}
	var body strings.Builder
	f.draw(&body, root, width, 0, nil)
	for _, box := range order {
		y := root.sheet.h
		for _, outer := range f.r.c.boxes(box) {
			y += panelGap + nested[outer].height()
		}
		f.draw(&body, nested[box], width, y+panelGap, f.when(func(v visit) bool { return f.r.c.within(box, v.step) != "" }))
	}
	height := root.sheet.h + below + legendRow
	f.legend(&body, 16)
	return fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %.0f %.0f" width="%.0f" height="%.0f" font-family="%s" role="img" aria-label="workflow %s">`+
		"<style>.names{display:none}%s@media(prefers-reduced-motion:reduce){*{animation:none!important}}</style>%s</svg>\n",
		width+2, height, width+2, height, font, esc(f.r.c.g.Name), f.styles.String(), body.String())
}

func (f *film) when(match func(visit) bool) []bool {
	out := make([]bool, len(f.visits))
	for i, v := range f.visits {
		out[i] = match(v)
	}
	return out
}

func (f *film) draw(w *strings.Builder, p *panel, width, y float64, shown []bool) {
	colors := f.r.colors
	fmt.Fprintf(w, `<g transform="translate(1 %.0f)"%s>`, y+1+legendRow, f.reveal(shown, f.first(shown)))
	if p.box != "" {
		fmt.Fprintf(w, `<text x="2" y="-10" font-size="15" fill="%s">%s › <tspan font-weight="650" fill="%s">%s</tspan></text>`,
			colors.muted, esc(strings.Join(append([]string{f.r.c.g.Name}, f.r.c.boxes(p.box)...), " › ")), colors.text, esc(p.box))
	}
	fmt.Fprintf(w, `<rect width="%.0f" height="%.0f" rx="10" fill="%s" fill-opacity=".04" stroke="%s" stroke-opacity=".6"/><g transform="translate(%.1f 0) scale(%.3f)">%s`,
		width, p.height()-2, colors.text, colors.line, (width-p.sheet.w*p.scale)/2, p.scale, p.sheet.body.String())
	for _, e := range p.level.edges {
		fired := f.when(func(v visit) bool {
			for _, t := range e.takes {
				if v.via != nil && t.o == v.via && t.nth == 0 {
					return true
				}
			}
			return false
		})
		if slices.Contains(fired, true) {
			fmt.Fprintf(w, `<path d="%s" fill="none" stroke="%s" stroke-width="4"%s/>`, p.sheet.lines[e], colors.start, f.reveal(fired, false))
		}
	}
	for _, s := range p.level.states {
		active := f.when(func(v visit) bool { return f.r.c.within(p.box, v.step) == s.id })
		if slices.Contains(active, true) {
			fmt.Fprintf(w, `%s fill="%s" fill-opacity=".18" stroke="%s" stroke-width="3.5"%s/>`, p.sheet.shapes[s.id], colors.start, colors.start, f.reveal(active, false))
		}
	}
	w.WriteString(`</g></g>`)
}

// resting is whether the element is visible when the reader turned animation off.
func (f *film) reveal(shown []bool, resting bool) string {
	if f.still || shown == nil {
		return ""
	}
	f.clips++
	total := float64(len(shown)) * stepTime
	fmt.Fprintf(&f.styles, ".c%d{opacity:%d;animation:c%d %.1fs step-end infinite}@keyframes c%d{", f.clips, bit(resting), f.clips, total, f.clips)
	for i, on := range shown {
		if i == 0 || on != shown[i-1] {
			fmt.Fprintf(&f.styles, "%.3f%%{opacity:%d}", float64(i)/float64(len(shown))*100, bit(on))
		}
	}
	f.styles.WriteString("}")
	return fmt.Sprintf(` class="c%d"`, f.clips)
}

func bit(on bool) int {
	if on {
		return 1
	}
	return 0
}

func (f *film) first(shown []bool) bool {
	if shown == nil {
		return false
	}
	for i, v := range f.visits {
		if len(f.r.c.boxes(v.step)) > 0 {
			return shown[i]
		}
	}
	return false
}

func (f *film) legend(w *strings.Builder, y float64) {
	x := 4.0
	for _, item := range []struct {
		class class
		text  string
	}{{classMain, "main path"}, {classBack, "return"}, {classGate, "owner decides"}, {classPlain, "other"}, {classEnd, "ends the task early"}} {
		fmt.Fprintf(w, `<path d="M%.0f %.0fh22" stroke="%s" stroke-width="3"/><text x="%.0f" y="%.0f" font-size="12" fill="%s">%s</text>`,
			x, y-4, f.r.colors.of(item.class), x+28, y, f.r.colors.muted, item.text)
		x += 28 + textWidth(item.text, 6.6) + 18
	}
}
