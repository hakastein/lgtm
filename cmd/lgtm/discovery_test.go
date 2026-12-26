package main_test

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	"github.com/hakastein/lgtm/internal/repo"
	"github.com/hakastein/lgtm/internal/settings"
)

const minimalWorkflow = `
const { Workflow, Step, Role } = require("lgtm");
const dev = new Role("dev");
exports.description = "%s";
exports.workflow = () => {
  const wf = new Workflow("%s");
  wf.addStep("work", new Step(dev.slot("work it").addOutcome("DONE", "done")));
  wf.addExit("done");
  wf.setStartStep("work");
  wf.addTransition("work", "done", "DONE");
  return wf;
};
`

func minimal(name, description string) string {
	return fmt.Sprintf(minimalWorkflow, description, name)
}

func writePersonalWorkflow(t *testing.T, w env, name, src string) string {
	t.Helper()
	path := filepath.Join(w.home, ".lgtm", "workflows", name+".js")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(src), 0o644))
	return path
}

func isIgnored(t *testing.T, dir, path string) bool {
	t.Helper()
	cmd := exec.Command("git", "check-ignore", "-q", "--no-index", path)
	cmd.Dir = dir
	cmd.Env = append(repo.CleanGitEnv(os.Environ()), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	err := cmd.Run()
	if err == nil {
		return true
	}
	var exit *exec.ExitError
	require.True(t, errors.As(err, &exit) && exit.ExitCode() == 1, "git check-ignore failed: %v", err)
	return false
}

func TestWorkflowListReadsRepositoryAndPersonalDirectoriesAndRepositoryWinsAClash(t *testing.T) {
	w := workspace(t, "", "")
	writeWorkflow(t, w.repo, "task", minimal("task", "repository task"))
	writeWorkflow(t, w.repo, "local", minimal("local", "only in the repository"))
	writePersonalWorkflow(t, w, "task", minimal("task", "personal task"))
	writePersonalWorkflow(t, w, "shared", minimal("shared", "only in the home directory"))

	// Neighbours of a module that discovery must skip: an instruction file, a library module
	// (it exports neither a description nor a workflow), and the old locations.
	require.NoError(t, os.WriteFile(filepath.Join(w.repo, ".lgtm", "workflows", "architect.md"), []byte("# role\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(w.repo, ".lgtm", "workflows", "helpers.js"), []byte("exports.x = 1;\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(w.home, ".lgtm", "workflows", "notes.md"), []byte("# notes\n"), 0o644))
	oldRepo := filepath.Join(w.repo, "lgtm", "workflows")
	require.NoError(t, os.MkdirAll(oldRepo, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(oldRepo, "oldrepo.js"), []byte(minimal("oldrepo", "old repository location")), 0o644))
	oldPersonal := filepath.Join(w.config, "lgtm", "workflows")
	require.NoError(t, os.MkdirAll(oldPersonal, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(oldPersonal, "oldpersonal.js"), []byte(minimal("oldpersonal", "old personal location")), 0o644))

	out, err := w.run(w.repo, "workflow", "list")
	require.NoError(t, err, out)
	var rows []struct {
		Name        string `yaml:"name"`
		Source      string `yaml:"source"`
		Description string `yaml:"description"`
	}
	require.NoError(t, yaml.Unmarshal([]byte(out), &rows), out)

	got := map[string][2]string{}
	for _, r := range rows {
		got[r.Name] = [2]string{r.Source, r.Description}
	}
	assert.Equal(t, map[string][2]string{
		"task":   {"repo", "repository task"},
		"local":  {"repo", "only in the repository"},
		"shared": {"personal", "only in the home directory"},
	}, got, "repository wins the clash on task; instruction files, libraries and the previous locations are not workflows")
}

func TestWorkflowFromThePersonalDirectoryRunsInAnyRepository(t *testing.T) {
	w := workspace(t, "", "")
	writePersonalWorkflow(t, w, "base", minimal("base", "a base workflow kept in the home directory"))

	out, err := w.run(w.repo, "run", "start")
	require.NoError(t, err, out)
	out, err = w.run(w.repo, "task", "create", "T-1", "--workflow", "base", "--reason", "personal workflow")
	require.NoError(t, err, out)
	assert.Contains(t, out, "workflow: base")
	assert.Contains(t, out, "step: work")
}

func TestRunStartWritesLgtmGitignoreSoOnlyTheWorkflowsAreTracked(t *testing.T) {
	w := workspace(t, "", "")
	writeWorkflow(t, w.repo, "task", minimal("task", "tracked workflow"))

	out, err := w.run(w.repo, "run", "start")
	require.NoError(t, err, out)
	require.FileExists(t, filepath.Join(w.repo, ".lgtm", ".gitignore"))

	out, err = w.run(w.repo, "task", "create", "T-1", "--workflow", "task", "--reason", "write run data")
	require.NoError(t, err, out)

	assert.False(t, isIgnored(t, w.repo, ".lgtm/workflows/task.js"), "the workflow is tracked")
	assert.False(t, isIgnored(t, w.repo, ".lgtm/workflows/helpers.js"), "so is every module of workflows/")
	assert.False(t, isIgnored(t, w.repo, ".lgtm/.gitignore"), "and the ignore file itself")
	assert.True(t, isIgnored(t, w.repo, ".lgtm/tasks/T-1/briefs/work/1-dev.md"), "the run data is ignored")
	assert.True(t, isIgnored(t, w.repo, ".lgtm/anything-else"), "everything else in .lgtm is ignored")

	status := runGit(t, w.repo, "status", "--porcelain", "--untracked-files=all")
	assert.Contains(t, status, ".lgtm/workflows/task.js")
	assert.Contains(t, status, ".lgtm/.gitignore")
	assert.NotContains(t, status, ".lgtm/tasks")
}

func TestRunStartLeavesAnExistingLgtmGitignoreUntouchedOnEveryRun(t *testing.T) {
	t.Run("a file written by the owner before the first run", func(t *testing.T) {
		w := workspace(t, "", "")
		path := filepath.Join(w.repo, ".lgtm", ".gitignore")
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		own := []byte("# my own rules\ntasks/\n")
		require.NoError(t, os.WriteFile(path, own, 0o644))

		out, err := w.run(w.repo, "run", "start")
		require.NoError(t, err, out)
		got, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, own, got)
	})

	t.Run("a file the owner edited after lgtm wrote it", func(t *testing.T) {
		w := workspace(t, "", "")
		out, err := w.run(w.repo, "run", "start")
		require.NoError(t, err, out)

		path := filepath.Join(w.repo, ".lgtm", ".gitignore")
		edited := []byte("/*\n!/.gitignore\n!/workflows/\n# edited by hand\n")
		require.NoError(t, os.WriteFile(path, edited, 0o644))

		out, err = w.run(w.repo, "run", "start")
		require.NoError(t, err, out)
		got, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, edited, got)
	})
}

