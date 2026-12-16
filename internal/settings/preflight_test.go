package settings_test

import (
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/settings"
)

func TestPreflightIsEmptyWhenEverythingIsInPlace(t *testing.T) {
	configDir, repo := dirs(t)
	skills := t.TempDir()
	write(t, filepath.Join(skills, "lgtm", "worker.md"), "role")
	write(t, filepath.Join(skills, "lgtm", "SOUL.md"), "soul")
	write(t, filepath.Join(skills, "tdd", "SKILL.md"), "skill")
	write(t, filepath.Join(repo, "docs", "comments.md"), "role")
	write(t, filepath.Join(repo, settings.FileName), `
models: [sonnet high]
worktree: .wt/{id}
prices: prices.json
skill-dirs: [`+strconv.Quote(skills)+`]
orchestrator: {soul: SOUL.md}
roles:
  worker: {file: worker.md, skills: [tdd]}
  cmd-check: {command: "git --version"}
  file-check: {file: docs/comments.md}
pipeline:
  initial: work
  states:
    work:
      meta: {roles: [worker]}
      on: {DONE: check}
    check:
      meta: {roles: [cmd-check, file-check]}
      on: {PASS: done}
    done: {type: final}
`)
	s, err := settings.Load(configDir, repo)
	require.NoError(t, err)

	assert.Empty(t, s.Preflight(repo))
}

func TestPreflightPassesWithoutASoul(t *testing.T) {
	configDir, repo := dirs(t)
	skills := t.TempDir()
	write(t, filepath.Join(skills, "lgtm", "worker.md"), "role")
	write(t, filepath.Join(repo, settings.FileName), minimalSettings+
		"skill-dirs: ["+strconv.Quote(skills)+"]\n")
	s, err := settings.Load(configDir, repo)
	require.NoError(t, err)

	assert.Empty(t, s.Orchestrator.Soul)
	assert.Empty(t, s.Preflight(repo))
}

func TestPreflightNamesEverythingMissing(t *testing.T) {
	configDir, repo := dirs(t)
	skills := t.TempDir()
	missing := filepath.Join(skills, "no", "such", "dir")
	write(t, filepath.Join(skills, "lgtm", "worker.md"), "role")
	write(t, filepath.Join(repo, settings.FileName), `
models: [sonnet high]
worktree: .wt/{id}
prices: prices.json
skill-dirs: [`+strconv.Quote(skills)+`, `+strconv.Quote(missing)+`]
roles:
  worker: {file: worker.md, skills: [tdd]}
  cmd-check: {command: "no-such-program {brief}"}
  checker: {file: docs/checker.md}
  idle: {}
orchestrator: {soul: docs/soul.md}
pipeline:
  initial: work
  states:
    work:
      meta: {roles: [worker]}
      on: {DONE: review}
    review:
      meta: {roles: [cmd-check, idle]}
      on: {PASS: check}
    check:
      meta: {roles: [checker]}
      on: {PASS: done}
    done: {type: final}
`)
	s, err := settings.Load(configDir, repo)
	require.NoError(t, err)

	assert.Equal(t, []string{
		"orchestrator: soul docs/soul.md is not found: an absolute or ~ path, a path in the repository, or a file of lgtm in a skill directory",
		"roles.checker: file docs/checker.md is not found: an absolute or ~ path, a path in the repository, or a file of lgtm in a skill directory",
		"roles.cmd-check: command no-such-program is not on PATH",
		"roles.idle has nothing to work from: give it a file, an assignment or skills",
		"roles.worker: skill tdd is in no skill directory",
		"skill-dirs: " + missing + " is not a directory",
	}, s.Preflight(repo))
}

func TestPreflightAsksForSkillDirs(t *testing.T) {
	configDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), minimalSettings)
	s, err := settings.Load(configDir, repo)
	require.NoError(t, err)

	assert.Contains(t, s.Preflight(repo), "skill-dirs is empty: role files and skills cannot be found")
}

func TestPreflightChecksStepFile(t *testing.T) {
	configDir, repo := dirs(t)
	skills := t.TempDir()
	write(t, filepath.Join(skills, "lgtm", "worker.md"), "role")
	write(t, filepath.Join(skills, "lgtm", "SOUL.md"), "soul")
	write(t, filepath.Join(repo, settings.FileName), `
models: [sonnet high]
worktree: .wt/{id}
prices: prices.json
skill-dirs: [`+strconv.Quote(skills)+`]
orchestrator: {soul: SOUL.md}
roles:
  worker: {file: worker.md}
pipeline:
  initial: work
  states:
    work:
      meta: {roles: [worker], file: step-extra.md}
      on: {DONE: done}
    done: {type: final}
`)
	s, err := settings.Load(configDir, repo)
	require.NoError(t, err)

	assert.Contains(t, s.Preflight(repo)[0], "pipeline.work: file step-extra.md is not found")

	write(t, filepath.Join(skills, "lgtm", "step-extra.md"), "step instructions")
	assert.Empty(t, s.Preflight(repo))
}

func TestPreflightAcceptsSkillWithArguments(t *testing.T) {
	configDir, repo := dirs(t)
	skills := t.TempDir()
	write(t, filepath.Join(skills, "lgtm", "worker.md"), "role")
	write(t, filepath.Join(skills, "lgtm", "SOUL.md"), "soul")
	write(t, filepath.Join(skills, "ponytail", "SKILL.md"), "skill")
	write(t, filepath.Join(repo, settings.FileName), `
models: [sonnet high]
worktree: .wt/{id}
prices: prices.json
skill-dirs: [`+strconv.Quote(skills)+`]
orchestrator: {soul: SOUL.md}
roles:
  worker: {file: worker.md, skills: [ponytail ultra]}
pipeline:
  initial: work
  states:
    work:
      meta: {roles: [worker]}
      on: {DONE: done}
    done: {type: final}
`)
	s, err := settings.Load(configDir, repo)
	require.NoError(t, err)

	assert.Empty(t, s.Preflight(repo))
}

func TestFileFindsPersonalRepositoryAndPipelineFiles(t *testing.T) {
	configDir, repo := dirs(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	skills := t.TempDir()
	write(t, filepath.Join(home, "roles", "personal.md"), "role")
	write(t, filepath.Join(repo, "docs", "team.md"), "role")
	write(t, filepath.Join(skills, "lgtm", "qa.md"), "role")
	write(t, filepath.Join(repo, settings.FileName), minimalSettings+
		"skill-dirs: ["+strconv.Quote(skills)+"]\n")
	s, err := settings.Load(configDir, repo)
	require.NoError(t, err)

	for file, want := range map[string]string{
		"~/roles/personal.md":                       filepath.Join(home, "roles", "personal.md"),
		filepath.Join(home, "roles", "personal.md"): filepath.Join(home, "roles", "personal.md"),
		"docs/team.md":                              filepath.Join(repo, "docs", "team.md"),
		"qa.md":                                     filepath.Join(skills, "lgtm", "qa.md"),
	} {
		path, ok := s.File(repo, file)
		assert.True(t, ok, file)
		assert.Equal(t, want, path, file)
	}
	_, ok := s.File(repo, "~/roles/missing.md")
	assert.False(t, ok)
}
