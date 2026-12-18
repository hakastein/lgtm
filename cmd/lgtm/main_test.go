package main_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

var lgtm string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "lgtm-bin-")
	if err != nil {
		panic(err)
	}
	lgtm = filepath.Join(dir, "lgtm")
	if runtime.GOOS == "windows" {
		lgtm += ".exe"
	}
	if out, err := exec.Command("go", "build", "-o", lgtm, ".").CombinedOutput(); err != nil {
		panic(string(out))
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

type env struct {
	repo   string
	config string
	data   string
	run    func(dir string, args ...string) (string, error)
}

func workspace(t *testing.T, repoYAML, localYAML string) env {
	t.Helper()
	dir := t.TempDir()
	skills, err := filepath.Abs(filepath.Join("..", "..", "skills"))
	require.NoError(t, err)
	prices := filepath.Join(t.TempDir(), "prices.json")
	require.NoError(t, os.WriteFile(prices, []byte(`{"m": {"litellm_provider": "anthropic", "mode": "chat"}}`), 0o644))

	baseRepo := "prices: " + strconv.Quote(prices) + "\n" + repoYAML
	require.NoError(t, os.WriteFile(filepath.Join(dir, "lgtm.yaml"), []byte(baseRepo), 0o644))

	config, data, cache := t.TempDir(), t.TempDir(), t.TempDir()
	personal := "models:\n  default: [m]\nskill-dirs: [" + strconv.Quote(skills) + "]\n"
	require.NoError(t, os.MkdirAll(filepath.Join(config, "lgtm"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(config, "lgtm", "lgtm.yaml"), []byte(personal), 0o644))

	if localYAML != "" {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "lgtm.local.yaml"), []byte(localYAML), 0o644))
	}

	return env{
		repo:   dir,
		config: config,
		data:   data,
		run: func(workdir string, args ...string) (string, error) {
			cmd := exec.Command(lgtm, args...)
			cmd.Dir = workdir
			cmd.Env = append(os.Environ(),
				"XDG_CONFIG_HOME="+config,
				"APPDATA="+config,
				"XDG_DATA_HOME="+data,
				"XDG_CACHE_HOME="+cache,
			)
			out, err := cmd.CombinedOutput()
			return string(out), err
		},
	}
}

func writeWorkflow(t *testing.T, dir, name, src string) string {
	t.Helper()
	path := filepath.Join(dir, "lgtm", "workflows", name+".js")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(src), 0o644))
	return path
}

func writeAnswerFile(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "answer.md")
	require.NoError(t, os.WriteFile(path, []byte(body), 0o644))
	return path
}

