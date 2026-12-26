package pipeline

import (
	"errors"
	"fmt"
	"strings"

	"github.com/hakastein/lgtm/internal/workflow"
)

// Cannot is the outcome any launch may report, with a reason, without the workflow declaring it.
const Cannot = "CANNOT"

// Decision is what the orchestrator passes with an advance: the owner's outcome at a gate and, for a reroute, the
// workflow the task goes on with. Anywhere but at a gate it must be empty.
type Decision struct {
	Event   string
	Reroute string
}

func (d Decision) refuseAt(place string) error {
	if d.Event != "" {
		return fmt.Errorf("task advance takes no event at %s (got %q)", place, d.Event)
	}
	if d.Reroute != "" {
		return errors.New("--workflow is only allowed at gates")
	}
	return nil
}

// StepOutcomes returns the outcomes the transitions of the task's current step are evaluated on: the reports of its
// launches at an agent step, the decision at a gate, none for a task that has not started. models are the live models
// of each slot. At an agent step it supersedes the reports of models the slots no longer run.
func (t *Task) StepOutcomes(g *workflow.Graph, d Decision, models map[string][]string) ([]workflow.LaunchOutcome, error) {
	if !t.Started() {
		return nil, d.refuseAt("the start of a blocked task")
	}
	v := t.CurrentVisit()
	if v == nil {
		return nil, fmt.Errorf("it has already ended at %q", t.Step)
	}
	st, ok := g.Step(v.Step)
	if !ok {
		return nil, fmt.Errorf("unknown step %q", v.Step)
	}
	switch st.Kind {
	case workflow.KindAgent:
		if err := d.refuseAt(fmt.Sprintf("agent step %q", v.Step)); err != nil {
			return nil, err
		}
		return v.launchOutcomes(st, models)
	case workflow.KindGate:
		if err := checkDeclared(fmt.Sprintf("gate %q", v.Step), st.Outcomes, d.Event); err != nil {
			return nil, err
		}
		if err := checkReroute(d.Event, d.Reroute); err != nil {
			return nil, err
		}
		return []workflow.LaunchOutcome{{Outcome: d.Event, Reroute: d.Reroute}}, nil
	default:
		return nil, fmt.Errorf("%s step %q cannot be advanced directly", st.Kind, v.Step)
	}
}

func (v *Visit) launchOutcomes(st workflow.StepSpec, models map[string][]string) ([]workflow.LaunchOutcome, error) {
	var out []workflow.LaunchOutcome
	live := map[string]map[int]bool{}
	reroute := ""
	for _, s := range st.Slots {
		live[s.Slot] = map[int]bool{}
		for _, m := range MatchLaunchReports(v.Reports, s.Slot, models[s.Slot]) {
			r := m.Report
			switch {
			case r == nil || r.Outcome == "":
				return nil, fmt.Errorf("%s (%s) at step %q has not reported yet", s.Slot, m.Model, v.Step)
			case r.Outcome == Cannot:
				return nil, fmt.Errorf("%s reported CANNOT: %s", s.Slot, r.Reason)
			case r.RerouteWorkflow != "" && reroute != "" && r.RerouteWorkflow != reroute:
				return nil, fmt.Errorf("conflicting reroute targets %q and %q", reroute, r.RerouteWorkflow)
			case r.RerouteWorkflow != "":
				reroute = r.RerouteWorkflow
			}
			live[s.Slot][r.Seq] = true
			out = append(out, workflow.LaunchOutcome{
				Slot: s.Slot, Role: s.Role, Model: r.Model, Outcome: r.Outcome, Answer: r.AnswerPath, Reroute: r.RerouteWorkflow,
			})
		}
	}
	for i := range v.Reports {
		if r := &v.Reports[i]; !live[r.Slot][r.Seq] {
			r.Superseded = true
		}
	}
	return out, nil
}

// Slot returns the agent step the task stands at and its slot named slot.
func (t *Task) Slot(g *workflow.Graph, slot string) (workflow.StepSpec, workflow.SlotSpec, error) {
	refuse := func(format string, args ...any) (workflow.StepSpec, workflow.SlotSpec, error) {
		return workflow.StepSpec{}, workflow.SlotSpec{}, fmt.Errorf(format, args...)
	}
	if !t.Started() {
		return refuse("it is blocked and has not entered a step yet")
	}
	v := t.CurrentVisit()
	if v == nil {
		return refuse("it has ended at %q and has no launches", t.Step)
	}
	st, ok := g.Step(v.Step)
	if !ok || st.Kind != workflow.KindAgent {
		return refuse("it is at %s step %q, not an agent step", st.Kind, v.Step)
	}
	names := make([]string, len(st.Slots))
	for i, s := range st.Slots {
		if s.Slot == slot {
			return st, s, nil
		}
		names[i] = s.Slot
	}
	return refuse("slot %q is not seated at step %q (slots: %s)", slot, v.Step, strings.Join(names, ", "))
}

// CheckReport refuses an outcome a launch of slot cannot report, or one without the reason or the workflow it needs.
func CheckReport(slot workflow.SlotSpec, outcome, reason, reroute string) error {
	if outcome == Cannot {
		if strings.TrimSpace(reason) == "" {
			return errors.New("outcome CANNOT requires --reason")
		}
	} else if err := checkDeclared(fmt.Sprintf("slot %q", slot.Slot), slot.Outcomes, outcome); err != nil {
		return err
	}
	return checkReroute(outcome, reroute)
}

func checkDeclared(place string, declared []workflow.OutcomeSpec, outcome string) error {
	list := make([]string, len(declared))
	for i, o := range declared {
		if o.Name == outcome {
			return nil
		}
		list[i] = fmt.Sprintf("%s (%s)", o.Name, o.Meaning)
	}
	if outcome == "" {
		return fmt.Errorf("%s requires an outcome: %s", place, strings.Join(list, ", "))
	}
	return fmt.Errorf("outcome %q is not declared for %s; declared outcomes: %s", outcome, place, strings.Join(list, ", "))
}

func checkReroute(outcome, reroute string) error {
	if outcome == workflow.ReroutedOutcome {
		if strings.TrimSpace(reroute) == "" {
			return errors.New("outcome rerouted requires --workflow <name>")
		}
		return nil
	}
	if reroute != "" {
		return errors.New("--workflow is only allowed with outcome rerouted")
	}
	return nil
}
