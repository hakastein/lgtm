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

	v1 := workflow.CheckSDKVersion(1)
	require.Error(t, v1, "tasks created under SDK v1 are refused, with no compatibility code")
	assert.Contains(t, v1.Error(), "SDK")

	future := workflow.CheckSDKVersion(workflow.SDKVersion + 5)
	require.Error(t, future)
	assert.Contains(t, future.Error(), "SDK")
}

func TestBuildConstructsGraphWithNestedWorkflowAndGate(t *testing.T) {
	snap := mustBuild(t, `
const { Workflow, Step, Gate, Role, limit, file, REROUTED } = require("lgtm");

const worker = new Role("worker", (b) => b.addInstruction(file("worker.md")));
const checker = new Role("checker");

exports.description = "Two-phase build and check workflow";
exports.workflow = () => {
  const build = new Workflow("build");
  build.addStep("code", new Step(
    worker.slot("implement").addOutcome("DONE", "implementation ready")
  ));
  build.addStep("verify", new Step(
    checker.slot("check").addOutcome("PASS", "ok").addOutcome("FAIL", "needs work")
  ));
  build.addExit("passed");
  build.addExit("stuck");
  build.setStartStep("code");
  build.addTransition("code", "verify", "DONE");
  build.addTransition("verify", "passed", "PASS");
  build.addTransition("verify", "code", "FAIL", limit(2));
  build.addTransition("verify", "stuck", "FAIL");

  const sm = new Workflow("feature");
  sm.setWorktree(".wt/{id}");
  sm.addStep("prep", new Step(
    worker.slot("prepare").addOutcome("OK", "ready")
  ));
  sm.addStep("build", build);
  sm.addStep("gate", new Gate("decide").addOutcome("RETRY", "try again").addOutcome(REROUTED, "pick another"));
  sm.addExit("done");
  sm.addExit(REROUTED);
  sm.setStartStep("prep");
  sm.addTransition("prep", "build", "OK");
  sm.addTransition("build", "done", "passed");
  sm.addTransition("build", "gate", "stuck");
  sm.addTransition("gate", "build", "RETRY");
  sm.addTransition("gate", REROUTED, REROUTED);
  return sm;
};
`)

	assert.Equal(t, workflow.SDKVersion, snap.SDKVersion)
	assert.Equal(t, 2, workflow.SDKVersion)
	assert.Equal(t, "Two-phase build and check workflow", snap.Description)
	assert.NotEmpty(t, snap.Digest)
	assert.Contains(t, snap.Modules, "wf.js")
	assert.Equal(t, "prep", snap.Graph.StartStep)
	assert.Empty(t, snap.Graph.Unlimited())
	assert.True(t, snap.Graph.InWorkflow("code", "build"))
	assert.True(t, snap.Graph.InWorkflow("verify", "build"))
	assert.False(t, snap.Graph.InWorkflow("gate", "build"))
	assert.True(t, snap.Graph.HasWorktree)

	gate, ok := snap.Graph.Step("gate")
	require.True(t, ok)
	assert.Equal(t, workflow.KindGate, gate.Kind)
	prep, ok := snap.Graph.Step("prep")
	require.True(t, ok)
	assert.Equal(t, workflow.KindAgent, prep.Kind)
	nested, ok := snap.Graph.Step("build")
	require.True(t, ok)
	assert.Equal(t, workflow.KindWorkflow, nested.Kind)
	assert.Equal(t, "code", nested.StartStep)
	require.Len(t, prep.Slots, 1)
	assert.Equal(t, "worker", prep.Slots[0].Slot)
	assert.Equal(t, "worker", prep.Slots[0].Role)
}

