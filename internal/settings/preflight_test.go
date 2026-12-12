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
	for _, file := range []string{"architect.md", "lead.md", "security.md", "developer.md", "reviewer.md", "writer.md", "qa.md"} {
		write(t, filepath.Join(skills, "lgtm", file), "role")
	}
	write(t, filepath.Join(skills, "tdd", "SKILL.md"), "skill")
	write(t, filepath.Join(repo, "docs", "comments.md"), "role")
	write(t, filepath.Join(repo, settings.FileName), `
models: [sonnet high]
skill-dirs: [`+skills+`]
roles:
  developer: {skills: [tdd]}
  reviewer-task: {command: "sh -c true"}
  reviewer-comments: {file: docs/comments.md}
pipeline:
  review: [reviewer-task, reviewer-comments]
`)
	s, err := settings.Load(configDir, repo)
	require.NoError(t, err)

	assert.Empty(t, s.Preflight(repo))
}

func TestPreflightNamesEverythingMissing(t *testing.T) {
	configDir, repo := dirs(t)
	skills := t.TempDir()
	write(t, filepath.Join(skills, "lgtm", "developer.md"), "role")
	write(t, filepath.Join(repo, settings.FileName), `
models: [sonnet high]
skill-dirs: [`+skills+`, /no/such/dir]
roles:
  developer: {skills: [tdd], helpers: []}
  reviewer-task: {command: "no-such-program {brief}", file: null}
  qa: {file: docs/qa.md}
  idle: {}
pipeline:
  design: []
  design-review: []
  review: [reviewer-task, idle]
`)
	s, err := settings.Load(configDir, repo)
	require.NoError(t, err)

	assert.Equal(t, []string{
		"roles.developer: skill tdd is in no skill directory",
		"roles.idle has nothing to work from: give it a file, an assignment or skills",
		"roles.qa: file docs/qa.md is neither in the repository nor in lgtm of a skill directory",
		"roles.reviewer-task: command no-such-program is not on PATH",
		"skill-dirs: /no/such/dir is not a directory",
	}, s.Preflight(repo))
}

func TestPreflightAsksForSkillDirs(t *testing.T) {
	configDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), "models: [a]\n")
	s, err := settings.Load(configDir, repo)
	require.NoError(t, err)

	assert.Contains(t, s.Preflight(repo), "skill-dirs is empty: role files and skills cannot be found")
}
