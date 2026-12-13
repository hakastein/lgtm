package machine

import (
	"fmt"
	"strings"
)

// Mermaid returns the machine as a Mermaid flowchart, its loops as %% comments. A limited transition is labelled
// with its limit, or "<taken> of <limit>" when taken is non-nil; the state at is outlined when it is a state.
func (m *Machine) Mermaid(at string, taken map[Edge]int) string {
	var b strings.Builder
	b.WriteString("flowchart LR\n")
	order := m.Order()
	id := map[string]string{}
	for i, name := range order {
		id[name] = fmt.Sprintf("s%d", i)
	}
	fmt.Fprintf(&b, "  start(( )) --> %s\n", id[m.Initial])
	for _, name := range order {
		fmt.Fprintf(&b, "  %s%s\n", id[name], m.shape(name))
	}
	for _, e := range m.Edges() {
		if _, ok := id[e.To]; !ok {
			continue
		}
		arrow, label := "-->", e.Event
		if limit := m.Limit(e); limit > 0 {
			arrow = "-.->"
			if taken == nil {
				label += fmt.Sprintf(" ≤ %d", limit)
			} else {
				label += fmt.Sprintf(" %d of %d", taken[e], limit)
			}
		}
		fmt.Fprintf(&b, "  %s %s|%q| %s\n", id[e.From], arrow, label, id[e.To])
	}
	if _, ok := id[at]; ok {
		fmt.Fprintf(&b, "  classDef current stroke-width:4px\n  class %s current\n", id[at])
	}
	for _, l := range m.Loops() {
		var caps []string
		for _, e := range l.Limited {
			caps = append(caps, fmt.Sprintf("%s ≤ %d", e, m.Limit(e)))
		}
		fmt.Fprintf(&b, "  %%%% loop %s: %s\n", strings.Join(l.States, " → "), strings.Join(caps, "; "))
	}
	return b.String()
}

func (m *Machine) shape(name string) string {
	state := m.States[name]
	switch {
	case state.Final():
		return fmt.Sprintf("((%q))", name)
	case len(state.Meta.Roles) > 0:
		return fmt.Sprintf("[%q]", name+"<br/>"+strings.Join(state.Meta.Roles, ", "))
	case state.Meta.By == Owner:
		return fmt.Sprintf("{{%q}}", name+"<br/>owner")
	default:
		return fmt.Sprintf("([%q])", name)
	}
}
