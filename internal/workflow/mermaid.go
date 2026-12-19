package workflow

import (
	"fmt"
	"strings"
)

// Mermaid renders g as a Mermaid flowchart. When at names a state in g, that state is highlighted with class current.
// When taken is non-nil, limited transitions show taken/max instead of ≤ max. Unlimited loops are marked visually and
// in comments.
func (g *Graph) Mermaid(at string, taken map[TransitionKey]int) string {
	order := g.stateOrder()
	id := map[string]string{}
	rank := map[string]int{}
	for i, name := range order {
		id[name] = fmt.Sprintf("s%d", i)
		rank[name] = i
	}

	// Identify nodes and edges that participate in unlimited loops.
	unlimitedCycles := g.Unlimited()
	unlimitedNodes := map[string]bool{}
	unlimitedEdgeSet := map[string]bool{}
	for _, cyc := range unlimitedCycles {
		for _, n := range cyc {
			unlimitedNodes[n] = true
		}
		for i := 0; i+1 < len(cyc); i++ {
			unlimitedEdgeSet[cyc[i]+"\x00"+cyc[i+1]] = true
		}
	}

	// Build parent -> ordered children map.
	children := map[string][]string{}
	for _, name := range order {
		st := g.States[name]
		children[st.Parent] = append(children[st.Parent], name)
	}

	type mermaidEdge struct {
		line      string
		unlimited bool
	}
	inside := map[string][]mermaidEdge{}
	var limitedComments []string

	for _, from := range order {
		st := g.States[from]
		box := st.Parent
		ts := g.Transitions[from]
		for _, t := range ts {
			label := transitionLabel(t)
			if t.LimitMax > 0 {
				if taken != nil {
					label += fmt.Sprintf(" %d/%d", taken[TransitionKey{From: from, Idx: t.Idx}], t.LimitMax)
				} else {
					label += fmt.Sprintf(" ≤ %d", t.LimitMax)
				}
				limitedComments = append(limitedComments, fmt.Sprintf("  %%%% %s --%s--> %s ≤ %d", from, transitionLabel(t), t.To, t.LimitMax))
			}

			toID := id[t.To]
			fromID := id[from]
			toSt := g.States[t.To]
			back := toSt.Kind != KindExit && rank[t.To] <= rank[from]

			isUnlimited := isUnlimitedEdge(g, from, t, unlimitedEdgeSet)

			var line string
			switch {
			case (t.LimitMax > 0 || isUnlimited) && back:
				line = fmt.Sprintf("%s <-.-|%q| %s", toID, label, fromID)
			case t.LimitMax > 0 || isUnlimited:
				line = fmt.Sprintf("%s -.->|%q| %s", fromID, label, toID)
			case back:
				line = fmt.Sprintf("%s <---|%q| %s", toID, label, fromID)
			default:
				line = fmt.Sprintf("%s -->|%q| %s", fromID, label, toID)
			}
			inside[box] = append(inside[box], mermaidEdge{line: line, unlimited: isUnlimited})
		}
	}

	var b strings.Builder
	b.WriteString("flowchart LR\n")

	startTarget := g.TopInitial
	if startTarget == "" || id[startTarget] == "" {
		startTarget = g.StartState
		for st := g.States[startTarget]; st.Parent != ""; st = g.States[st.Parent] {
			startTarget = st.Parent
		}
	}
	edgeCount := 0
	if id[startTarget] != "" {
		fmt.Fprintf(&b, "  start(( )) ==> %s\n", id[startTarget])
		edgeCount = 1
	}

	var owners, codes, finals []string
	var unlimitedLinkIndices []int
	var draw func(box, indent string)
	draw = func(box, indent string) {
		for _, name := range children[box] {
			st := g.States[name]
			switch st.Kind {
			case KindMachine:
				fmt.Fprintf(&b, "%ssubgraph %s [\"%s\"]\n%s  direction LR\n", indent, id[name], name, indent)
				draw(name, indent+"  ")
				fmt.Fprintf(&b, "%send\n", indent)
			case KindExit:
				if st.Parent != "" {
					fmt.Fprintf(&b, "%s%s((\"%s\"))\n", indent, id[name], exitLocalName(st))
				} else {
					fmt.Fprintf(&b, "%s%s([\"%s\"])\n", indent, id[name], name)
				}
				finals = append(finals, id[name])
			case KindOwner:
				fmt.Fprintf(&b, "%s%s{{\"%s<br/><small>owner</small>\"}}\n", indent, id[name], name)
				owners = append(owners, id[name])
			case KindCode:
				fmt.Fprintf(&b, "%s%s[/\"%s<br/><small>code</small>\"/]\n", indent, id[name], name)
				codes = append(codes, id[name])
			default:
				agents := make([]string, 0, len(st.Assignments))
				for _, a := range st.Assignments {
					if a.Slot == a.Role || a.Role == "" {
						agents = append(agents, a.Slot)
					} else {
						agents = append(agents, fmt.Sprintf("%s (%s)", a.Slot, a.Role))
					}
				}
				fmt.Fprintf(&b, "%s%s[\"%s<br/><small>%s</small>\"]\n", indent, id[name], name, strings.Join(agents, ", "))
			}
		}
		for _, e := range inside[box] {
			fmt.Fprintf(&b, "%s%s\n", indent, e.line)
			if e.unlimited {
				unlimitedLinkIndices = append(unlimitedLinkIndices, edgeCount)
			}
			edgeCount++
		}
	}
	draw("", "  ")

	b.WriteString("  classDef owner fill:#fff4d6,stroke:#d28e05\n")
	b.WriteString("  classDef code fill:#e8f4fd,stroke:#1f77b4\n")
	b.WriteString("  classDef final fill:#eee,stroke:#888,color:#555\n")
	if len(owners) > 0 {
		fmt.Fprintf(&b, "  class %s owner\n", strings.Join(owners, ","))
	}
	if len(codes) > 0 {
		fmt.Fprintf(&b, "  class %s code\n", strings.Join(codes, ","))
	}
	if len(finals) > 0 {
		fmt.Fprintf(&b, "  class %s final\n", strings.Join(finals, ","))
	}
	if len(unlimitedCycles) > 0 {
		b.WriteString("  classDef unlimited stroke:#e53935,stroke-dasharray:5 5\n")
		var uIDs []string
		for _, name := range order {
			if unlimitedNodes[name] {
				uIDs = append(uIDs, id[name])
			}
		}
		if len(uIDs) > 0 {
			fmt.Fprintf(&b, "  class %s unlimited\n", strings.Join(uIDs, ","))
		}
		for _, idx := range unlimitedLinkIndices {
			fmt.Fprintf(&b, "  linkStyle %d stroke:#e53935,stroke-dasharray:5 5\n", idx)
		}
	}
	if at != "" && id[at] != "" {
		b.WriteString("  classDef current stroke-width:4px,stroke:#338ced\n")
		fmt.Fprintf(&b, "  class %s current\n", id[at])
	}
	for _, c := range limitedComments {
		b.WriteString(c + "\n")
	}
	for _, cyc := range unlimitedCycles {
		fmt.Fprintf(&b, "  %%%% WARN: loop %s has no limit and no owner step (may not end)\n", strings.Join(cyc, " → "))
	}
	return b.String()
}

