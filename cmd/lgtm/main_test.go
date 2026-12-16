package main_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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

func TestOutsideGitATaskGoesUpToApprovalAndStopsBeforeTheBranch(t *testing.T) {
	dir, lgtm := workspace(t, "")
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
	assert.Contains(t, out, "step: design")
	assert.Contains(t, out, "events:\n  - DONE")
	out, err = lgtm(sub, "task", "create", "T-1")
	require.Error(t, err)
	assert.Contains(t, out, "task T-1 exists")
	for _, want := range []string{"step: design-review", "step: approval"} {
		out, err = lgtm(dir, "task", "advance", "T-1", "DONE")
		require.NoError(t, err, out)
		assert.Contains(t, out, want)
	}

	out, err = lgtm(sub, "task", "advance", "T-1", "APPROVED")
	require.Error(t, err)
	assert.Contains(t, out, "git")

	out, err = lgtm(dir, "task", "list")
	require.NoError(t, err, out)
	var listed []map[string]any
	require.NoError(t, yaml.Unmarshal([]byte(out), &listed), out)
	assert.Equal(t, []map[string]any{{"task": "T-1", "step": "approval", "round": 1}}, listed)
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

func TestLandingRefusesBranchChangedAfterQA(t *testing.T) {
	dir, lgtm := workspace(t, "")
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
		)
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
	}
	git("init", "-b", "main")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.txt"), []byte("v1\n"), 0o644))
	git("add", "a.txt")
	git("commit", "-m", "init")
	git("checkout", "-b", "feat")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.txt"), []byte("v2\n"), 0o644))
	git("commit", "-am", "feat")

	out, err := lgtm(dir, "run", "start")
	require.NoError(t, err, out)
	out, err = lgtm(dir, "task", "create", "T-1")
	require.NoError(t, err, out)
	for _, ev := range []string{"DONE", "DONE", "APPROVED", "DONE", "DONE"} {
		out, err = lgtm(dir, "task", "advance", "T-1", ev)
		require.NoError(t, err, out)
	}
	out, err = lgtm(dir, "task", "advance", "T-1", "NEEDS_FIX")
	require.NoError(t, err, out)
	assert.Contains(t, out, "step: review-triage")
	assert.Contains(t, out, "review-triage.md")

	for _, ev := range []string{"FIX", "DONE", "PASS", "PASS"} {
		out, err = lgtm(dir, "task", "advance", "T-1", ev)
		require.NoError(t, err, out)
	}
	assert.Contains(t, out, "step: landing")

	// Editing the task branch after QA must block landing.
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a.txt"), []byte("v3\n"), 0o644))
	git("commit", "-am", "unreviewed")
	out, err = lgtm(dir, "task", "advance", "T-1", "LANDED")
	require.Error(t, err)
	assert.Contains(t, out, "cannot land: branch feat")

	// Resetting back to the verified commit lets landing succeed.
	git("reset", "--hard", "HEAD~1")
	out, err = lgtm(dir, "task", "advance", "T-1", "LANDED")
	require.NoError(t, err, out)
	assert.Contains(t, out, "step: done")
}