func TestBuildErrorsNameWorkflowFileAndLineAndNeverLeakDriver(t *testing.T) {
	t.Run("misspelt transition target reports file and line", func(t *testing.T) {
		_, err := buildInline(t, `const { Workflow, Step, Gate, Role } = require("lgtm");
const dev = new Role("dev");
exports.description = "broken target";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("work", new Step(dev.slot().addOutcome("DONE", "done")));
  sm.addExit("done");
  sm.setStartStep("work");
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

	t.Run("non-Workflow return names workflow file and not driver", func(t *testing.T) {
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
const { Workflow, Step, Gate, Role } = require("lgtm");
const r = new Role("r");
exports.description = "tries node fs";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("a", new Step(r.slot().addOutcome("DONE", "ok")));
  sm.addExit("done");
  sm.setStartStep("a");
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
const { Workflow, Step, Gate, Role } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("a", new Step(r.slot().addOutcome("DONE", "ok")));
  sm.addExit("done");
  sm.addTransition("a", "done", "DONE");
  return sm;
};`,
		"no exit": `
const { Workflow, Step, Gate, Role } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("a", new Step(r.slot().addOutcome("LOOP", "again")));
  sm.setStartStep("a");
  sm.addTransition("a", "a", "LOOP");
  return sm;
};`,
		"unreachable step": `
const { Workflow, Step, Gate, Role } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("a", new Step(r.slot().addOutcome("DONE", "ok")));
  sm.addStep("orphan", new Step(r.slot().addOutcome("DONE", "ok")));
  sm.addExit("done");
  sm.setStartStep("a");
  sm.addTransition("a", "done", "DONE");
  sm.addTransition("orphan", "done", "DONE");
  return sm;
};`,
		"step reaching no exit": `
const { Workflow, Step, Gate, Role } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("a", new Step(r.slot().addOutcome("DONE", "ok").addOutcome("TRAP", "stuck")));
  sm.addStep("trap", new Step(r.slot().addOutcome("STAY", "forever")));
  sm.addExit("done");
  sm.setStartStep("a");
  sm.addTransition("a", "done", "DONE");
  sm.addTransition("a", "trap", "TRAP");
  sm.addTransition("trap", "trap", "STAY");
  return sm;
};`,
		"transition on undeclared outcome": `
const { Workflow, Step, Gate, Role } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("a", new Step(r.slot().addOutcome("DONE", "ok")));
  sm.addExit("done");
  sm.setStartStep("a");
  sm.addTransition("a", "done", "DONE");
  sm.addTransition("a", "done", "GHOST");
  return sm;
};`,
		"declared outcome without transition": `
const { Workflow, Step, Gate, Role } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("a", new Step(r.slot().addOutcome("DONE", "ok").addOutcome("FAIL", "bad")));
  sm.addExit("done");
  sm.setStartStep("a");
  sm.addTransition("a", "done", "DONE");
  return sm;
};`,
		"static outcome on multi-assignment step with disjoint outcome sets": `
const { Workflow, Step, Gate, Role } = require("lgtm");
const dev = new Role("dev");
const rev = new Role("rev");
exports.description = "x";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("pair", new Step(
    dev.slot().addOutcome("DONE", "built"),
    rev.slot().addOutcome("PASS", "ok").addOutcome("FAIL", "bad")
  ));
  sm.addExit("done");
  sm.setStartStep("pair");
  sm.addTransition("pair", "done", "PASS");
  sm.addTransition("pair", "done", (r) => r.of(dev).all("DONE") && r.of(rev).any("FAIL"));
  return sm;
};`,
		"predicate referencing undeclared outcome": `
const { Workflow, Step, Gate, Role } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("a", new Step(r.slot().addOutcome("CLEAN", "ok")));
  sm.addExit("done");
  sm.setStartStep("a");
  sm.addTransition("a", "done", (res) => res.all("CLEAN") || res.any("BOGUS"));
  return sm;
};`,
		"predicate catching SDK validation error for undeclared outcome": `
const { Workflow, Step, Gate, Role } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("a", new Step(r.slot().addOutcome("PASS", "ok").addOutcome("FAIL", "bad")));
  sm.addExit("done");
  sm.addExit("failed");
  sm.setStartStep("a");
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
const { Workflow, Step, Gate, Role } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("a", new Step(r.slot().addOutcome("DONE", "ok")));
  sm.addExit("done");
  sm.setStartStep("a");
  sm.addTransition("a", "done", (res) => res.of("nobody").all("DONE"));
  return sm;
};`,
		"results.none alone does not cover the negated outcome": `
const { Workflow, Step, Gate, Role } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("a", new Step(r.slot().addOutcome("CLEAN", "ok").addOutcome("FOUND", "bug")));
  sm.addExit("done");
  sm.setStartStep("a");
  sm.addTransition("a", "done", (res) => res.none("FOUND"));
  return sm;
};`,
		"results.any alone does not cover other declared outcomes via mixed multiplicity-2 pairs": `
const { Workflow, Step, Gate, Role } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("a", new Step(r.slot().addOutcome("PASS", "ok").addOutcome("FAIL", "bad")));
  sm.addExit("done");
  sm.setStartStep("a");
  sm.addTransition("a", "done", (res) => res.any("PASS"));
  return sm;
};`,
		"path to rerouted exit without rerouted outcome": `
const { Workflow, Step, Gate, Role, REROUTED } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("a", new Step(r.slot().addOutcome("DONE", "ok")));
  sm.addExit(REROUTED);
  sm.setStartStep("a");
  sm.addTransition("a", REROUTED, "DONE");
  return sm;
};`,
		"count >= 3 predicate targeting rerouted when REROUTED is not declared": `
const { Workflow, Step, Gate, Role, REROUTED } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("a", new Step(r.slot().addOutcome("PASS", "ok").addOutcome("FAIL", "bad")));
  sm.addExit("done");
  sm.addExit(REROUTED);
  sm.setStartStep("a");
  sm.addTransition("a", REROUTED, (res) => res.count("PASS") >= 3);
  sm.addTransition("a", "done", (res) => res.any("PASS") || res.any("FAIL"));
  return sm;
};`,
		"count >= 3 predicate targeting nested rerouted exit when REROUTED is not declared": `
const { Workflow, Step, Gate, Role, REROUTED } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sub = new Workflow("sub");
  sub.addStep("a", new Step(r.slot().addOutcome("PASS", "ok").addOutcome("FAIL", "bad")));
  sub.addExit("ok");
  sub.addExit(REROUTED);
  sub.setStartStep("a");
  sub.addTransition("a", REROUTED, (res) => res.count("PASS") >= 3);
  sub.addTransition("a", "ok", (res) => res.any("PASS") || res.any("FAIL"));
  const sm = new Workflow("wf");
  sm.addStep("sub", sub);
  sm.addExit("done");
  sm.addExit(REROUTED);
  sm.setStartStep("sub");
  sm.addTransition("sub", "done", "ok");
  sm.addTransition("sub", REROUTED, REROUTED);
  return sm;
};`,
		"static rerouted transition to non-rerouted exit": `
const { Workflow, Step, Gate, Role, REROUTED } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("a", new Step(r.slot().addOutcome(REROUTED, "switch")));
  sm.addExit("done");
  sm.setStartStep("a");
  sm.addTransition("a", "done", REROUTED);
  return sm;
};`,
		"predicate rerouted transition to non-rerouted exit": `
const { Workflow, Step, Gate, Role, REROUTED } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("a", new Step(r.slot().addOutcome("DONE", "ok").addOutcome(REROUTED, "switch")));
  sm.addExit("done");
  sm.setStartStep("a");
  sm.addTransition("a", "done", (res) => res.any(REROUTED));
  sm.addTransition("a", "done", (res) => res.all("DONE"));
  return sm;
};`,
		"outcomes-array predicate rerouted transition to non-rerouted exit": `
const { Workflow, Step, Gate, Role, REROUTED } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("a", new Step(r.slot().addOutcome("DONE", "ok").addOutcome(REROUTED, "switch")));
  sm.addExit("done");
  sm.setStartStep("a");
  sm.addTransition("a", "done", (res) => res.outcomes.some((o) => o.outcome === REROUTED));
  sm.addTransition("a", "done", (res) => res.all("DONE"));
  return sm;
};`,
		"owner state with limit guard": `
const { Workflow, Step, Gate, limit } = require("lgtm");
exports.description = "x";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("ask", new Gate("ok?").addOutcome("YES", "yes"));
  sm.addExit("done");
  sm.setStartStep("ask");
  sm.addTransition("ask", "done", "YES", limit(1));
  return sm;
};`,
		"role named default": `
const { Workflow, Step, Gate, Role } = require("lgtm");
const r = new Role("default");
exports.description = "x";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("a", new Step(r.slot().addOutcome("DONE", "ok")));
  sm.addExit("done");
  sm.setStartStep("a");
  sm.addTransition("a", "done", "DONE");
  return sm;
};`,
		"slot ending in .md": `
const { Workflow, Step, Gate, Role } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("a", new Step(r.slot().as("notes.md").addOutcome("DONE", "ok")));
  sm.addExit("done");
  sm.setStartStep("a");
  sm.addTransition("a", "done", "DONE");
  return sm;
};`,
		"CANNOT declared as outcome": `
const { Workflow, Step, Gate, Role } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("a", new Step(r.slot().addOutcome("CANNOT", "blocked")));
  sm.addExit("done");
  sm.setStartStep("a");
  sm.addTransition("a", "done", "CANNOT");
  return sm;
};`,
		"reserved step name briefs": `
const { Workflow, Step, Gate, Role } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("briefs", new Step(r.slot().addOutcome("DONE", "ok")));
  sm.addExit("done");
  sm.setStartStep("briefs");
  sm.addTransition("briefs", "done", "DONE");
  return sm;
};`,
		"duplicate state name across nested machines": `
const { Workflow, Step, Gate, Role } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sub = new Workflow("sub");
  sub.addStep("dup", new Step(r.slot().addOutcome("DONE", "ok")));
  sub.addExit("out");
  sub.setStartStep("dup");
  sub.addTransition("dup", "out", "DONE");
  const sm = new Workflow("wf");
  sm.addStep("dup", new Step(r.slot().addOutcome("DONE", "ok")));
  sm.addStep("sub", sub);
  sm.addExit("done");
  sm.setStartStep("dup");
  sm.addTransition("dup", "sub", "DONE");
  sm.addTransition("sub", "done", "out");
  return sm;
};`,
		"unhandled nested machine exit": `
const { Workflow, Step, Gate, Role } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sub = new Workflow("sub");
  sub.addStep("a", new Step(r.slot().addOutcome("OK", "ok").addOutcome("FAIL", "no")));
  sub.addExit("ok");
  sub.addExit("fail");
  sub.setStartStep("a");
  sub.addTransition("a", "ok", "OK");
  sub.addTransition("a", "fail", "FAIL");
  const sm = new Workflow("wf");
  sm.addStep("sub", sub);
  sm.addExit("done");
  sm.setStartStep("sub");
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
			src: `const { Workflow, Step, Gate, Role } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("a", new Step(r.slot().addOutcome("DONE", "ok")));
  sm.addStep("orphan", new Step(r.slot().addOutcome("DONE", "ok")));
  sm.addExit("done");
  sm.setStartStep("a");
  sm.addTransition("a", "done", "DONE");
  sm.addTransition("orphan", "done", "DONE");
  return sm;
};`,
			wantLine: true,
		},
		"step reaching no exit": {
			src: `const { Workflow, Step, Gate, Role } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("a", new Step(r.slot().addOutcome("DONE", "ok").addOutcome("TRAP", "stuck")));
  sm.addStep("trap", new Step(r.slot().addOutcome("STAY", "forever")));
  sm.addExit("done");
  sm.setStartStep("a");
  sm.addTransition("a", "done", "DONE");
  sm.addTransition("a", "trap", "TRAP");
  sm.addTransition("trap", "trap", "STAY");
  return sm;
};`,
			wantLine: true,
		},
		"no start state": {
			src: `const { Workflow, Step, Gate, Role } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("a", new Step(r.slot().addOutcome("DONE", "ok")));
  sm.addExit("done");
  sm.addTransition("a", "done", "DONE");
  return sm;
};`,
			wantLine: true,
		},
		"no exit": {
			src: `const { Workflow, Step, Gate, Role } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("a", new Step(r.slot().addOutcome("LOOP", "again")));
  sm.setStartStep("a");
  sm.addTransition("a", "a", "LOOP");
  return sm;
};`,
			wantLine: true,
		},
		"duplicate state name across nested machines": {
			src: `const { Workflow, Step, Gate, Role } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sub = new Workflow("sub");
  sub.addStep("dup", new Step(r.slot().addOutcome("DONE", "ok")));
  sub.addExit("out");
  sub.setStartStep("dup");
  sub.addTransition("dup", "out", "DONE");
  const sm = new Workflow("wf");
  sm.addStep("dup", new Step(r.slot().addOutcome("DONE", "ok")));
  sm.addStep("sub", sub);
  sm.addExit("done");
  sm.setStartStep("dup");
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
		_, err := buildInline(t, `const { Workflow, Step, Gate, Role } = require("lgtm");
const r = new Role("r");
exports.description = "x";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("a", new Step(r.slot().addOutcome("DONE", "ok")));
  sm.addExit("done");
  sm.setStartStep("a");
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
const { Workflow, Step, Gate, Role } = require("lgtm");
const r = new Role("r");
exports.description = "indexed outcomes";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("check", new Step(r.slot().addOutcome("PASS", "ok").addOutcome("FAIL", "bad")));
  sm.addExit("done");
  sm.addExit("failed");
  sm.setStartStep("check");
  sm.addTransition("check", "done", (res) => res.outcomes[0].outcome === "PASS");
  sm.addTransition("check", "failed", (res) => res.outcomes[0].outcome === "FAIL");
  return sm;
};
`)
		assert.Equal(t, "check", snap.Graph.StartStep)
	})

	t.Run("multi-model consensus predicate count >= 2", func(t *testing.T) {
		snap := mustBuild(t, `
const { Workflow, Step, Gate, Role } = require("lgtm");
const r = new Role("reviewer");
exports.description = "consensus";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("review", new Step(r.slot().addOutcome("PASS", "ok").addOutcome("FAIL", "bad")));
  sm.addExit("done");
  sm.addExit("failed");
  sm.setStartStep("review");
  sm.addTransition("review", "done", (res) => res.count("PASS") >= 2);
  sm.addTransition("review", "failed", (res) => res.any("FAIL") || res.count("PASS") < 2);
  return sm;
};
`)
		assert.Equal(t, "review", snap.Graph.StartStep)
	})

	t.Run("multi-model consensus predicate count >= 3", func(t *testing.T) {
		snap := mustBuild(t, `
const { Workflow, Step, Gate, Role } = require("lgtm");
const r = new Role("reviewer");
exports.description = "consensus-3";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("review", new Step(r.slot().addOutcome("PASS", "ok").addOutcome("FAIL", "bad")));
  sm.addExit("done");
  sm.addExit("failed");
  sm.setStartStep("review");
  sm.addTransition("review", "done", (res) => res.count("PASS") >= 3);
  sm.addTransition("review", "failed", (res) => res.any("FAIL") || res.count("PASS") < 3);
  return sm;
};
`)
		assert.Equal(t, "review", snap.Graph.StartStep)
	})

	t.Run("cross-slot mixed-pair predicate with split rev and all-FAIL test", func(t *testing.T) {
		snap := mustBuild(t, `
const { Workflow, Step, Gate, Role } = require("lgtm");
const rev = new Role("rev");
const test = new Role("test");
exports.description = "cross-slot mixed pair";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("check", new Step(
    rev.slot().addOutcome("PASS", "ok").addOutcome("FAIL", "bad"),
    test.slot().addOutcome("PASS", "ok").addOutcome("FAIL", "bad")
  ));
  sm.addExit("escalate");
  sm.addExit("done");
  sm.setStartStep("check");
  sm.addTransition("check", "escalate", (r) => r.of("rev").any("PASS") && r.of("rev").any("FAIL") && r.of("test").all("FAIL"));
  sm.addTransition("check", "done", (r) => r.any("PASS") || r.any("FAIL"));
  return sm;
};
`)
		assert.Equal(t, "check", snap.Graph.StartStep)
	})

	t.Run("two-slot mixed split predicate builds and evaluates", func(t *testing.T) {
		snap := mustBuild(t, `
const { Workflow, Step, Gate, Role } = require("lgtm");
const rev = new Role("rev");
const test = new Role("test");
exports.description = "two-slot mixed split";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("check", new Step(
    rev.slot().addOutcome("PASS", "ok").addOutcome("FAIL", "bad"),
    test.slot().addOutcome("PASS", "ok").addOutcome("FAIL", "bad")
  ));
  sm.addExit("escalate");
  sm.addExit("done");
  sm.setStartStep("check");
  sm.addTransition("check", "escalate", (r) => ["rev", "test"].every((s) => r.of(s).any("PASS") && r.of(s).any("FAIL")));
  sm.addTransition("check", "done", (r) => r.any("PASS") || r.any("FAIL"));
  return sm;
};
`)
		assert.Equal(t, "check", snap.Graph.StartStep)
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
const { Workflow, Step, Gate, Role } = require("lgtm");
const dev = new Role("dev");
exports.description = "find after any guard";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("work", new Step(dev.slot().addOutcome("PASS", "ok").addOutcome("FAIL", "bad")));
  sm.addExit("done");
  sm.addExit("failed");
  sm.setStartStep("work");
  sm.addTransition("work", "failed", (r) => r.any("FAIL") && r.outcomes.find((o) => o.outcome === "FAIL").slot === "dev");
  sm.addTransition("work", "done", (r) => r.all("PASS"));
  return sm;
};
`)
		assert.Equal(t, "work", snap.Graph.StartStep)
	})

	t.Run("split escalation alongside rerouted builds without falsely flagging escalation as reroute", func(t *testing.T) {
		snap := mustBuild(t, `
const { Workflow, Step, Gate, Role, REROUTED } = require("lgtm");
const rev = new Role("rev");
exports.description = "split escalation alongside rerouted";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("review", new Step(
    rev.slot()
      .addOutcome("PASS", "ok")
      .addOutcome("FAIL", "bad")
      .addOutcome(REROUTED, "switch")
  ));
  sm.addExit("done");
  sm.addExit("failed");
  sm.addExit("escalation");
  sm.addExit(REROUTED);
  sm.setStartStep("review");
  sm.addTransition("review", REROUTED, (r) => r.any(REROUTED));
  sm.addTransition("review", "escalation", (r) => !r.all("PASS") && !r.all("FAIL"));
  sm.addTransition("review", "done", "PASS");
  sm.addTransition("review", "failed", "FAIL");
  return sm;
};
`)
		assert.Equal(t, "review", snap.Graph.StartStep)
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
const { Workflow, Step, Gate, Role } = require("lgtm");
const r = new Role("r");
exports.description = "runtime task guard";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("check", new Step(r.slot().addOutcome("CLEAN", "ok").addOutcome("FOUND", "bug")));
  sm.addStep("fast", new Step(r.slot().addOutcome("DONE", "done")));
  sm.addExit("done");
  sm.setStartStep("check");
  sm.addTransition("check", "fast", (res) => res.none("FOUND"), (task) => {
    if (!task || !task.id) throw new Error("must not run at build time");
    return task.reason === "skip";
  });
  sm.addTransition("check", "done", (res) => res.none("FOUND"));
  sm.addTransition("check", "fast", (res) => res.any("FOUND"));
  sm.addTransition("fast", "done", "DONE");
  return sm;
};
`)

	assert.Equal(t, "check", snap.Graph.StartStep)
	ctx := context.Background()
	clean := []workflow.LaunchOutcome{{Slot: "r", Role: "r", Model: "m", Outcome: "CLEAN"}}

	withSkip, err := snap.Evaluate(ctx, "check", workflow.TaskContext{
		ID: "T-1", Workflow: "wf", Step: "check", Round: 1, Reason: "skip",
	}, clean, nil)
	require.NoError(t, err)
	assert.Equal(t, "fast", withSkip.Next)
	require.Len(t, withSkip.Edges, 1)
	assert.Equal(t, 0, withSkip.Edges[0].TransitionIdx)

	withoutSkip, err := snap.Evaluate(ctx, "check", workflow.TaskContext{
		ID: "T-1", Workflow: "wf", Step: "check", Round: 1,
	}, clean, nil)
	require.NoError(t, err)
	assert.Equal(t, "done", withoutSkip.Next)
	require.Len(t, withoutSkip.Edges, 1)
	assert.Equal(t, 1, withoutSkip.Edges[0].TransitionIdx)

	noFallback := mustBuild(t, `
const { Workflow, Step, Gate, Role } = require("lgtm");
const r = new Role("r");
exports.description = "guarded with no fallback";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("check", new Step(r.slot().addOutcome("CLEAN", "ok")));
  sm.addExit("done");
  sm.setStartStep("check");
  sm.addTransition("check", "done", "CLEAN", (task) => task.reason === "allow");
  return sm;
};
`)
	_, err = noFallback.Evaluate(ctx, "check", workflow.TaskContext{
		ID: "T-1", Workflow: "wf", Step: "check", Round: 1,
	}, clean, nil)
	require.Error(t, err, "unmatched guarded transition with no fallback must refuse with a reason")
	assert.Contains(t, err.Error(), "check")
}

