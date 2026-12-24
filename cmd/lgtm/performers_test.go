package main_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/hakastein/smith/agent"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	"github.com/hakastein/lgtm/internal/store"
)

const performersWorkflow = `
const { Workflow, Step, Role } = require("lgtm");
const writer = new Role("writer", (b) => b.addInstruction("write prose"));
const architect = new Role("architect");
const reviewer = new Role("reviewer");
exports.description = "Performers come from settings";
exports.workflow = () => {
  const wf = new Workflow("performers");
  wf.addStep("work", new Step(
    architect.slot("design it").addHelper(writer, "polish").addOutcome("DONE", "done"),
    reviewer.slot("review it").addOutcome("DONE", "done")
  ));
  wf.addExit("done");
  wf.setStartStep("work");
  wf.addTransition("work", "done", (r) => r.all("DONE"));
  return wf;
};
`

func createAs(t *testing.T, w env, harness string) map[string]parsedLaunch {
	t.Helper()
	writeWorkflow(t, w.repo, "performers", performersWorkflow)
	startRun(t, w)
	out, err := w.runAs(harness, w.repo, "task", "create", "T-1", "--workflow", "performers", "--reason", "performers")
	require.NoError(t, err, out)
	return launchesBySlot(t, out)
}

func launchesBySlot(t *testing.T, out string) map[string]parsedLaunch {
	t.Helper()
	var view parsedTaskView
	require.NoError(t, yaml.Unmarshal([]byte(out), &view), out)
	by := map[string]parsedLaunch{}
	for _, l := range view.Launches {
		by[l.Slot] = l
	}
	require.Len(t, by, 2, out)
	return by
}

func saveCodexUsage(t *testing.T, w env, usedPercent float64) {
	t.Helper()
	db, err := store.Open(filepath.Join(w.data, "lgtm", "lgtm.db"))
	require.NoError(t, err)
	require.NoError(t, db.SaveSubscription("codex", time.Now(), &agent.Limits{
		Windows: map[string]agent.Window{"seven_day": {UsedPercent: usedPercent}},
	}, nil))
	require.NoError(t, db.Close())
}

func TestHarnessOfAnAgentRoleComesFromHarnessesAndItsLimitHoldsOnlyThatRole(t *testing.T) {
	w := workspace(t, "", "harnesses:\n  reviewer: codex\nlimits:\n  codex: {seven_day: 80}\n")
	launches := createAs(t, w, "claude")
	saveCodexUsage(t, w, 85)

	out, err := w.runAs("claude", w.repo, "task", "show", "T-1")
	require.NoError(t, err, out)
	by := launchesBySlot(t, out)

	assert.Equal(t, "codex", by["reviewer"].Harness, "a role with a harnesses entry runs in that harness")
	assert.Contains(t, by["reviewer"].Held, "codex", "and its launches are held by the limit of that harness")
	assert.Equal(t, "claude", by["architect"].Harness, "a role with no entry runs in the harness of the orchestrator")
	assert.Empty(t, by["architect"].Held, "and no limit of codex holds it")
	require.Len(t, by["architect"].Helpers, 1)
	assert.Equal(t, "claude", by["architect"].Helpers[0].Harness)
	assert.Empty(t, by["architect"].Helpers[0].Held)
	assert.Equal(t, "codex", launches["reviewer"].Harness, "task create prints the harness too")
}

func TestLimitOfTheOrchestratorHarnessHoldsOnlyTheRolesThatRunInIt(t *testing.T) {
	w := workspace(t, "", "harnesses:\n  reviewer: claude\n  writer: claude\nlimits:\n  codex: {seven_day: 80}\n")
	createAs(t, w, "codex")
	saveCodexUsage(t, w, 85)

	out, err := w.runAs("codex", w.repo, "task", "show", "T-1")
	require.NoError(t, err, out)
	by := launchesBySlot(t, out)

	assert.Equal(t, "claude", by["reviewer"].Harness)
	assert.Empty(t, by["reviewer"].Held, "the limit of the orchestrator's harness does not hold a role that runs in another one")
	assert.Equal(t, "codex", by["architect"].Harness)
	assert.Contains(t, by["architect"].Held, "codex", "a role that runs in the orchestrator's harness is held by its limit")
	require.Len(t, by["architect"].Helpers, 1)
	assert.Equal(t, "claude", by["architect"].Helpers[0].Harness)
	assert.Empty(t, by["architect"].Helpers[0].Held, "nor does it hold a helper that runs in another one")
}

