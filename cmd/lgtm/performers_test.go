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
	require.NoError(t, db.SaveSubscription("codex", "", time.Now(), &agent.Limits{
		Windows: map[string]agent.Window{"seven_day": {UsedPercent: usedPercent}},
	}, nil))
	require.NoError(t, db.Close())
}

func TestALaunchIsHeldByTheLimitOfTheHarnessItRunsIn(t *testing.T) {
	w := workspace(t, "", "harnesses:\n  reviewer: codex\n  writer: codex\nlimits:\n  codex: {seven_day: 80}\n"+
		"models:\n  default: [opus]\n  writer: [{model: neon, effort: low}]\n")
	createAs(t, w, "claude")
	saveCodexUsage(t, w, 85)
	type performer struct {
		harness, model, effort string
		held                   bool
	}
	performers := func(orchestrator string) map[string]performer {
		out, err := w.runAs(orchestrator, w.repo, "task", "show", "T-1")
		require.NoError(t, err, out)
		by := map[string]performer{}
		for _, l := range launchesBySlot(t, out) {
			by[l.Slot] = performer{l.Harness, l.Model, l.Effort, l.Held != ""}
			for _, h := range l.Helpers {
				by[h.Slot] = performer{h.Harness, h.Model, h.Effort, h.Held != ""}
			}
		}
		return by
	}

	assert.Equal(t, map[string]performer{
		"reviewer":  {"codex", "opus", "", true},
		"architect": {"claude", "opus", "", false},
		"writer":    {"codex", "neon", "low", true},
	}, performers("claude"))
	assert.Equal(t, performer{"codex", "opus", "", true}, performers("codex")["architect"], "a role with no entry runs in the harness of the orchestrator")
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
