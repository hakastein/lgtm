package pipeline

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/hakastein/lgtm/internal/rundir"
	"github.com/hakastein/lgtm/internal/workflow"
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
	Step     string                 `yaml:"step"`
	Kind     workflow.StepKind      `yaml:"kind"`
	Round    int                    `yaml:"round"`
	Briefs   []workflow.Brief       `yaml:"briefs,omitempty"`
	Outcomes []workflow.OutcomeSpec `yaml:"outcomes,omitempty"`
	Outcome  string                 `yaml:"outcome,omitempty"`
	Edges    []workflow.Edge        `yaml:"edges,omitempty"`
	Next     string                 `yaml:"next,omitempty"`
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

// Walk takes a task over snap in memory by the outcomes of inputs, without agents, commands or files.
func Walk(ctx context.Context, snap *workflow.Snapshot, inputs []WalkInput) (*WalkResult, error) {
	res := &WalkResult{Workflow: snap.Name}
	e := Env{ID: "WALK", Repo: ".", Snap: snap}
	t := &Task{Workflow: snap.Name, Reason: "walk"}
	next := snap.Graph.StartStep
	for range maxWalkSteps {
		briefs, err := e.arrive(ctx, t, next, time.Time{})
		if err != nil {
			return res, err
		}
		v := t.CurrentVisit()
		if v == nil {
			res.Exit = t.Step
			return res, nil
		}
		st, _ := snap.Graph.Step(t.Step)
		for i, b := range briefs {
			for _, s := range st.Slots {
				if s.Slot == b.Slot {
					briefs[i].Outcomes = s.Outcomes
				}
			}
		}
		res.Steps = append(res.Steps, WalkStep{Step: st.Name, Kind: st.Kind, Round: t.Round, Briefs: briefs, Outcomes: st.Outcomes})
		if len(inputs) == 0 {
			return res, nil
		}
		ev, err := e.walkOn(ctx, t, st, inputs[0])
		if err != nil {
			return res, fmt.Errorf("step %q: %w", st.Name, err)
		}
		inputs = inputs[1:]
		step := &res.Steps[len(res.Steps)-1]
		step.Outcome, step.Edges, step.Next = ev.Outcome, ev.Edges, ev.Next
		if ev.Reroute != "" {
			res.Reroute = ev.Reroute
		}
		next = ev.Next
	}
	return res, fmt.Errorf("walk exceeded %d steps (possible unlimited loop)", maxWalkSteps)
}

func (e Env) walkOn(ctx context.Context, t *Task, st workflow.StepSpec, in WalkInput) (*workflow.EvalResult, error) {
	var d Decision
	models := map[string][]string{}
	if st.Kind == workflow.KindGate {
		out, err := in.decision()
		if err != nil {
			return nil, err
		}
		d = Decision{Event: out.Outcome, Reroute: out.Reroute}
	} else {
		bySlot, err := in.slots(st)
		if err != nil {
			return nil, err
		}
		v := t.CurrentVisit()
		for _, s := range st.Slots {
			for i, out := range bySlot[s.Slot] {
				if err := CheckReport(s, out.Outcome, "a walk has no agent to give a reason", out.Reroute); err != nil {
					return nil, err
				}
				model := ""
				if len(bySlot[s.Slot]) > 1 {
					model = fmt.Sprintf("m%d", i+1)
				}
				models[s.Slot] = append(models[s.Slot], model)
				r := LaunchReport{Slot: s.Slot, Attempt: 1, Role: s.Role, Model: model, Outcome: out.Outcome, RerouteWorkflow: out.Reroute}
				if r.BriefPath, err = rundir.Brief(e.root(), e.ID, v.Step, v.Round, 1, s.Slot, model); err != nil {
					return nil, err
				}
				if r.AnswerPath, err = rundir.Answer(e.root(), e.ID, v.Step, v.Round, 1, s.Slot, model); err != nil {
					return nil, err
				}
				v.addReport(r)
			}
		}
	}
	outcomes, err := t.StepOutcomes(&e.Snap.Graph, d, models)
	if err != nil {
		return nil, err
	}
	return e.leave(ctx, t, outcomes, time.Time{})
}

func (in WalkInput) decision() (WalkOutcome, error) {
	switch {
	case in.BySlot != nil || len(in.Positional) > 1:
		return WalkOutcome{}, fmt.Errorf("a gate takes one outcome, got %q", in.Raw)
	case len(in.Positional) == 1:
		return in.Positional[0], nil
	}
	return WalkOutcome{Outcome: in.Single, Reroute: in.Reroute}, nil
}

// slots gives every slot of st its outcomes: a single one goes to every slot, a list to the slots in their order or, at
// a step of one slot, to the models of that slot.
func (in WalkInput) slots(st workflow.StepSpec) (map[string][]WalkOutcome, error) {
	names := make([]string, len(st.Slots))
	for i, s := range st.Slots {
		names[i] = s.Slot
	}
	out := map[string][]WalkOutcome{}
	switch {
	case in.BySlot != nil:
		for slot := range in.BySlot {
			if !slices.Contains(names, slot) {
				return nil, fmt.Errorf("unknown slot %q in %q", slot, in.Raw)
			}
		}
		for _, name := range names {
			if len(in.BySlot[name]) == 0 {
				return nil, fmt.Errorf("missing outcome for slot %q in %q", name, in.Raw)
			}
		}
		return in.BySlot, nil
	case len(in.Positional) > 0 && len(names) == 1:
		out[names[0]] = in.Positional
	case len(in.Positional) > 0:
		if len(in.Positional) != len(names) {
			return nil, fmt.Errorf("the step has %d slots, got %d outcomes in %q", len(names), len(in.Positional), in.Raw)
		}
		for i, name := range names {
			out[name] = in.Positional[i : i+1]
		}
	default:
		for _, name := range names {
			out[name] = []WalkOutcome{{Outcome: in.Single, Reroute: in.Reroute}}
		}
	}
	return out, nil
}
