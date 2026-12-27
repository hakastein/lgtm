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
	for id, version := range map[string]int{"T-V1": 1, "T-YAML": 0} {
		require.NoError(t, db.Change(runID, store.Call{Time: entered, Command: "earlier", Task: id}, func(tx *store.Tx) error {
			return tx.CreateTask(id, &pipeline.Task{
				SDKVersion: version,
				Step:       "build",
				Round:      1,
				Visits:     []pipeline.Visit{{Step: "build", Round: 1, Entered: entered}},
			}, nil, nil)
		}))
	}
	require.NoError(t, db.Close())

	out, err := w.run(w.repo, "task", "list")
	require.NoError(t, err, out)
	assert.Contains(t, out, "T-V1")

	w.refused(t, "YAML pipeline", "task", "advance", "T-YAML")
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
      b.resume(dev);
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
	assert.Equal(t, "new", l.Resume)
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
