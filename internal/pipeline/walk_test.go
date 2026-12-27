package pipeline_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	"github.com/hakastein/lgtm/internal/pipeline"
	"github.com/hakastein/lgtm/internal/workflow"
)

func walkInputs(t *testing.T, raw ...string) []pipeline.WalkInput {
	t.Helper()
	out := make([]pipeline.WalkInput, len(raw))
	for i, s := range raw {
		in, err := pipeline.ParseWalkInput(s)
		require.NoError(t, err, s)
		out[i] = in
	}
	return out
}

func TestWalkTracesAgentAndGateStepsAndRecordsCommandsWithoutRunningThem(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "should-not-exist")
	snap := buildWorkflow(t, `
const { Workflow, Step, Gate, Role, REROUTED } = require("lgtm");

const dev = new Role("dev", (b) => b.addInstruction("dev role"));
const rev = new Role("rev", (b) => {
  b.addInstruction("rev role");
  b.addCommand("touch", [`+"`"+filepath.ToSlash(marker)+"`"+`]);
});

exports.description = "walkable workflow";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("review", new Step(
    dev.slot((b) => b.addInstruction("implement")).addOutcome("CLEAN", "ok").addOutcome("FOUND", "bug"),
    rev.slot((b) => b.addInstruction("check")).addOutcome("CLEAN", "ok").addOutcome("FOUND", "bug")
  ));
  sm.addStep("gate", new Gate((b) => {
    b.addInstruction("approve?");
    b.addCommand("git", ["status"]);
  }).addOutcome("PASS", "ship").addOutcome(REROUTED, "switch"));
  sm.addExit("done");
  sm.addExit(REROUTED);
  sm.setStartStep("review");
  sm.addTransition("review", "gate", (r) => r.any("FOUND"));
  sm.addTransition("review", "done", (r) => r.all("CLEAN"));
  sm.addTransition("gate", "done", "PASS");
  sm.addTransition("gate", REROUTED, REROUTED);
  return sm;
};
`)

	res, err := pipeline.Walk(context.Background(), snap, walkInputs(t, "dev=CLEAN,rev=FOUND", "rerouted:hotfix"))
	require.NoError(t, err)
	assert.NoFileExists(t, marker, "walk records the commands of a step and never runs them")
	assert.Equal(t, "rerouted", res.Exit)
	assert.Equal(t, "hotfix", res.Reroute)
	require.Len(t, res.Steps, 2)

	assert.Equal(t, "review", res.Steps[0].Step)
	assert.Equal(t, workflow.KindAgent, res.Steps[0].Kind)
	require.Len(t, res.Steps[0].Briefs, 2)
	assert.Empty(t, res.Steps[0].Briefs[0].Commands)
	require.Len(t, res.Steps[0].Briefs[1].Commands, 1)
	assert.Equal(t, "touch", res.Steps[0].Briefs[1].Commands[0].Program)
	assert.Equal(t, []string{filepath.ToSlash(marker)}, res.Steps[0].Briefs[1].Commands[0].Args)
	assert.Equal(t, "gate", res.Steps[0].Next)

	assert.Equal(t, "gate", res.Steps[1].Step)
	assert.Equal(t, workflow.KindGate, res.Steps[1].Kind)
	require.Len(t, res.Steps[1].Briefs, 1)
	assert.Equal(t, []workflow.Command{{Program: "git", Args: []string{"status"}}}, res.Steps[1].Briefs[0].Commands)
	assert.Equal(t, "rerouted", res.Steps[1].Next)
}

