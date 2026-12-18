package workflow_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/repo"
	"github.com/hakastein/lgtm/internal/workflow"
)

func buildInline(t *testing.T, src string) (*workflow.Snapshot, error) {
	t.Helper()
	fsys := fstest.MapFS{
		"wf.js": &fstest.MapFile{Data: []byte(src)},
	}
	return workflow.Build(context.Background(), fsys, "wf.js")
}

func mustBuild(t *testing.T, src string) *workflow.Snapshot {
	t.Helper()
	snap, err := buildInline(t, src)
	require.NoError(t, err)
	return snap
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(repo.CleanGitEnv(os.Environ()), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
	return strings.TrimRight(string(out), "\r\n")
}

func buildTestCmd(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join(dir, "main.go")
	const code = `package main

import (
	"flag"
	"fmt"
	"os"
)

func main() {
	out := flag.String("out", "", "")
	errOut := flag.String("err", "", "")
	envKey := flag.String("env", "", "")
	code := flag.Int("exit", 0, "")
	flag.Parse()
	if *envKey != "" {
		fmt.Fprint(os.Stdout, os.Getenv(*envKey))
	}
	if *out != "" {
		fmt.Fprint(os.Stdout, *out)
	}
	if *errOut != "" {
		fmt.Fprint(os.Stderr, *errOut)
	}
	os.Exit(*code)
}
`
	require.NoError(t, os.WriteFile(src, []byte(code), 0o644))
	bin := filepath.Join(dir, "testcmd")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	cmd := exec.Command("go", "build", "-o", bin, src)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
	return bin
}

func TestCheckSDKVersionRefusesLegacyAndUnsupportedVersions(t *testing.T) {
	assert.NoError(t, workflow.CheckSDKVersion(workflow.SDKVersion))

	legacy := workflow.CheckSDKVersion(0)
	require.Error(t, legacy)
	assert.Contains(t, legacy.Error(), "YAML pipeline")

	future := workflow.CheckSDKVersion(workflow.SDKVersion + 5)
	require.Error(t, future)
	assert.Contains(t, future.Error(), "SDK")
}

func TestBuildConstructsGraphWithNestedMachinesCodeOwnerAndChecks(t *testing.T) {
	snap := mustBuild(t, `
const { StateMachine, State, Role, limit, REROUTED } = require("lgtm");

const worker = new Role("worker", (b) => b.read("worker.md"));
const checker = new Role("checker");

exports.description = "Two-phase build and check workflow";
exports.workflow = () => {
  const build = new StateMachine("build");
  build.addState("code", new State(
    worker.task("implement").addOutcome("DONE", "implementation ready")
  ));
  build.addState("verify", new State(
    checker.task("check").addOutcome("PASS", "ok").addOutcome("FAIL", "needs work")
  ));
  build.addExit("passed");
  build.addExit("stuck");
  build.setStartState("code");
  build.addTransition("code", "verify", "DONE");
  build.addTransition("verify", "passed", "PASS");
  build.addTransition("verify", "code", "FAIL", limit(2));
  build.addTransition("verify", "stuck", "FAIL");

  const sm = new StateMachine("feature");
  sm.setWorktree(".wt/{id}");
  sm.addCheck("git", "git", ["--version"]);
  sm.addState("prep", State.code(async () => "OK").addOutcome("OK", "ready"));
  sm.addState("build", build);
  sm.addState("gate", State.owner("decide").addOutcome("RETRY", "try again").addOutcome(REROUTED, "pick another"));
  sm.addExit("done");
  sm.addExit(REROUTED);
  sm.setStartState("prep");
  sm.addTransition("prep", "build", "OK");
  sm.addTransition("build", "done", "passed");
  sm.addTransition("build", "gate", "stuck");
  sm.addTransition("gate", "build", "RETRY");
  sm.addTransition("gate", REROUTED, REROUTED);
  return sm;
};
`)

	assert.Equal(t, workflow.SDKVersion, snap.SDKVersion)
	assert.Equal(t, "Two-phase build and check workflow", snap.Description)
	assert.NotEmpty(t, snap.Digest)
	assert.Contains(t, snap.Modules, "wf.js")
	assert.Equal(t, "prep", snap.Graph.StartState)
	assert.Empty(t, snap.Graph.Unlimited())
	assert.True(t, snap.Graph.InMachine("code", "build"))
	assert.True(t, snap.Graph.InMachine("verify", "build"))
	assert.False(t, snap.Graph.InMachine("gate", "build"))
	assert.Len(t, snap.Graph.Checks, 1)
	assert.Equal(t, workflow.CheckSpec{Name: "git", Program: "git", Args: []string{"--version"}}, snap.Graph.Checks[0])

	gate, ok := snap.Graph.State("gate")
	require.True(t, ok)
	assert.Equal(t, workflow.KindOwner, gate.Kind)
	prep, ok := snap.Graph.State("prep")
	require.True(t, ok)
	assert.Equal(t, workflow.KindCode, prep.Kind)
}

func TestBuildErrorsNameWorkflowFileAndLineAndNeverLeakDriver(t *testing.T) {
	t.Run("misspelt transition target reports file and line", func(t *testing.T) {
		_, err := buildInline(t, `const { StateMachine, State, Role } = require("lgtm");
const dev = new Role("dev");
exports.description = "broken target";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("work", new State(dev.task().addOutcome("DONE", "done")));
  sm.addExit("done");
  sm.setStartState("work");
  sm.addTransition("work", "dnoe", "DONE");
  return sm;
};
`)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "wf.js")
		assert.Contains(t, err.Error(), ":9")
		assert.NotContains(t, err.Error(), "__lgtm_driver__")
	})

	t.Run("missing workflow export names workflow file and not driver", func(t *testing.T) {
		_, err := buildInline(t, `exports.description = "no workflow fn";`)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "wf.js")
		assert.NotContains(t, err.Error(), "__lgtm_driver__")
	})

	t.Run("non-StateMachine return names workflow file and not driver", func(t *testing.T) {
		_, err := buildInline(t, `
exports.description = "bad return";
exports.workflow = () => ({ not: "a machine" });
`)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "wf.js")
		assert.NotContains(t, err.Error(), "__lgtm_driver__")
	})

	t.Run("node fs is not available in workflow sandbox", func(t *testing.T) {
		_, err := buildInline(t, `
const fs = require("fs");
const { StateMachine, State, Role } = require("lgtm");
const r = new Role("r");
exports.description = "tries node fs";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("a", new State(r.task().addOutcome("DONE", "ok")));
  sm.addExit("done");
  sm.setStartState("a");
  sm.addTransition("a", "done", "DONE");
  return sm;
};
`)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "fs")
		assert.NotContains(t, err.Error(), "__lgtm_driver__")
	})
}