func TestUnlimitedLoopBuildsIsReportedAndMarkedOnDiagram(t *testing.T) {
	snap := mustBuild(t, `
const { Workflow, Step, Gate, Role } = require("lgtm");
const dev = new Role("dev");
const rev = new Role("rev");
exports.description = "unlimited loop";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("code", new Step(dev.slot().addOutcome("DONE", "coded")));
  sm.addStep("review", new Step(rev.slot().addOutcome("PASS", "ok").addOutcome("FIX", "fix")));
  sm.addExit("done");
  sm.setStartStep("code");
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
const { Workflow, Step, Gate, Role, limit } = require("lgtm");
const dev = new Role("dev");
const rev = new Role("rev");
exports.description = "diagram test";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("code", new Step(dev.slot().addOutcome("DONE", "coded")));
  sm.addStep("review", new Step(rev.slot().addOutcome("PASS", "ok").addOutcome("FIX", "fix")));
  sm.addStep("gate", new Gate("decide").addOutcome("PASS", "ok"));
  sm.addExit("done");
  sm.setStartStep("code");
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

func TestMermaidDrawsAGateWithTheGateClassAndNoOwnerOrCodeShape(t *testing.T) {
	snap := mustBuild(t, `
const { Workflow, Step, Gate, Role } = require("lgtm");
const dev = new Role("dev");
exports.description = "gate diagram";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("work", new Step(dev.slot().addOutcome("DONE", "ok")));
  sm.addStep("approve", new Gate("decide").addOutcome("PASS", "ship"));
  sm.addExit("done");
  sm.setStartStep("work");
  sm.addTransition("work", "approve", "DONE");
  sm.addTransition("approve", "done", "PASS");
  return sm;
};
`)
	diagram := snap.Graph.Mermaid("", nil)
	assert.Contains(t, diagram, "classDef gate")
	assert.Regexp(t, `class \S+ gate`, diagram)
	assert.NotContains(t, diagram, "owner")
	assert.NotContains(t, diagram, "classDef code")
}

func TestUnlimitedLoopThroughAGateIsNotReportedBecauseTheGateIsADecision(t *testing.T) {
	snap := mustBuild(t, `
const { Workflow, Step, Gate, Role } = require("lgtm");
const dev = new Role("dev");
exports.description = "loop through gate";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("work", new Step(dev.slot().addOutcome("DONE", "ok")));
  sm.addStep("approve", new Gate("decide").addOutcome("RETRY", "again").addOutcome("PASS", "ship"));
  sm.addExit("done");
  sm.setStartStep("work");
  sm.addTransition("work", "approve", "DONE");
  sm.addTransition("approve", "work", "RETRY");
  sm.addTransition("approve", "done", "PASS");
  return sm;
};
`)
	assert.Empty(t, snap.Graph.Unlimited())
}

func TestMermaidLinkStyleMatchesEmittedSubgraphEdgeOrderAndDrawsDescriptivePredicateLabels(t *testing.T) {
	t.Run("linkStyle index points at unlimited subgraph edge, not top-level exit edge", func(t *testing.T) {
		snap := mustBuild(t, `