func transitionLabel(t TransitionSpec) string {
	if t.Label != "" {
		return t.Label
	}
	if t.Outcome != "" {
		return t.Outcome
	}
	return "cond"
}

func isUnlimitedEdge(g *Graph, from string, t TransitionSpec, unlimitedEdgeSet map[string]bool) bool {
	if t.LimitMax > 0 || len(unlimitedEdgeSet) == 0 {
		return false
	}
	srcSt, ok := g.States[from]
	if !ok {
		return false
	}
	var srcLeaves []string
	switch srcSt.Kind {
	case KindAgent, KindCode:
		srcLeaves = []string{from}
	case KindMachine:
		srcLeaves = sourceLeavesForExit(g, from+"/"+t.Outcome)
	default:
		return false
	}
	dstLeaves := targetLeavesForEdge(g, t.To)
	for _, u := range srcLeaves {
		for _, v := range dstLeaves {
			if unlimitedEdgeSet[u+"\x00"+v] {
				return true
			}
		}
	}
	return false
}

func sourceLeavesForExit(g *Graph, exitKey string) []string {
	var out []string
	seenLeaf := map[string]bool{}
	seenExit := map[string]bool{exitKey: true}
	queue := []string{exitKey}
	for len(queue) > 0 {
		target := queue[0]
		queue = queue[1:]
		for from, list := range g.Transitions {
			src, ok := g.States[from]
			if !ok {
				continue
			}
			for _, tr := range list {
				if tr.LimitMax > 0 || tr.To != target {
					continue
				}
				switch src.Kind {
				case KindAgent, KindCode:
					if !seenLeaf[from] {
						seenLeaf[from] = true
						out = append(out, from)
					}
				case KindMachine:
					nestedExit := from + "/" + tr.Outcome
					if !seenExit[nestedExit] {
						seenExit[nestedExit] = true
						queue = append(queue, nestedExit)
					}
				}
			}
		}
	}
	return out
}

func targetLeavesForEdge(g *Graph, to string) []string {
	var out []string
	seen := map[string]bool{}
	var follow func(target string, depth int)
	follow = func(target string, depth int) {
		if depth > 64 {
			return
		}
		st, ok := g.States[target]
		if !ok {
			return
		}
		switch st.Kind {
		case KindMachine:
			follow(st.Initial, depth+1)
		case KindExit:
			if st.Parent == "" {
				return
			}
			local := exitLocalName(st)
			for _, pt := range g.Transitions[st.Parent] {
				if pt.Outcome != local || pt.LimitMax > 0 {
					continue
				}
				follow(pt.To, depth+1)
			}
		case KindAgent, KindCode:
			if !seen[target] {
				seen[target] = true
				out = append(out, target)
			}
		}
	}
	follow(to, 0)
	return out
}
