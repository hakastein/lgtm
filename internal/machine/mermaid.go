package machine

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Mermaid returns the machine as Mermaid flowchart source. The state named at is highlighted when it exists;
// a non-nil taken puts the task's counts on the limited transitions in place of their limits.
func (m *Machine) Mermaid(at string, taken map[Edge]int) string {
	ix := m.index()

	type cost struct{ owners, steps int }
	less := func(a, b cost) bool { return a.owners < b.owners || a.owners == b.owners && a.steps < b.steps }
	best := map[string]cost{m.Start(): {}}
	from := map[string]step{}
	for changed := true; changed; {
		changed = false
		for at, c := range best {
			if ix.all[at].Final() {
				continue
			}
			for _, s := range ix.steps(at) {
				next := cost{c.owners, c.steps + 1}
				if ix.all[s.To].Meta.By == Owner {
					next.owners++
				}
				if old, seen := best[s.To]; s.Plain && (!seen || less(next, old)) {
					best[s.To], from[s.To], changed = next, s, true
				}
			}
		}
	}
	end := ""
	for _, name := range m.Order() {
		if ix.all[name].Final() && ix.parent[name] == "" {
			if c, ok := best[name]; ok && (end == "" || c.steps > best[end].steps) {
				end = name
			}
		}
	}
	main := map[Edge]bool{}
	var path []string
	for at := end; at != "" && at != m.Start(); at = from[at].From {
		path = append([]string{at}, path...)
		for _, e := range from[at].Edges {
			main[e] = true
		}
	}
	path = append([]string{m.Start()}, path...)

	rank := map[string]int{}
	for i, name := range append(path, m.Order()...) {
		for n := name; n != ""; n = ix.parent[n] {
			if _, ok := rank[n]; !ok {
				rank[n] = i
			}
		}
	}
	for name := range ix.all {
		if _, ok := rank[name]; !ok {
			rank[name] = len(ix.all) + len(path)
		}
	}
	sorted := func(names []string) []string {
		names = slices.Sorted(slices.Values(names))
		slices.SortStableFunc(names, func(a, b string) int { return rank[a] - rank[b] })
		return names
	}
	id := map[string]string{}
	for _, name := range sorted(slices.Collect(maps.Keys(ix.all))) {
		id[name] = fmt.Sprintf("s%d", len(id))
	}

	ends := map[string]string{}
	for name := range ix.all {
		group := ix.parent[name]
		if ts := ix.all[group].On[display(name)]; ix.exit(name) && len(ts) == 1 && ts[0].Guard == nil {
			if target := ix.key(ix.parent[group], ts[0].Target); ix.all[target].Final() && ix.parent[target] == "" {
				ends[name] = target
			}
		}
	}

	inside := map[string][]string{}
	nodes := map[string][]string{}
	drawn := map[string]bool{}
	local := map[string]string{}
	for _, name := range sorted(slices.Collect(maps.Keys(ix.all))) {
		state := ix.all[name]
		box := ix.parent[name]
		for _, event := range slices.Sorted(maps.Keys(state.On)) {
			if _, ok := ends[name+"/"+event]; ok && len(state.States) > 0 {
				continue
			}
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
				case i > 0 && ix.all[ix.key(box, t.Target)].Final() && ix.parent[ix.key(box, t.Target)] == "":
					labels[i-1] += ", then " + t.Target
					skip[i] = true
				case i > 0 && ts[i-1].Guard != nil:
					labels[i] += fmt.Sprintf(" > %d", ts[i-1].Guard.Params.Max)
				}
			}
			for i, t := range ts {
				if skip[i] {
					continue
				}
				target := ix.key(box, t.Target)
				to := id[target]
				end, toEnd := ends[target]
				if toEnd {
					key := box + "\x00" + end
					if local[key] == "" {
						local[key] = fmt.Sprintf("e%d", len(local))
						nodes[box] = append(nodes[box], local[key]+`(["`+display(end)+`"])`)
					}
					to = local[key]
				} else {
					drawn[target] = true
				}
				// A back arrow written from its target keeps dagre from turning the boxes around.
				back := !toEnd && !ix.all[target].Final() && rank[target] <= rank[name]
				var line string
				switch {
				case t.Guard != nil && back:
					line = fmt.Sprintf("%s <-.-|%q| %s", to, labels[i], id[name])
				case t.Guard != nil:
					line = fmt.Sprintf("%s -.->|%q| %s", id[name], labels[i], to)
				case back:
					line = fmt.Sprintf("%s <---|%q| %s", to, labels[i], id[name])
				case main[Edge{name, event, t.Target}]:
					line = fmt.Sprintf("%s ==>|%q| %s", id[name], labels[i], to)
				default:
					line = fmt.Sprintf("%s -->|%q| %s", id[name], labels[i], to)
				}
				inside[box] = append(inside[box], line)
			}
		}
	}

	var b strings.Builder
	b.WriteString("flowchart LR\n")
	var owners, finals []string
	var draw func(box string, states map[string]State, indent string)
	draw = func(box string, states map[string]State, indent string) {
		var keys []string
		for name := range states {
			keys = append(keys, ix.key(box, name))
		}
		for _, name := range sorted(keys) {
			state := ix.all[name]
			switch {
			case len(state.States) > 0:
				fmt.Fprintf(&b, "%ssubgraph %s [\"%s\"]\n%s  direction LR\n", indent, id[name], display(name), indent)
				draw(name, state.States, indent+"  ")
				fmt.Fprintf(&b, "%send\n", indent)
			case state.Final() && (!drawn[name] || ends[name] != ""):
			case state.Final() && ix.parent[name] != "":
				fmt.Fprintf(&b, "%s%s((\"%s\"))\n", indent, id[name], display(name))
				finals = append(finals, id[name])
			case state.Final():
				fmt.Fprintf(&b, "%s%s([\"%s\"])\n", indent, id[name], name)
				finals = append(finals, id[name])
			case state.Meta.By == Owner:
				fmt.Fprintf(&b, "%s%s{{\"%s<br/><small>owner</small>\"}}\n", indent, id[name], name)
				owners = append(owners, id[name])
			case state.Meta.By == Orchestrator:
				fmt.Fprintf(&b, "%s%s([\"%s<br/><small>orchestrator</small>\"])\n", indent, id[name], name)
			default:
				fmt.Fprintf(&b, "%s%s[\"%s<br/><small>%s</small>\"]\n", indent, id[name], name, strings.Join(state.Meta.Roles, ", "))
			}
		}
		for _, n := range nodes[box] {
			fmt.Fprintf(&b, "%s%s\n", indent, n)
			finals = append(finals, strings.SplitN(n, "(", 2)[0])
		}
		for _, line := range inside[box] {
			fmt.Fprintf(&b, "%s%s\n", indent, line)
		}
	}
	fmt.Fprintf(&b, "  start(( )) ==> %s\n", id[m.Initial])
	draw("", m.States, "  ")
	b.WriteString("  classDef owner fill:#fff4d6,stroke:#d28e05\n  classDef final fill:#eee,stroke:#888,color:#555\n")
	if len(owners) > 0 {
		fmt.Fprintf(&b, "  class %s owner\n", strings.Join(owners, ","))
	}
	if len(finals) > 0 {
		fmt.Fprintf(&b, "  class %s final\n", strings.Join(finals, ","))
	}
	if _, ok := ix.all[at]; ok {
		fmt.Fprintf(&b, "  classDef current stroke-width:4px,stroke:#338ced\n  class %s current\n", id[at])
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
