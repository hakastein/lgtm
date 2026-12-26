package pipeline_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/pipeline"
	"github.com/hakastein/lgtm/internal/workflow"
)

func reviewGraph() *workflow.Graph {
	outcomes := []workflow.OutcomeSpec{{Name: "DONE", Meaning: "finished"}, {Name: workflow.ReroutedOutcome, Meaning: "another workflow"}}
	return &workflow.Graph{Steps: map[string]workflow.StepSpec{
		"work": {Name: "work", Kind: workflow.KindAgent, Slots: []workflow.SlotSpec{
			{Slot: "dev", Role: "developer", Outcomes: outcomes},
			{Slot: "rev", Role: "reviewer", Outcomes: outcomes},
		}},
		"gate": {Name: "gate", Kind: workflow.KindGate, Outcomes: []workflow.OutcomeSpec{
			{Name: "PASS", Meaning: "ship"}, {Name: workflow.ReroutedOutcome, Meaning: "another workflow"},
		}},
		"done": {Name: "done", Kind: workflow.KindExit},
	}}
}

func working(reports ...pipeline.LaunchReport) *pipeline.Task {
	return &pipeline.Task{Step: "work", Visits: []pipeline.Visit{{Step: "work", Reports: reports}}}
}

func TestStepOutcomesOfAnAgentStepAreTheReportsOfItsLiveLaunches(t *testing.T) {
	task := working(
		pipeline.LaunchReport{Seq: 1, Slot: "dev", Model: "opus", Outcome: "DONE", AnswerPath: "opus.md"},
		pipeline.LaunchReport{Seq: 2, Slot: "dev", Model: "dropped", Outcome: "DONE"},
		pipeline.LaunchReport{Seq: 3, Slot: "dev", Model: "neon", Outcome: "DONE", AnswerPath: "neon.md"},
		pipeline.LaunchReport{Seq: 1, Slot: "rev", Model: "opus", Outcome: workflow.ReroutedOutcome, RerouteWorkflow: "hotfix", AnswerPath: "rev.md"},
	)

	got, err := task.StepOutcomes(reviewGraph(), pipeline.Decision{}, map[string][]string{"dev": {"opus", "neon"}, "rev": {"opus"}})

	require.NoError(t, err)
	assert.Equal(t, []workflow.LaunchOutcome{
		{Slot: "dev", Role: "developer", Model: "opus", Outcome: "DONE", Answer: "opus.md"},
		{Slot: "dev", Role: "developer", Model: "neon", Outcome: "DONE", Answer: "neon.md"},
		{Slot: "rev", Role: "reviewer", Model: "opus", Outcome: workflow.ReroutedOutcome, Reroute: "hotfix", Answer: "rev.md"},
	}, got)
	var superseded []string
	for _, r := range task.Visits[0].Reports {
		if r.Superseded {
			superseded = append(superseded, r.Model)
		}
	}
	assert.Equal(t, []string{"dropped"}, superseded)
}

func TestStepOutcomesRefusesAnAgentStepThatIsNotFinished(t *testing.T) {
	dev := pipeline.LaunchReport{Seq: 1, Slot: "dev", Model: "m", Outcome: "DONE"}
	for _, tc := range []struct {
		name     string
		task     *pipeline.Task
		decision pipeline.Decision
		want     string
	}{
		{"no report", working(dev), pipeline.Decision{}, `rev (m) at step "work" has not reported yet`},
		{"open relaunch", working(dev, pipeline.LaunchReport{Seq: 1, Slot: "rev", Model: "m"}), pipeline.Decision{}, `rev (m) at step "work" has not reported yet`},
		{"CANNOT", working(dev, pipeline.LaunchReport{Seq: 1, Slot: "rev", Model: "m", Outcome: "CANNOT", Reason: "no access"}), pipeline.Decision{}, "rev reported CANNOT: no access"},
		{
			"two reroute targets",
			working(
				pipeline.LaunchReport{Seq: 1, Slot: "dev", Model: "m", Outcome: workflow.ReroutedOutcome, RerouteWorkflow: "a"},
				pipeline.LaunchReport{Seq: 1, Slot: "rev", Model: "m", Outcome: workflow.ReroutedOutcome, RerouteWorkflow: "b"},
			),
			pipeline.Decision{}, `conflicting reroute targets "a" and "b"`,
		},
		{"an event", working(dev), pipeline.Decision{Event: "DONE"}, `takes no event at agent step "work"`},
		{"a workflow", working(dev), pipeline.Decision{Reroute: "hotfix"}, "only allowed at gates"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := tc.task.StepOutcomes(reviewGraph(), tc.decision, map[string][]string{"dev": {"m"}, "rev": {"m"}})
			assert.ErrorContains(t, err, tc.want)
		})
	}
}