func TestBuildRefusesInvalidGraphsAndCallSiteViolations(t *testing.T) {
	for name, src := range map[string]string{
		"no start state": `
const { StateMachine, State, Role } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("a", new State(r.task().addOutcome("DONE", "ok")));
  sm.addExit("done");
  sm.addTransition("a", "done", "DONE");
  return sm;
};`,
		"no exit": `
const { StateMachine, State, Role } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("a", new State(r.task().addOutcome("LOOP", "again")));
  sm.setStartState("a");
  sm.addTransition("a", "a", "LOOP");
  return sm;
};`,
		"unreachable step": `
const { StateMachine, State, Role } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("a", new State(r.task().addOutcome("DONE", "ok")));
  sm.addState("orphan", new State(r.task().addOutcome("DONE", "ok")));
  sm.addExit("done");
  sm.setStartState("a");
  sm.addTransition("a", "done", "DONE");
  sm.addTransition("orphan", "done", "DONE");
  return sm;
};`,
		"step reaching no exit": `
const { StateMachine, State, Role } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("a", new State(r.task().addOutcome("DONE", "ok").addOutcome("TRAP", "stuck")));
  sm.addState("trap", new State(r.task().addOutcome("STAY", "forever")));
  sm.addExit("done");
  sm.setStartState("a");
  sm.addTransition("a", "done", "DONE");
  sm.addTransition("a", "trap", "TRAP");
  sm.addTransition("trap", "trap", "STAY");
  return sm;
};`,
		"transition on undeclared outcome": `
const { StateMachine, State, Role } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("a", new State(r.task().addOutcome("DONE", "ok")));
  sm.addExit("done");
  sm.setStartState("a");
  sm.addTransition("a", "done", "DONE");
  sm.addTransition("a", "done", "GHOST");
  return sm;
};`,
		"declared outcome without transition": `
const { StateMachine, State, Role } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("a", new State(r.task().addOutcome("DONE", "ok").addOutcome("FAIL", "bad")));
  sm.addExit("done");
  sm.setStartState("a");
  sm.addTransition("a", "done", "DONE");
  return sm;
};`,
		"static outcome on multi-assignment step with disjoint outcome sets": `
const { StateMachine, State, Role } = require("lgtm");
const dev = new Role("dev");
const rev = new Role("rev");
exports.description = "x";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("pair", new State(
    dev.task().addOutcome("DONE", "built"),
    rev.task().addOutcome("PASS", "ok").addOutcome("FAIL", "bad")
  ));
  sm.addExit("done");
  sm.setStartState("pair");
  sm.addTransition("pair", "done", "PASS");
  sm.addTransition("pair", "done", (r) => r.of(dev).all("DONE") && r.of(rev).any("FAIL"));
  return sm;
};`,
		"predicate referencing undeclared outcome": `
const { StateMachine, State, Role } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("a", new State(r.task().addOutcome("CLEAN", "ok")));
  sm.addExit("done");
  sm.setStartState("a");
  sm.addTransition("a", "done", (res) => res.all("CLEAN") || res.any("BOGUS"));
  return sm;
};`,
		"predicate catching SDK validation error for undeclared outcome": `
const { StateMachine, State, Role } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("a", new State(r.task().addOutcome("PASS", "ok").addOutcome("FAIL", "bad")));
  sm.addExit("done");
  sm.addExit("failed");
  sm.setStartState("a");
  sm.addTransition("a", "done", (res) => {
    try {
      return res.any("PASSED");
    } catch (_e) {
      return false;
    }
  });
  sm.addTransition("a", "done", "PASS");
  sm.addTransition("a", "failed", "FAIL");
  return sm;
};`,
		"predicate referencing unknown slot or role": `
const { StateMachine, State, Role } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("a", new State(r.task().addOutcome("DONE", "ok")));
  sm.addExit("done");
  sm.setStartState("a");
  sm.addTransition("a", "done", (res) => res.of("nobody").all("DONE"));
  return sm;
};`,
		"results.none alone does not cover the negated outcome": `
const { StateMachine, State, Role } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("a", new State(r.task().addOutcome("CLEAN", "ok").addOutcome("FOUND", "bug")));
  sm.addExit("done");
  sm.setStartState("a");
  sm.addTransition("a", "done", (res) => res.none("FOUND"));
  return sm;
};`,
		"results.any alone does not cover other declared outcomes via mixed multiplicity-2 pairs": `
const { StateMachine, State, Role } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("a", new State(r.task().addOutcome("PASS", "ok").addOutcome("FAIL", "bad")));
  sm.addExit("done");
  sm.setStartState("a");
  sm.addTransition("a", "done", (res) => res.any("PASS"));
  return sm;
};`,
		"path to rerouted exit without rerouted outcome": `
const { StateMachine, State, Role, REROUTED } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("a", new State(r.task().addOutcome("DONE", "ok")));
  sm.addExit(REROUTED);
  sm.setStartState("a");
  sm.addTransition("a", REROUTED, "DONE");
  return sm;
};`,
		"count >= 3 predicate targeting rerouted when REROUTED is not declared": `
const { StateMachine, State, Role, REROUTED } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("a", new State(r.task().addOutcome("PASS", "ok").addOutcome("FAIL", "bad")));
  sm.addExit("done");
  sm.addExit(REROUTED);
  sm.setStartState("a");
  sm.addTransition("a", REROUTED, (res) => res.count("PASS") >= 3);
  sm.addTransition("a", "done", (res) => res.any("PASS") || res.any("FAIL"));
  return sm;
};`,
		"count >= 3 predicate targeting nested rerouted exit when REROUTED is not declared": `
const { StateMachine, State, Role, REROUTED } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sub = new StateMachine("sub");
  sub.addState("a", new State(r.task().addOutcome("PASS", "ok").addOutcome("FAIL", "bad")));
  sub.addExit("ok");
  sub.addExit(REROUTED);
  sub.setStartState("a");
  sub.addTransition("a", REROUTED, (res) => res.count("PASS") >= 3);
  sub.addTransition("a", "ok", (res) => res.any("PASS") || res.any("FAIL"));
  const sm = new StateMachine("wf");
  sm.addState("sub", sub);
  sm.addExit("done");
  sm.addExit(REROUTED);
  sm.setStartState("sub");
  sm.addTransition("sub", "done", "ok");
  sm.addTransition("sub", REROUTED, REROUTED);
  return sm;
};`,
		"static rerouted transition to non-rerouted exit": `
const { StateMachine, State, Role, REROUTED } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("a", new State(r.task().addOutcome(REROUTED, "switch")));
  sm.addExit("done");
  sm.setStartState("a");
  sm.addTransition("a", "done", REROUTED);
  return sm;
};`,
		"predicate rerouted transition to non-rerouted exit": `
const { StateMachine, State, Role, REROUTED } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("a", new State(r.task().addOutcome("DONE", "ok").addOutcome(REROUTED, "switch")));
  sm.addExit("done");
  sm.setStartState("a");
  sm.addTransition("a", "done", (res) => res.any(REROUTED));
  sm.addTransition("a", "done", (res) => res.all("DONE"));
  return sm;
};`,
		"outcomes-array predicate rerouted transition to non-rerouted exit": `
const { StateMachine, State, Role, REROUTED } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("a", new State(r.task().addOutcome("DONE", "ok").addOutcome(REROUTED, "switch")));
  sm.addExit("done");
  sm.setStartState("a");
  sm.addTransition("a", "done", (res) => res.outcomes.some((o) => o.outcome === REROUTED));
  sm.addTransition("a", "done", (res) => res.all("DONE"));
  return sm;
};`,
		"owner state with limit guard": `
const { StateMachine, State, limit } = require("lgtm");
exports.description = "x";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("ask", State.owner("ok?").addOutcome("YES", "yes"));
  sm.addExit("done");
  sm.setStartState("ask");
  sm.addTransition("ask", "done", "YES", limit(1));
  return sm;
};`,
		"role named default": `
const { StateMachine, State, Role } = require("lgtm");
const r = new Role("default");
exports.description = "x";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("a", new State(r.task().addOutcome("DONE", "ok")));
  sm.addExit("done");
  sm.setStartState("a");
  sm.addTransition("a", "done", "DONE");
  return sm;
};`,
		"slot ending in .md": `
const { StateMachine, State, Role } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("a", new State(r.task().as("notes.md").addOutcome("DONE", "ok")));
  sm.addExit("done");
  sm.setStartState("a");
  sm.addTransition("a", "done", "DONE");
  return sm;
};`,
		"CANNOT declared as outcome": `
const { StateMachine, State, Role } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("a", new State(r.task().addOutcome("CANNOT", "blocked")));
  sm.addExit("done");
  sm.setStartState("a");
  sm.addTransition("a", "done", "CANNOT");
  return sm;
};`,
		"reserved step name briefs": `
const { StateMachine, State, Role } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("briefs", new State(r.task().addOutcome("DONE", "ok")));
  sm.addExit("done");
  sm.setStartState("briefs");
  sm.addTransition("briefs", "done", "DONE");
  return sm;
};`,
		"duplicate state name across nested machines": `
const { StateMachine, State, Role } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sub = new StateMachine("sub");
  sub.addState("dup", new State(r.task().addOutcome("DONE", "ok")));
  sub.addExit("out");
  sub.setStartState("dup");
  sub.addTransition("dup", "out", "DONE");
  const sm = new StateMachine("wf");
  sm.addState("dup", new State(r.task().addOutcome("DONE", "ok")));
  sm.addState("sub", sub);
  sm.addExit("done");
  sm.setStartState("dup");
  sm.addTransition("dup", "sub", "DONE");
  sm.addTransition("sub", "done", "out");
  return sm;
};`,
		"unhandled nested machine exit": `
const { StateMachine, State, Role } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sub = new StateMachine("sub");
  sub.addState("a", new State(r.task().addOutcome("OK", "ok").addOutcome("FAIL", "no")));
  sub.addExit("ok");
  sub.addExit("fail");
  sub.setStartState("a");
  sub.addTransition("a", "ok", "OK");
  sub.addTransition("a", "fail", "FAIL");
  const sm = new StateMachine("wf");
  sm.addState("sub", sub);
  sm.addExit("done");
  sm.setStartState("sub");
  sm.addTransition("sub", "done", "ok");
  return sm;
};`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := buildInline(t, src)
			assert.Error(t, err)
		})
	}

	for name, tc := range map[string]struct {
		src      string
		wantLine bool
	}{
		"unreachable step": {
			src: `const { StateMachine, State, Role } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("a", new State(r.task().addOutcome("DONE", "ok")));
  sm.addState("orphan", new State(r.task().addOutcome("DONE", "ok")));
  sm.addExit("done");
  sm.setStartState("a");
  sm.addTransition("a", "done", "DONE");
  sm.addTransition("orphan", "done", "DONE");
  return sm;
};`,
			wantLine: true,
		},
		"step reaching no exit": {
			src: `const { StateMachine, State, Role } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("a", new State(r.task().addOutcome("DONE", "ok").addOutcome("TRAP", "stuck")));
  sm.addState("trap", new State(r.task().addOutcome("STAY", "forever")));
  sm.addExit("done");
  sm.setStartState("a");
  sm.addTransition("a", "done", "DONE");
  sm.addTransition("a", "trap", "TRAP");
  sm.addTransition("trap", "trap", "STAY");
  return sm;
};`,
			wantLine: true,
		},
		"no start state": {
			src: `const { StateMachine, State, Role } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("a", new State(r.task().addOutcome("DONE", "ok")));
  sm.addExit("done");
  sm.addTransition("a", "done", "DONE");
  return sm;
};`,
			wantLine: true,
		},
		"no exit": {
			src: `const { StateMachine, State, Role } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("a", new State(r.task().addOutcome("LOOP", "again")));
  sm.setStartState("a");
  sm.addTransition("a", "a", "LOOP");
  return sm;
};`,
			wantLine: true,
		},
		"duplicate state name across nested machines": {
			src: `const { StateMachine, State, Role } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sub = new StateMachine("sub");
  sub.addState("dup", new State(r.task().addOutcome("DONE", "ok")));
  sub.addExit("out");
  sub.setStartState("dup");
  sub.addTransition("dup", "out", "DONE");
  const sm = new StateMachine("wf");
  sm.addState("dup", new State(r.task().addOutcome("DONE", "ok")));
  sm.addState("sub", sub);
  sm.addExit("done");
  sm.setStartState("dup");
  sm.addTransition("dup", "sub", "DONE");
  sm.addTransition("sub", "done", "out");
  return sm;
};`,
			wantLine: true,
		},
	} {
		t.Run("location/"+name, func(t *testing.T) {
			_, err := buildInline(t, tc.src)
			require.Error(t, err)
			assert.Regexp(t, regexp.MustCompile(`wf\.js:[1-9][0-9]*`), err.Error(), "error must report workflow file and line")
			assert.NotContains(t, err.Error(), "__lgtm_driver__")
			assert.NotContains(t, err.Error(), "wf.js: wf.js:", "filename prefix must not be duplicated")
		})
	}

	t.Run("location/undeclared transition target state names missing state and line", func(t *testing.T) {
		_, err := buildInline(t, `const { StateMachine, State, Role } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("a", new State(r.task().addOutcome("DONE", "ok")));
  sm.addExit("done");
  sm.setStartState("a");
  sm.addTransition("a", "missing", "DONE");
  return sm;
};`)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "missing")
		assert.Regexp(t, regexp.MustCompile(`wf\.js:9\b`), err.Error())
		assert.NotContains(t, err.Error(), "__lgtm_driver__")
	})
}

