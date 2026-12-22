package drawing

import (
	_ "embed"
	"fmt"
	"html/template"
	"io"
	"slices"
	"strings"

	"github.com/hakastein/lgtm/internal/workflow"
)

//go:embed page.html
var pageSource string

var pageTemplate = template.Must(template.New("page").Parse(pageSource))

type pageLevel struct {
	Box     string
	Outer   []string
	Drawing template.HTML
}

type pageOutcome struct {
	ID      int      `json:"id"`
	Label   string   `json:"label"`
	Meaning string   `json:"meaning"`
	Routes  []string `json:"routes"`
}

type pageStep struct {
	Who      string        `json:"who"`
	Boxes    []string      `json:"boxes"`
	Outcomes []pageOutcome `json:"outcomes"`
}

type pageData struct {
	Steps map[string]pageStep `json:"steps"`
	Boxes map[string][]string `json:"boxes"`
	Open  string              `json:"open"`
}

// Page writes g as a self-contained HTML page: the workflow on top, the opened nested workflow under it, and the
// outcomes of the selected step or line. With a task it opens at the task's step, highlights it and shows how much of
// every limit is used.
func Page(w io.Writer, g *workflow.Graph, description string, task *Task) error {
	c := newChart(g)
	r := &renderer{c: c, colors: pageColors, at: map[string]string{}}
	data := pageData{Steps: map[string]pageStep{}, Boxes: map[string][]string{}, Open: c.busiest()}
	step := ""
	if task != nil {
		step, r.counts = task.Step, task.counts()
		boxes := append([]string{""}, c.boxes(step)...)
		for _, box := range boxes {
			r.at[box] = c.within(box, step)
		}
		if len(boxes) > 1 {
			data.Open = boxes[len(boxes)-1]
		}
	}
	var levels []pageLevel
	for _, name := range append([]string{""}, g.StepOrder()...) {
		if name != "" && g.Steps[name].Kind != workflow.KindWorkflow {
			continue
		}
		if name != "" {
			data.Boxes[name] = append(c.boxes(name), name)
		}
		s := r.level(c.level(name))
		levels = append(levels, pageLevel{Box: name, Outer: append([]string{g.Name}, c.boxes(name)...), Drawing: template.HTML(fmt.Sprintf(
			`<svg viewBox="0 0 %.0f %.0f" style="width:%.0fpx" xmlns="http://www.w3.org/2000/svg">%s</svg>`, s.w, s.h, s.w, s.body.String()))})
	}
	slices.SortStableFunc(levels, func(a, b pageLevel) int { return len(a.Outer) - len(b.Outer) })
	for name, list := range c.out {
		st := pageStep{Who: c.newState(name).who, Boxes: append([]string{}, c.boxes(name)...)}
		for _, o := range list {
			row := pageOutcome{ID: o.id, Label: o.label, Meaning: o.meaning}
			for _, rt := range o.routes {
				row.Routes = append(row.Routes, r.describe(rt))
			}
			st.Outcomes = append(st.Outcomes, row)
		}
		data.Steps[name] = st
	}
	var loops []string
	for _, loop := range g.Unlimited() {
		loops = append(loops, strings.Join(loop, " → "))
	}
	return pageTemplate.Execute(w, map[string]any{
		"Name": g.Name, "Description": description, "Step": step, "Levels": levels, "Loops": loops, "Data": data,
	})
}

func (r *renderer) describe(rt route) string {
	glyph := "→"
	switch {
	case r.c.isExit(rt.leaf):
		glyph = "■"
	case rt.back:
		glyph = "↩"
	}
	text := glyph + " " + rt.to
	if len(rt.limits) > 0 {
		text += " (" + r.limit(rt) + ")"
	}
	return text
}

func (c *chart) busiest() string {
	best, most := "", 0
	for _, name := range c.g.StepOrder() {
		if c.g.Steps[name].Kind == workflow.KindWorkflow {
			if n := len(c.level(name).states); n > most {
				best, most = name, n
			}
		}
	}
	return best
}
