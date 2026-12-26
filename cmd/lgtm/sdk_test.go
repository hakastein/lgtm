package main_test

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	"github.com/hakastein/lgtm/internal/pipeline"
	"github.com/hakastein/lgtm/internal/store"
)

func failLines(out string) string {
	var lines []string
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "FAIL") {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

func startRun(t *testing.T, w env) {
	t.Helper()
	out, err := w.run(w.repo, "run", "start")
	require.NoError(t, err, out)
}

func TestTaskWithAnEarlierSDKVersionIsRefusedWithTheVersionMessage(t *testing.T) {
	w := workspace(t, "", "")
	startRun(t, w)

	entered := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	db, err := store.Open(filepath.Join(w.data, "lgtm", "lgtm.db"))
	require.NoError(t, err)
	runID, err := db.Run(w.repo)
	require.NoError(t, err)
	require.NoError(t, db.Change(runID, store.Call{
		Time: entered, Command: "v1", Task: "T-V1", Actor: store.ActorOrchestrator,
	}, func(tx *store.Tx) error {
		return tx.SaveTask("T-V1", &pipeline.Task{
			SDKVersion: 1,
			Step:       "build",
			Round:      1,
			Visits:     []pipeline.Visit{{Step: "build", Round: 1, Entered: entered}},
		})
	}))
	require.NoError(t, db.Close())

	out, err := w.run(w.repo, "task", "list")
	require.NoError(t, err, out)
	assert.Contains(t, out, "T-V1")

	for _, args := range [][]string{
		{"task", "show", "T-V1"},
		{"task", "advance", "T-V1"},
		{"workflow", "draw", "--task", "T-V1"},
	} {
		out, err = w.run(w.repo, args...)
		require.Error(t, err, strings.Join(args, " "))
		assert.Contains(t, out, "SDK v1", strings.Join(args, " "))
		assert.Contains(t, out, "SDK v2", strings.Join(args, " "))
	}
}

func TestTaskPrintsEveryLaunchFieldOfAStepAndTheFieldsOfAGate(t *testing.T) {
	w := workspace(t, "", "")
	attachment := filepath.Join(w.repo, "spec.txt")
	require.NoError(t, os.WriteFile(attachment, []byte("spec"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(w.repo, "architect.md"), []byte("# architect\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(w.repo, "soul.md"), []byte("# soul\n"), 0o644))
	writeWorkflow(t, w.repo, "fields", `
const { Workflow, Step, Gate, Role, file } = require("lgtm");
const dev = new Role("dev");
const writer = new Role("writer", (b) => b.addInstruction("write prose"));
exports.description = "Launch fields";
exports.workflow = () => {
  const wf = new Workflow("fields");
  wf.addStep("build", new Step(
    dev.slot((b, task) => {
      b.addInstruction("first text");
      b.addInstruction(file("architect.md"));
      b.addInstruction("second text");
      b.addSkill("lgtm");
      b.addAttachment(`+strconv.Quote(attachment)+`);
      b.setSoul("soul.md");
      b.addLaunchInstruction("for task " + task.id + " write into the run directory");
      b.setInteractive();
    })
      .addHelper(writer, "polish")
      .addOutcome("DONE", "built")
  ));
  wf.addStep("approve", new Gate((b) => {
    b.addInstruction("approve it");
    b.addInstruction(file("architect.md"));
    b.addAttachment(`+strconv.Quote(attachment)+`);
  }).addOutcome("PASS", "ship it").addOutcome("RETRY", "build again"));
  wf.addExit("done");
  wf.setStartStep("build");
  wf.addTransition("build", "approve", "DONE");
  wf.addTransition("approve", "done", "PASS");
  wf.addTransition("approve", "build", "RETRY");
  return wf;
};
`)
	startRun(t, w)

	out, err := w.run(w.repo, "task", "create", "T-1", "--workflow", "fields", "--reason", "fields")
	require.NoError(t, err, out)
	var view parsedTaskView
	require.NoError(t, yaml.Unmarshal([]byte(out), &view), out)
	assert.Equal(t, "agent", view.Kind)
	require.Len(t, view.Launches, 1)
	l := view.Launches[0]
	assert.Equal(t, []parsedInstruction{
		{Text: "first text"},
		{File: filepath.Join(w.repo, "architect.md")},
		{Text: "second text"},
	}, l.Instructions, "text and files keep the order of the workflow, and a file is an absolute path")
	assert.Equal(t, []string{"lgtm"}, l.Skills)
	assert.Equal(t, []string{attachment}, l.Attachments)
	assert.Equal(t, filepath.Join(w.repo, "soul.md"), l.Soul)
	assert.Equal(t, []string{"for task T-1 write into the run directory"}, l.LaunchInstructions)
	assert.True(t, l.Interactive)
	assert.NotContains(t, out, "launch-instructions:\n    - first text", "launch instructions are a field of their own")
	require.Len(t, l.Helpers, 1)
	assert.Equal(t, "writer", l.Helpers[0].Role)
	assert.Equal(t, []string{"write prose", "polish"}, texts(l.Helpers[0].Instructions))
	assert.Empty(t, l.Helpers[0].LaunchInstructions)

	shown := showTask(t, w, "T-1")
	require.Len(t, shown.Launches, 1)
	assert.Equal(t, l.Instructions, shown.Launches[0].Instructions)
	assert.Equal(t, l.LaunchInstructions, shown.Launches[0].LaunchInstructions, "task show prints the launch instructions again")

	out, err = w.run(w.repo, "task", "report", "T-1", "dev", "DONE", "--file", writeAnswerFile(t, "built\n"))
	require.NoError(t, err, out)
	out, err = w.run(w.repo, "task", "advance", "T-1")
	require.NoError(t, err, out)
	var gate parsedTaskView
	require.NoError(t, yaml.Unmarshal([]byte(out), &gate), out)
	assert.Equal(t, "approve", gate.Step)
	assert.Equal(t, "gate", gate.Kind)
	assert.Equal(t, []parsedInstruction{
		{Text: "approve it"},
		{File: filepath.Join(w.repo, "architect.md")},
	}, gate.Instructions)
	assert.Equal(t, []string{attachment}, gate.Attachments)
	assert.Equal(t, []parsedOutcome{{Name: "PASS", Meaning: "ship it"}, {Name: "RETRY", Meaning: "build again"}}, gate.Outcomes)
	assert.Empty(t, gate.Launches, "the owner decides a gate: nothing is launched")
}

func TestCheckFailsOnAnInstructionFileThatIsNowhere(t *testing.T) {
	w := workspace(t, "", "")
	writeWorkflow(t, w.repo, "filed", `
const { Workflow, Step, Role, file } = require("lgtm");
const dev = new Role("dev", (b) => b.addInstruction(file("missing-role.md")));
exports.description = "instruction file";
exports.workflow = () => {
  const wf = new Workflow("filed");
  wf.addStep("work", new Step(dev.slot("go").addOutcome("DONE", "done")));
  wf.addExit("done");
  wf.setStartStep("work");
  wf.addTransition("work", "done", "DONE");
  return wf;
};
`)
	out, err := w.run(w.repo, "check", "filed")
	require.Error(t, err, out)
	assert.Contains(t, failLines(out), "missing-role.md")
}

func TestResumeNamesTheLastKeptAgentAcrossRoundsAndWithinOneWorkflow(t *testing.T) {
	w := workspace(t, "", "")
	writeWorkflow(t, w.repo, "resuming", `
const { Workflow, Step, Gate, Role } = require("lgtm");
const architect = new Role("architect", (b) => b.resume(architect));
const scoped = new Role("scoped", (b) => b.resume(scoped, { inWorkflow: true }));
const reviewer = new Role("reviewer", (b) => b.resume(architect));
exports.description = "Resume across rounds";
exports.workflow = () => {
  const design = new Workflow("design");
  design.addStep("draft", new Step(
    architect.slot("draft").addOutcome("REVISE", "again").addOutcome("DONE", "drafted"),
    scoped.slot("draft").addOutcome("REVISE", "again").addOutcome("DONE", "drafted"),
    reviewer.slot("draft").addOutcome("REVISE", "again").addOutcome("DONE", "drafted")
  ));
  design.addExit("ok");
  design.setStartStep("draft");
  design.addTransition("draft", "draft", (r) => r.all("REVISE"));
  design.addTransition("draft", "ok", (r) => r.all("DONE"));

  const wf = new Workflow("resuming");
  wf.addStep("design", design);
  wf.addStep("gate", new Gate("accept?").addOutcome("PASS", "accept").addOutcome("BACK", "design again"));
  wf.addExit("done");
  wf.setStartStep("design");
  wf.addTransition("design", "gate", "ok");
  wf.addTransition("gate", "done", "PASS");
  wf.addTransition("gate", "design", "BACK");
  return wf;
};
`)
	startRun(t, w)
	answer := writeAnswerFile(t, "answer\n")

	launches := func(out string) map[string]parsedLaunch {
		t.Helper()
		var v parsedTaskView
		require.NoError(t, yaml.Unmarshal([]byte(out), &v), out)
		m := map[string]parsedLaunch{}
		for _, l := range v.Launches {
			m[l.Slot] = l
		}
		require.Len(t, m, 3, out)
		return m
	}
	reportBoth := func(outcome string) {
		t.Helper()
		for _, role := range []string{"architect", "scoped", "reviewer"} {
			out, err := w.run(w.repo, "task", "report", "T-1", role, outcome, "--file", answer)
			require.NoError(t, err, out)
		}
	}

	out, err := w.run(w.repo, "task", "create", "T-1", "--workflow", "resuming", "--reason", "resume")
	require.NoError(t, err, out)
	round1 := launches(out)
	assert.Equal(t, "new", round1["architect"].Resume, "no agent of the role to continue yet")
	assert.Equal(t, "new", round1["scoped"].Resume)
	assert.Equal(t, "new", round1["reviewer"].Resume, "the architect has no earlier agent either")

	reportBoth("REVISE")
	out, err = w.run(w.repo, "task", "advance", "T-1")
	require.NoError(t, err, out)
	round2 := launches(out)
	assert.Equal(t, round1["architect"].Brief, round2["architect"].Resume, "the second round continues the agent of the first")
	assert.Equal(t, round1["scoped"].Brief, round2["scoped"].Resume)
	assert.Equal(t, round1["architect"].Brief, round2["reviewer"].Resume, "resume(architect) continues the architect's agent, not the reviewer's own")
	assert.NotEqual(t, round1["reviewer"].Brief, round2["reviewer"].Resume)

	reportBoth("DONE")
	out, err = w.run(w.repo, "task", "advance", "T-1")
	require.NoError(t, err, out)
	out, err = w.run(w.repo, "task", "advance", "T-1", "BACK")
	require.NoError(t, err, out)
	reentered := launches(out)
	assert.Equal(t, round2["architect"].Brief, reentered["architect"].Resume, "resume without inWorkflow reaches back out of the nested workflow")
	assert.Equal(t, round2["architect"].Brief, reentered["reviewer"].Resume)
	assert.Equal(t, "new", reentered["scoped"].Resume, "inWorkflow looks only within the current visit of the nested workflow")
}

func TestWorkflowDrawAndShowUseTheNamesOfTheSDK(t *testing.T) {
	w := workspace(t, "", "")
	writeWorkflow(t, w.repo, "named", `
const { Workflow, Step, Gate, Role } = require("lgtm");
const dev = new Role("dev");
exports.description = "Names in the drawing";
exports.workflow = () => {
  const wf = new Workflow("named");
  wf.addStep("work", new Step(dev.slot("go").addOutcome("DONE", "done")));
  wf.addStep("approve", new Gate("approve").addOutcome("PASS", "ship"));
  wf.addExit("done");
  wf.setStartStep("work");
  wf.addTransition("work", "approve", "DONE");
  wf.addTransition("approve", "done", "PASS");
  return wf;
};
`)

	out, err := w.run(w.repo, "workflow", "draw", "named")
	require.NoError(t, err, out)
	assert.Contains(t, out, `data-state="approve" data-kind="gate"`)
	assert.Contains(t, out, `data-state="work" data-kind="agent"`)

	out, err = w.run(w.repo, "workflow", "draw", "named", "--format", "svg", "--theme", "light")
	require.NoError(t, err, out)
	assert.True(t, strings.HasPrefix(out, "<svg "), out)

	for want, args := range map[string][]string{
		`unknown --format "png"`:     {"--format", "png"},
		`unknown --theme "sepia"`:    {"--format", "svg", "--theme", "sepia"},
		"--theme needs --format svg": {"--theme", "light"},
	} {
		out, err = w.run(w.repo, append([]string{"workflow", "draw", "named"}, args...)...)
		require.Error(t, err, args)
		assert.Contains(t, out, want, args)
	}

	out, err = w.run(w.repo, "workflow", "show", "named")
	require.NoError(t, err, out)
	var shown struct {
		Graph map[string]any `yaml:"graph"`
	}
	require.NoError(t, yaml.Unmarshal([]byte(out), &shown), out)
	assert.Equal(t, "work", shown.Graph["start-step"])
	steps, ok := shown.Graph["steps"].(map[string]any)
	require.True(t, ok, "graph.steps: %v", shown.Graph)
	assert.Equal(t, "gate", steps["approve"].(map[string]any)["kind"])
	assert.Equal(t, "agent", steps["work"].(map[string]any)["kind"])
	assert.Contains(t, steps["work"].(map[string]any), "slots")
	for _, gone := range []string{"states", "start-state", "checks"} {
		assert.NotContains(t, shown.Graph, gone)
	}
}
