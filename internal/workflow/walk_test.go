package workflow_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	"github.com/hakastein/lgtm/internal/workflow"
)

func walkInputs(t *testing.T, raw ...string) []workflow.WalkInput {
	t.Helper()
	out := make([]workflow.WalkInput, len(raw))
	for i, s := range raw {
		in, err := workflow.ParseWalkInput(s)
		require.NoError(t, err, s)
		out[i] = in
	}
	return out
}

func TestWalkTracesAgentOwnerAndDryRunCodeStepsWithoutRunningCommands(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "should-not-exist")
	snap := mustBuild(t, `
const { StateMachine, State, Role, REROUTED } = require("lgtm");

const dev = new Role("dev", (b) => b.say("dev role"));
const rev = new Role("rev", (b) => b.say("rev role"));

exports.description = "walkable workflow";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("prep", State.code(async (task, sh) => {
    await sh("touch", [`+"`"+filepath.ToSlash(marker)+"`"+`]);
    return "OK";
  }).addOutcome("OK", "prepared"));
  sm.addState("review", new State(
    dev.task((b) => b.say("implement")).addOutcome("CLEAN", "ok").addOutcome("FOUND", "bug"),
    rev.task((b) => b.say("check")).addOutcome("CLEAN", "ok").addOutcome("FOUND", "bug")
  ));
  sm.addState("gate", State.owner("approve?").addOutcome("PASS", "ship").addOutcome(REROUTED, "switch"));
  sm.addExit("done");
  sm.addExit(REROUTED);
  sm.setStartState("prep");
  sm.addTransition("prep", "review", "OK");
  sm.addTransition("review", "gate", (r) => r.any("FOUND"));
  sm.addTransition("review", "done", (r) => r.all("CLEAN"));
  sm.addTransition("gate", "done", "PASS");
  sm.addTransition("gate", REROUTED, REROUTED);
  return sm;
};
`)

	res, err := workflow.Walk(context.Background(), snap, walkInputs(t, "dev=CLEAN,rev=FOUND", "rerouted:hotfix"))
	require.NoError(t, err)
	assert.NoFileExists(t, marker, "walk must dry-run code steps without executing commands")
	assert.Equal(t, "rerouted", res.Exit)
	assert.Equal(t, "hotfix", res.Reroute)
	require.Len(t, res.Steps, 3)

	assert.Equal(t, "prep", res.Steps[0].Step)
	require.Len(t, res.Steps[0].Commands, 1)
	assert.Equal(t, "touch", res.Steps[0].Commands[0].Program)
	assert.Equal(t, "review", res.Steps[0].Next)

	assert.Equal(t, "review", res.Steps[1].Step)
	assert.Len(t, res.Steps[1].Briefs, 2)
	assert.Equal(t, "gate", res.Steps[1].Next)

	assert.Equal(t, "gate", res.Steps[2].Step)
	assert.Equal(t, "rerouted", res.Steps[2].Next)
}

func TestWalkCatchesDryRunCodeStepThrowWhenOutcomeSuppliedAndReturnsErrorOtherwise(t *testing.T) {
	snap := mustBuild(t, `
const { StateMachine, State, git } = require("lgtm");

exports.description = "code step throwing on dry-run empty stdout";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("check_wt", State.code(async (task, sh) => {
    await git.checkWorktree(sh, task.worktree, task.repo, "main");
    return "OK";
  }).addOutcome("OK", "ok").addOutcome("FAIL", "bad"));
  sm.addExit("done");
  sm.addExit("failed");
  sm.setStartState("check_wt");
  sm.addTransition("check_wt", "done", "OK");
  sm.addTransition("check_wt", "failed", "FAIL");
  return sm;
};
`)

	res, err := workflow.Walk(context.Background(), snap, walkInputs(t, "check_wt=OK"))
	require.NoError(t, err)
	assert.Equal(t, "done", res.Exit)
	require.Len(t, res.Steps, 1)
	assert.NotEmpty(t, res.Steps[0].Commands)
	assert.Equal(t, "git", res.Steps[0].Commands[0].Program)
	assert.NotEmpty(t, res.Steps[0].DryRunError)

	resBare, err := workflow.Walk(context.Background(), snap, walkInputs(t, "OK"))
	require.Error(t, err)
	require.NotNil(t, resBare)
	require.Len(t, resBare.Steps, 1)
	assert.NotEmpty(t, resBare.Steps[0].Commands)

	resErr, err := workflow.Walk(context.Background(), snap, nil)
	require.Error(t, err)
	require.NotNil(t, resErr)
	require.Len(t, resErr.Steps, 1)
	assert.NotEmpty(t, resErr.Steps[0].Commands)
}