func TestWalkCountsInGroupAndGroupExitLimitsSeparatelyAndTerminates(t *testing.T) {
	snap := buildWorkflow(t, `
const { Workflow, Step, Gate, Role, limit } = require("lgtm");
const r = new Role("worker");
exports.description = "in-group and group-exit limits to same target";
exports.workflow = () => {
  const g = new Workflow("g");
  g.addStep("work", new Step(r.slot().addOutcome("RETRY", "again").addOutcome("DONE", "done")));
  g.addExit("ok");
  g.addExit("reset");
  g.setStartStep("work");
  g.addTransition("work", "work", "RETRY", limit(1));
  g.addTransition("work", "reset", "RETRY");
  g.addTransition("work", "ok", "DONE");

  const sm = new Workflow("wf");
  sm.addStep("g", g);
  sm.addExit("done");
  sm.addExit("stopped");
  sm.setStartStep("g");
  sm.addTransition("g", "done", "ok");
  sm.addTransition("g", "g", "reset", limit(1));
  sm.addTransition("g", "stopped", "reset");
  return sm;
};
`)

	res, err := pipeline.Walk(context.Background(), snap, walkInputs(t, "RETRY", "RETRY", "RETRY"))
	require.NoError(t, err)
	assert.Equal(t, "stopped", res.Exit, "in-group limit(1) + group-exit limit(1) both exhaust and reach stopped")
	require.Len(t, res.Steps, 3)
	assert.Len(t, res.Steps[0].Edges, 1, "first RETRY takes in-group edge")
	assert.Len(t, res.Steps[1].Edges, 2, "second RETRY takes exit + parent group re-entry")
	assert.Len(t, res.Steps[2].Edges, 2, "third RETRY takes exit + parent fallback to stopped")
}

func TestWalkResolvesWorktreeAndCarriesHistoryAndAnswersAcrossSteps(t *testing.T) {
	snap := buildWorkflow(t, `
const { Workflow, Step, Gate, Role } = require("lgtm");
const dev = new Role("dev");
const rev = new Role("rev");
exports.description = "walk carries worktree, history, answers";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.setWorktree(".wt/{id}");
  sm.addStep("work", new Step(
    dev.slot((b, task) => {
      b.addInstruction("wt:" + task.worktree);
      b.addCommand("echo-wt", [task.worktree]);
    }).addOutcome("DONE", "work done")
  ));
  sm.addStep("review", new Step(
    rev.slot((b, task) => {
      b.addAttachment(task.answers("work"));
      b.addInstruction("history:" + task.history.length + " first:" + task.history[0].step + "=" + task.history[0].outcome);
    }).addOutcome("PASS", "ship")
  ));
  sm.addExit("done");
  sm.setStartStep("work");
  sm.addTransition("work", "review", "DONE");
  sm.addTransition("review", "done", "PASS");
  return sm;
};
`)

	res, err := pipeline.Walk(context.Background(), snap, walkInputs(t, "DONE", "PASS"))
	require.NoError(t, err)
	assert.Equal(t, "done", res.Exit)
	require.Len(t, res.Steps, 2)

	require.Len(t, res.Steps[0].Briefs, 1)
	require.Len(t, res.Steps[0].Briefs[0].Commands, 1)
	assert.Equal(t, filepath.Join(".wt", "WALK"), res.Steps[0].Briefs[0].Commands[0].Args[0],
		"walk must resolve worktree template against repo '.' with task ID WALK")
	assert.Contains(t, res.Steps[0].Briefs[0].Items, workflow.BriefItem{Kind: "text", Value: "wt:" + filepath.Join(".wt", "WALK")})

	require.Len(t, res.Steps[1].Briefs, 1)
	hasAttach := false
	hasHistory := false
	for _, it := range res.Steps[1].Briefs[0].Items {
		if it.Kind == "attachment" && it.Value != "" {
			hasAttach = true
		}
		if it.Kind == "text" && it.Value == "history:1 first:work=DONE" {
			hasHistory = true
		}
	}
	assert.True(t, hasAttach, "walk must carry prior step answers into task.answers")
	assert.True(t, hasHistory, "walk must carry history across steps")
}

func TestWalkRefusesUndeclaredAgentOutcome(t *testing.T) {
	snap := buildWorkflow(t, `
const { Workflow, Step, Gate, Role } = require("lgtm");
const rev = new Role("rev");
exports.description = "undeclared walk outcome";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("check", new Step(
    rev.slot("check").addOutcome("PASS", "ok").addOutcome("FAIL", "bad")
  ));
  sm.addExit("done");
  sm.addExit("failed");
  sm.setStartStep("check");
  sm.addTransition("check", "done", (r) => r.none("FAIL"));
  sm.addTransition("check", "failed", (r) => r.any("FAIL"));
  return sm;
};
`)

	_, err := pipeline.Walk(context.Background(), snap, walkInputs(t, "TYPO"))
	require.Error(t, err, "walk must refuse undeclared agent outcome TYPO even against r.none(FAIL)")
	assert.Contains(t, err.Error(), "TYPO")
}

