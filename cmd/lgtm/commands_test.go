package main_test

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

const missingProgram = "lgtm-no-such-program-for-tests"

type commandSpace struct {
	env
	helper string
	marker string
}

func newCommandSpace(t *testing.T, allowed ...string) commandSpace {
	t.Helper()
	helper := buildTestCmd(t)
	names := []string{strconv.Quote(helper)}
	for _, a := range allowed {
		names = append(names, strconv.Quote(a))
	}
	w := workspace(t, "", "allowed-programs: ["+strings.Join(names, ", ")+"]\n")
	return commandSpace{env: w, helper: helper, marker: filepath.Join(t.TempDir(), "marker")}
}

func (c commandSpace) js() string {
	return "const HELPER = " + strconv.Quote(c.helper) + ";\nconst MARKER = " + strconv.Quote(c.marker) + ";\n"
}

func (c commandSpace) ran(t *testing.T) int {
	t.Helper()
	data, err := os.ReadFile(c.marker)
	if os.IsNotExist(err) {
		return 0
	}
	require.NoError(t, err)
	return strings.Count(string(data), "ran")
}

func decodeView(t *testing.T, out string) parsedTaskView {
	t.Helper()
	var v parsedTaskView
	require.NoError(t, yaml.Unmarshal([]byte(out), &v), out)
	return v
}

func TestCommandOutputIsAFileWithExitCodeStdoutAndStderrAndANonZeroExitIsData(t *testing.T) {
	c := newCommandSpace(t)
	writeWorkflow(t, c.repo, "cmd", c.js()+`
const { Workflow, Step, Role } = require("lgtm");
const dev = new Role("dev", (b) => b.addCommand(HELPER, ["-out", "out text\n", "-err", "err text\n", "-exit", "3", "-append", MARKER]));
exports.description = "A step with a command";
exports.workflow = () => {
  const wf = new Workflow("cmd");
  wf.addStep("build", new Step(dev.slot("judge the result").addOutcome("DONE", "done")));
  wf.addExit("done");
  wf.setStartStep("build");
  wf.addTransition("build", "done", "DONE");
  return wf;
};
`)
	startRun(t, c.env)

	out, err := c.run(c.repo, "task", "create", "T-1", "--workflow", "cmd", "--reason", "command")
	require.NoError(t, err, "a non-zero exit code is data and does not block the step:\n"+out)
	view := decodeView(t, out)
	assert.Equal(t, "build", view.Step)
	require.Len(t, view.Launches, 1)
	require.Len(t, view.Launches[0].Commands, 1)

	file := view.Launches[0].Commands[0]
	assert.True(t, filepath.IsAbs(file), file)
	assert.Equal(t, filepath.Join(c.repo, ".lgtm", "tasks", "T-1", "commands", "build"), filepath.Dir(file))
	log := readCommandLog(t, file)
	assert.Equal(t, c.helper, log.Program)
	assert.Equal(t, []string{"-out", "out text\n", "-err", "err text\n", "-exit", "3", "-append", c.marker}, log.Args)
	require.NotNil(t, log.ExitCode)
	assert.Equal(t, 3, *log.ExitCode)
	assert.Equal(t, "out text", strings.TrimSpace(log.Stdout))
	assert.Equal(t, "err text", strings.TrimSpace(log.Stderr))
	assert.Equal(t, filepath.Clean(c.repo), filepath.Clean(log.Cwd), "with no worktree a command runs in the repository")

	shown := showTask(t, c.env, "T-1")
	require.Len(t, shown.Launches, 1)
	assert.Equal(t, view.Launches[0].Commands, shown.Launches[0].Commands)
	out, err = c.run(c.repo, "task", "relaunch", "T-1", "dev")
	require.NoError(t, err, out)
	assert.Equal(t, 1, c.ran(t), "show and relaunch print the same files and run nothing again")

	out, err = c.run(c.repo, "task", "report", "T-1", "dev", "DONE", "--file", writeAnswerFile(t, "judged\n"))
	require.NoError(t, err, out)
	out, err = c.run(c.repo, "task", "advance", "T-1")
	require.NoError(t, err, out)
	assert.Equal(t, "done", decodeView(t, out).Step)
}