func TestWalkCountsInGroupAndGroupExitLimitsSeparatelyAndTerminates(t *testing.T) {
	snap := mustBuild(t, `
const { StateMachine, State, Role, limit } = require("lgtm");
const r = new Role("worker");
exports.description = "in-group and group-exit limits to same target";
exports.workflow = () => {
  const g = new StateMachine("g");
  g.addState("work", new State(r.task().addOutcome("RETRY", "again").addOutcome("DONE", "done")));
  g.addExit("ok");
  g.addExit("reset");
  g.setStartState("work");
  g.addTransition("work", "work", "RETRY", limit(1));
  g.addTransition("work", "reset", "RETRY");
  g.addTransition("work", "ok", "DONE");

  const sm = new StateMachine("wf");
  sm.addState("g", g);
  sm.addExit("done");
  sm.addExit("stopped");
  sm.setStartState("g");
  sm.addTransition("g", "done", "ok");
  sm.addTransition("g", "g", "reset", limit(1));
  sm.addTransition("g", "stopped", "reset");
  return sm;
};
`)

	res, err := workflow.Walk(context.Background(), snap, walkInputs(t, "RETRY", "RETRY", "RETRY"))
	require.NoError(t, err)
	assert.Equal(t, "stopped", res.Exit, "in-group limit(1) + group-exit limit(1) both exhaust and reach stopped")
	require.Len(t, res.Steps, 3)
	assert.Len(t, res.Steps[0].Edges, 1, "first RETRY takes in-group edge")
	assert.Len(t, res.Steps[1].Edges, 2, "second RETRY takes exit + parent group re-entry")
	assert.Len(t, res.Steps[2].Edges, 2, "third RETRY takes exit + parent fallback to stopped")
}

func TestWalkResolvesWorktreeCarriesHistoryAnswersAndDataAcrossSteps(t *testing.T) {
	snap := mustBuild(t, `
const { StateMachine, State, Role } = require("lgtm");
const dev = new Role("dev");
const rev = new Role("rev");
exports.description = "walk carries worktree, data, history, answers";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.setWorktree(".wt/{id}");
  sm.addState("prep", State.code(async (task, sh) => {
    await sh("echo-wt", [task.worktree]);
    task.set("flag", "yes");
    return "OK";
  }).addOutcome("OK", "ready"));
  sm.addState("work", new State(
    dev.task((b, task) => {
      const prev = task.history.length > 0 ? task.history[0].step + "=" + task.history[0].outcome : "none";
      b.say("prev:" + prev + " flag:" + task.get("flag") + " wt:" + task.worktree);
    }).addOutcome("DONE", "work done")
  ));
  sm.addState("fallback", new State(dev.task("fallback").addOutcome("DONE", "done")));
  sm.addState("review", new State(
    rev.task((b, task) => {
      b.attach(task.answers("work"));
      b.say("history:" + task.history.length);
    }).addOutcome("PASS", "ship")
  ));
  sm.addExit("done");
  sm.setStartState("prep");
  sm.addTransition("prep", "work", "OK", (task) => task.get("flag") === "yes");
  sm.addTransition("prep", "fallback", "OK");
  sm.addTransition("work", "review", "DONE");
  sm.addTransition("fallback", "done", "DONE");
  sm.addTransition("review", "done", "PASS");
  return sm;
};
`)

	res, err := workflow.Walk(context.Background(), snap, walkInputs(t, "DONE", "PASS"))
	require.NoError(t, err)
	assert.Equal(t, "done", res.Exit)
	require.Len(t, res.Steps, 3)

	require.Len(t, res.Steps[0].Commands, 1)
	assert.Equal(t, filepath.Join(".wt", "WALK"), res.Steps[0].Commands[0].Args[0],
		"walk must resolve worktree template against repo '.' with task ID WALK")
	assert.Equal(t, "work", res.Steps[0].Next, "task.set inside State.code must be visible to its own transition guard")

	require.Len(t, res.Steps[1].Briefs, 1)
	require.NotEmpty(t, res.Steps[1].Briefs[0].Items)
	assert.Contains(t, res.Steps[1].Briefs[0].Items[0].Value, "prev:prep=OK")
	assert.Contains(t, res.Steps[1].Briefs[0].Items[0].Value, "flag:yes")

	require.Len(t, res.Steps[2].Briefs, 1)
	hasAttach := false
	hasHistory := false
	for _, it := range res.Steps[2].Briefs[0].Items {
		if it.Kind == "attach" && it.Value != "" {
			hasAttach = true
		}
		if it.Kind == "say" && it.Value == "history:2" {
			hasHistory = true
		}
	}
	assert.True(t, hasAttach, "walk must carry prior step answers into task.answers")
	assert.True(t, hasHistory, "walk must carry history across steps")
}