func TestTaskLifecycleCreateReportRelaunchAdvanceSnapshotAndReroute(t *testing.T) {
	w := workspace(t, "", "")
	wfPath := writeWorkflow(t, w.repo, "demo", `
const { StateMachine, State, Role, limit, REROUTED } = require("lgtm");
const dev = new Role("dev", (b) => b.say("dev role instruction"));
exports.description = "Demo agent and owner workflow";
exports.workflow = () => {
  const sm = new StateMachine("demo");
  sm.addState("work", new State(
    dev.task((b, task) => b.say("work on " + task.id + " (" + task.reason + ")"))
      .addOutcome("DONE", "work complete")
      .addOutcome(REROUTED, "needs another workflow")
  ));
  sm.addState("gate", State.owner("approve work")
    .addOutcome("PASS", "ship it")
    .addOutcome("RETRY", "do it again")
  );
  sm.addExit("done");
  sm.addExit(REROUTED);
  sm.setStartState("work");
  sm.addTransition("work", "gate", "DONE");
  sm.addTransition("work", REROUTED, REROUTED);
  sm.addTransition("gate", "done", "PASS");
  sm.addTransition("gate", "work", "RETRY");
  return sm;
};
`)
	writeWorkflow(t, w.repo, "hotfix", `
const { StateMachine, State, Role } = require("lgtm");
const dev = new Role("dev");
exports.description = "Fast hotfix workflow";
exports.workflow = () => {
  const sm = new StateMachine("hotfix");
  sm.addState("fix", new State(dev.task("fix").addOutcome("DONE", "fixed")));
  sm.addExit("done");
  sm.setStartState("fix");
  sm.addTransition("fix", "done", "DONE");
  return sm;
};
`)

	out, err := w.run(w.repo, "workflow", "list")
	require.NoError(t, err, out)
	assert.Contains(t, out, "demo")
	assert.Contains(t, out, "Demo agent and owner workflow")
	assert.Contains(t, out, "hotfix")

	out, err = w.run(w.repo, "run", "start")
	require.NoError(t, err, out)

	out, err = w.run(w.repo, "task", "create", "T-1", "--workflow", "demo", "--reason", "implement feature")
	require.NoError(t, err, out)
	assert.Contains(t, out, "workflow: demo")
	assert.Contains(t, out, "reason: implement feature")
	assert.Contains(t, out, "step: work")
	assert.Contains(t, out, "work on T-1 (implement feature)")

	// Edit workflow on disk: running task T-1 must stay isolated on its stored snapshot.
	require.NoError(t, os.WriteFile(wfPath, []byte(`throw new Error("edited after create");`), 0o644))

	out, err = w.run(w.repo, "task", "show", "T-1")
	require.NoError(t, err, out)
	assert.Contains(t, out, "work on T-1 (implement feature)")

	out, err = w.run(w.repo, "task", "list")
	require.NoError(t, err, out)
	var listed []map[string]any
	require.NoError(t, yaml.Unmarshal([]byte(out), &listed), out)
	require.Len(t, listed, 1)
	assert.Equal(t, "T-1", listed[0]["task"])
	assert.Equal(t, "demo", listed[0]["workflow"])
	assert.Equal(t, "implement feature", listed[0]["reason"])

	// Advance without report is refused.
	out, err = w.run(w.repo, "task", "advance", "T-1")
	require.Error(t, err, out)

	// Passing an event to task advance at an agent step is refused.
	out, err = w.run(w.repo, "task", "advance", "T-1", "DONE")
	require.Error(t, err, out)

	// Reporting an undeclared outcome is refused listing the declared ones.
	ans1 := writeAnswerFile(t, "first attempt\n")
	out, err = w.run(w.repo, "task", "report", "T-1", "dev", "BOGUS", "--file", ans1)
	require.Error(t, err)
	assert.Contains(t, out, "DONE")
	assert.Contains(t, out, "rerouted")

	// Reporting rerouted with an unknown workflow is refused.
	out, err = w.run(w.repo, "task", "report", "T-1", "dev", "rerouted", "--workflow", "no-such-wf", "--file", ans1)
	require.Error(t, err, out)

	// Report DONE, then relaunch dev and report rerouted -> hotfix.
	out, err = w.run(w.repo, "task", "report", "T-1", "dev", "DONE", "--file", ans1)
	require.NoError(t, err, out)

	out, err = w.run(w.repo, "task", "relaunch", "T-1", "dev")
	require.NoError(t, err, out)
	assert.Contains(t, out, "1.2-dev")

	ans2 := writeAnswerFile(t, "needs hotfix instead\n")
	out, err = w.run(w.repo, "task", "report", "T-1", "dev", "rerouted", "--workflow", "hotfix", "--file", ans2)
	require.NoError(t, err, out)

	out, err = w.run(w.repo, "task", "advance", "T-1")
	require.NoError(t, err, out)
	assert.Contains(t, out, "workflow: hotfix")
	assert.Contains(t, out, "1.2-dev.md", "reroute prints active answers as material for the new task")
	assert.NotContains(t, out, "1-dev.md", "superseded attempt is not active material")

	out, err = w.run(w.repo, "workflow", "draw", "--task", "T-1")
	require.NoError(t, err, out)
	assert.Contains(t, out, "flowchart")
}

