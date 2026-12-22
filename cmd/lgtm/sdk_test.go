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

func TestEverySDKNameLoadsThroughCheck(t *testing.T) {
	helper := buildTestCmd(t)
	w := workspace(t, "", "allowed-programs: ["+strconv.Quote(helper)+"]\n")
	require.NoError(t, os.WriteFile(filepath.Join(w.repo, "role.md"), []byte("# role\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(w.repo, "soul.md"), []byte("# soul\n"), 0o644))
	writeWorkflow(t, w.repo, "everything", `
const { Workflow, Step, Gate, Role, limit, file, REROUTED } = require("lgtm");
const HELPER = `+strconv.Quote(helper)+`;
const writer = new Role("writer", (b) => b.addInstruction("write prose"));
const dev = new Role("dev", (b, task) => {
  b.addInstruction("dev instruction");
  b.addInstruction(file("role.md"));
  b.addSkill("lgtm");
  b.addAttachment(["a.txt", null, undefined]);
  b.addAttachment(null);
  b.setSoul("soul.md");
  b.addCommand(HELPER, ["-out", "x"]);
  b.addCommand(HELPER);
  b.addLaunchInstruction("note for the orchestrator");
  b.addHelper(writer, "polish");
  b.addHelper(writer);
  b.resume(dev);
  b.setInteractive();
});
const reviewer = new Role("reviewer");
const scoped = new Role("scoped", (b) => b.resume("scoped", { inWorkflow: true }));
const cleared = new Role("cleared", (b) => { b.addInstruction("dropped"); b.addHelper(writer); });
exports.description = "Every SDK v2 name";
exports.workflow = () => {
  const inner = new Workflow("inner");
  inner.addStep("again", new Step(
    reviewer.slot("first seat").as("rev-a").addOutcome("PASS", "ok").addOutcome("FAIL", "no"),
    reviewer.slot("second seat").as("rev-b").addOutcome("PASS", "ok").addOutcome("FAIL", "no")
  ));
  inner.addExit("ok");
  inner.addExit("failed");
  inner.setStartStep("again");
  inner.addTransition("again", "again", (r) => r.any("FAIL"), limit(2));
  inner.addTransition("again", "ok", (r) => r.all("PASS"));
  inner.addTransition("again", "failed", (r) => r.any("FAIL"));

  const wf = new Workflow("everything");
  wf.addStep("work", new Step(
    dev.slot((b, task) => b.addInstruction("work on " + task.id))
      .addHelper(writer, (b) => b.addInstruction("slot helper"))
      .addOutcome("DONE", "done")
      .addOutcome(REROUTED, "other workflow")
  ));
  wf.addStep("scoped", new Step(scoped.slot().addOutcome("DONE", "done")));
  wf.addStep("cleared", new Step(
    cleared.slot((b) => { b.clear(); b.addInstruction("fresh"); }).addOutcome("DONE", "done"),
    writer.slot((b) => { b.clearHelpers(); }).addOutcome("DONE", "done")
  ));
  wf.addStep("inner", inner);
  wf.addStep("gate", new Gate((b, task) => {
    b.addInstruction("decide");
    b.addInstruction(file("role.md"));
    b.addAttachment("a.txt");
    b.addCommand(HELPER, ["-out", "gate"]);
  }).addOutcome("PASS", "ship").addOutcome("RETRY", "again"));
  wf.addExit("done");
  wf.addExit(REROUTED);
  wf.setStartStep("work");
  wf.addTransition("work", "scoped", "DONE");
  wf.addTransition("work", REROUTED, REROUTED);
  wf.addTransition("scoped", "cleared", "DONE");
  wf.addTransition("cleared", "inner", (r) => r.all("DONE"));
  wf.addTransition("inner", "gate", "ok");
  wf.addTransition("inner", "gate", "failed");
  wf.addTransition("gate", "done", "PASS");
  wf.addTransition("gate", "work", "RETRY");
  return wf;
};
`)

	out, err := w.run(w.repo, "check", "everything")
	require.NoError(t, err, out)
	assert.Empty(t, failLines(out))
}

func TestRemovedSDKNamesAreRefusedAtCheckAndNameThemselves(t *testing.T) {
	const slot = `dev.slot("do it")`
	source := func(preamble, roleInit, slotExpr, wfExtra string) string {
		return `
const { Workflow, Step, Role } = require("lgtm");
` + preamble + `
const dev = new Role("dev", (b, task) => { ` + roleInit + ` });
exports.description = "stale code";
exports.workflow = () => {
  const wf = new Workflow("stale");
  ` + wfExtra + `
  wf.addStep("work", new Step(` + slotExpr + `.addOutcome("DONE", "done")));
  wf.addExit("done");
  wf.setStartStep("work");
  wf.addTransition("work", "done", "DONE");
  return wf;
};
`
	}

	cases := []struct{ name, src string }{
		{"StateMachine", source(`const { StateMachine } = require("lgtm");`, "", slot, "")},
		{"State", source(`const { State } = require("lgtm");`, "", slot, "")},
		{"reroute", source(`const { reroute } = require("lgtm");`, "", slot, "")},
		{"git", source(`const { git } = require("lgtm");`, "", slot, "")},
		{"addState", source("", "", slot, `wf.addState("x", new Step(dev.slot("x")));`)},
		{"setStartState", source("", "", slot, `wf.setStartState("work");`)},
		{"addCheck", source("", "", slot, `wf.addCheck("git", "git", ["--version"]);`)},
		{"task", source("", "", `dev.task("do it")`, "")},
		{"helper", source("", "", `dev.slot("do it").helper(dev)`, "")},
		{"read", source("", `b.read("x.md");`, slot, "")},
		{"say", source("", `b.say("x");`, slot, "")},
		{"skill", source("", `b.skill("x");`, slot, "")},
		{"attach", source("", `b.attach("x");`, slot, "")},
		{"soul", source("", `b.soul("x");`, slot, "")},
		{"command", source("", `b.command("echo {brief}");`, slot, "")},
		{"continue", source("", `b.continue(null);`, slot, "")},
		{"interactive", source("", `b.interactive();`, slot, "")},
		{"helper", source("", `b.helper(dev);`, slot, "")},
		{"lastBrief", source("", `task.lastBrief(dev);`, slot, "")},
		{"get", source("", `task.get("key");`, slot, "")},
		{"set", source("", `task.set("key", "value");`, slot, "")},
		{"data", source("", `void task.data;`, slot, "")},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := workspace(t, "", "")
			writeWorkflow(t, w.repo, "stale", tc.src)

			out, err := w.run(w.repo, "check", "stale")
			require.Error(t, err, "stale code must not load:\n%s", out)
			fails := failLines(out)
			assert.Contains(t, fails, tc.name, "the error names the removed name")
			assert.Contains(t, fails, "removed")
		})
	}

	t.Run("task create refuses a removed module name and a removed brief method", func(t *testing.T) {
		for name, src := range map[string]string{
			"StateMachine": cases[0].src,
			"read":         cases[9].src,
		} {
			w := workspace(t, "", "")
			writeWorkflow(t, w.repo, "stale", src)
			startRun(t, w)
			out, err := w.run(w.repo, "task", "create", "T-1", "--workflow", "stale", "--reason", "stale")
			require.Error(t, err, out)
			assert.Contains(t, out, name)
		}
	})
}

func TestSetWorktreeOnANestedWorkflowIsRefusedInEitherCallOrder(t *testing.T) {
	source := func(before, after string) string {
		return `
const { Workflow, Step, Role } = require("lgtm");
const dev = new Role("dev");
exports.description = "nested worktree";
exports.workflow = () => {
  const sub = new Workflow("sub");
  sub.addStep("work", new Step(dev.slot("go").addOutcome("DONE", "done")));
  sub.addExit("ok");
  sub.setStartStep("work");
  sub.addTransition("work", "ok", "DONE");
  ` + before + `
  const wf = new Workflow("nested");
  wf.addStep("sub", sub);
  ` + after + `
  wf.addExit("done");
  wf.setStartStep("sub");
  wf.addTransition("sub", "done", "ok");
  return wf;
};
`
	}
	for name, src := range map[string]string{
		"before the nested workflow is added": source(`sub.setWorktree("wt");`, ""),
		"after the nested workflow is added":  source("", `sub.setWorktree("wt");`),
	} {
		t.Run(name, func(t *testing.T) {
			w := workspace(t, "", "")
			writeWorkflow(t, w.repo, "nested", src)
			out, err := w.run(w.repo, "check", "nested")
			require.Error(t, err, out)
			assert.Contains(t, failLines(out), "setWorktree")
		})
	}

	t.Run("the top-level workflow may have one", func(t *testing.T) {
		w := workspace(t, "", "")
		writeWorkflow(t, w.repo, "top", `
const { Workflow, Step, Role } = require("lgtm");
const dev = new Role("dev");
exports.description = "top worktree";
exports.workflow = () => {
  const wf = new Workflow("top");
  wf.setWorktree("wt");
  wf.addStep("work", new Step(dev.slot("go").addOutcome("DONE", "done")));
  wf.addExit("done");
  wf.setStartStep("work");
  wf.addTransition("work", "done", "DONE");
  return wf;
};
`)
		out, err := w.run(w.repo, "check", "top")
		require.NoError(t, err, out)
	})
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

func TestClearAndClearHelpersDropWhatTheRoleInitializerAdded(t *testing.T) {
	c := newCommandSpace(t)
	w := c.env
	writeWorkflow(t, w.repo, "clearing", c.js()+`
const { Workflow, Step, Role } = require("lgtm");
const writer = new Role("writer", (b) => b.addInstruction("write prose"));
const dev = new Role("dev", (b) => { b.addInstruction("from the role"); b.addHelper(writer, "polish"); b.addCommand(HELPER, ["-append", MARKER]); });
const lead = new Role("lead", (b) => { b.addInstruction("from the role"); b.addHelper(writer, "polish"); });
exports.description = "clear and clearHelpers";
exports.workflow = () => {
  const wf = new Workflow("clearing");
  wf.addStep("work", new Step(
    dev.slot((b) => { b.clear(); b.addInstruction("from the step"); }).addOutcome("DONE", "done"),
    lead.slot((b) => { b.clearHelpers(); b.addInstruction("from the step"); }).addOutcome("DONE", "done")
  ));
  wf.addExit("done");
  wf.setStartStep("work");
  wf.addTransition("work", "done", (r) => r.all("DONE"));
  return wf;
};
`)
	startRun(t, w)
	out, err := w.run(w.repo, "task", "create", "T-1", "--workflow", "clearing", "--reason", "clear")
	require.NoError(t, err, out)
	var view parsedTaskView
	require.NoError(t, yaml.Unmarshal([]byte(out), &view), out)
	require.Len(t, view.Launches, 2)
	by := map[string]parsedLaunch{}
	for _, l := range view.Launches {
		by[l.Slot] = l
	}

	assert.Equal(t, []string{"from the step"}, texts(by["dev"].Instructions), "clear drops the instructions of the role")
	assert.Len(t, by["dev"].Helpers, 1, "clear keeps the helpers")
	assert.Empty(t, by["dev"].Commands, "clear drops the commands of the role")
	assert.Zero(t, c.ran(t), "a command dropped by clear does not run")
	assert.Equal(t, []string{"from the role", "from the step"}, texts(by["lead"].Instructions), "clearHelpers keeps the instructions")
	assert.Empty(t, by["lead"].Helpers, "clearHelpers drops the helpers")
}

func TestAddInstructionRefusesWhatIsNeitherTextNorAFile(t *testing.T) {
	w := workspace(t, "", "")
	writeWorkflow(t, w.repo, "badinstruction", `
const { Workflow, Step, Role } = require("lgtm");
const dev = new Role("dev");
exports.description = "addInstruction of a number";
exports.workflow = () => {
  const wf = new Workflow("badinstruction");
  wf.addStep("work", new Step(dev.slot((b) => b.addInstruction(42)).addOutcome("DONE", "done")));
  wf.addExit("done");
  wf.setStartStep("work");
  wf.addTransition("work", "done", "DONE");
  return wf;
};
`)
	startRun(t, w)
	out, err := w.run(w.repo, "task", "create", "T-1", "--workflow", "badinstruction", "--reason", "bad")
	require.Error(t, err, out)
	assert.Contains(t, out, "addInstruction")
}

func TestStartStepBriefReadingTheTaskReasonLoadsAndPrintsTheReason(t *testing.T) {
	w := workspace(t, "", "")
	writeWorkflow(t, w.repo, "reasoned", `
const { Workflow, Step, Role } = require("lgtm");
const dev = new Role("dev");
exports.description = "start brief from the task reason";
exports.workflow = () => {
  const wf = new Workflow("reasoned");
  wf.addStep("work", new Step(dev.slot((b, task) => b.addInstruction(task.reason)).addOutcome("DONE", "done")));
  wf.addExit("done");
  wf.setStartStep("work");
  wf.addTransition("work", "done", "DONE");
  return wf;
};
`)
	out, err := w.run(w.repo, "check", "reasoned")
	require.NoError(t, err, out)

	startRun(t, w)
	out, err = w.run(w.repo, "task", "create", "T-1", "--workflow", "reasoned", "--reason", "fix the login form")
	require.NoError(t, err, out)
	var view parsedTaskView
	require.NoError(t, yaml.Unmarshal([]byte(out), &view), out)
	require.Len(t, view.Launches, 1)
	assert.Equal(t, []string{"fix the login form"}, texts(view.Launches[0].Instructions))
}

func TestGateRefusesBriefMethodsThatApplyOnlyToAnAgentLaunch(t *testing.T) {
	for _, method := range []string{"addSkill", "setSoul", "addHelper", "resume", "setInteractive", "addLaunchInstruction"} {
		t.Run(method, func(t *testing.T) {
			call := map[string]string{
				"addSkill":             `b.addSkill("lgtm");`,
				"setSoul":              `b.setSoul("soul.md");`,
				"addHelper":            `b.addHelper(dev);`,
				"resume":               `b.resume(dev);`,
				"setInteractive":       `b.setInteractive();`,
				"addLaunchInstruction": `b.addLaunchInstruction("launch it so");`,
			}[method]
			w := workspace(t, "", "")
			writeWorkflow(t, w.repo, "gated", `
const { Workflow, Step, Gate, Role } = require("lgtm");
const dev = new Role("dev");
exports.description = "gate misuse";
exports.workflow = () => {
  const wf = new Workflow("gated");
  wf.addStep("work", new Step(dev.slot("go").addOutcome("DONE", "done")));
  wf.addStep("gate", new Gate((b) => { `+call+` }).addOutcome("PASS", "ship"));
  wf.addExit("done");
  wf.setStartStep("work");
  wf.addTransition("work", "gate", "DONE");
  wf.addTransition("gate", "done", "PASS");
  return wf;
};
`)
			startRun(t, w)
			out, err := w.run(w.repo, "task", "create", "T-1", "--workflow", "gated", "--reason", "gate misuse")
			require.NoError(t, err, out)
			out, err = w.run(w.repo, "task", "report", "T-1", "dev", "DONE", "--file", writeAnswerFile(t, "ok\n"))
			require.NoError(t, err, out)

			out, err = w.run(w.repo, "task", "advance", "T-1")
			require.Error(t, err, "a gate has no launch:\n%s", out)
			assert.Contains(t, out, method)
			assert.Contains(t, showTask(t, w, "T-1").Step, "work", "the task stays on its step")
		})
	}
}

func TestInstructionFilesResolveInTheRepositoryThenInTheLgtmFolderOfASkillDirectory(t *testing.T) {
	skillDir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(skillDir, "lgtm"), 0o755))
	personal := "models:\n  default: [m]\nskill-dirs: [" + strconv.Quote(skillDir) + "]\n"

	source := func(name string) string {
		return `
const { Workflow, Step, Role, file } = require("lgtm");
const dev = new Role("dev", (b) => b.addInstruction(file(` + strconv.Quote(name) + `)));
exports.description = "instruction file";
exports.workflow = () => {
  const wf = new Workflow("filed");
  wf.addStep("work", new Step(dev.slot("go").addOutcome("DONE", "done")));
  wf.addExit("done");
  wf.setStartStep("work");
  wf.addTransition("work", "done", "DONE");
  return wf;
};
`
	}
	createdFile := func(t *testing.T, w env) string {
		t.Helper()
		startRun(t, w)
		out, err := w.run(w.repo, "task", "create", "T-1", "--workflow", "filed", "--reason", "file")
		require.NoError(t, err, out)
		var view parsedTaskView
		require.NoError(t, yaml.Unmarshal([]byte(out), &view), out)
		require.Len(t, view.Launches, 1)
		var files []string
		for _, it := range view.Launches[0].Instructions {
			if it.File != "" {
				files = append(files, it.File)
			}
		}
		require.Len(t, files, 1)
		return files[0]
	}

	t.Run("a file of the repository", func(t *testing.T) {
		w := workspaceWithPersonal(t, "", "", personal)
		require.NoError(t, os.WriteFile(filepath.Join(w.repo, "local-role.md"), []byte("# local\n"), 0o644))
		writeWorkflow(t, w.repo, "filed", source("local-role.md"))
		assert.Equal(t, filepath.Join(w.repo, "local-role.md"), createdFile(t, w))
	})

	t.Run("a file of the lgtm folder of a skill directory", func(t *testing.T) {
		w := workspaceWithPersonal(t, "", "", personal)
		require.NoError(t, os.WriteFile(filepath.Join(skillDir, "lgtm", "skill-role.md"), []byte("# skill\n"), 0o644))
		writeWorkflow(t, w.repo, "filed", source("skill-role.md"))
		assert.Equal(t, filepath.Join(skillDir, "lgtm", "skill-role.md"), createdFile(t, w))
	})

	t.Run("the repository wins when both have the file", func(t *testing.T) {
		w := workspaceWithPersonal(t, "", "", personal)
		require.NoError(t, os.WriteFile(filepath.Join(skillDir, "lgtm", "both.md"), []byte("# skill\n"), 0o644))
		require.NoError(t, os.WriteFile(filepath.Join(w.repo, "both.md"), []byte("# repo\n"), 0o644))
		writeWorkflow(t, w.repo, "filed", source("both.md"))
		assert.Equal(t, filepath.Join(w.repo, "both.md"), createdFile(t, w))
	})

	t.Run("check fails on a file that resolves nowhere", func(t *testing.T) {
		w := workspaceWithPersonal(t, "", "", personal)
		writeWorkflow(t, w.repo, "filed", source("missing-role.md"))
		out, err := w.run(w.repo, "check", "filed")
		require.Error(t, err, out)
		assert.Contains(t, failLines(out), "missing-role.md")
	})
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