func TestStepOutcomesOfAGateAreTheDecision(t *testing.T) {
	g := reviewGraph()

	got, err := at("gate").StepOutcomes(g, pipeline.Decision{Event: "PASS"}, nil)
	require.NoError(t, err)
	assert.Equal(t, []workflow.LaunchOutcome{{Outcome: "PASS"}}, got)

	got, err = at("gate").StepOutcomes(g, pipeline.Decision{Event: workflow.ReroutedOutcome, Reroute: "hotfix"}, nil)
	require.NoError(t, err)
	assert.Equal(t, []workflow.LaunchOutcome{{Outcome: workflow.ReroutedOutcome, Reroute: "hotfix"}}, got)

	for want, decision := range map[string]pipeline.Decision{
		"requires an outcome: PASS (ship)":       {},
		`"NOPE" is not declared for gate "gate"`: {Event: "NOPE"},
		"rerouted requires --workflow":           {Event: workflow.ReroutedOutcome},
		"only allowed with outcome rerouted":     {Event: "PASS", Reroute: "hotfix"},
	} {
		_, err := at("gate").StepOutcomes(g, decision, nil)
		assert.ErrorContains(t, err, want)
	}
}

func TestStepOutcomesOfATaskOutsideItsSteps(t *testing.T) {
	g := reviewGraph()

	got, err := waiting("A").StepOutcomes(g, pipeline.Decision{}, nil)
	require.NoError(t, err)
	assert.Empty(t, got)

	_, err = waiting("A").StepOutcomes(g, pipeline.Decision{Event: "PASS"}, nil)
	assert.ErrorContains(t, err, "takes no event at the start of a blocked task")
	_, err = waiting("A").StepOutcomes(g, pipeline.Decision{Reroute: "hotfix"}, nil)
	assert.ErrorContains(t, err, "only allowed at gates")
	_, err = ended("done").StepOutcomes(g, pipeline.Decision{}, nil)
	assert.ErrorContains(t, err, `already ended at "done"`)
}

func TestSlotIsSeatedAtTheAgentStepTheTaskStandsAt(t *testing.T) {
	g := reviewGraph()

	st, slot, err := working().Slot(g, "rev")
	require.NoError(t, err)
	assert.Equal(t, "work", st.Name)
	assert.Equal(t, "reviewer", slot.Role)

	for want, task := range map[string]*pipeline.Task{
		"blocked and has not entered a step": waiting("A"),
		`ended at "done"`:                    ended("done"),
		`at gate step "gate"`:                at("gate"),
	} {
		_, _, err := task.Slot(g, "dev")
		assert.ErrorContains(t, err, want)
	}
	_, _, err = working().Slot(g, "qa")
	assert.ErrorContains(t, err, `slot "qa" is not seated at step "work" (slots: dev, rev)`)
}

func TestCheckReport(t *testing.T) {
	dev := reviewGraph().Steps["work"].Slots[0]
	for _, tc := range []struct {
		outcome, reason, reroute string
		want                     string
	}{
		{outcome: "DONE"},
		{outcome: "CANNOT", reason: "no access"},
		{outcome: workflow.ReroutedOutcome, reroute: "hotfix"},
		{outcome: "BOGUS", want: "declared outcomes: DONE (finished), rerouted (another workflow)"},
		{outcome: "CANNOT", reason: " ", want: "requires --reason"},
		{outcome: "CANNOT", reason: "no access", reroute: "hotfix", want: "only allowed with outcome rerouted"},
		{outcome: workflow.ReroutedOutcome, want: "requires --workflow"},
		{outcome: "DONE", reroute: "hotfix", want: "only allowed with outcome rerouted"},
	} {
		err := pipeline.CheckReport(dev, tc.outcome, tc.reason, tc.reroute)
		if tc.want == "" {
			assert.NoError(t, err, "%+v", tc)
		} else {
			assert.ErrorContains(t, err, tc.want, "%+v", tc)
		}
	}
}