func TestCodeStepAdvancePrintsCommandsOutputExitCodeAndEnforcesAllowedPrograms(t *testing.T) {
	t.Run("allowed code step prints workflow metadata and command output and rolls back on failure", func(t *testing.T) {
		w := workspace(t, "", "allowed-programs: [printf, sh]\n")
		writeWorkflow(t, w.repo, "coded", `
const { StateMachine, State, Role } = require("lgtm");
const dev = new Role("dev");
exports.description = "Code step demo";
exports.workflow = () => {
  const sm = new StateMachine("coded");
  sm.addState("start", new State(dev.task("go").addOutcome("OK", "ok").addOutcome("FAIL", "trigger failing code")));
  sm.addState("run_ok", State.code(async (task, sh) => {
    await sh.must("printf", ["hello from code step\n"]);
    return "PASSED";
  }).addOutcome("PASSED", "code passed"));
  sm.addState("run_fail", State.code(async (task, sh) => {
    await sh.must("sh", ["-c", "echo bad news >&2; exit 4"]);
    return "PASSED";
  }).addOutcome("PASSED", "never"));
  sm.addExit("done");
  sm.setStartState("start");
  sm.addTransition("start", "run_ok", "OK");
  sm.addTransition("start", "run_fail", "FAIL");
  sm.addTransition("run_ok", "done", "PASSED");
  sm.addTransition("run_fail", "done", "PASSED");
  return sm;
};
`)

		out, err := w.run(w.repo, "run", "start")
		require.NoError(t, err, out)

		// Failing code step keeps the task before the step and prints the command error.
		out, err = w.run(w.repo, "task", "create", "T-FAIL", "--workflow", "coded", "--reason", "test failure rollback")
		require.NoError(t, err, out)
		ans := writeAnswerFile(t, "trigger fail\n")
		out, err = w.run(w.repo, "task", "report", "T-FAIL", "dev", "FAIL", "--file", ans)
		require.NoError(t, err, out)
		out, err = w.run(w.repo, "task", "advance", "T-FAIL")
		require.Error(t, err)
		assert.Contains(t, out, "coded.js")
		assert.Contains(t, out, "bad news")
		assert.Contains(t, out, "4")

		showOut, err := w.run(w.repo, "task", "show", "T-FAIL")
		require.NoError(t, err, showOut)
		assert.Contains(t, showOut, "step: start", "failed code step keeps task before the step")

		// Succeeding code step runs inside task advance and prints workflow file, stored version, command output, and exit code.
		out, err = w.run(w.repo, "task", "create", "T-OK", "--workflow", "coded", "--reason", "test code step")
		require.NoError(t, err, out)
		out, err = w.run(w.repo, "task", "report", "T-OK", "dev", "OK", "--file", ans)
		require.NoError(t, err, out)
		out, err = w.run(w.repo, "task", "advance", "T-OK")
		require.NoError(t, err, out)
		assert.Contains(t, out, "workflow-file")
		assert.Contains(t, out, "coded.js")
		assert.Contains(t, out, "workflow-digest")
		assert.Contains(t, out, "sdk-version")
		assert.Contains(t, out, "hello from code step")
		assert.Contains(t, out, "step: done")
	})

	t.Run("program outside allowed-programs is refused naming program and key", func(t *testing.T) {
		w := workspace(t, "", "allowed-programs: [git]\n")
		writeWorkflow(t, w.repo, "blocked", `
const { StateMachine, State, Role } = require("lgtm");
const dev = new Role("dev");
exports.description = "Blocked code step";
exports.workflow = () => {
  const sm = new StateMachine("blocked");
  sm.addState("start", new State(dev.task("go").addOutcome("OK", "ok")));
  sm.addState("run", State.code(async (task, sh) => {
    await sh("printf", ["nope"]);
    return "DONE";
  }).addOutcome("DONE", "ok"));
  sm.addExit("done");
  sm.setStartState("start");
  sm.addTransition("start", "run", "OK");
  sm.addTransition("run", "done", "DONE");
  return sm;
};
`)
		out, err := w.run(w.repo, "run", "start")
		require.NoError(t, err, out)
		out, err = w.run(w.repo, "task", "create", "T-1", "--workflow", "blocked", "--reason", "check block")
		require.NoError(t, err, out)
		out, err = w.run(w.repo, "task", "report", "T-1", "dev", "OK", "--file", writeAnswerFile(t, "ok\n"))
		require.NoError(t, err, out)
		out, err = w.run(w.repo, "task", "advance", "T-1")
		require.Error(t, err)
		assert.Contains(t, out, "printf")
		assert.Contains(t, out, "allowed-programs")
	})

	t.Run("allowed-programs in repository lgtm.yaml is refused", func(t *testing.T) {
		w := workspace(t, "allowed-programs: [git]\n", "")

		out, err := w.run(w.repo, "config")
		require.Error(t, err)
		assert.Contains(t, out, "allowed-programs may only be set in personal or local settings")
	})
}

