package workflow

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/hakastein/lgtm/internal/rundir"
)

// WalkOutcome keeps each launch's reroute target separate so Walk can detect
// conflicting targets across launches before evaluating transitions.
type WalkOutcome struct {
	Outcome string
	Reroute string
}

// WalkInput is one step's caller-supplied outcome specification for Walk.
type WalkInput struct {
	Raw        string
	Single     string
	BySlot     map[string][]WalkOutcome
	Positional []WalkOutcome
	Reroute    string
}

// WalkStep is one visited step in a WalkResult.
type WalkStep struct {
	Step     string        `yaml:"step"`
	Kind     StepKind      `yaml:"kind"`
	Round    int           `yaml:"round"`
	Briefs   []Brief       `yaml:"briefs,omitempty"`
	Outcomes []OutcomeSpec `yaml:"outcomes,omitempty"`
	Outcome  string        `yaml:"outcome,omitempty"`
	Edges    []Edge        `yaml:"edges,omitempty"`
	Next     string        `yaml:"next,omitempty"`
}

// WalkResult is the trace produced by Walk.
type WalkResult struct {
	Workflow string     `yaml:"workflow"`
	Steps    []WalkStep `yaml:"steps"`
	Exit     string     `yaml:"exit,omitempty"`
	Reroute  string     `yaml:"reroute,omitempty"`
}

// ParseWalkInput parses a step outcome token in any of the forms:
//   - OUTCOME
//   - OUTCOME:targetWorkflow
//   - slot=OUTCOME,slot=OUTCOME
//   - OUTCOME,OUTCOME
func ParseWalkInput(raw string) (WalkInput, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return WalkInput{}, errors.New("walk outcome must not be empty")
	}
	in := WalkInput{Raw: raw}
	parts := strings.Split(raw, ",")
	if len(parts) == 1 && !strings.Contains(parts[0], "=") {
		out, rerouteWf := splitReroute(parts[0])
		in.Single = out
		in.Reroute = rerouteWf
		return in, nil
	}
	hasEq := false
	for _, p := range parts {
		if strings.Contains(p, "=") {
			hasEq = true
			break
		}
	}
	if hasEq {
		in.BySlot = make(map[string][]WalkOutcome, len(parts))
		for _, p := range parts {
			slot, val, ok := strings.Cut(strings.TrimSpace(p), "=")
			if !ok || slot == "" || val == "" {
				return WalkInput{}, fmt.Errorf("invalid slot outcome %q: want slot=OUTCOME", p)
			}
			out, rerouteWf := splitReroute(val)
			in.BySlot[slot] = append(in.BySlot[slot], WalkOutcome{Outcome: out, Reroute: rerouteWf})
		}
		return in, nil
	}
	in.Positional = make([]WalkOutcome, 0, len(parts))
	for _, p := range parts {
		out, rerouteWf := splitReroute(strings.TrimSpace(p))
		if out == "" {
			return WalkInput{}, fmt.Errorf("empty outcome in %q", raw)
		}
		in.Positional = append(in.Positional, WalkOutcome{Outcome: out, Reroute: rerouteWf})
	}
	return in, nil
}

func splitReroute(s string) (outcome, workflow string) {
	s = strings.TrimSpace(s)
	if out, wf, ok := strings.Cut(s, ":"); ok {
		return strings.TrimSpace(out), strings.TrimSpace(wf)
	}
	return s, ""
}

const maxWalkSteps = 256