const { Workflow, Step, Gate, Role } = require("lgtm");
const dev = new Role("dev");
exports.description = "subgraph unlimited loop";
exports.workflow = () => {
  const sub = new Workflow("sub");
  sub.addStep("work", new Step(dev.slot().addOutcome("LOOP", "again").addOutcome("DONE", "ok")));
  sub.addExit("out");
  sub.setStartStep("work");
  sub.addTransition("work", "work", "LOOP");
  sub.addTransition("work", "out", "DONE");

  const sm = new Workflow("wf");
  sm.addStep("sub", sub);
  sm.addExit("done");
  sm.setStartStep("sub");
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
const { Workflow, Step, Gate, Role } = require("lgtm");
const rev = new Role("rev");
exports.description = "predicate labels";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("review", new Step(rev.slot().addOutcome("CLEAN", "ok").addOutcome("FOUND", "bug")));
  sm.addExit("done");
  sm.addExit("failed");
  sm.setStartStep("review");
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
const { Workflow, Step, Gate, Role } = require("lgtm");
const rev = new Role("rev");
exports.description = "negated labels";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("review", new Step(rev.slot().addOutcome("PASS", "ok").addOutcome("FAIL", "bad")));
  sm.addExit("done");
  sm.addExit("failed");
  sm.setStartStep("review");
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
const { Workflow, Step, Gate, Role } = require("lgtm");
const rev = new Role("rev");
exports.description = "comparison labels";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("review", new Step(rev.slot().addOutcome("PASS", "ok").addOutcome("FAIL", "bad")));
  sm.addExit("done");
  sm.addExit("failed");
  sm.setStartStep("review");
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
const { Workflow, Step, Gate, Role } = require("lgtm");
const rev = new Role("rev");
const voted = (o) => (r) => r.any(o);
exports.description = "factory closure labels";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("review", new Step(rev.slot().addOutcome("PASS", "ok").addOutcome("FAIL", "bad")));
  sm.addExit("done");
  sm.addExit("failed");
  sm.setStartStep("review");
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

func TestDiscoverReadsRepositoryAndPersonalWorkflowDirectoriesWithRepositoryPrecedence(t *testing.T) {
	personalDir, repo := t.TempDir(), t.TempDir()
	personalWorkflows := filepath.Join(personalDir, "workflows")
	repoWorkflows := filepath.Join(repo, ".lgtm", "workflows")
	require.NoError(t, os.MkdirAll(personalWorkflows, 0o755))
	require.NoError(t, os.MkdirAll(repoWorkflows, 0o755))

	writeJS := func(path, body string) {
		require.NoError(t, os.WriteFile(path, []byte(body), 0o644))
	}

	writeJS(filepath.Join(repoWorkflows, "roles.js"), `
const { Role } = require("lgtm");
exports.dev = new Role("dev");
`)
	writeJS(filepath.Join(repoWorkflows, "architect.md"), "# role file next to the workflows\n")
	writeJS(filepath.Join(personalWorkflows, "notes.md"), "# not a workflow\n")
	writeJS(filepath.Join(personalWorkflows, "task.js"), `
const { Workflow, Step, Gate, Role } = require("lgtm");
const dev = new Role("dev");
exports.description = "personal task workflow";
exports.workflow = () => {
  const sm = new Workflow("task");
  sm.addStep("a", new Step(dev.slot().addOutcome("DONE", "ok")));
  sm.addExit("done");
  sm.setStartStep("a");
  sm.addTransition("a", "done", "DONE");
  return sm;
};
`)
	writeJS(filepath.Join(personalWorkflows, "hotfix.js"), `
const { Workflow, Step, Gate, Role } = require("lgtm");
const dev = new Role("dev");
exports.description = "personal hotfix workflow";
exports.workflow = () => {
  const sm = new Workflow("hotfix");
  sm.addStep("a", new Step(dev.slot().addOutcome("DONE", "ok")));
  sm.addExit("done");
  sm.setStartStep("a");
  sm.addTransition("a", "done", "DONE");
  return sm;
};
`)
	writeJS(filepath.Join(repoWorkflows, "task.js"), `
const { Workflow, Step, Gate } = require("lgtm");
const { dev } = require("./roles");
exports.description = "repo task workflow";
exports.workflow = () => {
  const sm = new Workflow("task");
  sm.addStep("a", new Step(dev.slot().addOutcome("DONE", "ok")));
  sm.addExit("done");
  sm.setStartStep("a");
  sm.addTransition("a", "done", "DONE");
  return sm;
};
`)

	found, err := workflow.Discover(personalDir, repo)
	require.NoError(t, err)
	byName := map[string]workflow.Discovered{}
	for _, d := range found {
		byName[d.Name] = d
	}
	assert.Len(t, found, 2, "roles.js is a library, .md files are skipped and duplicate task.js is deduplicated")
	assert.NotContains(t, byName, "roles")
	assert.NotContains(t, byName, "architect")
	assert.NotContains(t, byName, "notes")
	assert.Equal(t, "repo task workflow", byName["task"].Description, "repository workflow wins on name clash")
	assert.Equal(t, "repo", byName["task"].Source)
	assert.Equal(t, "personal hotfix workflow", byName["hotfix"].Description)
	assert.Equal(t, "personal", byName["hotfix"].Source)

	foundTask, err := workflow.Find(personalDir, repo, "task")
	require.NoError(t, err)
	assert.Equal(t, "repo task workflow", foundTask.Description, "Find must obey repository-over-personal precedence")
	assert.Equal(t, "repo", foundTask.Source)
	assert.Equal(t, filepath.Join(repoWorkflows, "task.js"), foundTask.File)

	foundHotfix, err := workflow.Find(personalDir, repo, "hotfix")
	require.NoError(t, err)
	assert.Equal(t, "personal hotfix workflow", foundHotfix.Description)
	assert.Equal(t, "personal", foundHotfix.Source)
	assert.Equal(t, filepath.Join(personalWorkflows, "hotfix.js"), foundHotfix.File)

	writeJS(filepath.Join(repoWorkflows, "half.js"), `exports.description = "missing workflow export";`)
	_, err = workflow.Discover(personalDir, repo)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "half.js")
}