func TestCommandRunsInTheWorktreeWhenItExistsAndInTheRepositoryOtherwise(t *testing.T) {
	source := func(c commandSpace, worktree string) string {
		return c.js() + `
const { Workflow, Step, Role } = require("lgtm");
const dev = new Role("dev", (b) => b.addCommand(HELPER, ["-out", "here"]));
exports.description = "Command working directory";
exports.workflow = () => {
  const wf = new Workflow("cwd");
  wf.setWorktree(() => ` + strconv.Quote(worktree) + `);
  wf.addStep("build", new Step(dev.slot("go").addOutcome("DONE", "done")));
  wf.addExit("done");
  wf.setStartStep("build");
  wf.addTransition("build", "done", "DONE");
  return wf;
};
`
	}
	cwdOf := func(t *testing.T, c commandSpace) string {
		t.Helper()
		out, err := c.run(c.repo, "task", "create", "T-1", "--workflow", "cwd", "--reason", "cwd")
		require.NoError(t, err, out)
		view := decodeView(t, out)
		require.Len(t, view.Launches, 1)
		require.Len(t, view.Launches[0].Commands, 1)
		return filepath.Clean(readCommandLog(t, view.Launches[0].Commands[0]).Cwd)
	}

	t.Run("the worktree exists", func(t *testing.T) {
		c := newCommandSpace(t)
		worktree, err := filepath.EvalSymlinks(t.TempDir())
		require.NoError(t, err)
		writeWorkflow(t, c.repo, "cwd", source(c, worktree))
		startRun(t, c.env)
		assert.Equal(t, filepath.Clean(worktree), cwdOf(t, c))
	})

	t.Run("the worktree does not exist", func(t *testing.T) {
		c := newCommandSpace(t)
		writeWorkflow(t, c.repo, "cwd", source(c, filepath.Join(c.repo, "no-such-worktree")))
		startRun(t, c.env)
		assert.Equal(t, filepath.Clean(c.repo), cwdOf(t, c))
	})
}

func TestTheSameCommandOfTwoSlotsRunsOnceAndBothBriefsListItsFile(t *testing.T) {
	c := newCommandSpace(t)
	writeWorkflow(t, c.repo, "twice", c.js()+`
const { Workflow, Step, Role } = require("lgtm");
const shared = ["-out", "shared", "-append", MARKER];
const a = new Role("alpha", (b) => b.addCommand(HELPER, shared));
const b = new Role("beta", (b) => b.addCommand(HELPER, shared));
exports.description = "One command, two slots";
exports.workflow = () => {
  const wf = new Workflow("twice");
  wf.addStep("work", new Step(
    a.slot((br) => br.addCommand(HELPER, shared)).addOutcome("DONE", "done"),
    b.slot("go").addOutcome("DONE", "done")
  ));
  wf.addExit("done");
  wf.setStartStep("work");
  wf.addTransition("work", "done", (r) => r.all("DONE"));
  return wf;
};
`)
	startRun(t, c.env)

	out, err := c.run(c.repo, "task", "create", "T-1", "--workflow", "twice", "--reason", "dedup")
	require.NoError(t, err, out)
	by := launchesBySlot(t, out)

	require.Len(t, by["alpha"].Commands, 1)
	assert.Equal(t, by["alpha"].Commands, by["beta"].Commands)
	assert.Equal(t, 1, c.ran(t), "an identical command of one step runs once")
	files, err := os.ReadDir(filepath.Dir(by["alpha"].Commands[0]))
	require.NoError(t, err)
	assert.Len(t, files, 1)
}