func TestWalkIncludesDeclaredOutcomesOnStoppedAgentAndOwnerSteps(t *testing.T) {
	snap := buildWorkflow(t, `
const { Workflow, Step, Gate, Role } = require("lgtm");
const rev = new Role("rev");
exports.description = "declared outcomes in walk";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("review", new Step(
    rev.slot("check").addOutcome("CLEAN", "looks good").addOutcome("FOUND", "defect found")
  ));
  sm.addStep("gate", new Gate("decide")
    .addOutcome("APPROVE", "ship it")
    .addOutcome("REJECT", "rework")
  );
  sm.addExit("done");
  sm.setStartStep("review");
  sm.addTransition("review", "gate", (r) => r.all("CLEAN"));
  sm.addTransition("review", "done", (r) => r.any("FOUND"));
  sm.addTransition("gate", "done", "APPROVE");
  sm.addTransition("gate", "review", "REJECT");
  return sm;
};
`)

	atAgent, err := pipeline.Walk(context.Background(), snap, nil)
	require.NoError(t, err)
	require.Len(t, atAgent.Steps, 1)
	agentYAML, err := yaml.Marshal(atAgent.Steps[0])
	require.NoError(t, err)
	assert.Contains(t, string(agentYAML), "outcomes:")
	assert.Contains(t, string(agentYAML), "CLEAN")
	assert.Contains(t, string(agentYAML), "looks good")
	assert.Contains(t, string(agentYAML), "FOUND")
	assert.Contains(t, string(agentYAML), "defect found")

	atOwner, err := pipeline.Walk(context.Background(), snap, walkInputs(t, "CLEAN"))
	require.NoError(t, err)
	require.Len(t, atOwner.Steps, 2)
	ownerYAML, err := yaml.Marshal(atOwner.Steps[1])
	require.NoError(t, err)
	assert.Contains(t, string(ownerYAML), "outcomes:")
	assert.Contains(t, string(ownerYAML), "APPROVE")
	assert.Contains(t, string(ownerYAML), "ship it")
	assert.Contains(t, string(ownerYAML), "REJECT")
	assert.Contains(t, string(ownerYAML), "rework")
}

func TestWalkCurrentStepAnswersVisibleToTransitionGuard(t *testing.T) {
	snap := buildWorkflow(t, `
const { Workflow, Step, Gate, Role } = require("lgtm");
const dev = new Role("dev");
exports.description = "current-step answers visible to guard";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("work", new Step(dev.slot("do it").addOutcome("DONE", "done")));
  sm.addExit("with_answer");
  sm.addExit("fallback");
  sm.setStartStep("work");
  sm.addTransition("work", "with_answer", "DONE", (task) => task.answers("work").length > 0);
  sm.addTransition("work", "fallback", "DONE");
  return sm;
};
`)

	res, err := pipeline.Walk(context.Background(), snap, walkInputs(t, "DONE"))
	require.NoError(t, err)
	assert.Equal(t, "with_answer", res.Exit, "walk must expose current step's synthetic answers to its transition guard")
	require.Len(t, res.Steps, 1)
	assert.Equal(t, "with_answer", res.Steps[0].Next)
}

func TestWalkPrintsResumeFieldsOfTheBrief(t *testing.T) {
	snap := buildWorkflow(t, `
const { Workflow, Step, Role } = require("lgtm");
const dev = new Role("dev");
const rev = new Role("rev");
exports.description = "resume in walk";
exports.workflow = () => {
  const g = new Workflow("g");
  g.addStep("a", new Step(
    dev.slot((b) => b.resume(dev, { inWorkflow: true })).addOutcome("TO_B", "review")
  ));
  g.addStep("b", new Step(
    rev.slot((b) => b.resume("rev")).addOutcome("DONE", "ok")
  ));
  g.addExit("ok");
  g.setStartStep("a");
  g.addTransition("a", "b", "TO_B");
  g.addTransition("b", "ok", "DONE");

  const sm = new Workflow("wf");
  sm.addStep("g", g);
  sm.addExit("done");
  sm.setStartStep("g");
  sm.addTransition("g", "done", "ok");
  return sm;
};
`)

	res, err := pipeline.Walk(context.Background(), snap, walkInputs(t, "TO_B", "DONE"))
	require.NoError(t, err)
	assert.Equal(t, "done", res.Exit)
	require.Len(t, res.Steps, 2)
	require.Len(t, res.Steps[0].Briefs, 1)
	assert.Equal(t, "dev", res.Steps[0].Briefs[0].ResumeRole)
	assert.True(t, res.Steps[0].Briefs[0].ResumeInWorkflow)
	require.Len(t, res.Steps[1].Briefs, 1)
	assert.Equal(t, "rev", res.Steps[1].Briefs[0].ResumeRole)
	assert.False(t, res.Steps[1].Briefs[0].ResumeInWorkflow)
}