// Walk traces snap in memory without agents. The briefs it prints list the commands of a step; none is run.
func Walk(ctx context.Context, snap *Snapshot, inputs []WalkInput) (*WalkResult, error) {
	res := &WalkResult{Workflow: snap.Name}
	cur := snap.Graph.StartStep
	taken := map[TransitionKey]int{}
	rounds := map[string]int{}
	var history []HistoryEntry
	answersByStep := map[string][]string{}
	var allAnswers []string
	inputIdx := 0

	for stepCount := 0; stepCount < maxWalkSteps; stepCount++ {
		st, ok := snap.Graph.Step(cur)
		if !ok {
			return res, fmt.Errorf("unknown state %q", cur)
		}
		if st.Kind == KindExit {
			res.Exit = cur
			return res, nil
		}
		rounds[cur]++
		round := rounds[cur]
		taskFile, _ := rundir.TaskFile(".lgtm", "WALK")
		ansClone := make(map[string][]string, len(answersByStep))
		for k, list := range answersByStep {
			ansClone[k] = slices.Clone(list)
		}
		tc := TaskContext{
			ID:         "WALK",
			Workflow:   snap.Name,
			Reason:     "walk",
			Step:       cur,
			Round:      round,
			Repo:       ".",
			RunDir:     ".lgtm",
			TaskFile:   taskFile,
			History:    slices.Clone(history),
			Answers:    ansClone,
			AllAnswers: slices.Clone(allAnswers),
		}
		if snap.Graph.HasWorktree {
			wt, err := snap.Worktree(ctx, ".", tc)
			if err != nil {
				return res, err
			}
			tc.Worktree = wt
		}

		ws := WalkStep{
			Step:  cur,
			Kind:  st.Kind,
			Round: round,
		}

		var outcomes []LaunchOutcome
		switch st.Kind {
		case KindGate:
			briefs, err := snap.Enter(ctx, cur, tc)
			if err != nil {
				return res, err
			}
			ws.Briefs = briefs
			ws.Outcomes = st.Outcomes
			if inputIdx >= len(inputs) {
				res.Steps = append(res.Steps, ws)
				return res, nil
			}
			in := inputs[inputIdx]
			inputIdx++
			out := in.Single
			rr := in.Reroute
			if out == "" && len(in.Positional) > 0 {
				out = in.Positional[0].Outcome
				rr = in.Positional[0].Reroute
			}
			if err := checkDeclaredOutcome(st.Name, "", out, st.Outcomes); err != nil {
				res.Steps = append(res.Steps, ws)
				return res, err
			}
			outcomes = []LaunchOutcome{{Outcome: out, Reroute: rr}}

		case KindAgent:
			briefs, err := snap.Enter(ctx, cur, tc)
			if err != nil {
				return res, err
			}
			assignOutcomes := map[string][]OutcomeSpec{}
			for _, a := range st.Slots {
				assignOutcomes[a.Slot] = a.Outcomes
			}
			for i := range briefs {
				if list, ok := assignOutcomes[briefs[i].Slot]; ok {
					briefs[i].Outcomes = list
				}
			}
			ws.Briefs = briefs
			if inputIdx >= len(inputs) {
				res.Steps = append(res.Steps, ws)
				return res, nil
			}
			in := inputs[inputIdx]
			inputIdx++
			var errBuild error
			outcomes, errBuild = walkAgentOutcomes(st, in)
			if errBuild != nil {
				res.Steps = append(res.Steps, ws)
				return res, errBuild
			}
		}

		var histReports []HistoryReport
		if st.Kind == KindAgent {
			seqBySlot := map[string]int{}
			for i, o := range outcomes {
				seqBySlot[o.Slot]++
				briefPath, _ := rundir.Brief(".lgtm", "WALK", cur, round, 1, o.Slot, o.Model)
				ansPath, _ := rundir.Answer(".lgtm", "WALK", cur, round, 1, o.Slot, o.Model)
				outcomes[i].Answer = ansPath
				if ansPath != "" {
					answersByStep[cur] = append(answersByStep[cur], ansPath)
					allAnswers = append(allAnswers, ansPath)
				}
				histReports = append(histReports, HistoryReport{
					Seq:        seqBySlot[o.Slot],
					Slot:       o.Slot,
					Attempt:    1,
					Role:       o.Role,
					Model:      o.Model,
					BriefPath:  briefPath,
					AnswerPath: ansPath,
					Outcome:    o.Outcome,
					Reroute:    o.Reroute,
				})
			}
			tc.Answers[cur] = slices.Clone(answersByStep[cur])
			tc.AllAnswers = slices.Clone(allAnswers)
		}

		ev, err := snap.Evaluate(ctx, cur, tc, outcomes, taken)
		if err != nil {
			res.Steps = append(res.Steps, ws)
			return res, err
		}
		if snap.Graph.IsReroutedExit(ev.Next) && strings.TrimSpace(ev.Reroute) == "" {
			res.Steps = append(res.Steps, ws)
			return res, fmt.Errorf("step %q: rerouted exit reached without a target workflow", cur)
		}
		ws.Outcome = ev.Outcome
		ws.Edges = ev.Edges
		ws.Next = ev.Next
		res.Steps = append(res.Steps, ws)

		history = append(history, HistoryEntry{
			Step:    cur,
			Round:   round,
			Outcome: ev.Outcome,
			Edges:   ev.Edges,
			Reports: histReports,
		})

		if st.Kind == KindGate {
			clear(taken)
		}
		for _, e := range ev.Edges {
			taken[TransitionKey{From: e.From, Idx: e.TransitionIdx}]++
		}
		if ev.Reroute != "" {
			res.Reroute = ev.Reroute
		}
		cur = ev.Next
	}
	return res, fmt.Errorf("walk exceeded %d steps (possible unlimited loop)", maxWalkSteps)
}

