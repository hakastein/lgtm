package workflow_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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

	// With a supplied outcome, Walk catches the dry-run error, keeps logged sh calls, and follows the outcome.
	res, err := workflow.Walk(context.Background(), snap, walkInputs(t, "OK"))
	require.NoError(t, err)
	assert.Equal(t, "done", res.Exit)
	require.Len(t, res.Steps, 1)
	assert.NotEmpty(t, res.Steps[0].Commands)
	assert.Equal(t, "git", res.Steps[0].Commands[0].Program)
	assert.NotEmpty(t, res.Steps[0].DryRunError)

	// Without a supplied outcome, Walk returns the error alongside the logged sh calls.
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