func TestWalkSupportsRepeatedOutcomesForMultiModelConsensusPredicate(t *testing.T) {
	snap := buildWorkflow(t, `
const { Workflow, Step, Gate, Role } = require("lgtm");
const rev = new Role("reviewer");
exports.description = "walk multi-model consensus";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("review", new Step(rev.slot("review").addOutcome("PASS", "ok").addOutcome("FAIL", "bad")));
  sm.addExit("approved");
  sm.addExit("rejected");
  sm.setStartStep("review");
  sm.addTransition("review", "approved", (r) => r.count("PASS") >= 2);
  sm.addTransition("review", "rejected", (r) => r.any("FAIL") || r.count("PASS") < 2);
  return sm;
};
`)

	pos, err := pipeline.Walk(context.Background(), snap, walkInputs(t, "PASS,PASS"))
	require.NoError(t, err)
	assert.Equal(t, "approved", pos.Exit, "positional PASS,PASS on a 1-slot step must satisfy count(PASS) >= 2")

	bySlot, err := pipeline.Walk(context.Background(), snap, walkInputs(t, "reviewer=PASS,reviewer=PASS"))
	require.NoError(t, err)
	assert.Equal(t, "approved", bySlot.Exit, "repeated slot=PASS,slot=PASS must satisfy count(PASS) >= 2")

	single, err := pipeline.Walk(context.Background(), snap, walkInputs(t, "PASS"))
	require.NoError(t, err)
	assert.Equal(t, "rejected", single.Exit)
}

func TestWalkRefusesConflictingRerouteTargets(t *testing.T) {
	snap := buildWorkflow(t, `
const { Workflow, Step, Gate, Role, REROUTED } = require("lgtm");
const dev = new Role("dev");
exports.description = "conflicting reroute targets";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("work", new Step(
    dev.slot("work").addOutcome("DONE", "done").addOutcome(REROUTED, "switch")
  ));
  sm.addExit("done");
  sm.addExit(REROUTED);
  sm.setStartStep("work");
  sm.addTransition("work", "done", "DONE");
  sm.addTransition("work", REROUTED, REROUTED);
  return sm;
};
`)

	_, err := pipeline.Walk(context.Background(), snap, walkInputs(t, "dev=rerouted:alpha,dev=rerouted:beta"))
	require.Error(t, err, "conflicting reroute targets must be refused")
	assert.Contains(t, err.Error(), "alpha")
	assert.Contains(t, err.Error(), "beta")

	res, err := pipeline.Walk(context.Background(), snap, walkInputs(t, "dev=rerouted:alpha,dev=rerouted:alpha"))
	require.NoError(t, err)
	assert.Equal(t, "rerouted", res.Exit)
	assert.Equal(t, "alpha", res.Reroute)
}