func TestWorkflowWalkPrintsBriefsTransitionsAndDryRunCommandsWithoutExecuting(t *testing.T) {
	w := workspace(t, "", "")
	marker := filepath.Join(t.TempDir(), "walk-side-effect")
	writeWorkflow(t, w.repo, "walkme", `
const { StateMachine, State, Role } = require("lgtm");
const dev = new Role("dev", (b) => b.say("do the work"));
exports.description = "Walkable workflow";
exports.workflow = () => {
  const sm = new StateMachine("walkme");
  sm.addState("prep", State.code(async (task, sh) => {
    await sh("touch", [`+"`"+filepath.ToSlash(marker)+"`"+`]);
    return "OK";
  }).addOutcome("OK", "ready"));
  sm.addState("work", new State(dev.task("build it").addOutcome("DONE", "built")));
  sm.addExit("done");
  sm.setStartState("prep");
  sm.addTransition("prep", "work", "OK");
  sm.addTransition("work", "done", "DONE");
  return sm;
};
`)

	out, err := w.run(w.repo, "workflow", "walk", "walkme", "DONE")
	require.NoError(t, err, out)
	assert.NoFileExists(t, marker, "workflow walk must not execute code step commands")
	assert.Contains(t, out, "touch")
	assert.Contains(t, out, "do the work")
	assert.Contains(t, out, "build it")
	assert.Contains(t, out, "done")
}

func TestLegacyPipelineKeyAndUnknownHarnessAreRefused(t *testing.T) {
	w := workspace(t, "pipeline:\n  initial: a\n  states:\n    a: {on: {DONE: b}}\n    b: {type: final}\n", "")
	out, err := w.run(w.repo, "config")
	require.Error(t, err)
	assert.Contains(t, out, "pipeline")

	w2 := workspace(t, "harnesses:\n  qa: unknown-driver\n", "")
	out, err = w2.run(w2.repo, "config")
	require.Error(t, err)
	assert.Contains(t, out, "unknown-driver")
}

func TestCheckMarksUnlimitedLoopWithWarningAndRunsWorkflowChecks(t *testing.T) {
	w := workspace(t, "", "allowed-programs: [git]\n")
	writeWorkflow(t, w.repo, "looped", `
const { StateMachine, State, Role } = require("lgtm");
const dev = new Role("dev");
exports.description = "Unlimited loop workflow";
exports.workflow = () => {
  const sm = new StateMachine("looped");
  sm.addCheck("git", "git", ["--version"]);
  sm.addState("a", new State(dev.task("work").addOutcome("LOOP", "again").addOutcome("DONE", "done")));
  sm.addExit("done");
  sm.setStartState("a");
  sm.addTransition("a", "a", "LOOP");
  sm.addTransition("a", "done", "DONE");
  return sm;
};
`)

	out, err := w.run(w.repo, "check", "looped")
	require.NoError(t, err, out)
	assert.Contains(t, out, "WARN")
	assert.Contains(t, out, "may not end")
	assert.Contains(t, out, "git")
}

func TestReferenceWorkflowPassesCheckInIsolatedRepo(t *testing.T) {
	w := workspace(t, "", "")
	srcDir, err := filepath.Abs(filepath.Join("..", "..", "skills", "setup-lgtm", "workflows"))
	require.NoError(t, err)
	entries, err := os.ReadDir(srcDir)
	require.NoError(t, err)
	dstDir := filepath.Join(w.repo, "lgtm", "workflows")
	require.NoError(t, os.MkdirAll(dstDir, 0o755))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(srcDir, e.Name()))
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(dstDir, e.Name()), data, 0o644))
	}

	out, err := w.run(w.repo, "check")
	require.NoError(t, err, out)
}