func TestPersonalSettingsAreReadFromTheHomeLgtmYaml(t *testing.T) {
	personal := "models:\n  default: [personal-model]\n"
	w := workspaceWithPersonal(t, "", "", personal)

	out, err := w.run(w.repo, "config")
	require.NoError(t, err, out)
	var cfg struct {
		Models map[string][]string `yaml:"models"`
	}
	require.NoError(t, yaml.Unmarshal([]byte(out), &cfg), out)
	assert.Equal(t, []string{"personal-model"}, cfg.Models["default"])

	var raw map[string]any
	require.NoError(t, yaml.Unmarshal([]byte(out), &raw), out)
	assert.NotContains(t, raw, "sources")
	assert.NotContains(t, raw, "layers")
	wantHeader := "# Layers (in merge order):\n#   " + filepath.Join(w.home, ".lgtm", "lgtm.yaml") + "\n#   " + filepath.Join(w.repo, "lgtm.yaml") + "\n\n"
	assert.True(t, strings.HasPrefix(out, wantHeader), "got:\n%s", out)
}

func TestSettingsLeftInThePreviousPersonalLocationAreNotRead(t *testing.T) {
	w := workspace(t, "", "")
	require.NoError(t, os.Remove(filepath.Join(w.home, ".lgtm", "lgtm.yaml")))
	old := filepath.Join(w.config, "lgtm", "lgtm.yaml")
	require.NoError(t, os.MkdirAll(filepath.Dir(old), 0o755))
	require.NoError(t, os.WriteFile(old, []byte("models:\n  default: [old-location-model]\n"), 0o644))

	out, err := w.run(w.repo, "config")
	require.NoError(t, err, out)
	assert.NotContains(t, out, "old-location-model")
	assert.NotContains(t, out, w.config)
}

