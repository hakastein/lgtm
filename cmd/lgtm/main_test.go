package main_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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

func workspace(t *testing.T, settings string) (dir string, run func(dir string, args ...string) (string, error)) {
	t.Helper()
	dir = t.TempDir()
	skills, err := filepath.Abs(filepath.Join("..", "..", "skills"))
	require.NoError(t, err)
	prices := filepath.Join(t.TempDir(), "prices.json")
	require.NoError(t, os.WriteFile(prices, []byte(`{"m": {"litellm_provider": "anthropic", "mode": "chat"}}`), 0o644))
	settings = "models: [m]\nskill-dirs: [" + skills + "]\nprices: " + prices + "\n" + settings
	require.NoError(t, os.WriteFile(filepath.Join(dir, "lgtm.yaml"), []byte(settings), 0o644))
	config, data := t.TempDir(), t.TempDir()
	return dir, func(dir string, args ...string) (string, error) {
		cmd := exec.Command(lgtm, args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "XDG_CONFIG_HOME="+config, "APPDATA="+config, "XDG_DATA_HOME="+data)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
}

func TestOutsideGitATaskGoesUpToApprovalAndStopsBeforeDevelopment(t *testing.T) {
	dir, lgtm := workspace(t, "")
	sub := filepath.Join(dir, "pkg")
	require.NoError(t, os.Mkdir(sub, 0o755))

	out, err := lgtm(sub, "config")
	require.NoError(t, err, out)
	assert.Contains(t, out, "models:\n  - m", "lgtm.yaml of the parent directory applies")

	out, err = lgtm(sub, "task", "T-1")
	require.NoError(t, err, out)
	assert.Contains(t, out, "step: design")
	assert.Contains(t, out, "events:\n  - DONE")
	for _, want := range []string{"step: design-review", "step: approval"} {
		out, err = lgtm(dir, "advance", "T-1", "DONE")
		require.NoError(t, err, out)
		assert.Contains(t, out, want)
	}

	out, err = lgtm(sub, "advance", "T-1", "APPROVED")
	require.Error(t, err)
	assert.Contains(t, out, "git")

	out, err = lgtm(dir, "status")
	require.NoError(t, err, out)
	assert.Equal(t, "T-1\tapproval\tround 1", strings.TrimSpace(out))

	out, err = lgtm(dir, "workflow", "--task", "T-1")
	require.NoError(t, err, out)
	assert.Contains(t, out, "flowchart LR")
	assert.Contains(t, out, `s0 <---|"CHANGES_REQUESTED"| s3`)
	assert.Contains(t, out, `s5 <-.-|"NEEDS_FIX 0/3"| s6`)
	assert.Contains(t, out, "class s3 current")
}

func TestCheckRunsToolChecksInItsOwnShell(t *testing.T) {
	dir, lgtm := workspace(t, `tools:
  ready:
    for: [all]
    check: test -n "$PATH" && exit 0
  missing:
    for: [all]
    check: exit 3
`)

	out, err := lgtm(dir, "check")
	require.Error(t, err)
	assert.Contains(t, out, "ok    tools.ready")
	assert.Contains(t, out, "FAIL  tools.missing")
	assert.Contains(t, out, "--    run: ")
}

func TestWorkflowDrawsEachWorkflowByName(t *testing.T) {
	dir, lgtm := workspace(t, `workflows:
  short:
    initial: scan
    states:
      scan: {meta: {by: orchestrator}, on: {DONE: done}}
      done: {type: final}
`)

	out, err := lgtm(dir, "workflow")
	require.NoError(t, err, out)
	assert.Regexp(t, "(?s)^## short\n\n```mermaid\nflowchart LR\n.*\n```\n\n## task\n\n```mermaid\nflowchart LR\n", out)

	out, err = lgtm(dir, "workflow", "short")
	require.NoError(t, err, out)
	assert.True(t, strings.HasPrefix(out, "## short\n"), out)
	assert.NotContains(t, out, "## task")

	out, err = lgtm(dir, "workflow", "nope")
	require.Error(t, err)
	assert.Contains(t, out, "short, task")

	out, err = lgtm(dir, "task", "T-1")
	require.NoError(t, err, out)
	out, err = lgtm(dir, "workflow", "short", "--task", "T-1")
	require.Error(t, err, out)
	assert.Contains(t, out, "name no workflow with it")
}

func TestANewTaskStartsAtTheFirstStepOfTheWorkflowNamed(t *testing.T) {
	dir, lgtm := workspace(t, `workflow: short
workflows:
  short:
    initial: scan
    states:
      scan: {meta: {by: orchestrator}, on: {DONE: done}}
      done: {type: final}
`)

	out, err := lgtm(dir, "task", "T-1")
	require.NoError(t, err, out)
	assert.Contains(t, out, "step: scan")

	out, err = lgtm(dir, "workflow", "--task", "T-1")
	require.NoError(t, err, out)
	assert.True(t, strings.HasPrefix(out, "## short\n"), out)
}

func TestWorkflowDrawsTheWorkflowsGivenToTheRun(t *testing.T) {
	dir, lgtm := workspace(t, "")
	extra := filepath.Join(t.TempDir(), "extra.yaml")
	require.NoError(t, os.WriteFile(extra, []byte("workflows:\n  short:\n    initial: scan\n    states:\n      scan: {meta: {by: orchestrator}, on: {DONE: done}}\n      done: {type: final}\n"), 0o644))
	out, err := lgtm(dir, "check", "-f", extra)
	require.NoError(t, err, out)

	out, err = lgtm(dir, "workflow")
	require.NoError(t, err, out)
	assert.Contains(t, out, "## short\n")
	assert.Contains(t, out, "## task\n")

	out, err = lgtm(dir, "workflow", "short")
	require.NoError(t, err, out)
	assert.True(t, strings.HasPrefix(out, "## short\n"), out)
}

func TestTheOldPipelineKeyIsRefusedFromAFileAndFromSet(t *testing.T) {
	dir, lgtm := workspace(t, "pipeline:\n  initial: design\n")

	out, err := lgtm(dir, "config")
	require.Error(t, err)
	assert.Contains(t, out, "lgtm.yaml")
	assert.Contains(t, out, "workflows.task")

	require.NoError(t, os.WriteFile(filepath.Join(dir, "lgtm.yaml"), []byte("models: [m]\n"), 0o644))
	out, err = lgtm(dir, "check", "--set", "pipeline.initial=plan")
	require.Error(t, err)
	assert.Contains(t, out, "workflows.task")
}

func TestWorkflowRefusesANameWithAnEmptyTask(t *testing.T) {
	dir, lgtm := workspace(t, "")

	out, err := lgtm(dir, "workflow", "task", "--task=")

	require.Error(t, err, out)
	assert.Contains(t, out, "name no workflow with it")
}

func TestWorkflowRefusesAnEmptyTask(t *testing.T) {
	dir, lgtm := workspace(t, "")

	out, err := lgtm(dir, "workflow", "--task=")

	require.Error(t, err, out)
	assert.Contains(t, out, "--task needs a task ID")
}

func TestTheReportReadsTasksByTheWorkflowOfTheRun(t *testing.T) {
	dir, lgtm := workspace(t, `workflows:
  short:
    initial: scan
    states:
      scan: {meta: {by: orchestrator}, on: {DONE: done}}
      done: {type: final}
`)
	out, err := lgtm(dir, "check", "--set", "workflow=short")
	require.NoError(t, err, out)

	out, err = lgtm(dir, "report", "--json")
	require.NoError(t, err, out)
	var r struct {
		StepOrder []string `json:"stepOrder"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &r), out)
	assert.Equal(t, []string{"scan", "done"}, r.StepOrder)
}

func TestRefusedValuesAreNotStored(t *testing.T) {
	dir, lgtm := workspace(t, "")

	out, err := lgtm(dir, "check", "--set", "workflows.task.initial=plan")
	require.Error(t, err)
	assert.Contains(t, out, "workflows.task.states: is required (from run)")

	out, err = lgtm(dir, "check", "--set", "workflows.0x1.initial=done")
	require.Error(t, err)
	assert.Contains(t, out, "workflows.0x1: a workflow name is letters and digits")

	out, err = lgtm(dir, "task", "T-1", "--set", "workflow=nope")
	require.Error(t, err)
	assert.Contains(t, out, "workflow: nope is not in workflows (from task T-1)")

	out, err = lgtm(dir, "config", "--task", "T-1")
	require.NoError(t, err, out)
	assert.Contains(t, out, "workflow: task")
}