func TestBuildAcceptsIndexedOutcomesAndMultiModelConsensusPredicates(t *testing.T) {
	t.Run("predicate indexing results.outcomes[0]", func(t *testing.T) {
		snap := mustBuild(t, `
const { StateMachine, State, Role } = require("lgtm");
const r = new Role("r");
exports.description = "indexed outcomes";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("check", new State(r.task().addOutcome("PASS", "ok").addOutcome("FAIL", "bad")));
  sm.addExit("done");
  sm.addExit("failed");
  sm.setStartState("check");
  sm.addTransition("check", "done", (res) => res.outcomes[0].outcome === "PASS");
  sm.addTransition("check", "failed", (res) => res.outcomes[0].outcome === "FAIL");
  return sm;
};
`)
		assert.Equal(t, "check", snap.Graph.StartState)
	})

	t.Run("multi-model consensus predicate count >= 2", func(t *testing.T) {
		snap := mustBuild(t, `
const { StateMachine, State, Role } = require("lgtm");
const r = new Role("reviewer");
exports.description = "consensus";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("review", new State(r.task().addOutcome("PASS", "ok").addOutcome("FAIL", "bad")));
  sm.addExit("done");
  sm.addExit("failed");
  sm.setStartState("review");
  sm.addTransition("review", "done", (res) => res.count("PASS") >= 2);
  sm.addTransition("review", "failed", (res) => res.any("FAIL") || res.count("PASS") < 2);
  return sm;
};
`)
		assert.Equal(t, "review", snap.Graph.StartState)
	})

	t.Run("multi-model consensus predicate count >= 3", func(t *testing.T) {
		snap := mustBuild(t, `
const { StateMachine, State, Role } = require("lgtm");
const r = new Role("reviewer");
exports.description = "consensus-3";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("review", new State(r.task().addOutcome("PASS", "ok").addOutcome("FAIL", "bad")));
  sm.addExit("done");
  sm.addExit("failed");
  sm.setStartState("review");
  sm.addTransition("review", "done", (res) => res.count("PASS") >= 3);
  sm.addTransition("review", "failed", (res) => res.any("FAIL") || res.count("PASS") < 3);
  return sm;
};
`)
		assert.Equal(t, "review", snap.Graph.StartState)
	})

	t.Run("cross-slot mixed-pair predicate with split rev and all-FAIL test", func(t *testing.T) {
		snap := mustBuild(t, `
const { StateMachine, State, Role } = require("lgtm");
const rev = new Role("rev");
const test = new Role("test");
exports.description = "cross-slot mixed pair";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("check", new State(
    rev.task().addOutcome("PASS", "ok").addOutcome("FAIL", "bad"),
    test.task().addOutcome("PASS", "ok").addOutcome("FAIL", "bad")
  ));
  sm.addExit("escalate");
  sm.addExit("done");
  sm.setStartState("check");
  sm.addTransition("check", "escalate", (r) => r.of("rev").any("PASS") && r.of("rev").any("FAIL") && r.of("test").all("FAIL"));
  sm.addTransition("check", "done", (r) => r.any("PASS") || r.any("FAIL"));
  return sm;
};
`)
		assert.Equal(t, "check", snap.Graph.StartState)
	})

	t.Run("two-slot mixed split predicate builds and evaluates", func(t *testing.T) {
		snap := mustBuild(t, `
const { StateMachine, State, Role } = require("lgtm");
const rev = new Role("rev");
const test = new Role("test");
exports.description = "two-slot mixed split";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("check", new State(
    rev.task().addOutcome("PASS", "ok").addOutcome("FAIL", "bad"),
    test.task().addOutcome("PASS", "ok").addOutcome("FAIL", "bad")
  ));
  sm.addExit("escalate");
  sm.addExit("done");
  sm.setStartState("check");
  sm.addTransition("check", "escalate", (r) => ["rev", "test"].every((s) => r.of(s).any("PASS") && r.of(s).any("FAIL")));
  sm.addTransition("check", "done", (r) => r.any("PASS") || r.any("FAIL"));
  return sm;
};
`)
		assert.Equal(t, "check", snap.Graph.StartState)
		ev, err := snap.Evaluate(context.Background(), "check", workflow.TaskContext{
			ID: "T-1", Workflow: "wf", Step: "check", Round: 1,
		}, []workflow.LaunchOutcome{
			{Slot: "rev", Role: "rev", Model: "m1", Outcome: "PASS"},
			{Slot: "rev", Role: "rev", Model: "m2", Outcome: "FAIL"},
			{Slot: "test", Role: "test", Model: "m1", Outcome: "PASS"},
			{Slot: "test", Role: "test", Model: "m2", Outcome: "FAIL"},
		}, nil)
		require.NoError(t, err)
		assert.Equal(t, "escalate", ev.Next)
	})

	t.Run("predicate calling outcomes.find after short-circuit guard", func(t *testing.T) {
		snap := mustBuild(t, `
const { StateMachine, State, Role } = require("lgtm");
const dev = new Role("dev");
exports.description = "find after any guard";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("work", new State(dev.task().addOutcome("PASS", "ok").addOutcome("FAIL", "bad")));
  sm.addExit("done");
  sm.addExit("failed");
  sm.setStartState("work");
  sm.addTransition("work", "failed", (r) => r.any("FAIL") && r.outcomes.find((o) => o.outcome === "FAIL").slot === "dev");
  sm.addTransition("work", "done", (r) => r.all("PASS"));
  return sm;
};
`)
		assert.Equal(t, "work", snap.Graph.StartState)
	})

	t.Run("split escalation alongside rerouted builds without falsely flagging escalation as reroute", func(t *testing.T) {
		snap := mustBuild(t, `
const { StateMachine, State, Role, REROUTED } = require("lgtm");
const rev = new Role("rev");
exports.description = "split escalation alongside rerouted";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("review", new State(
    rev.task()
      .addOutcome("PASS", "ok")
      .addOutcome("FAIL", "bad")
      .addOutcome(REROUTED, "switch")
  ));
  sm.addExit("done");
  sm.addExit("failed");
  sm.addExit("escalation");
  sm.addExit(REROUTED);
  sm.setStartState("review");
  sm.addTransition("review", REROUTED, (r) => r.any(REROUTED));
  sm.addTransition("review", "escalation", (r) => !r.all("PASS") && !r.all("FAIL"));
  sm.addTransition("review", "done", "PASS");
  sm.addTransition("review", "failed", "FAIL");
  return sm;
};
`)
		assert.Equal(t, "review", snap.Graph.StartState)
		ev, err := snap.Evaluate(context.Background(), "review", workflow.TaskContext{
			ID: "T-1", Workflow: "wf", Step: "review", Round: 1,
		}, []workflow.LaunchOutcome{
			{Slot: "rev", Role: "rev", Model: "m1", Outcome: "PASS"},
			{Slot: "rev", Role: "rev", Model: "m2", Outcome: "FAIL"},
		}, nil)
		require.NoError(t, err)
		assert.Equal(t, "escalation", ev.Next)
	})
}