func TestCommandOutsideAllowedProgramsIsRefusedLeavingTheTaskOnItsStepAndRunningNothing(t *testing.T) {
	for _, tc := range []struct {
		name    string
		program string
		allowed []string
		want    string
	}{
		{"a program that is not allowed", "git", nil, "allowed-programs"},
		{"a program that is not found", missingProgram, []string{missingProgram}, missingProgram},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newCommandSpace(t, tc.allowed...)
			writeWorkflow(t, c.repo, "refused", c.js()+`
const { Workflow, Step, Role } = require("lgtm");
const dev = new Role("dev");
const verifier = new Role("verifier", (b) => {
  b.addCommand(HELPER, ["-append", MARKER]);
  b.addCommand(`+strconv.Quote(tc.program)+`, ["--version"]);
});
exports.description = "A refused command";
exports.workflow = () => {
  const wf = new Workflow("refused");
  wf.addStep("work", new Step(dev.slot("go").addOutcome("DONE", "done")));
  wf.addStep("verify", new Step(verifier.slot("check it").addOutcome("DONE", "done")));
  wf.addExit("done");
  wf.setStartStep("work");
  wf.addTransition("work", "verify", "DONE");
  wf.addTransition("verify", "done", "DONE");
  return wf;
};
`)
			startRun(t, c.env)
			out, err := c.run(c.repo, "task", "create", "T-1", "--workflow", "refused", "--reason", "refuse")
			require.NoError(t, err, out)
			out, err = c.run(c.repo, "task", "report", "T-1", "dev", "DONE", "--file", writeAnswerFile(t, "done\n"))
			require.NoError(t, err, out)

			out, err = c.run(c.repo, "task", "advance", "T-1")
			require.Error(t, err, out)
			assert.Contains(t, out, tc.program, "the error names the program")
			assert.Contains(t, out, tc.want)
			assert.Equal(t, 0, c.ran(t), "an earlier command of the same step must not run before the refusal")
			assert.Equal(t, "work", showTask(t, c.env, "T-1").Step, "the task stays on its previous step")
		})
	}

	t.Run("allowing the program lets the same advance go through and run both commands", func(t *testing.T) {
		c := newCommandSpace(t)
		writeWorkflow(t, c.repo, "refused", c.js()+`
const { Workflow, Step, Role } = require("lgtm");
const dev = new Role("dev");
const verifier = new Role("verifier", (b) => {
  b.addCommand(HELPER, ["-append", MARKER]);
  b.addCommand("git", ["--version"]);
});
exports.description = "A refused command";
exports.workflow = () => {
  const wf = new Workflow("refused");
  wf.addStep("work", new Step(dev.slot("go").addOutcome("DONE", "done")));
  wf.addStep("verify", new Step(verifier.slot("check it").addOutcome("DONE", "done")));
  wf.addExit("done");
  wf.setStartStep("work");
  wf.addTransition("work", "verify", "DONE");
  wf.addTransition("verify", "done", "DONE");
  return wf;
};
`)
		startRun(t, c.env)
		out, err := c.run(c.repo, "task", "create", "T-1", "--workflow", "refused", "--reason", "refuse")
		require.NoError(t, err, out)
		out, err = c.run(c.repo, "task", "report", "T-1", "dev", "DONE", "--file", writeAnswerFile(t, "done\n"))
		require.NoError(t, err, out)
		_, err = c.run(c.repo, "task", "advance", "T-1")
		require.Error(t, err)

		local := "allowed-programs: [" + strconv.Quote(c.helper) + ", git]\n"
		require.NoError(t, os.WriteFile(filepath.Join(c.repo, "lgtm.local.yaml"), []byte(local), 0o644))
		out, err = c.run(c.repo, "task", "advance", "T-1")
		require.NoError(t, err, out)
		view := decodeView(t, out)
		assert.Equal(t, "verify", view.Step)
		require.Len(t, view.Launches, 1)
		assert.Len(t, view.Launches[0].Commands, 2)
		assert.Equal(t, 1, c.ran(t))
	})
}

func TestCommandOfTheFirstStepIsRefusedAtTaskCreateWithoutCreatingTheTask(t *testing.T) {
	c := newCommandSpace(t)
	writeWorkflow(t, c.repo, "first", c.js()+`
const { Workflow, Step, Role } = require("lgtm");
const dev = new Role("dev", (b) => {
  b.addCommand(HELPER, ["-append", MARKER]);
  b.addCommand("git", ["--version"]);
});
exports.description = "A refused command at the start";
exports.workflow = () => {
  const wf = new Workflow("first");
  wf.addStep("work", new Step(dev.slot("go").addOutcome("DONE", "done")));
  wf.addExit("done");
  wf.setStartStep("work");
  wf.addTransition("work", "done", "DONE");
  return wf;
};
`)
	startRun(t, c.env)

	out, err := c.run(c.repo, "task", "create", "T-1", "--workflow", "first", "--reason", "refuse")
	require.Error(t, err, out)
	assert.Contains(t, out, "git")
	assert.Equal(t, 0, c.ran(t))
	out, err = c.run(c.repo, "task", "show", "T-1")
	require.Error(t, err, "no task was created:\n"+out)
}