func hasDeclaredOutcome(declared []OutcomeSpec, name string) bool {
	for _, o := range declared {
		if o.Name == name {
			return true
		}
	}
	return false
}

func checkDeclaredOutcome(step, slot, outcome string, declared []OutcomeSpec) error {
	if hasDeclaredOutcome(declared, outcome) {
		return nil
	}
	names := make([]string, len(declared))
	for i, o := range declared {
		names[i] = o.Name
	}
	if slot != "" {
		return fmt.Errorf("step %q slot %q: outcome %q is not declared (declared: %s)", step, slot, outcome, strings.Join(names, ", "))
	}
	return fmt.Errorf("step %q: outcome %q is not declared (declared: %s)", step, outcome, strings.Join(names, ", "))
}

func walkAgentOutcomes(st StepSpec, in WalkInput) ([]LaunchOutcome, error) {
	out := make([]LaunchOutcome, 0, len(st.Slots))
	switch {
	case len(in.BySlot) > 0:
		known := make(map[string]bool, len(st.Slots))
		for _, a := range st.Slots {
			known[a.Slot] = true
		}
		for slot := range in.BySlot {
			if !known[slot] {
				return nil, fmt.Errorf("step %q: unknown slot %q in %q", st.Name, slot, in.Raw)
			}
		}
		for _, a := range st.Slots {
			vals := in.BySlot[a.Slot]
			if len(vals) == 0 {
				return nil, fmt.Errorf("step %q: missing outcome for slot %q in %q", st.Name, a.Slot, in.Raw)
			}
			for i, val := range vals {
				if err := checkDeclaredOutcome(st.Name, a.Slot, val.Outcome, a.Outcomes); err != nil {
					return nil, err
				}
				model := ""
				if len(vals) >= 2 {
					model = fmt.Sprintf("m%d", i+1)
				}
				rr := ""
				if val.Outcome == ReroutedOutcome {
					rr = val.Reroute
				}
				out = append(out, LaunchOutcome{Slot: a.Slot, Role: a.Role, Model: model, Outcome: val.Outcome, Reroute: rr})
			}
		}
	case len(in.Positional) > 0:
		if len(st.Slots) == 1 {
			a := st.Slots[0]
			for i, val := range in.Positional {
				if err := checkDeclaredOutcome(st.Name, a.Slot, val.Outcome, a.Outcomes); err != nil {
					return nil, err
				}
				model := ""
				if len(in.Positional) >= 2 {
					model = fmt.Sprintf("m%d", i+1)
				}
				rr := ""
				if val.Outcome == ReroutedOutcome {
					rr = val.Reroute
				}
				out = append(out, LaunchOutcome{Slot: a.Slot, Role: a.Role, Model: model, Outcome: val.Outcome, Reroute: rr})
			}
		} else {
			if len(in.Positional) != len(st.Slots) {
				return nil, fmt.Errorf("step %q has %d assignments, got %d outcomes in %q", st.Name, len(st.Slots), len(in.Positional), in.Raw)
			}
			for i, a := range st.Slots {
				val := in.Positional[i]
				if err := checkDeclaredOutcome(st.Name, a.Slot, val.Outcome, a.Outcomes); err != nil {
					return nil, err
				}
				rr := ""
				if val.Outcome == ReroutedOutcome {
					rr = val.Reroute
				}
				out = append(out, LaunchOutcome{Slot: a.Slot, Role: a.Role, Outcome: val.Outcome, Reroute: rr})
			}
		}
	default:
		for _, a := range st.Slots {
			if err := checkDeclaredOutcome(st.Name, a.Slot, in.Single, a.Outcomes); err != nil {
				return nil, err
			}
			rr := ""
			if in.Single == ReroutedOutcome {
				rr = in.Reroute
			}
			out = append(out, LaunchOutcome{Slot: a.Slot, Role: a.Role, Outcome: in.Single, Reroute: rr})
		}
	}
	rerouteTarget := ""
	for _, o := range out {
		if o.Reroute != "" {
			if rerouteTarget != "" && rerouteTarget != o.Reroute {
				return nil, fmt.Errorf("step %q: conflicting reroute targets %q and %q", st.Name, rerouteTarget, o.Reroute)
			}
			rerouteTarget = o.Reroute
		}
	}
	return out, nil
}
