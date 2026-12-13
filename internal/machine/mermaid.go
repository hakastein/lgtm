package machine

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Mermaid returns the machine as Mermaid state diagram source. The state named at is highlighted when it exists;
// a non-nil taken puts the task's counts on the limited transitions in place of their limits.
func (m *Machine) Mermaid(at string, taken map[Edge]int) string {
	ix := m.index()
	rank := map[string]int{}
	for i, name := range m.Order() {
		for n := name; n != ""; n = ix.parent[n] {
			if r, ok := rank[n]; !ok || i < r {
				rank[n] = i
			}
		}
	}
	for name := range ix.all {
		if _, ok := rank[name]; !ok {
			rank[name] = len(ix.all)
		}
	}
	sorted := func(states map[string]State) []string {
		names := slices.Sorted(maps.Keys(states))
		slices.SortStableFunc(names, func(a, b string) int { return rank[a] - rank[b] })
		return names
	}
	id := map[string]string{}
	var number func(states map[string]State)
	number = func(states map[string]State) {
		for _, name := range sorted(states) {
			id[name] = fmt.Sprintf("s%d", len(id))
			number(states[name].States)
		}
	}
	number(m.States)

	ends := map[string]string{}
	for name := range ix.all {
		if ts := ix.all[ix.parent[name]].On[name]; ix.exit(name) && len(ts) == 1 && ts[0].Guard == nil &&
			ix.all[ts[0].Target].Final() && ix.parent[ts[0].Target] == "" {
			ends[name] = ts[0].Target
		}
	}
	type arrow struct{ from, to, label string }
	inside := map[string][]arrow{}
	drawn := map[string]bool{}
	all := slices.Sorted(maps.Keys(ix.all))
	slices.SortStableFunc(all, func(a, b string) int { return rank[a] - rank[b] })
	for _, name := range all {
		state := ix.all[name]
		for _, event := range slices.Sorted(maps.Keys(state.On)) {
			ts := state.On[event]
			labels := make([]string, len(ts))
			skip := make([]bool, len(ts))
			for i, t := range ts {
				labels[i] = event
				switch {
				case t.Guard != nil && taken != nil:
					labels[i] += fmt.Sprintf(" %d/%d", taken[Edge{name, event, t.Target}], t.Guard.Params.Max)
				case t.Guard != nil:
					labels[i] += fmt.Sprintf(" ≤ %d", t.Guard.Params.Max)
				case i > 0 && ix.all[t.Target].Final() && ix.parent[t.Target] == "":
					labels[i-1] += ", then " + t.Target
					skip[i] = true
				case i > 0 && ts[i-1].Guard != nil:
					labels[i] += fmt.Sprintf(" > %d", ts[i-1].Guard.Params.Max)
				}
			}
			for i, t := range ts {
				if _, ok := ends[event]; ok && len(state.States) > 0 {
					continue
				}
				if end, ok := ends[t.Target]; ok {
					inside[ix.parent[name]] = append(inside[ix.parent[name]], arrow{id[name], "[*]", labels[i] + " → " + end})
					continue
				}
				if skip[i] {
					continue
				}
				drawn[t.Target] = true
				box := ix.parent[name]
				inside[box] = append(inside[box], arrow{id[name], id[t.Target], labels[i]})
			}
		}
	}

	var b strings.Builder
	b.WriteString("stateDiagram-v2\n  direction LR\n")
	var classes []string
	var draw func(box string, states map[string]State, initial, indent string)
	draw = func(box string, states map[string]State, initial, indent string) {
		fmt.Fprintf(&b, "%s[*] --> %s\n", indent, id[initial])
		for _, name := range sorted(states) {
			state := states[name]
			switch {
			case len(state.States) > 0:
				fmt.Fprintf(&b, "%sstate \"%s\" as %s {\n%s  direction LR\n", indent, name, id[name], indent)
				draw(name, state.States, state.Initial, indent+"  ")
				fmt.Fprintf(&b, "%s}\n", indent)
			case state.Final() && (!drawn[name] || ends[name] != ""):
			default:
				fmt.Fprintf(&b, "%sstate \"%s\" as %s\n", indent, name, id[name])
				if len(state.Meta.Roles) > 0 {
					fmt.Fprintf(&b, "%s%s : %s\n", indent, id[name], strings.Join(state.Meta.Roles, ", "))
				}
				if state.Meta.By != "" {
					fmt.Fprintf(&b, "%s%s : %s\n", indent, id[name], state.Meta.By)
				}
				if state.Meta.By == Owner {
					classes = append(classes, fmt.Sprintf("class %s owner", id[name]))
				}
				if state.Final() {
					classes = append(classes, fmt.Sprintf("class %s final", id[name]))
				}
			}
		}
		for _, a := range inside[box] {
			fmt.Fprintf(&b, "%s%s --> %s : %s\n", indent, a.from, a.to, a.label)
		}
	}
	draw("", m.States, m.Initial, "  ")
	b.WriteString("  classDef owner fill:#fff4d6,stroke:#d28e05\n  classDef final fill:#eee,stroke:#888\n")
	if _, ok := ix.all[at]; ok {
		b.WriteString("  classDef current stroke-width:4px,stroke:#338ced\n")
		classes = append(classes, fmt.Sprintf("class %s current", id[at]))
	}
	for _, c := range classes {
		fmt.Fprintf(&b, "  %s\n", c)
	}
	loops := m.Loops()
	for _, e := range m.Transitions() {
		if m.Limit(e) == 0 {
			continue
		}
		var capped []Loop
		for _, l := range loops {
			if slices.Contains(l.Limited, e) {
				capped = append(capped, l)
			}
		}
		if len(capped) == 1 {
			fmt.Fprintf(&b, "  %%%% %s ≤ %d caps the loop %s\n", e, m.Limit(e), strings.Join(capped[0].States, " → "))
			continue
		}
		var through []string
		for _, step := range m.Order() {
			for _, l := range capped {
				if slices.Contains(l.States, step) {
					through = append(through, step)
					break
				}
			}
		}
		fmt.Fprintf(&b, "  %%%% %s ≤ %d caps %d loops through %s\n", e, m.Limit(e), len(capped), strings.Join(through, ", "))
	}
	return b.String()
}