func TestWalkNumbersHistoryReportSeqFromOnePerSlot(t *testing.T) {
	snap := buildWorkflow(t, `
const { Workflow, Step, Gate, Role } = require("lgtm");
const rev = new Role("rev");
const test = new Role("test");
const dev = new Role("dev");
exports.description = "per-slot history report seq";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("review", new Step(
    rev.slot("review").addOutcome("PASS", "ok"),
    test.slot("test").addOutcome("PASS", "ok")
  ));
  sm.addStep("next", new Step(
    dev.slot((b, task) => {
      const reps = task.history[0].reports;
      b.addInstruction(reps.map((r) => r.slot + ":" + r.seq).join(","));
    }).addOutcome("DONE", "done")
  ));
  sm.addExit("seq_ok");
  sm.addExit("seq_wrong");
  sm.setStartStep("review");
  sm.addTransition("review", "next", "PASS");
  sm.addTransition("next", "seq_ok", "DONE", (task) => {
    const testRep = task.history[0].reports.find((r) => r.slot === "test");
    return Boolean(testRep && testRep.seq === 1);
  });
  sm.addTransition("next", "seq_wrong", "DONE");
  return sm;
};
`)

	res, err := pipeline.Walk(context.Background(), snap, walkInputs(t, "rev=PASS,rev=PASS,test=PASS", "DONE"))
	require.NoError(t, err)
	assert.Equal(t, "seq_ok", res.Exit, "each slot's HistoryReport.Seq must start at 1 independently")
	require.Len(t, res.Steps, 2)
	require.Len(t, res.Steps[1].Briefs, 1)
	require.NotEmpty(t, res.Steps[1].Briefs[0].Items)
	assert.Equal(t, "rev:1,rev:2,test:1", res.Steps[1].Briefs[0].Items[0].Value)
}

func TestWalkRefusesReroutedExitWithoutTargetWorkflow(t *testing.T) {
	snap := buildWorkflow(t, `
const { Workflow, Step, Gate, Role, REROUTED } = require("lgtm");
const rev = new Role("rev");
exports.description = "walk empty reroute target";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("check", new Step(
    rev.slot("check").addOutcome("PASS", "ok").addOutcome(REROUTED, "switch")
  ));
  sm.addExit("done");
  sm.addExit(REROUTED);
  sm.setStartStep("check");
  sm.addTransition("check", REROUTED, (r) => r.count("PASS") >= 2);
  sm.addTransition("check", "done", "PASS");
  sm.addTransition("check", REROUTED, REROUTED);
  return sm;
};
`)

	_, err := pipeline.Walk(context.Background(), snap, walkInputs(t, "PASS,PASS"))
	require.Error(t, err, "reaching top-level rerouted exit without a reroute target must be refused")
	assert.Contains(t, err.Error(), "rerouted")
}

func TestWalkAllowsNonExitStepNamedRerouted(t *testing.T) {
	snap := buildWorkflow(t, `
const { Workflow, Step, Gate } = require("lgtm");
exports.description = "non-exit step named rerouted";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("start", new Gate("begin").addOutcome("GO", "continue"));
  sm.addStep("rerouted", new Gate("second owner step").addOutcome("END", "finish"));
  sm.addExit("done");
  sm.setStartStep("start");
  sm.addTransition("start", "rerouted", "GO");
  sm.addTransition("rerouted", "done", "END");
  return sm;
};
`)

	res, err := pipeline.Walk(context.Background(), snap, walkInputs(t, "GO", "END"))
	require.NoError(t, err)
	assert.Equal(t, "done", res.Exit)
	assert.Empty(t, res.Reroute)
	require.Len(t, res.Steps, 2)
	assert.Equal(t, "start", res.Steps[0].Step)
	assert.Equal(t, "rerouted", res.Steps[0].Next)
	assert.Equal(t, "rerouted", res.Steps[1].Step)
	assert.Equal(t, "done", res.Steps[1].Next)
	require.Len(t, res.Steps[1].Briefs, 1)
	assert.Contains(t, res.Steps[1].Briefs[0].Items, workflow.BriefItem{Kind: "text", Value: "second owner step"})
}

func TestWalkRefusesWhatARunRefuses(t *testing.T) {
	for want, inputs := range map[string][]string{
		`outcome "DONE" takes no target workflow`: {"DONE:hotfix"},
		"rerouted requires a target workflow":     {"rerouted"},
		"reported CANNOT: a walk has no agent":    {"CANNOT"},
		`outcome "PASS" takes no target workflow`: {"DONE", "CLEAN", "PASS:hotfix"},
		"a gate takes one outcome":                {"DONE", "CLEAN", "PASS,BACK"},
	} {
		_, err := pipeline.Walk(context.Background(), workflowOf(t, "feature.js"), walkInputs(t, inputs...))
		assert.ErrorContains(t, err, want, inputs)
	}
}