func TestBuildAcceptsRuntimeTaskGuardWithoutExecutingItAtBuildTime(t *testing.T) {
	snap := mustBuild(t, `
const { StateMachine, State, Role } = require("lgtm");
const r = new Role("r");
exports.description = "runtime task guard";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("check", new State(r.task().addOutcome("CLEAN", "ok").addOutcome("FOUND", "bug")));
  sm.addState("fast", new State(r.task().addOutcome("DONE", "done")));
  sm.addExit("done");
  sm.setStartState("check");
  sm.addTransition("check", "fast", (res) => res.none("FOUND"), (task) => {
    if (!task || !task.id) throw new Error("must not run at build time");
    return task.get("skip") === "1";
  });
  sm.addTransition("check", "done", (res) => res.none("FOUND"));
  sm.addTransition("check", "fast", (res) => res.any("FOUND"));
  sm.addTransition("fast", "done", "DONE");
  return sm;
};
`)

	assert.Equal(t, "check", snap.Graph.StartState)
	ctx := context.Background()
	clean := []workflow.LaunchOutcome{{Slot: "r", Role: "r", Model: "m", Outcome: "CLEAN"}}

	withSkip, err := snap.Evaluate(ctx, "check", workflow.TaskContext{
		ID: "T-1", Workflow: "wf", Step: "check", Round: 1, Data: map[string]string{"skip": "1"},
	}, clean, nil)
	require.NoError(t, err)
	assert.Equal(t, "fast", withSkip.Next)
	require.Len(t, withSkip.Edges, 1)
	assert.Equal(t, 0, withSkip.Edges[0].TransitionIdx)

	withoutSkip, err := snap.Evaluate(ctx, "check", workflow.TaskContext{
		ID: "T-1", Workflow: "wf", Step: "check", Round: 1, Data: map[string]string{},
	}, clean, nil)
	require.NoError(t, err)
	assert.Equal(t, "done", withoutSkip.Next)
	require.Len(t, withoutSkip.Edges, 1)
	assert.Equal(t, 1, withoutSkip.Edges[0].TransitionIdx)

	noFallback := mustBuild(t, `
const { StateMachine, State, Role } = require("lgtm");
const r = new Role("r");
exports.description = "guarded with no fallback";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("check", new State(r.task().addOutcome("CLEAN", "ok")));
  sm.addExit("done");
  sm.setStartState("check");
  sm.addTransition("check", "done", "CLEAN", (task) => task.get("allow") === "1");
  return sm;
};
`)
	_, err = noFallback.Evaluate(ctx, "check", workflow.TaskContext{
		ID: "T-1", Workflow: "wf", Step: "check", Round: 1, Data: map[string]string{},
	}, clean, nil)
	require.Error(t, err, "unmatched guarded transition with no fallback must refuse with a reason")
	assert.Contains(t, err.Error(), "check")
}

func TestUnlimitedLoopBuildsIsReportedAndMarkedOnDiagram(t *testing.T) {
	snap := mustBuild(t, `
const { StateMachine, State, Role } = require("lgtm");
const dev = new Role("dev");
const rev = new Role("rev");
exports.description = "unlimited loop";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("code", new State(dev.task().addOutcome("DONE", "coded")));
  sm.addState("review", new State(rev.task().addOutcome("PASS", "ok").addOutcome("FIX", "fix")));
  sm.addExit("done");
  sm.setStartState("code");
  sm.addTransition("code", "review", "DONE");
  sm.addTransition("review", "code", "FIX");
  sm.addTransition("review", "done", "PASS");
  return sm;
};
`)

	loops := snap.Graph.Unlimited()
	require.Len(t, loops, 1)
	assert.Contains(t, loops[0], "code")
	assert.Contains(t, loops[0], "review")

	diagram := snap.Graph.Mermaid("", nil)
	assert.Contains(t, diagram, "flowchart")
	assert.Contains(t, diagram, "WARN")
	assert.Contains(t, diagram, "may not end")
	assert.Contains(t, diagram, "unlimited")
}

func TestMermaidDrawsStepsAgentsOutcomesLimitsCountsAndCurrentState(t *testing.T) {
	snap := mustBuild(t, `
const { StateMachine, State, Role, limit } = require("lgtm");
const dev = new Role("dev");
const rev = new Role("rev");
exports.description = "diagram test";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("code", new State(dev.task().addOutcome("DONE", "coded")));
  sm.addState("review", new State(rev.task().addOutcome("PASS", "ok").addOutcome("FIX", "fix")));
  sm.addState("gate", State.owner("decide").addOutcome("PASS", "ok"));
  sm.addExit("done");
  sm.setStartState("code");
  sm.addTransition("code", "review", "DONE");
  sm.addTransition("review", "code", "FIX", limit(3));
  sm.addTransition("review", "gate", "FIX");
  sm.addTransition("review", "done", "PASS");
  sm.addTransition("gate", "done", "PASS");
  return sm;
};
`)

	plain := snap.Graph.Mermaid("", nil)
	assert.Contains(t, plain, "code")
	assert.Contains(t, plain, "dev")
	assert.Contains(t, plain, "review")
	assert.Contains(t, plain, "rev")
	assert.Contains(t, plain, "gate")
	assert.Contains(t, plain, "DONE")
	assert.Contains(t, plain, "FIX")
	assert.Contains(t, plain, "3")
	assert.NotContains(t, plain, "current")

	taken := map[workflow.TransitionKey]int{{From: "review", Idx: 0}: 2}
	active := snap.Graph.Mermaid("review", taken)
	assert.Contains(t, active, "2/3")
	assert.Contains(t, active, "current")
}