func TestWalkRefusesUndeclaredAgentOutcome(t *testing.T) {
	snap := mustBuild(t, `
const { StateMachine, State, Role } = require("lgtm");
const rev = new Role("rev");
exports.description = "undeclared walk outcome";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("check", new State(
    rev.task("check").addOutcome("PASS", "ok").addOutcome("FAIL", "bad")
  ));
  sm.addExit("done");
  sm.addExit("failed");
  sm.setStartState("check");
  sm.addTransition("check", "done", (r) => r.none("FAIL"));
  sm.addTransition("check", "failed", (r) => r.any("FAIL"));
  return sm;
};
`)

	_, err := workflow.Walk(context.Background(), snap, walkInputs(t, "TYPO"))
	require.Error(t, err, "walk must refuse undeclared agent outcome TYPO even against r.none(FAIL)")
	assert.Contains(t, err.Error(), "TYPO")
}

func TestWalkIncludesDeclaredOutcomesOnStoppedAgentAndOwnerSteps(t *testing.T) {
	snap := mustBuild(t, `
const { StateMachine, State, Role } = require("lgtm");
const rev = new Role("rev");
exports.description = "declared outcomes in walk";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("review", new State(
    rev.task("check").addOutcome("CLEAN", "looks good").addOutcome("FOUND", "defect found")
  ));
  sm.addState("gate", State.owner("decide")
    .addOutcome("APPROVE", "ship it")
    .addOutcome("REJECT", "rework")
  );
  sm.addExit("done");
  sm.setStartState("review");
  sm.addTransition("review", "gate", (r) => r.all("CLEAN"));
  sm.addTransition("review", "done", (r) => r.any("FOUND"));
  sm.addTransition("gate", "done", "APPROVE");
  sm.addTransition("gate", "review", "REJECT");
  return sm;
};
`)

	atAgent, err := workflow.Walk(context.Background(), snap, nil)
	require.NoError(t, err)
	require.Len(t, atAgent.Steps, 1)
	agentYAML, err := yaml.Marshal(atAgent.Steps[0])
	require.NoError(t, err)
	assert.Contains(t, string(agentYAML), "outcomes:")
	assert.Contains(t, string(agentYAML), "CLEAN")
	assert.Contains(t, string(agentYAML), "looks good")
	assert.Contains(t, string(agentYAML), "FOUND")
	assert.Contains(t, string(agentYAML), "defect found")

	atOwner, err := workflow.Walk(context.Background(), snap, walkInputs(t, "CLEAN"))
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
	snap := mustBuild(t, `
const { StateMachine, State, Role } = require("lgtm");
const dev = new Role("dev");
exports.description = "current-step answers visible to guard";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("work", new State(dev.task("do it").addOutcome("DONE", "done")));
  sm.addExit("with_answer");
  sm.addExit("fallback");
  sm.setStartState("work");
  sm.addTransition("work", "with_answer", "DONE", (task) => task.answers("work").length > 0);
  sm.addTransition("work", "fallback", "DONE");
  return sm;
};
`)

	res, err := workflow.Walk(context.Background(), snap, walkInputs(t, "DONE"))
	require.NoError(t, err)
	assert.Equal(t, "with_answer", res.Exit, "walk must expose current step's synthetic answers to its transition guard")
	require.Len(t, res.Steps, 1)
	assert.Equal(t, "with_answer", res.Steps[0].Next)
}