func TestDiscoverIgnoresTheLegacyRepositoryWorkflowDirectory(t *testing.T) {
	personalDir, repo := t.TempDir(), t.TempDir()
	oldDir := filepath.Join(repo, "lgtm", "workflows")
	require.NoError(t, os.MkdirAll(oldDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(oldDir, "task.js"), []byte(`
const { Workflow, Step, Role } = require("lgtm");
const dev = new Role("dev");
exports.description = "old location";
exports.workflow = () => {
  const sm = new Workflow("task");
  sm.addStep("a", new Step(dev.slot().addOutcome("DONE", "ok")));
  sm.addExit("done");
  sm.setStartStep("a");
  sm.addTransition("a", "done", "DONE");
  return sm;
};
`), 0o644))

	found, err := workflow.Discover(personalDir, repo)
	require.NoError(t, err)
	assert.Empty(t, found, "<repo>/lgtm/workflows is no longer read")
	_, err = workflow.Find(personalDir, repo, "task")
	require.Error(t, err)
}

func TestDiscoverAndFindRefuseSymlinkEscapingWorkflowDirectory(t *testing.T) {
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "outside.js")
	require.NoError(t, os.WriteFile(outsideFile, []byte(`
const { Role } = require("lgtm");
exports.dev = new Role("dev");
`), 0o644))

	personalDir, repoDir := t.TempDir(), t.TempDir()
	wfDir := filepath.Join(repoDir, ".lgtm", "workflows")
	libDir := filepath.Join(wfDir, "lib")
	require.NoError(t, os.MkdirAll(libDir, 0o755))

	relTarget, err := filepath.Rel(libDir, outsideFile)
	require.NoError(t, err)
	if err := os.Symlink(relTarget, filepath.Join(libDir, "escaped.js")); err != nil {
		t.Skipf("no symlinks: %v", err)
	}

	require.NoError(t, os.WriteFile(filepath.Join(wfDir, "wf.js"), []byte(`
const { Workflow, Step, Gate } = require("lgtm");
const { dev } = require("./lib/escaped");
exports.description = "symlink escape";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("a", new Step(dev.slot().addOutcome("DONE", "ok")));
  sm.addExit("done");
  sm.setStartStep("a");
  sm.addTransition("a", "done", "DONE");
  return sm;
};
`), 0o644))

	_, err = workflow.Find(personalDir, repoDir, "wf")
	require.Error(t, err, "Find must refuse requiring a relative symlink pointing outside the workflow directory")

	_, err = workflow.Discover(personalDir, repoDir)
	require.Error(t, err, "Discover must refuse requiring a relative symlink pointing outside the workflow directory")
}