func TestMermaidLinkStyleMatchesEmittedSubgraphEdgeOrderAndDrawsDescriptivePredicateLabels(t *testing.T) {
	t.Run("linkStyle index points at unlimited subgraph edge, not top-level exit edge", func(t *testing.T) {
		snap := mustBuild(t, `
const { StateMachine, State, Role } = require("lgtm");
const dev = new Role("dev");
exports.description = "subgraph unlimited loop";
exports.workflow = () => {
  const sub = new StateMachine("sub");
  sub.addState("work", new State(dev.task().addOutcome("LOOP", "again").addOutcome("DONE", "ok")));
  sub.addExit("out");
  sub.setStartState("work");
  sub.addTransition("work", "work", "LOOP");
  sub.addTransition("work", "out", "DONE");

  const sm = new StateMachine("wf");
  sm.addState("sub", sub);
  sm.addExit("done");
  sm.setStartState("sub");
  sm.addTransition("sub", "done", "out");
  return sm;
};
`)
		diagram := snap.Graph.Mermaid("", nil)
		var edges []string
		var linkIndices []int
		linkRe := regexp.MustCompile(`^\s*linkStyle\s+(\d+)\b`)
		for _, line := range strings.Split(diagram, "\n") {
			trimmed := strings.TrimSpace(line)
			if strings.Contains(trimmed, "==>") ||
				strings.Contains(trimmed, "-->") ||
				strings.Contains(trimmed, "<---") ||
				strings.Contains(trimmed, "-.->") ||
				strings.Contains(trimmed, "<-.-") {
				edges = append(edges, trimmed)
			}
			if m := linkRe.FindStringSubmatch(line); m != nil {
				idx, err := strconv.Atoi(m[1])
				require.NoError(t, err)
				linkIndices = append(linkIndices, idx)
			}
		}
		require.NotEmpty(t, linkIndices, "unlimited loop must emit linkStyle:\n%s", diagram)
		for _, idx := range linkIndices {
			require.Less(t, idx, len(edges), "linkStyle index %d out of range:\n%s", idx, diagram)
			assert.Contains(t, edges[idx], "LOOP", "linkStyle %d highlighted wrong edge %q:\n%s", idx, edges[idx], diagram)
		}
	})

	t.Run("unlabeled predicates draw descriptive labels instead of cond", func(t *testing.T) {
		snap := mustBuild(t, `
const { StateMachine, State, Role } = require("lgtm");
const rev = new Role("rev");
exports.description = "predicate labels";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("review", new State(rev.task().addOutcome("CLEAN", "ok").addOutcome("FOUND", "bug")));
  sm.addExit("done");
  sm.addExit("failed");
  sm.setStartState("review");
  sm.addTransition("review", "done", (r) => r.all("CLEAN"));
  sm.addTransition("review", "failed", (r) => r.any("FOUND"));
  return sm;
};
`)
		diagram := snap.Graph.Mermaid("", nil)
		assert.Contains(t, diagram, "CLEAN")
		assert.Contains(t, diagram, "FOUND")
		assert.NotContains(t, diagram, `"cond"`)
	})

	t.Run("unlabeled negated and comparison predicates preserve operators and stay distinct", func(t *testing.T) {
		negSnap := mustBuild(t, `
const { StateMachine, State, Role } = require("lgtm");
const rev = new Role("rev");
exports.description = "negated labels";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("review", new State(rev.task().addOutcome("PASS", "ok").addOutcome("FAIL", "bad")));
  sm.addExit("done");
  sm.addExit("failed");
  sm.setStartState("review");
  sm.addTransition("review", "done", (r) => !r.any("FAIL"));
  sm.addTransition("review", "failed", (r) => r.any("FAIL"));
  return sm;
};
`)
		negTrans := negSnap.Graph.Transitions["review"]
		require.Len(t, negTrans, 2)
		assert.NotEmpty(t, negTrans[0].Label)
		assert.NotEmpty(t, negTrans[1].Label)
		assert.NotEqual(t, negTrans[0].Label, negTrans[1].Label, "!r.any(FAIL) and r.any(FAIL) must have distinct labels")
		assert.Contains(t, negTrans[0].Label, "!")
		assert.NotContains(t, negTrans[1].Label, "!")
		negDiagram := negSnap.Graph.Mermaid("", nil)
		assert.Contains(t, negDiagram, `|"!any(FAIL)"|`)
		assert.Contains(t, negDiagram, `|"any(FAIL)"|`)

		cmpSnap := mustBuild(t, `
const { StateMachine, State, Role } = require("lgtm");
const rev = new Role("rev");
exports.description = "comparison labels";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("review", new State(rev.task().addOutcome("PASS", "ok").addOutcome("FAIL", "bad")));
  sm.addExit("done");
  sm.addExit("failed");
  sm.setStartState("review");
  sm.addTransition("review", "done", (r) => r.count("PASS") >= 2);
  sm.addTransition("review", "failed", (r) => r.count("PASS") < 2);
  return sm;
};
`)
		cmpTrans := cmpSnap.Graph.Transitions["review"]
		require.Len(t, cmpTrans, 2)
		assert.NotEmpty(t, cmpTrans[0].Label)
		assert.NotEmpty(t, cmpTrans[1].Label)
		assert.NotEqual(t, cmpTrans[0].Label, cmpTrans[1].Label, "count(PASS) >= 2 and count(PASS) < 2 must have distinct labels")
		assert.Contains(t, cmpTrans[0].Label, ">=")
		assert.Contains(t, cmpTrans[1].Label, "<")
		cmpDiagram := cmpSnap.Graph.Mermaid("", nil)
		assert.Contains(t, cmpDiagram, `|"count(PASS) >= 2"|`)
		assert.Contains(t, cmpDiagram, `|"count(PASS) < 2"|`)

		factorySnap := mustBuild(t, `
const { StateMachine, State, Role } = require("lgtm");
const rev = new Role("rev");
const voted = (o) => (r) => r.any(o);
exports.description = "factory closure labels";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("review", new State(rev.task().addOutcome("PASS", "ok").addOutcome("FAIL", "bad")));
  sm.addExit("done");
  sm.addExit("failed");
  sm.setStartState("review");
  sm.addTransition("review", "done", voted("PASS"));
  sm.addTransition("review", "failed", voted("FAIL"));
  return sm;
};
`)
		factoryTrans := factorySnap.Graph.Transitions["review"]
		require.Len(t, factoryTrans, 2)
		assert.Equal(t, "any(PASS)", factoryTrans[0].Label)
		assert.Equal(t, "any(FAIL)", factoryTrans[1].Label)
		factoryDiagram := factorySnap.Graph.Mermaid("", nil)
		assert.Contains(t, factoryDiagram, `|"any(PASS)"|`)
		assert.Contains(t, factoryDiagram, `|"any(FAIL)"|`)
	})
}

func TestDiscoverPrecedenceSharedModulesAndInvalidFiles(t *testing.T) {
	configDir, repo := t.TempDir(), t.TempDir()
	personalDir := filepath.Join(configDir, "lgtm", "workflows")
	repoDir := filepath.Join(repo, "lgtm", "workflows")
	require.NoError(t, os.MkdirAll(personalDir, 0o755))
	require.NoError(t, os.MkdirAll(repoDir, 0o755))

	writeJS := func(path, body string) {
		require.NoError(t, os.WriteFile(path, []byte(body), 0o644))
	}

	writeJS(filepath.Join(repoDir, "roles.js"), `
const { Role } = require("lgtm");
exports.dev = new Role("dev");
`)
	writeJS(filepath.Join(personalDir, "task.js"), `
const { StateMachine, State, Role } = require("lgtm");
const dev = new Role("dev");
exports.description = "personal task workflow";
exports.workflow = () => {
  const sm = new StateMachine("task");
  sm.addState("a", new State(dev.task().addOutcome("DONE", "ok")));
  sm.addExit("done");
  sm.setStartState("a");
  sm.addTransition("a", "done", "DONE");
  return sm;
};
`)
	writeJS(filepath.Join(personalDir, "hotfix.js"), `
const { StateMachine, State, Role } = require("lgtm");
const dev = new Role("dev");
exports.description = "personal hotfix workflow";
exports.workflow = () => {
  const sm = new StateMachine("hotfix");
  sm.addState("a", new State(dev.task().addOutcome("DONE", "ok")));
  sm.addExit("done");
  sm.setStartState("a");
  sm.addTransition("a", "done", "DONE");
  return sm;
};
`)
	writeJS(filepath.Join(repoDir, "task.js"), `
const { StateMachine, State } = require("lgtm");
const { dev } = require("./roles");
exports.description = "repo task workflow";
exports.workflow = () => {
  const sm = new StateMachine("task");
  sm.addState("a", new State(dev.task().addOutcome("DONE", "ok")));
  sm.addExit("done");
  sm.setStartState("a");
  sm.addTransition("a", "done", "DONE");
  return sm;
};
`)

	found, err := workflow.Discover(configDir, repo)
	require.NoError(t, err)
	byName := map[string]workflow.Discovered{}
	for _, d := range found {
		byName[d.Name] = d
	}
	assert.Len(t, found, 2, "roles.js is skipped and duplicate task.js deduplicated")
	assert.NotContains(t, byName, "roles")
	assert.Equal(t, "repo task workflow", byName["task"].Description, "repository workflow wins on name clash")
	assert.Equal(t, "personal hotfix workflow", byName["hotfix"].Description)

	foundTask, err := workflow.Find(configDir, repo, "task")
	require.NoError(t, err)
	assert.Equal(t, "repo task workflow", foundTask.Description, "Find must obey repository-over-personal precedence")
	assert.Equal(t, "repo", foundTask.Source)
	assert.Equal(t, filepath.Join(repoDir, "task.js"), foundTask.File)

	foundHotfix, err := workflow.Find(configDir, repo, "hotfix")
	require.NoError(t, err)
	assert.Equal(t, "personal hotfix workflow", foundHotfix.Description)
	assert.Equal(t, "personal", foundHotfix.Source)
	assert.Equal(t, filepath.Join(personalDir, "hotfix.js"), foundHotfix.File)

	writeJS(filepath.Join(repoDir, "half.js"), `exports.description = "missing workflow export";`)
	_, err = workflow.Discover(configDir, repo)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "half.js")
}