func TestWalkLastBriefInGroupReturnsEmptyAfterUnkeptStepExitsGroup(t *testing.T) {
	snap := mustBuild(t, `
const { StateMachine, State, Role, limit } = require("lgtm");
const dev = new Role("dev");
const rev = new Role("rev");
exports.description = "lastBrief inGroup across unkept group exit";
exports.workflow = () => {
  const g = new StateMachine("g");
  g.addState("a", new State(
    dev.task((b, task) => {
      const prev = task.lastBrief(dev, { inGroup: true });
      b.continue(prev);
      b.say("prev=" + String(prev));
    }).addOutcome("TO_B", "review").addOutcome("DONE", "ok")
  ));
  g.addState("b", new State(
    rev.task("unkept check").addOutcome("RESET", "exit group").addOutcome("DONE", "ok")
  ));
  g.addExit("ok");
  g.addExit("reset");
  g.setStartState("a");
  g.addTransition("a", "b", "TO_B");
  g.addTransition("a", "ok", "DONE");
  g.addTransition("b", "reset", "RESET");
  g.addTransition("b", "ok", "DONE");

  const sm = new StateMachine("wf");
  sm.addState("g", g);
  sm.addExit("done");
  sm.setStartState("g");
  sm.addTransition("g", "g", "reset", limit(1));
  sm.addTransition("g", "done", "reset");
  sm.addTransition("g", "done", "ok");
  return sm;
};
`)

	res, err := workflow.Walk(context.Background(), snap, walkInputs(t, "TO_B", "RESET", "DONE"))
	require.NoError(t, err)
	assert.Equal(t, "done", res.Exit)
	require.Len(t, res.Steps, 3)
	require.Len(t, res.Steps[2].Briefs, 1)
	require.NotEmpty(t, res.Steps[2].Briefs[0].Items)
	assert.Equal(t, "prev=", res.Steps[2].Briefs[0].Items[0].Value,
		"re-entering group after an unkept step exited it must reset lastBrief(..., { inGroup: true }) to empty")
}

func TestWalkSupportsRepeatedOutcomesForMultiModelConsensusPredicate(t *testing.T) {
	snap := mustBuild(t, `
const { StateMachine, State, Role } = require("lgtm");
const rev = new Role("reviewer");
exports.description = "walk multi-model consensus";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("review", new State(rev.task("review").addOutcome("PASS", "ok").addOutcome("FAIL", "bad")));
  sm.addExit("approved");
  sm.addExit("rejected");
  sm.setStartState("review");
  sm.addTransition("review", "approved", (r) => r.count("PASS") >= 2);
  sm.addTransition("review", "rejected", (r) => r.any("FAIL") || r.count("PASS") < 2);
  return sm;
};
`)

	pos, err := workflow.Walk(context.Background(), snap, walkInputs(t, "PASS,PASS"))
	require.NoError(t, err)
	assert.Equal(t, "approved", pos.Exit, "positional PASS,PASS on a 1-assignment step must satisfy count(PASS) >= 2")

	bySlot, err := workflow.Walk(context.Background(), snap, walkInputs(t, "reviewer=PASS,reviewer=PASS"))
	require.NoError(t, err)
	assert.Equal(t, "approved", bySlot.Exit, "repeated slot=PASS,slot=PASS must satisfy count(PASS) >= 2")

	single, err := workflow.Walk(context.Background(), snap, walkInputs(t, "PASS"))
	require.NoError(t, err)
	assert.Equal(t, "rejected", single.Exit)
}

func TestWalkRefusesConflictingRerouteTargets(t *testing.T) {
	snap := mustBuild(t, `
const { StateMachine, State, Role, REROUTED } = require("lgtm");
const dev = new Role("dev");
exports.description = "conflicting reroute targets";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("work", new State(
    dev.task("work").addOutcome("DONE", "done").addOutcome(REROUTED, "switch")
  ));
  sm.addExit("done");
  sm.addExit(REROUTED);
  sm.setStartState("work");
  sm.addTransition("work", "done", "DONE");
  sm.addTransition("work", REROUTED, REROUTED);
  return sm;
};
`)

	_, err := workflow.Walk(context.Background(), snap, walkInputs(t, "dev=rerouted:alpha,dev=rerouted:beta"))
	require.Error(t, err, "conflicting reroute targets must be refused")
	assert.Contains(t, err.Error(), "alpha")
	assert.Contains(t, err.Error(), "beta")

	res, err := workflow.Walk(context.Background(), snap, walkInputs(t, "dev=rerouted:alpha,dev=rerouted:alpha"))
	require.NoError(t, err)
	assert.Equal(t, "rerouted", res.Exit)
	assert.Equal(t, "alpha", res.Reroute)
}