func TestHarnessOfAHelperRoleComesFromHarnesses(t *testing.T) {
	w := workspace(t, "", "harnesses:\n  writer: codex\nlimits:\n  codex: {seven_day: 80}\n")
	createAs(t, w, "claude")
	saveCodexUsage(t, w, 85)

	out, err := w.runAs("claude", w.repo, "task", "show", "T-1")
	require.NoError(t, err, out)
	by := launchesBySlot(t, out)

	require.Len(t, by["architect"].Helpers, 1)
	assert.Equal(t, "codex", by["architect"].Helpers[0].Harness)
	assert.Contains(t, by["architect"].Helpers[0].Held, "codex")
	assert.Equal(t, "claude", by["architect"].Harness)
	assert.Empty(t, by["architect"].Held)
}

func TestHarnessesDefaultAppliesToEveryRoleWithoutAnEntryOfItsOwn(t *testing.T) {
	w := workspace(t, "", "harnesses:\n  default: codex\n  reviewer: claude\n")
	by := createAs(t, w, "claude")

	assert.Equal(t, "codex", by["architect"].Harness)
	assert.Equal(t, "claude", by["reviewer"].Harness, "a role entry wins over default")
	require.Len(t, by["architect"].Helpers, 1)
	assert.Equal(t, "codex", by["architect"].Helpers[0].Harness)
}

func TestLaunchWithNoHarnessesEntryRunsInTheHarnessOfTheOrchestrator(t *testing.T) {
	for _, harness := range []string{"claude", "codex"} {
		t.Run(harness, func(t *testing.T) {
			w := workspace(t, "", "")
			by := createAs(t, w, harness)
			for slot, l := range by {
				assert.Equal(t, harness, l.Harness, slot)
			}
		})
	}
}

func TestEffortOfAModelIsPrintedWithItsLaunchAndHelper(t *testing.T) {
	w := workspace(t, "", "models:\n  architect: [{model: opus, effort: high}]\n  writer: [{model: neon, effort: low}]\n  reviewer: [opus]\n")
	by := createAs(t, w, "claude")

	assert.Equal(t, "opus", by["architect"].Model)
	assert.Equal(t, "high", by["architect"].Effort)
	require.Len(t, by["architect"].Helpers, 1)
	assert.Equal(t, "neon", by["architect"].Helpers[0].Model)
	assert.Equal(t, "low", by["architect"].Helpers[0].Effort)
	assert.Equal(t, "opus", by["reviewer"].Model)
	assert.Empty(t, by["reviewer"].Effort)
}

func TestOneModelAtTwoEffortsRunsAsTwoLaunches(t *testing.T) {
	w := workspace(t, "", "models:\n  reviewer: [{model: opus, effort: high}, {model: opus, effort: low}, neon]\n")
	writeWorkflow(t, w.repo, "performers", performersWorkflow)
	startRun(t, w)
	out, err := w.run(w.repo, "task", "create", "T-1", "--workflow", "performers", "--reason", "efforts")
	require.NoError(t, err, out)

	report := func(model string) (string, error) {
		return w.run(w.repo, "task", "report", "T-1", "reviewer", "DONE", "--model", model, "--file", writeAnswerFile(t, model+"\n"))
	}
	out, err = report("opus")
	require.Error(t, err, "opus alone names two launches")
	assert.Contains(t, out, "opus high, opus low, neon")
	out, err = report("opus high")
	require.NoError(t, err, out)

	out, err = w.run(w.repo, "task", "relaunch", "T-1", "reviewer", "--model", "opus low")
	require.NoError(t, err, out)
	var relaunched parsedLaunch
	require.NoError(t, yaml.Unmarshal([]byte(out), &relaunched), out)
	assert.Equal(t, "opus", relaunched.Model)
	assert.Equal(t, "low", relaunched.Effort)

	out, err = w.run(w.repo, "task", "show", "T-1")
	require.NoError(t, err, out)
	var view parsedTaskView
	require.NoError(t, yaml.Unmarshal([]byte(out), &view), out)
	status, briefs := map[string]string{}, map[string]bool{}
	for _, l := range view.Launches {
		if l.Slot == "reviewer" {
			status[l.Model+"/"+l.Effort] = l.Status
			briefs[l.Brief] = true
		}
	}
	assert.Equal(t, map[string]string{"opus/high": "reported", "opus/low": "pending", "neon/": "pending"}, status)
	assert.Len(t, briefs, 3, "each launch has a brief of its own")
}

func TestReportAcceptsTheModelAloneWhenOneLaunchRunsIt(t *testing.T) {
	w := workspace(t, "", "models:\n  reviewer: [{model: opus, effort: high}]\n")
	createAs(t, w, "claude")

	out, err := w.run(w.repo, "task", "report", "T-1", "reviewer", "DONE", "--model", "opus", "--file", writeAnswerFile(t, "ok\n"))

	require.NoError(t, err, out)
}