func TestDiscoverAndFindRefuseSymlinkEscapingWorkflowDirectory(t *testing.T) {
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "outside.js")
	require.NoError(t, os.WriteFile(outsideFile, []byte(`
const { Role } = require("lgtm");
exports.dev = new Role("dev");
`), 0o644))

	configDir, repoDir := t.TempDir(), t.TempDir()
	wfDir := filepath.Join(repoDir, "lgtm", "workflows")
	libDir := filepath.Join(wfDir, "lib")
	require.NoError(t, os.MkdirAll(libDir, 0o755))

	relTarget, err := filepath.Rel(libDir, outsideFile)
	require.NoError(t, err)
	if err := os.Symlink(relTarget, filepath.Join(libDir, "escaped.js")); err != nil {
		t.Skipf("no symlinks: %v", err)
	}

	require.NoError(t, os.WriteFile(filepath.Join(wfDir, "wf.js"), []byte(`
const { StateMachine, State } = require("lgtm");
const { dev } = require("./lib/escaped");
exports.description = "symlink escape";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("a", new State(dev.task().addOutcome("DONE", "ok")));
  sm.addExit("done");
  sm.setStartState("a");
  sm.addTransition("a", "done", "DONE");
  return sm;
};
`), 0o644))

	_, err = workflow.Find(configDir, repoDir, "wf")
	require.Error(t, err, "Find must refuse requiring a relative symlink pointing outside the workflow directory")

	_, err = workflow.Discover(configDir, repoDir)
	require.Error(t, err, "Discover must refuse requiring a relative symlink pointing outside the workflow directory")
}

func TestSnapshotIsIsolatedFromLaterDiskEdits(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "roles.js"), []byte(`
const { Role } = require("lgtm");
exports.dev = new Role("dev", (b) => b.say("v1 role instruction"));
`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "task.js"), []byte(`
const { StateMachine, State } = require("lgtm");
const { dev } = require("./roles");
exports.description = "snapshot test";
exports.workflow = () => {
  const sm = new StateMachine("task");
  sm.addState("work", new State(dev.task((b) => b.say("v1 step")).addOutcome("DONE", "ok")));
  sm.addExit("done");
  sm.setStartState("work");
  sm.addTransition("work", "done", "DONE");
  return sm;
};
`), 0o644))

	snap, err := workflow.Build(context.Background(), os.DirFS(dir), "task.js")
	require.NoError(t, err)
	assert.Contains(t, snap.Modules, "task.js")
	assert.Contains(t, snap.Modules, "roles.js")

	// Overwrite both files on disk after building the snapshot.
	require.NoError(t, os.WriteFile(filepath.Join(dir, "roles.js"), []byte(`throw new Error("disk edited");`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "task.js"), []byte(`throw new Error("disk edited");`), 0o644))

	briefs, err := snap.Enter(context.Background(), "work", workflow.TaskContext{ID: "T-1", Workflow: "task", Step: "work", Round: 1})
	require.NoError(t, err)
	require.Len(t, briefs, 1)
	assert.Equal(t, []workflow.BriefItem{
		{Kind: "say", Value: "v1 role instruction"},
		{Kind: "say", Value: "v1 step"},
	}, briefs[0].Items)
}

func TestEnterComputesBriefSoulContinueHelpersAndRefusesTaskSet(t *testing.T) {
	snap := mustBuild(t, `
const { StateMachine, State, Role } = require("lgtm");

const helper = new Role("writer", (b) => b.read("writer.md"));
const arch = new Role("architect", (b) => {
  b.read("architect.md");
  b.soul("SOUL.md");
  b.skill("domain-naming");
  b.helper(helper, "polish");
});

exports.description = "brief features";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.setWorktree((task) => ".wt/" + task.id);
  sm.addState("design", new State(
    arch.task((b, task) => {
      const ref = task.lastBrief(arch, { inGroup: true });
      b.continue(ref);
      b.say("round " + task.round + " prev=" + String(ref) + " reason=" + task.reason);
      b.attach([task.answers("prior"), null, ""]);
      b.interactive();
    }).addOutcome("DONE", "design ready")
  ));
  sm.addState("override", new State(
    arch.task((b) => {
      b.clear();
      b.clearHelpers();
      b.say("fresh only");
      b.command("run-tool {brief}");
    }).addOutcome("DONE", "ok")
  ));
  sm.addState("bad", new State(
    arch.task((b, task) => {
      task.set("k", "v");
    }).addOutcome("DONE", "ok")
  ));
  sm.addExit("done");
  sm.setStartState("design");
  sm.addTransition("design", "override", "DONE");
  sm.addTransition("override", "bad", "DONE");
  sm.addTransition("bad", "done", "DONE");
  return sm;
};
`)

	repo := t.TempDir()
	wt, err := snap.Worktree(context.Background(), repo, workflow.TaskContext{ID: "T-42"})
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(repo, ".wt", "T-42"), wt)

	briefs, err := snap.Enter(context.Background(), "design", workflow.TaskContext{
		ID:       "T-42",
		Workflow: "wf",
		Reason:   "feature",
		Step:     "design",
		Round:    1,
		Answers:  map[string][]string{"prior": {"/r/1-a.md"}},
		LastBrief: func(role string, inGroup bool) string {
			return ""
		},
	})
	require.NoError(t, err)
	require.Len(t, briefs, 1)
	b := briefs[0]
	assert.Equal(t, "architect", b.Slot)
	assert.Equal(t, "architect", b.Role)
	assert.Equal(t, "SOUL.md", b.Soul)
	assert.True(t, b.Keep, "continue(task.lastBrief(...)) sets keep even on round 1 when path is empty")
	assert.Equal(t, "architect", b.ContinueRole)
	assert.True(t, b.ContinueInGroup)
	assert.True(t, b.Interactive)
	assert.Contains(t, b.Items, workflow.BriefItem{Kind: "read", Value: "architect.md"})
	assert.Contains(t, b.Items, workflow.BriefItem{Kind: "skill", Value: "domain-naming"})
	assert.Contains(t, b.Items, workflow.BriefItem{Kind: "say", Value: "round 1 prev= reason=feature"})
	assert.Contains(t, b.Items, workflow.BriefItem{Kind: "attach", Value: "/r/1-a.md"})
	require.Len(t, b.Helpers, 1)
	assert.Equal(t, "writer", b.Helpers[0].Slot)
	assert.Equal(t, "writer", b.Helpers[0].Role)

	over, err := snap.Enter(context.Background(), "override", workflow.TaskContext{ID: "T-42", Step: "override", Round: 1})
	require.NoError(t, err)
	require.Len(t, over, 1)
	assert.Empty(t, over[0].Helpers, "clearHelpers removes role helpers")
	assert.Equal(t, "run-tool {brief}", over[0].Command)
	assert.Equal(t, []workflow.BriefItem{{Kind: "say", Value: "fresh only"}}, over[0].Items)

	_, err = snap.Enter(context.Background(), "bad", workflow.TaskContext{ID: "T-42", Step: "bad", Round: 1})
	assert.Error(t, err, "task.set must throw outside code steps")
}

