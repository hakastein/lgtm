package settings_test

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/settings"
)

func TestPreflightIsEmptyWhenEverythingIsInPlace(t *testing.T) {
	configDir, repo := dirs(t)
	skills := t.TempDir()
	for _, file := range []string{"architect.md", "lead.md", "security.md", "developer.md", "reviewer.md", "writer.md", "qa.md", "SOUL.md"} {
		write(t, filepath.Join(skills, "lgtm", file), "role")
	}
	write(t, filepath.Join(skills, "tdd", "SKILL.md"), "skill")
	write(t, filepath.Join(skills, "domain-naming", "SKILL.md"), "skill")
	write(t, filepath.Join(repo, "docs", "comments.md"), "role")
	write(t, filepath.Join(repo, settings.FileName), `
models: [sonnet high]
skill-dirs: [`+skills+`]
roles:
  developer: {skills: [tdd]}
  reviewer-task: {command: "git --version"}
  reviewer-comments: {file: docs/comments.md}
pipeline:
  initial: development
  states:
    development:
      meta: {roles: [developer]}
      on: {DONE: review}
    review:
      meta: {roles: [reviewer-task, reviewer-comments]}
      on: {PASS: done}
    done: {type: final}
`)
	s, err := settings.Load(configDir, repo)
	require.NoError(t, err)

	assert.Empty(t, s.Preflight(repo))
}

func TestPreflightNamesEverythingMissing(t *testing.T) {
	configDir, repo := dirs(t)
	skills := t.TempDir()
	missing := filepath.Join(skills, "no", "such", "dir")
	write(t, filepath.Join(skills, "lgtm", "developer.md"), "role")
	write(t, filepath.Join(repo, settings.FileName), `
models: [sonnet high]
skill-dirs: [`+skills+`, `+missing+`]
roles:
  developer: {skills: [tdd], helpers: []}
  reviewer-task: {command: "no-such-program {brief}", file: null}
  qa: {file: docs/qa.md}
  idle: {}
orchestrator: {soul: docs/soul.md}
pipeline:
  initial: development
  states:
    development:
      meta: {roles: [developer]}
      on: {DONE: review}
    review:
      meta: {roles: [reviewer-task, idle]}
      on: {PASS: qa}
    qa:
      meta: {roles: [qa]}
      on: {PASS: done}
    done: {type: final}
`)
	s, err := settings.Load(configDir, repo)
	require.NoError(t, err)

	assert.Equal(t, []string{
		"orchestrator: soul docs/soul.md is not found: an absolute or ~ path, a path in the repository, or a file of lgtm in a skill directory",
		"roles.developer: skill tdd is in no skill directory",
		"roles.idle has nothing to work from: give it a file, an assignment or skills",
		"roles.qa: file docs/qa.md is not found: an absolute or ~ path, a path in the repository, or a file of lgtm in a skill directory",
		"roles.reviewer-task: command no-such-program is not on PATH",
		"skill-dirs: " + missing + " is not a directory",
	}, s.Preflight(repo))
}

func TestPreflightAsksForSkillDirs(t *testing.T) {
	configDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), "models: [a]\n")
	s, err := settings.Load(configDir, repo)
	require.NoError(t, err)

	assert.Contains(t, s.Preflight(repo), "skill-dirs is empty: role files and skills cannot be found")
}

func TestPreflightChecksStepFile(t *testing.T) {
	configDir, repo := dirs(t)
	skills := t.TempDir()
	write(t, filepath.Join(skills, "lgtm", "developer.md"), "role")
	write(t, filepath.Join(skills, "lgtm", "SOUL.md"), "soul")
	write(t, filepath.Join(skills, "domain-naming", "SKILL.md"), "skill")
	write(t, filepath.Join(repo, settings.FileName), `
models: [sonnet high]
skill-dirs: [`+skills+`]
roles:
  developer: {helpers: []}
pipeline:
  initial: development
  states:
    development:
      meta: {roles: [developer], file: step-extra.md}
      on: {DONE: done}
    done: {type: final}
`)
	s, err := settings.Load(configDir, repo)
	require.NoError(t, err)

	assert.Contains(t, s.Preflight(repo)[0], "pipeline.development: file step-extra.md is not found")

	write(t, filepath.Join(skills, "lgtm", "step-extra.md"), "step instructions")
	assert.Empty(t, s.Preflight(repo))
}

func TestPreflightAcceptsSkillWithArguments(t *testing.T) {
	configDir, repo := dirs(t)
	skills := t.TempDir()
	write(t, filepath.Join(skills, "lgtm", "developer.md"), "role")
	write(t, filepath.Join(skills, "lgtm", "SOUL.md"), "soul")
	write(t, filepath.Join(skills, "domain-naming", "SKILL.md"), "skill")
	write(t, filepath.Join(skills, "ponytail", "SKILL.md"), "skill")
	write(t, filepath.Join(repo, settings.FileName), `
models: [sonnet high]
skill-dirs: [`+skills+`]
roles:
  developer: {skills: [ponytail ultra], helpers: []}
pipeline:
  initial: development
  states:
    development:
      meta: {roles: [developer]}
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
	write(t, filepath.Join(repo, settings.FileName), "models: [a]\nskill-dirs: ["+skills+"]\n")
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