func TestSnapshotIsIsolatedFromLaterDiskEdits(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "roles.js"), []byte(`
const { Role } = require("lgtm");
exports.dev = new Role("dev", (b) => b.addInstruction("v1 role instruction"));
`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "task.js"), []byte(`
const { Workflow, Step, Gate } = require("lgtm");
const { dev } = require("./roles");
exports.description = "snapshot test";
exports.workflow = () => {
  const sm = new Workflow("task");
  sm.addStep("work", new Step(dev.slot((b) => b.addInstruction("v1 step")).addOutcome("DONE", "ok")));
  sm.addExit("done");
  sm.setStartStep("work");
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
		{Kind: "text", Value: "v1 role instruction"},
		{Kind: "text", Value: "v1 step"},
	}, briefs[0].Items)
}

func TestEnterComputesBriefItemsInOrderSoulResumeHelpersAndLaunchFields(t *testing.T) {
	snap := mustBuild(t, `
const { Workflow, Step, Gate, Role, file } = require("lgtm");

const helper = new Role("writer", (b) => b.addInstruction(file("writer.md")));
const arch = new Role("architect", (b) => {
  b.addInstruction(file("architect.md"));
  b.addInstruction("then say this");
  b.addInstruction(file("second.md"));
  b.setSoul("SOUL.md");
  b.addSkill("domain-naming");
  b.addHelper(helper, "polish");
});

exports.description = "brief features";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.setWorktree((task) => ".wt/" + task.id);
  sm.addStep("design", new Step(
    arch.slot((b, task) => {
      b.resume(arch);
      b.addInstruction("round " + task.round + " reason=" + task.reason);
      b.addAttachment([task.answers("prior"), null, ""]);
      b.addLaunchInstruction("write into " + task.runDir);
      b.addCommand("make", ["test", "-v"]);
      b.setInteractive();
    }).addOutcome("DONE", "design ready")
  ));
  sm.addStep("override", new Step(
    arch.slot((b) => {
      b.clear();
      b.clearHelpers();
      b.addInstruction("fresh only");
    }).addOutcome("DONE", "ok")
  ));
  sm.addStep("scoped", new Step(
    arch.slot((b) => b.resume("architect", { inWorkflow: true })).addOutcome("DONE", "ok")
  ));
  sm.addExit("done");
  sm.setStartStep("design");
  sm.addTransition("design", "override", "DONE");
  sm.addTransition("override", "scoped", "DONE");
  sm.addTransition("scoped", "done", "DONE");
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
		RunDir:   "/run",
		Answers:  map[string][]string{"prior": {"/r/1-a.md"}},
	})
	require.NoError(t, err)
	require.Len(t, briefs, 1)
	b := briefs[0]
	assert.Equal(t, "architect", b.Slot)
	assert.Equal(t, "architect", b.Role)
	assert.Equal(t, "SOUL.md", b.Soul)
	assert.Equal(t, "architect", b.ResumeRole)
	assert.False(t, b.ResumeInWorkflow)
	assert.True(t, b.Interactive)
	assert.Equal(t, []workflow.BriefItem{
		{Kind: "file", Value: "architect.md"},
		{Kind: "text", Value: "then say this"},
		{Kind: "file", Value: "second.md"},
		{Kind: "skill", Value: "domain-naming"},
		{Kind: "text", Value: "round 1 reason=feature"},
		{Kind: "attachment", Value: "/r/1-a.md"},
		{Kind: "launch-instruction", Value: "write into /run"},
	}, b.Items, "instructions keep the order the workflow added them; null and empty attachments are skipped")
	assert.Equal(t, []workflow.Command{{Program: "make", Args: []string{"test", "-v"}}}, b.Commands)
	require.Len(t, b.Helpers, 1)
	assert.Equal(t, "writer", b.Helpers[0].Slot)
	assert.Equal(t, "writer", b.Helpers[0].Role)

	over, err := snap.Enter(context.Background(), "override", workflow.TaskContext{ID: "T-42", Step: "override", Round: 1})
	require.NoError(t, err)
	require.Len(t, over, 1)
	assert.Empty(t, over[0].Helpers, "clearHelpers removes role helpers")
	assert.Empty(t, over[0].Soul, "clear drops what the role initializer set")
	assert.Equal(t, []workflow.BriefItem{{Kind: "text", Value: "fresh only"}}, over[0].Items)

	scoped, err := snap.Enter(context.Background(), "scoped", workflow.TaskContext{ID: "T-42", Step: "scoped", Round: 1})
	require.NoError(t, err)
	require.Len(t, scoped, 1)
	assert.Equal(t, "architect", scoped[0].ResumeRole, "resume accepts a role name")
	assert.True(t, scoped[0].ResumeInWorkflow, "resume with inWorkflow looks only inside the current nested workflow")
}

func TestAddInstructionTakesTextOrFileAndRefusesAnythingElse(t *testing.T) {
	for name, arg := range map[string]string{
		"number":       `42`,
		"null":         `null`,
		"empty string": `""`,
		"object":       `{ path: "x.md" }`,
		"array":        `["x.md"]`,
	} {
		t.Run(name, func(t *testing.T) {
			snap := mustBuild(t, `
const { Workflow, Step, Role } = require("lgtm");
const dev = new Role("dev", (b) => b.addInstruction(`+arg+`));
exports.description = "bad instruction";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("a", new Step(dev.slot().addOutcome("DONE", "ok")));
  sm.addExit("done");
  sm.setStartStep("a");
  sm.addTransition("a", "done", "DONE");
  return sm;
};
`)
			_, err := snap.Enter(context.Background(), "a", workflow.TaskContext{ID: "T-1", Step: "a", Round: 1, Reason: "feature"})
			require.Error(t, err, "addInstruction(%s) must be refused when a task enters the step", arg)
			assert.Contains(t, err.Error(), "addInstruction")
		})
	}
}

func TestFileRefIsFrozenAndNotAPlainString(t *testing.T) {
	snap := mustBuild(t, `
const { Workflow, Step, Role, file } = require("lgtm");
const ref = file("role.md");
if (!Object.isFrozen(ref)) throw new Error("file(path) must return a frozen reference");
const dev = new Role("dev", (b) => b.addInstruction(ref));
exports.description = "file ref";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("a", new Step(dev.slot().addOutcome("DONE", "ok")));
  sm.addExit("done");
  sm.setStartStep("a");
  sm.addTransition("a", "done", "DONE");
  return sm;
};
`)
	briefs, err := snap.Enter(context.Background(), "a", workflow.TaskContext{ID: "T-1", Step: "a", Round: 1})
	require.NoError(t, err)
	require.Len(t, briefs, 1)
	assert.Equal(t, []workflow.BriefItem{{Kind: "file", Value: "role.md"}}, briefs[0].Items)
}

func TestGateBriefRefusesMethodsThatApplyOnlyToAnAgentLaunch(t *testing.T) {
	for _, call := range []string{
		`b.addSkill("x")`,
		`b.setSoul("SOUL.md")`,
		`b.addHelper(other, "x")`,
		`b.resume(other)`,
		`b.setInteractive()`,
		`b.addLaunchInstruction("x")`,
	} {
		method := call[2:strings.Index(call, "(")]
		t.Run(method, func(t *testing.T) {
			_, err := buildInline(t, `
const { Workflow, Step, Gate, Role } = require("lgtm");
const other = new Role("other");
exports.description = "gate misuse";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("ask", new Gate((b) => { `+call+`; }).addOutcome("YES", "yes"));
  sm.addExit("done");
  sm.setStartStep("ask");
  sm.addTransition("ask", "done", "YES");
  return sm;
};
`)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "gate brief: "+method+" applies only to an agent launch")
		})
	}

	t.Run("instructions, attachments and commands are allowed", func(t *testing.T) {
		snap := mustBuild(t, `
const { Workflow, Gate, file } = require("lgtm");
exports.description = "gate brief";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("ask", new Gate((b) => {
    b.addInstruction("decide");
    b.addInstruction(file("gate.md"));
    b.addAttachment("/x/answer.md");
    b.addCommand("git", ["status"]);
  }).addOutcome("YES", "yes"));
  sm.addExit("done");
  sm.setStartStep("ask");
  sm.addTransition("ask", "done", "YES");
  return sm;
};
`)
		briefs, err := snap.Enter(context.Background(), "ask", workflow.TaskContext{ID: "T-1", Step: "ask", Round: 1})
		require.NoError(t, err)
		require.Len(t, briefs, 1)
		assert.Equal(t, "gate", briefs[0].Kind)
		assert.Equal(t, []workflow.BriefItem{
			{Kind: "text", Value: "decide"},
			{Kind: "file", Value: "gate.md"},
			{Kind: "attachment", Value: "/x/answer.md"},
		}, briefs[0].Items)
		assert.Equal(t, []workflow.Command{{Program: "git", Args: []string{"status"}}}, briefs[0].Commands)
	})
}