func TestEvaluateMultiAssignmentPredicatesGuardsLimitsAndNestedExits(t *testing.T) {
	snap := mustBuild(t, `
const { StateMachine, State, Role, limit } = require("lgtm");

const rev = new Role("reviewer");
const sec = new Role("security");

exports.description = "multi-outcome evaluation";
exports.workflow = () => {
  const inner = new StateMachine("inner");
  inner.addState("review", new State(
    rev.task().as("rev-a").addOutcome("CLEAN", "ok").addOutcome("FOUND", "bug"),
    sec.task().as("sec-a").addOutcome("CLEAN", "ok").addOutcome("FOUND", "vuln")
  ));
  inner.addExit("passed");
  inner.addExit("failed");
  inner.setStartState("review");
  inner.addTransition("review", "passed", (results) => {
    if ("outcome" in results.of("rev-a")) throw new Error("sub-Results must not expose .outcome");
    return results.all("CLEAN");
  });
  inner.addTransition("review", "review", (results) => results.any("FOUND"), limit(1));
  inner.addTransition("review", "failed", (results) => results.any("FOUND"));

  const sm = new StateMachine("wf");
  sm.addState("inner", inner);
  sm.addState("gate", State.owner("decide").addOutcome("OK", "ok"));
  sm.addExit("done");
  sm.setStartState("inner");
  sm.addTransition("inner", "done", "passed");
  sm.addTransition("inner", "inner", "failed", limit(1));
  sm.addTransition("inner", "gate", "failed");
  sm.addTransition("gate", "done", "OK");
  return sm;
};
`)

	ctx := context.Background()
	tc := workflow.TaskContext{ID: "T-1", Workflow: "wf", Step: "review", Round: 1}
	found := []workflow.LaunchOutcome{
		{Slot: "rev-a", Role: "reviewer", Model: "m1", Outcome: "CLEAN"},
		{Slot: "rev-a", Role: "reviewer", Model: "m2", Outcome: "FOUND"},
		{Slot: "sec-a", Role: "security", Model: "m1", Outcome: "CLEAN"},
	}
	taken := map[workflow.TransitionKey]int{}

	// First FOUND takes in-group limit(1) edge (review, 1) -> review.
	res1, err := snap.Evaluate(ctx, "review", tc, found, taken)
	require.NoError(t, err)
	assert.Equal(t, "review", res1.Next)
	require.Len(t, res1.Edges, 1)
	assert.Equal(t, workflow.Edge{From: "review", TransitionIdx: 1, To: "review"}, res1.Edges[0])
	for _, e := range res1.Edges {
		taken[workflow.TransitionKey{From: e.From, Idx: e.TransitionIdx}]++
	}

	// Second FOUND exhausts in-group limit(1), takes group exit (review, 2) -> failed and parent limit(1) (inner, 1) -> inner (resolving to review).
	res2, err := snap.Evaluate(ctx, "review", tc, found, taken)
	require.NoError(t, err)
	assert.Equal(t, "review", res2.Next)
	require.Len(t, res2.Edges, 2)
	assert.Equal(t, workflow.Edge{From: "review", TransitionIdx: 2, To: "inner/failed"}, res2.Edges[0])
	assert.Equal(t, workflow.Edge{From: "inner", TransitionIdx: 1, To: "inner"}, res2.Edges[1])
	for _, e := range res2.Edges {
		taken[workflow.TransitionKey{From: e.From, Idx: e.TransitionIdx}]++
	}

	// Third FOUND exhausts both limits and falls through to gate!
	res3, err := snap.Evaluate(ctx, "review", tc, found, taken)
	require.NoError(t, err)
	assert.Equal(t, "gate", res3.Next)
	require.Len(t, res3.Edges, 2)
	assert.Equal(t, workflow.Edge{From: "inner", TransitionIdx: 2, To: "gate"}, res3.Edges[1])

	// All CLEAN exits inner -> done.
	clean := []workflow.LaunchOutcome{
		{Slot: "rev-a", Role: "reviewer", Model: "m1", Outcome: "CLEAN"},
		{Slot: "sec-a", Role: "security", Model: "m1", Outcome: "CLEAN"},
	}
	res4, err := snap.Evaluate(ctx, "review", tc, clean, nil)
	require.NoError(t, err)
	assert.Equal(t, "done", res4.Next)
}