func TestOutsideGitBelowTheHomeDirectoryTheRunIsNotTheHomeDirectorys(t *testing.T) {
	w := workspace(t, "", "")
	writePersonalWorkflow(t, w, "task", minimal("task", "personal task"))
	home, err := filepath.EvalSymlinks(w.home)
	require.NoError(t, err)
	dir := filepath.Join(home, "proj", "sub")
	require.NoError(t, os.MkdirAll(dir, 0o755))

	// Listed before the run starts: run start gives dir an .lgtm of its own.
	out, err := w.run(dir, "workflow", "list")
	require.NoError(t, err, out)
	var rows []struct {
		Name   string `yaml:"name"`
		Source string `yaml:"source"`
	}
	require.NoError(t, yaml.Unmarshal([]byte(out), &rows), out)
	require.Len(t, rows, 1, out)
	assert.Equal(t, "task", rows[0].Name)
	assert.Equal(t, "personal", rows[0].Source)

	out, err = w.run(dir, "run", "start")
	require.NoError(t, err, out)
	var started struct {
		Run string `yaml:"run"`
	}
	require.NoError(t, yaml.Unmarshal([]byte(out), &started), out)
	assert.Equal(t, dir, started.Run)
	assert.FileExists(t, filepath.Join(dir, ".lgtm", ".gitignore"))
	assert.NoFileExists(t, filepath.Join(home, ".lgtm", ".gitignore"))
}

func TestWithoutAnySettingsFileTheRefusalNamesThePersonalOne(t *testing.T) {
	w := workspace(t, "", "")
	personal := filepath.Join(w.home, ".lgtm", "lgtm.yaml")
	require.NoError(t, os.Remove(personal))
	require.NoError(t, os.Remove(filepath.Join(w.repo, "lgtm.yaml")))

	out, err := w.run(w.repo, "config")

	require.Error(t, err, out)
	assert.Contains(t, out, "no settings")
	assert.Contains(t, out, personal)
}

func TestConfigPrintsAModelTheWayASettingsFileWritesIt(t *testing.T) {
	w := workspace(t, "", "")
	startRun(t, w)
	out, err := w.run(w.repo, "config", "set", "models.reviewer=[{model: opus, effort: high}, neon]")
	require.NoError(t, err, out)

	out, err = w.run(w.repo, "config")
	require.NoError(t, err, out)
	var cfg struct {
		Models map[string][]any `yaml:"models"`
	}
	require.NoError(t, yaml.Unmarshal([]byte(out), &cfg), out)
	assert.Equal(t, []any{map[string]any{"model": "opus", "effort": "high"}, "neon"}, cfg.Models["reviewer"])

	wantHeader := "# Layers (in merge order):\n#   " + filepath.Join(w.home, ".lgtm", "lgtm.yaml") + "\n#   " + filepath.Join(w.repo, "lgtm.yaml") + "\n#   run\n\n"
	assert.True(t, strings.HasPrefix(out, wantHeader), "got:\n%s", out)

	rtPersonal, rtRepo := t.TempDir(), t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(rtPersonal, settings.FileName), []byte(out), 0o644))
	loaded, err := settings.Load(rtPersonal, rtRepo)
	require.NoError(t, err, out)
	assert.Equal(t, []settings.Model{{Name: "opus", Effort: "high"}, {Name: "neon"}}, loaded.Models["reviewer"])
}