func TestRemovedSDKNamesFailAtBuildNamingTheName(t *testing.T) {
	const tail = `
exports.description = "stale";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("a", new Step(dev.slot().addOutcome("DONE", "ok")));
  sm.addExit("done");
  sm.setStartStep("a");
  sm.addTransition("a", "done", "DONE");
  return sm;
};
`
	const head = `const { Workflow, Step, Gate, Role } = require("lgtm");
`
	cases := map[string]struct{ name, src string }{
		"StateMachine export": {"StateMachine", `const { StateMachine } = require("lgtm");
exports.description = "stale";
exports.workflow = () => new StateMachine("wf");
`},
		"State export": {"State", `const { State } = require("lgtm");
exports.description = "stale";
exports.workflow = () => new State();
`},
		"reroute export": {"reroute", `const { reroute } = require("lgtm");
exports.description = "stale";
exports.workflow = () => reroute("x");
`},
		"git export": {"git", `const { git } = require("lgtm");
exports.description = "stale";
exports.workflow = () => git;
`},
		"addState": {"addState", head + `const dev = new Role("dev");
const make = () => {
  const sm = new Workflow("wf");
  sm.addState("a", new Step(dev.slot().addOutcome("DONE", "ok")));
  return sm;
};
exports.description = "stale";
exports.workflow = make;
`},
		"setStartState": {"setStartState", head + `const dev = new Role("dev");
exports.description = "stale";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("a", new Step(dev.slot().addOutcome("DONE", "ok")));
  sm.addExit("done");
  sm.setStartState("a");
  return sm;
};
`},
		"addCheck": {"addCheck", head + `const dev = new Role("dev");
exports.description = "stale";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addCheck("git", "git", ["--version"]);
  return sm;
};
`},
		"Role.task": {"task", head + `const dev = new Role("dev");
exports.description = "stale";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("a", new Step(dev.task().addOutcome("DONE", "ok")));
  return sm;
};
`},
		"Slot.helper": {"helper", head + `const dev = new Role("dev");
const w = new Role("writer");
exports.description = "stale";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("a", new Step(dev.slot().helper(w).addOutcome("DONE", "ok")));
  return sm;
};
`},
	}
	for _, m := range []string{"read", "say", "skill", "attach", "soul", "command", "continue", "interactive", "helper"} {
		call := `b.` + m + `("x")`
		if m == "interactive" {
			call = `b.interactive()`
		}
		cases["brief."+m+" in a role initializer"] = struct{ name, src string }{m, head + `const dev = new Role("dev", (b) => { ` + call + `; });` + tail}
		cases["brief."+m+" in a step callback"] = struct{ name, src string }{m, head + `const dev = new Role("dev");
exports.description = "stale";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("a", new Step(dev.slot((b) => { ` + call + `; }).addOutcome("DONE", "ok")));
  sm.addExit("done");
  sm.setStartStep("a");
  sm.addTransition("a", "done", "DONE");
  return sm;
};
`}
		cases["brief."+m+" in a gate callback"] = struct{ name, src string }{m, head + `exports.description = "stale";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("a", new Gate((b) => { ` + call + `; }).addOutcome("DONE", "ok"));
  sm.addExit("done");
  sm.setStartStep("a");
  sm.addTransition("a", "done", "DONE");
  return sm;
};
`}
	}
	for _, m := range []string{"lastBrief", "get", "set", "data"} {
		use := `task.` + m + `("k")`
		if m == "data" {
			use = `task.data`
		}
		cases["task."+m] = struct{ name, src string }{m, head + `const dev = new Role("dev", (b, task) => { ` + use + `; });` + tail}
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := buildInline(t, tc.src)
			require.Error(t, err, "stale SDK name must fail at load")
			assert.Contains(t, err.Error(), tc.name, "the error names the removed SDK name")
			assert.Contains(t, err.Error(), "removed")
			assert.NotContains(t, err.Error(), "__lgtm_driver__")
		})
	}
}

func TestBuildProbeSwallowsOrdinaryCallbackErrors(t *testing.T) {
	t.Run("a callback reading an answer of an empty task still builds", func(t *testing.T) {
		snap, err := buildInline(t, `
const { Workflow, Step, Role } = require("lgtm");
const dev = new Role("dev");
exports.description = "dynamic brief";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("a", new Step(dev.slot((b, task) => {
    b.addAttachment(task.lastAnswer("a"));
    b.addInstruction("seen " + task.answers("a")[0].length);
  }).addOutcome("DONE", "ok")));
  sm.addExit("done");
  sm.setStartStep("a");
  sm.addTransition("a", "done", "DONE");
  return sm;
};
`)
		require.NoError(t, err)
		assert.Equal(t, "a", snap.Graph.StartStep)
	})
}

func TestSetWorktreeIsRefusedOnANestedWorkflowInEitherCallOrder(t *testing.T) {
	for name, body := range map[string]string{
		"before addStep": `
  sub.setWorktree(".wt/{id}");
  sm.addStep("sub", sub);`,
		"after addStep": `
  sm.addStep("sub", sub);
  sub.setWorktree(".wt/{id}");`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := buildInline(t, `
const { Workflow, Step, Role } = require("lgtm");
const dev = new Role("dev");
exports.description = "nested worktree";
exports.workflow = () => {
  const sub = new Workflow("sub");
  sub.addStep("work", new Step(dev.slot().addOutcome("DONE", "ok")));
  sub.addExit("out");
  sub.setStartStep("work");
  sub.addTransition("work", "out", "DONE");
  const sm = new Workflow("wf");`+body+`
  sm.addExit("done");
  sm.setStartStep("sub");
  sm.addTransition("sub", "done", "out");
  return sm;
};
`)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "setWorktree")
		})
	}
}

func TestAddCommandLandsInTheBriefOfASlotAndOfItsHelpers(t *testing.T) {
	snap := mustBuild(t, `
const { Workflow, Step, Role } = require("lgtm");
const writer = new Role("writer", (b) => b.addCommand("fmt"));
const dev = new Role("dev", (b) => {
  b.addCommand("go", ["build", "./..."]);
  b.addHelper(writer);
});
exports.description = "commands";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("a", new Step(dev.slot((b) => b.addCommand("go", ["test", "./..."])).addOutcome("DONE", "ok")));
  sm.addExit("done");
  sm.setStartStep("a");
  sm.addTransition("a", "done", "DONE");
  return sm;
};
`)
	briefs, err := snap.Enter(context.Background(), "a", workflow.TaskContext{ID: "T-1", Step: "a", Round: 1})
	require.NoError(t, err)
	require.Len(t, briefs, 1)
	assert.Equal(t, []workflow.Command{
		{Program: "go", Args: []string{"build", "./..."}},
		{Program: "go", Args: []string{"test", "./..."}},
	}, briefs[0].Commands, "commands keep the order they were added")
	require.Len(t, briefs[0].Helpers, 1)
	assert.Equal(t, []workflow.Command{{Program: "fmt"}}, briefs[0].Helpers[0].Commands)
}