func TestRunCodeAllowedProgramsDataPersistenceAndGitHelpers(t *testing.T) {
	helper := buildTestCmd(t)
	helperJS := strconv.Quote(helper)

	snap := mustBuild(t, `
const { StateMachine, State, reroute, REROUTED, git } = require("lgtm");
const HELPER = `+helperJS+`;

exports.description = "code step tests";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("echo_step", State.code(async (task, sh) => {
    const out = await sh.must(HELPER, ["-out", "  hello world  \r\n"]);
    task.set("greeting", out.stdout);
    task.set("temp", "drop-me");
    task.set("temp", null);
    return "OK";
  }).addOutcome("OK", "done").addOutcome("TO_FAIL", "branch to fail step"));

  sm.addState("git_step", State.code(async (task, sh) => {
    const head = await git.head(sh, task.worktree);
    const br = await git.branch(sh, task.worktree);
    await git.checkWorktree(sh, task.worktree, task.repo, br);
    await git.verifyCommit(sh, task, task.worktree);
    task.set("head", head);
    task.set("branch", br);
    return "OK";
  }).addOutcome("OK", "verified"));

  sm.addState("reroute_step", State.code(async () => {
    return reroute("other-wf");
  }).addOutcome(REROUTED, "switch"));

  sm.addState("fail_step", State.code(async (task, sh) => {
    await sh(HELPER, ["-out", "before failure\n"]);
    await sh.must(HELPER, ["-err", "boom\n", "-exit", "7"]);
    return "OK";
  }).addOutcome("OK", "never"));

  sm.addState("env_step", State.code(async (task, sh) => {
    const out = await sh.must(HELPER, ["-env", "LGTM_TEST_INJECTED_ENV"], { env: { LGTM_TEST_INJECTED_ENV: "injected" } });
    task.set("injected", out.stdout);
    return "OK";
  }).addOutcome("OK", "checked"));

  sm.addState("swallow_denied", State.code(async (task, sh) => {
    try {
      await sh(HELPER, ["-out", "should not run\n"]);
    } catch (_e) {
    }
    return "OK";
  }).addOutcome("OK", "swallowed"));

  sm.addState("rethrow_denied", State.code(async (task, sh) => {
    try {
      await sh("git", ["status"]);
    } catch (_e) {
      throw new Error("check failed");
    }
    return "OK";
  }).addOutcome("OK", "rethrew"));

  sm.addExit("done");
  sm.addExit(REROUTED);
  sm.setStartState("echo_step");
  sm.addTransition("echo_step", "git_step", "OK");
  sm.addTransition("echo_step", "fail_step", "TO_FAIL");
  sm.addTransition("git_step", "reroute_step", "OK");
  sm.addTransition("reroute_step", REROUTED, REROUTED);
  sm.addTransition("fail_step", "env_step", "OK");
  sm.addTransition("env_step", "swallow_denied", "OK");
  sm.addTransition("swallow_denied", "rethrow_denied", "OK");
  sm.addTransition("rethrow_denied", "done", "OK");
  return sm;
};
`)

	ctx := context.Background()

	t.Run("refuses program not in allowed-programs naming program and key", func(t *testing.T) {
		_, err := snap.RunCode(ctx, "echo_step", workflow.TaskContext{ID: "T-1", Repo: t.TempDir()}, []string{"git"})
		require.Error(t, err)
		assert.True(t, strings.Contains(err.Error(), helper) || strings.Contains(err.Error(), strconv.Quote(helper)),
			"error must name denied program %s: %s", helper, err.Error())
		assert.Contains(t, err.Error(), "allowed-programs")
	})

	t.Run("strips only trailing newlines and persists task.set mutations", func(t *testing.T) {
		res, err := snap.RunCode(ctx, "echo_step", workflow.TaskContext{ID: "T-1", Repo: t.TempDir(), Data: map[string]string{}}, []string{helper})
		require.NoError(t, err)
		assert.Equal(t, "OK", res.Outcome)
		assert.Equal(t, "  hello world  ", res.Data["greeting"], "leading and trailing spaces are preserved")
		assert.NotContains(t, res.Data, "temp", "setting null deletes key")
		require.Len(t, res.Commands, 1)
		assert.Equal(t, helper, res.Commands[0].Program)
		assert.Equal(t, "  hello world  ", res.Commands[0].Stdout)
		assert.Equal(t, 0, res.Commands[0].ExitCode)
	})

	t.Run("failing sh.must returns error alongside commands already executed", func(t *testing.T) {
		res, err := snap.RunCode(ctx, "fail_step", workflow.TaskContext{ID: "T-1", Repo: t.TempDir()}, []string{helper})
		require.Error(t, err)
		require.Len(t, res.Commands, 2)
		assert.Equal(t, "before failure", res.Commands[0].Stdout)
		assert.Equal(t, 7, res.Commands[1].ExitCode)
		assert.Equal(t, "boom", res.Commands[1].Stderr)
	})

	t.Run("reroute returns rerouted outcome and target workflow", func(t *testing.T) {
		res, err := snap.RunCode(ctx, "reroute_step", workflow.TaskContext{ID: "T-1", Repo: t.TempDir()}, nil)
		require.NoError(t, err)
		assert.Equal(t, "rerouted", res.Outcome)
		assert.Equal(t, "other-wf", res.Reroute)
	})

	t.Run("ShOptions.env is ignored or unsupported and never injected into child process", func(t *testing.T) {
		t.Setenv("LGTM_TEST_INJECTED_ENV", "")
		res, err := snap.RunCode(ctx, "env_step", workflow.TaskContext{ID: "T-1", Repo: t.TempDir(), Data: map[string]string{}}, []string{helper})
		if err != nil {
			assert.Contains(t, strings.ToLower(err.Error()), "env", "unexpected error: %v", err)
			return
		}
		assert.Empty(t, res.Data["injected"], "workflow-supplied ShOptions.env must not reach child process")
	})

	t.Run("catching allowed-programs denial in JS still fails RunCode", func(t *testing.T) {
		res, err := snap.RunCode(ctx, "swallow_denied", workflow.TaskContext{ID: "T-1", Repo: t.TempDir()}, []string{"git"})
		require.Error(t, err, "caught allowed-programs refusal must still fail RunCode")
		assert.Contains(t, err.Error(), "allowed-programs")
		assert.Empty(t, res.Commands)
	})

	t.Run("catching allowed-programs denial and throwing replacement error still reports allowed-programs refusal", func(t *testing.T) {
		res, err := snap.RunCode(ctx, "rethrow_denied", workflow.TaskContext{ID: "T-1", Repo: t.TempDir()}, []string{helper})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "git")
		assert.Contains(t, err.Error(), "allowed-programs")
		assert.NotContains(t, err.Error(), "check failed")
		assert.Empty(t, res.Commands)
	})

	t.Run("git.checkWorktree refuses wrong branch, other repo, and subdirectory", func(t *testing.T) {
		main, err := filepath.EvalSymlinks(t.TempDir())
		require.NoError(t, err)
		runGit(t, main, "init", "-q", "-b", "main")
		runGit(t, main, "commit", "-q", "--allow-empty", "-m", "init")
		wt := filepath.Join(main, ".wt", "T-1")
		runGit(t, main, "worktree", "add", "-q", "-b", "feat-1", wt)

		checkSnap := mustBuild(t, `
const { StateMachine, State, git } = require("lgtm");
exports.description = "checkWorktree negative cases";
exports.workflow = () => {
  const sm = new StateMachine("wf");
  sm.addState("check", State.code(async (task, sh) => {
    await git.checkWorktree(sh, task.worktree, task.repo, task.get("want_branch"));
    return "OK";
  }).addOutcome("OK", "ok"));
  sm.addExit("done");
  sm.setStartState("check");
  sm.addTransition("check", "done", "OK");
  return sm;
};
`)
		_, err = checkSnap.RunCode(ctx, "check", workflow.TaskContext{
			ID: "T-1", Repo: main, Worktree: wt, Data: map[string]string{"want_branch": "other-branch"},
		}, []string{"git"})
		require.Error(t, err, "wrong branch must be refused")
		assert.Contains(t, err.Error(), "feat-1")
		assert.Contains(t, err.Error(), "other-branch")

		otherRepo, err := filepath.EvalSymlinks(t.TempDir())
		require.NoError(t, err)
		runGit(t, otherRepo, "init", "-q", "-b", "feat-1")
		runGit(t, otherRepo, "commit", "-q", "--allow-empty", "-m", "other")
		_, err = checkSnap.RunCode(ctx, "check", workflow.TaskContext{
			ID: "T-1", Repo: main, Worktree: otherRepo, Data: map[string]string{"want_branch": "feat-1"},
		}, []string{"git"})
		require.Error(t, err, "different repository must be refused")

		subDir := filepath.Join(wt, "nested")
		require.NoError(t, os.MkdirAll(subDir, 0o755))
		_, err = checkSnap.RunCode(ctx, "check", workflow.TaskContext{
			ID: "T-1", Repo: main, Worktree: subDir, Data: map[string]string{"want_branch": "feat-1"},
		}, []string{"git"})
		require.Error(t, err, "subdirectory of worktree must be refused")
	})

	t.Run("git SDK helpers work with symlinked worktree, exported GIT_DIR, and verifyCommit drift", func(t *testing.T) {
		main, err := filepath.EvalSymlinks(t.TempDir())
		require.NoError(t, err)
		runGit(t, main, "init", "-q", "-b", "main")
		runGit(t, main, "commit", "-q", "--allow-empty", "-m", "init")
		wt := filepath.Join(main, ".wt", "T-1")
		runGit(t, main, "worktree", "add", "-q", "-b", "feat-1", wt)
		runGit(t, wt, "commit", "-q", "--allow-empty", "-m", "work")
		wantHead := runGit(t, wt, "rev-parse", "HEAD")

		linkDir := filepath.Join(t.TempDir(), "wt-link")
		if err := os.Symlink(wt, linkDir); err != nil {
			t.Skipf("no symlinks: %v", err)
		}

		// Export GIT_DIR pointing to main to verify sh strips repo-local GIT_* env vars.
		t.Setenv("GIT_DIR", filepath.Join(main, ".git"))

		res, err := snap.RunCode(ctx, "git_step", workflow.TaskContext{
			ID:       "T-1",
			Repo:     main,
			Worktree: linkDir,
			Data:     map[string]string{},
		}, []string{"git"})
		require.NoError(t, err)
		assert.Equal(t, "OK", res.Outcome)
		assert.Equal(t, wantHead, res.Data["head"])
		assert.Equal(t, "feat-1", res.Data["branch"])
		assert.Equal(t, wantHead, res.Data["verified_commit"])

		resRepeat, err := snap.RunCode(ctx, "git_step", workflow.TaskContext{
			ID:       "T-1",
			Repo:     main,
			Worktree: linkDir,
			Data:     res.Data,
		}, []string{"git"})
		require.NoError(t, err)
		assert.Equal(t, wantHead, resRepeat.Data["verified_commit"])

		runGit(t, wt, "commit", "-q", "--allow-empty", "-m", "drift")
		newHead := runGit(t, wt, "rev-parse", "HEAD")
		require.NotEqual(t, wantHead, newHead)

		_, err = snap.RunCode(ctx, "git_step", workflow.TaskContext{
			ID:       "T-1",
			Repo:     main,
			Worktree: linkDir,
			Data:     res.Data,
		}, []string{"git"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), wantHead)
		assert.Contains(t, err.Error(), newHead)
	})
}

func TestRunCheckEnforcesAllowedPrograms(t *testing.T) {
	ctx := context.Background()
	check := workflow.CheckSpec{Name: "git", Program: "git", Args: []string{"--version"}}

	_, err := workflow.RunCheck(ctx, check, t.TempDir(), nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "git")
	assert.Contains(t, err.Error(), "allowed-programs")

	log, err := workflow.RunCheck(ctx, check, t.TempDir(), []string{"git"})
	require.NoError(t, err)
	assert.Equal(t, 0, log.ExitCode)
	assert.Contains(t, log.Stdout, "git version")
}