func TestWalkNumbersHistoryReportSeqFromOnePerSlot(t *testing.T) {
	snap := mustBuild(t, `
const { StateMachine, State, Role } = require("lgtm");
const rev = new Role("rev");
const test = new Role("test");
const dev = new Role("dev");
exports.description = "per-slot history report seq";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("review", new State(
    rev.task("review").addOutcome("PASS", "ok"),
    test.task("test").addOutcome("PASS", "ok")
  ));
  sm.addState("next", new State(
    dev.task((b, task) => {
      const reps = task.history[0].reports;
      b.say(reps.map((r) => r.slot + ":" + r.seq).join(","));
    }).addOutcome("DONE", "done")
  ));
  sm.addExit("seq_ok");
  sm.addExit("seq_wrong");
  sm.setStartState("review");
  sm.addTransition("review", "next", "PASS");
  sm.addTransition("next", "seq_ok", "DONE", (task) => {
    const testRep = task.history[0].reports.find((r) => r.slot === "test");
    return Boolean(testRep && testRep.seq === 1);
  });
  sm.addTransition("next", "seq_wrong", "DONE");
  return sm;
};
`)

	res, err := workflow.Walk(context.Background(), snap, walkInputs(t, "rev=PASS,rev=PASS,test=PASS", "DONE"))
	require.NoError(t, err)
	assert.Equal(t, "seq_ok", res.Exit, "each slot's HistoryReport.Seq must start at 1 independently")
	require.Len(t, res.Steps, 2)
	require.Len(t, res.Steps[1].Briefs, 1)
	require.NotEmpty(t, res.Steps[1].Briefs[0].Items)
	assert.Equal(t, "rev:1,rev:2,test:1", res.Steps[1].Briefs[0].Items[0].Value)
}

func TestWalkRefusesReroutedExitWithoutTargetWorkflow(t *testing.T) {
	snap := mustBuild(t, `
const { StateMachine, State, Role, REROUTED } = require("lgtm");
const rev = new Role("rev");
exports.description = "walk empty reroute target";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("check", new State(
    rev.task("check").addOutcome("PASS", "ok").addOutcome(REROUTED, "switch")
  ));
  sm.addExit("done");
  sm.addExit(REROUTED);
  sm.setStartState("check");
  sm.addTransition("check", REROUTED, (r) => r.count("PASS") >= 2);
  sm.addTransition("check", "done", "PASS");
  sm.addTransition("check", REROUTED, REROUTED);
  return sm;
};
`)

	_, err := workflow.Walk(context.Background(), snap, walkInputs(t, "PASS,PASS"))
	require.Error(t, err, "reaching top-level rerouted exit without a reroute target must be refused")
	assert.Contains(t, err.Error(), "rerouted")
}

func TestWalkAllowsNonExitStepNamedRerouted(t *testing.T) {
	snap := mustBuild(t, `
const { StateMachine, State } = require("lgtm");
exports.description = "non-exit step named rerouted";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("start", State.owner("begin").addOutcome("GO", "continue"));
  sm.addState("rerouted", State.owner("second owner step").addOutcome("END", "finish"));
  sm.addExit("done");
  sm.setStartState("start");
  sm.addTransition("start", "rerouted", "GO");
  sm.addTransition("rerouted", "done", "END");
  return sm;
};
`)

	res, err := workflow.Walk(context.Background(), snap, walkInputs(t, "GO", "END"))
	require.NoError(t, err)
	assert.Equal(t, "done", res.Exit)
	assert.Empty(t, res.Reroute)
	require.Len(t, res.Steps, 2)
	assert.Equal(t, "start", res.Steps[0].Step)
	assert.Equal(t, "rerouted", res.Steps[0].Next)
	assert.Equal(t, "rerouted", res.Steps[1].Step)
	assert.Equal(t, "done", res.Steps[1].Next)
	require.Len(t, res.Steps[1].Briefs, 1)
	assert.Contains(t, res.Steps[1].Briefs[0].Items, workflow.BriefItem{Kind: "say", Value: "second owner step"})
}