func TestSlotNamingAndAddOutcomeAndAddHelperOnSlot(t *testing.T) {
	snap := mustBuild(t, `
const { Workflow, Step, Role } = require("lgtm");
const rev = new Role("reviewer");
const writer = new Role("writer");
exports.description = "slots";
exports.workflow = () => {
  const sm = new Workflow("wf");
  sm.addStep("once", new Step(rev.slot().addOutcome("PASS", "ok").addHelper(writer, "polish")));
  sm.addStep("twice", new Step(
    rev.slot().addOutcome("PASS", "ok"),
    rev.slot().addOutcome("PASS", "ok")
  ));
  sm.addStep("named", new Step(
    rev.slot().as("alpha").addOutcome("PASS", "ok"),
    rev.slot().as("beta").addOutcome("PASS", "ok")
  ));
  sm.addExit("done");
  sm.setStartStep("once");
  sm.addTransition("once", "twice", "PASS");
  sm.addTransition("twice", "named", "PASS");
  sm.addTransition("named", "done", "PASS");
  return sm;
};
`)
	slotsOf := func(step string) []string {
		briefs, err := snap.Enter(context.Background(), step, workflow.TaskContext{ID: "T-1", Step: step, Round: 1})
		require.NoError(t, err)
		var slots []string
		for _, b := range briefs {
			slots = append(slots, b.Slot)
		}
		return slots
	}
	assert.Equal(t, []string{"reviewer"}, slotsOf("once"), "a role seated once keeps its own name")
	assert.Equal(t, []string{"reviewer-1", "reviewer-2"}, slotsOf("twice"), "a role seated twice is numbered")
	assert.Equal(t, []string{"alpha", "beta"}, slotsOf("named"), "as(name) names the slot")

	briefs, err := snap.Enter(context.Background(), "once", workflow.TaskContext{ID: "T-1", Step: "once", Round: 1})
	require.NoError(t, err)
	require.Len(t, briefs[0].Helpers, 1)
	assert.Equal(t, "writer", briefs[0].Helpers[0].Role)
	assert.Equal(t, []workflow.BriefItem{{Kind: "text", Value: "polish"}}, briefs[0].Helpers[0].Items)
}

func TestRunCommandsRunsEachDistinctCommandOnceInOrderAndTreatsExitCodeAsData(t *testing.T) {
	helper := buildTestCmd(t)
	dir := t.TempDir()

	logs, err := workflow.RunCommands(context.Background(), []workflow.Command{
		{Program: helper, Args: []string{"-out", "one\n"}},
		{Program: helper, Args: []string{"-out", "one\n"}},
		{Program: helper, Args: []string{"-out", "bad\n", "-err", "boom\n", "-exit", "3"}},
		{Program: helper, Args: []string{"-out", "one\n"}},
	}, dir, []string{helper})
	require.NoError(t, err, "a non-zero exit code is data, not an error")
	require.Len(t, logs, 2, "identical (program, args) run once, in first-appearance order")

	assert.Equal(t, helper, logs[0].Program)
	assert.Equal(t, []string{"-out", "one\n"}, logs[0].Args)
	assert.Equal(t, 0, logs[0].ExitCode)
	assert.Equal(t, "one", strings.TrimSpace(logs[0].Stdout))

	assert.Equal(t, 3, logs[1].ExitCode)
	assert.Equal(t, "bad", strings.TrimSpace(logs[1].Stdout))
	assert.Equal(t, "boom", strings.TrimSpace(logs[1].Stderr))
}

func TestRunCommandsRunsInTheGivenDirectoryWithoutAShell(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("pwd is not a program on Windows")
	}
	pwd, err := exec.LookPath("pwd")
	require.NoError(t, err)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)

	logs, err := workflow.RunCommands(context.Background(), []workflow.Command{{Program: pwd}}, dir, []string{pwd})
	require.NoError(t, err)
	require.Len(t, logs, 1)
	assert.Equal(t, dir, strings.TrimSpace(logs[0].Stdout))

	marker := filepath.Join(dir, "shell-ran")
	echo, err := exec.LookPath("echo")
	require.NoError(t, err)
	logs, err = workflow.RunCommands(context.Background(), []workflow.Command{{Program: echo, Args: []string{"x;", "touch", marker}}}, dir, []string{echo})
	require.NoError(t, err)
	require.Len(t, logs, 1)
	assert.NoFileExists(t, marker, "arguments are not interpreted by a shell")
}

func TestRunCommandsChecksEveryProgramBeforeRunningAny(t *testing.T) {
	helper := buildTestCmd(t)
	dir := t.TempDir()
	marker := filepath.Join(dir, "ran")
	touch := func() workflow.Command {
		return workflow.Command{Program: helper, Args: []string{"-out", "x"}}
	}

	t.Run("a program outside allowed-programs refuses the chain and runs nothing", func(t *testing.T) {
		logs, err := workflow.RunCommands(context.Background(), []workflow.Command{
			touch(),
			{Program: "forbidden-program", Args: []string{marker}},
		}, dir, []string{helper})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "forbidden-program")
		assert.Contains(t, err.Error(), "allowed-programs")
		assert.Empty(t, logs, "an earlier command of the same step must not have run")
	})

	t.Run("an allowed program that is not on PATH refuses the chain and runs nothing", func(t *testing.T) {
		logs, err := workflow.RunCommands(context.Background(), []workflow.Command{
			touch(),
			{Program: "lgtm-no-such-program-xyz"},
		}, dir, []string{helper, "lgtm-no-such-program-xyz"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "lgtm-no-such-program-xyz")
		assert.Empty(t, logs)
	})

	t.Run("a refused chain leaves no trace of the earlier command", func(t *testing.T) {
		touchBin := buildTouchCmd(t)
		_, err := workflow.RunCommands(context.Background(), []workflow.Command{
			{Program: touchBin, Args: []string{marker}},
			{Program: "forbidden-program"},
		}, dir, []string{touchBin})
		require.Error(t, err)
		assert.NoFileExists(t, marker)
	})
}

func buildTouchCmd(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join(dir, "main.go")
	const code = `package main

import "os"

func main() {
	for _, p := range os.Args[1:] {
		if err := os.WriteFile(p, nil, 0o644); err != nil {
			os.Exit(1)
		}
	}
}
`
	require.NoError(t, os.WriteFile(src, []byte(code), 0o644))
	bin := filepath.Join(dir, "touchcmd")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	out, err := exec.Command("go", "build", "-o", bin, src).CombinedOutput()
	require.NoError(t, err, string(out))
	return bin
}

func TestEvaluateMultiAssignmentPredicatesGuardsLimitsAndNestedExits(t *testing.T) {
	snap := mustBuild(t, `
const { Workflow, Step, Gate, Role, limit } = require("lgtm");

const rev = new Role("reviewer");
const sec = new Role("security");

exports.description = "multi-outcome evaluation";
exports.workflow = () => {
  const inner = new Workflow("inner");
  inner.addStep("review", new Step(
    rev.slot().as("rev-a").addOutcome("CLEAN", "ok").addOutcome("FOUND", "bug"),
    sec.slot().as("sec-a").addOutcome("CLEAN", "ok").addOutcome("FOUND", "vuln")
  ));
  inner.addExit("passed");
  inner.addExit("failed");
  inner.setStartStep("review");
  inner.addTransition("review", "passed", (results) => {
    if ("outcome" in results.of("rev-a")) throw new Error("sub-Results must not expose .outcome");
    return results.all("CLEAN");
  });
  inner.addTransition("review", "review", (results) => results.any("FOUND"), limit(1));
  inner.addTransition("review", "failed", (results) => results.any("FOUND"));

  const sm = new Workflow("wf");
  sm.addStep("inner", inner);
  sm.addStep("gate", new Gate("decide").addOutcome("OK", "ok"));
  sm.addExit("done");
  sm.setStartStep("inner");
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
