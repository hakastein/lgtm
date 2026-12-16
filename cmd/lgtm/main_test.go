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

func workspace(t *testing.T, settings string) (dir string, run func(dir string, args ...string) (string, error)) {
	t.Helper()
	dir = t.TempDir()
	skills, err := filepath.Abs(filepath.Join("..", "..", "skills"))
	require.NoError(t, err)
	prices := filepath.Join(t.TempDir(), "prices.json")
	require.NoError(t, os.WriteFile(prices, []byte(`{"m": {"litellm_provider": "anthropic", "mode": "chat"}}`), 0o644))
	settings = "models: [m]\nworktree: .wt/{id}\nskill-dirs: [" + strconv.Quote(skills) + "]\nprices: " + strconv.Quote(prices) + "\n" + settings
	require.NoError(t, os.WriteFile(filepath.Join(dir, "lgtm.yaml"), []byte(settings), 0o644))
	config, data, cache := t.TempDir(), t.TempDir(), t.TempDir()
	return dir, func(dir string, args ...string) (string, error) {
		cmd := exec.Command(lgtm, args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "XDG_CONFIG_HOME="+config, "APPDATA="+config, "XDG_DATA_HOME="+data, "XDG_CACHE_HOME="+cache)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
}

func TestOutsideGitATaskStopsBeforeTheFirstBranchStep(t *testing.T) {
	dir, lgtm := workspace(t, `roles:
  worker: {assignment: work}
pipeline:
  initial: draft
  states:
    draft:
      meta: {roles: [worker]}
      on: {DONE: approve}
    approve:
      meta: {by: owner}
      on: {APPROVED: prepare}
    prepare:
      meta: {by: orchestrator}
      on: {DONE: work}
    work:
      meta: {roles: [worker], branch: true}
      on: {DONE: done}
    done: {type: final}
`)
	sub := filepath.Join(dir, "pkg")
	require.NoError(t, os.Mkdir(sub, 0o755))

	out, err := lgtm(sub, "config")
	require.NoError(t, err, out)
	assert.Contains(t, out, "models:\n  - m", "lgtm.yaml of the parent directory applies")

	out, err = lgtm(sub, "task", "show", "T-1")
	require.Error(t, err)
	assert.Contains(t, out, "task T-1 does not exist")

	out, err = lgtm(sub, "run", "start")
	require.NoError(t, err, out)

	out, err = lgtm(sub, "task", "create", "T-1")
	require.NoError(t, err, out)
	assert.Contains(t, out, "step: draft")
	assert.Contains(t, out, "events:\n  - DONE")
	out, err = lgtm(sub, "task", "create", "T-1")
	require.Error(t, err)
	assert.Contains(t, out, "task T-1 exists")

	out, err = lgtm(dir, "task", "advance", "T-1", "DONE")
	require.NoError(t, err, out)
	assert.Contains(t, out, "step: approve")

	out, err = lgtm(sub, "task", "advance", "T-1", "APPROVED")
	require.NoError(t, err, out)
	assert.Contains(t, out, "step: prepare")

	out, err = lgtm(sub, "task", "advance", "T-1", "DONE")
	require.Error(t, err)
	assert.Contains(t, out, "git")

	out, err = lgtm(dir, "task", "list")
	require.NoError(t, err, out)
	var listed []map[string]any
	require.NoError(t, yaml.Unmarshal([]byte(out), &listed), out)
	assert.Equal(t, []map[string]any{{"task": "T-1", "step": "prepare", "round": 1}}, listed)
}

func TestPipelineOfATaskShowsItsStepAndLoopCount(t *testing.T) {
	dir, lgtm := workspace(t, `roles:
  worker: {assignment: write}
  checker: {assignment: check}
pipeline:
  initial: write
  states:
    write:
      meta: {roles: [worker]}
      on: {DONE: check}
    check:
      meta: {roles: [checker]}
      on:
        PASS: done
        FAIL:
          - {target: write, guard: {type: limit, params: {max: 2}}}
          - stuck
    stuck: {type: final}
    done: {type: final}
`)
	out, err := lgtm(dir, "run", "start")
	require.NoError(t, err, out)
	out, err = lgtm(dir, "task", "create", "T-1")
	require.NoError(t, err, out)
	for _, ev := range []string{"DONE", "FAIL", "DONE"} {
		out, err = lgtm(dir, "task", "advance", "T-1", ev)
		require.NoError(t, err, out)
	}

	out, err = lgtm(dir, "pipeline", "--task", "T-1")
	require.NoError(t, err, out)
	assert.Contains(t, out, "flowchart LR")
	assert.Contains(t, out, `s0 ==>|"DONE"| s1`)
	assert.Contains(t, out, `s0 <-.-|"FAIL 1/2, then stuck"| s1`)
	assert.Contains(t, out, "class s1 current")
}

func TestCheckRunsToolChecksInItsOwnShell(t *testing.T) {
	dir, lgtm := workspace(t, `roles:
  worker: {assignment: work}
pipeline:
  initial: work
  states:
    work: {meta: {roles: [worker]}, on: {DONE: done}}
    done: {type: final}
tools:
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