func TestCommandWorksAtAGateAndItsOutputIsListedWithTheGate(t *testing.T) {
	c := newCommandSpace(t)
	writeWorkflow(t, c.repo, "gated", c.js()+`
const { Workflow, Step, Gate, Role } = require("lgtm");
const dev = new Role("dev");
exports.description = "A command at a gate";
exports.workflow = () => {
  const wf = new Workflow("gated");
  wf.addStep("work", new Step(dev.slot("go").addOutcome("DONE", "done")));
  wf.addStep("gate", new Gate((b) => {
    b.addInstruction("look at the result");
    b.addCommand(HELPER, ["-out", "gate out\n", "-exit", "2", "-append", MARKER]);
  }).addOutcome("PASS", "ship"));
  wf.addExit("done");
  wf.setStartStep("work");
  wf.addTransition("work", "gate", "DONE");
  wf.addTransition("gate", "done", "PASS");
  return wf;
};
`)
	startRun(t, c.env)
	out, err := c.run(c.repo, "task", "create", "T-1", "--workflow", "gated", "--reason", "gate command")
	require.NoError(t, err, out)
	assert.Equal(t, 0, c.ran(t), "the command runs when its step is entered, not before")
	out, err = c.run(c.repo, "task", "report", "T-1", "dev", "DONE", "--file", writeAnswerFile(t, "done\n"))
	require.NoError(t, err, out)

	out, err = c.run(c.repo, "task", "advance", "T-1")
	require.NoError(t, err, out)
	view := decodeView(t, out)
	assert.Equal(t, "gate", view.Kind)
	require.Len(t, view.Commands, 1)
	log := readCommandLog(t, view.Commands[0])
	assert.Equal(t, "gate out", strings.TrimSpace(log.Stdout))
	require.NotNil(t, log.ExitCode)
	assert.Equal(t, 2, *log.ExitCode)
	assert.Equal(t, 1, c.ran(t))
}

func collectStrings(v any, into *[]string) {
	switch x := v.(type) {
	case string:
		*into = append(*into, x)
	case []any:
		for _, e := range x {
			collectStrings(e, into)
		}
	case map[string]any:
		for _, e := range x {
			collectStrings(e, into)
		}
	}
}

func TestWorkflowWalkRecordsTheCommandsOfAStepAndRunsNothing(t *testing.T) {
	c := newCommandSpace(t)
	writeWorkflow(t, c.repo, "walkme", c.js()+`
const { Workflow, Step, Role } = require("lgtm");
const dev = new Role("dev", (b) => b.addCommand(HELPER, ["-append", MARKER]));
exports.description = "Walkable workflow with a command";
exports.workflow = () => {
  const wf = new Workflow("walkme");
  wf.addStep("work", new Step(dev.slot("build it").addOutcome("DONE", "built")));
  wf.addExit("done");
  wf.setStartStep("work");
  wf.addTransition("work", "done", "DONE");
  return wf;
};
`)

	out, err := c.run(c.repo, "workflow", "walk", "walkme", "DONE")
	require.NoError(t, err, out)
	assert.Equal(t, 0, c.ran(t), "walk runs no command")
	assert.NoDirExists(t, filepath.Join(c.repo, ".lgtm", "tasks"), "and writes no output files")

	var doc any
	require.NoError(t, yaml.Unmarshal([]byte(out), &doc), out)
	var all []string
	collectStrings(doc, &all)
	assert.Contains(t, all, c.helper, "the brief lists the program")
	assert.Contains(t, all, "-append")
	assert.Contains(t, all, "build it")
}

func TestCheckVerifiesTheProgramsOfTheCommandsOfTheFirstRoundAndRunsNothing(t *testing.T) {
	workflowOf := func(c commandSpace, program string) string {
		return c.js() + `
const { Workflow, Step, Role } = require("lgtm");
const dev = new Role("dev", (b) => {
  b.addCommand(HELPER, ["-append", MARKER]);
  b.addCommand(` + strconv.Quote(program) + `);
});
exports.description = "Commands to check";
exports.workflow = () => {
  const wf = new Workflow("probed");
  wf.addStep("work", new Step(dev.slot("go").addOutcome("DONE", "done")));
  wf.addExit("done");
  wf.setStartStep("work");
  wf.addTransition("work", "done", "DONE");
  return wf;
};
`
	}

	t.Run("a program that is not in allowed-programs", func(t *testing.T) {
		c := newCommandSpace(t)
		writeWorkflow(t, c.repo, "probed", workflowOf(c, "git"))
		out, err := c.run(c.repo, "check", "probed")
		require.Error(t, err, out)
		assert.Contains(t, failLines(out), "git")
		assert.Equal(t, 0, c.ran(t))
	})

	t.Run("a program that is allowed but is not on PATH", func(t *testing.T) {
		c := newCommandSpace(t, missingProgram)
		writeWorkflow(t, c.repo, "probed", workflowOf(c, missingProgram))
		out, err := c.run(c.repo, "check", "probed")
		require.Error(t, err, out)
		assert.Contains(t, failLines(out), missingProgram)
		assert.Equal(t, 0, c.ran(t))
	})

	t.Run("programs that are allowed and found pass without running", func(t *testing.T) {
		c := newCommandSpace(t, "git")
		writeWorkflow(t, c.repo, "probed", workflowOf(c, "git"))
		out, err := c.run(c.repo, "check", "probed")
		require.NoError(t, err, out)
		assert.Equal(t, 0, c.ran(t), "check changes nothing")
	})
}
