package settings_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/settings"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
}

func dirs(t *testing.T) (configDir, repo string) {
	t.Helper()
	return t.TempDir(), t.TempDir()
}

func TestLoadGivesDefaultRolesTheTopLevelModels(t *testing.T) {
	configDir, repo := dirs(t)
	write(t, filepath.Join(configDir, "lgtm", settings.FileName), "models: [sonnet high]\n")

	s, err := settings.Load(configDir, repo)

	require.NoError(t, err)
	assert.Len(t, s.Roles, 10)
	assert.Equal(t, []string{"sonnet high"}, s.Roles["architect"].Models)
	assert.Equal(t, []string{"lead", "security-assessment"}, s.Pipeline["design-review"])
	assert.Equal(t, "pass: tests", s.Roles["reviewer-tests"].Assignment)
}

func TestLoadSeatsOnlyThePipelinesRoles(t *testing.T) {
	configDir, repo := dirs(t)
	write(t, filepath.Join(configDir, "lgtm", settings.FileName), "models: [sonnet high]\n")
	write(t, filepath.Join(repo, settings.FileName), `
roles:
  security-check: {models: [opus high, sonnet high]}
  reviewer-task: {command: "review {brief}"}
  reviewer-comments: {file: docs/agents/comments.md}
pipeline:
  design-review: []
  review: [reviewer-task, reviewer-comments, security-check]
tools:
  mytool: {for: [reviewer-comments, orchestrator], check: "true"}
`)

	s, err := settings.Load(configDir, repo)

	require.NoError(t, err)
	assert.NotContains(t, s.Roles, "lead")
	assert.NotContains(t, s.Roles, "security-assessment")
	assert.Equal(t, []string{"opus high", "sonnet high"}, s.Roles["security-check"].Models)
	assert.Equal(t, "review {brief}", s.Roles["reviewer-task"].Command)
	assert.Empty(t, s.Roles["reviewer-task"].Models)
	assert.Equal(t, []string{"sonnet high"}, s.Roles["reviewer-comments"].Models)
	assert.Empty(t, s.Overridden)
}

func TestLoadReportsRepositoryEntriesTheLocalFileChanges(t *testing.T) {
	configDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), `
models: [sonnet high]
review-rounds: 3
tools:
  teamtool: {for: [developer], check: "false"}
  linter: {for: [developer], check: lint --version}
`)
	write(t, filepath.Join(repo, settings.LocalFileName), `
tools:
  teamtool: null
  linter: {check: mylint --version}
`)

	s, err := settings.Load(configDir, repo)

	require.NoError(t, err)
	assert.NotContains(t, s.Tools, "teamtool")
	assert.Equal(t, "mylint --version", s.Tools["linter"].Check)
	assert.Equal(t, []string{"developer"}, s.Tools["linter"].For)
	assert.Equal(t, 3, s.ReviewRounds)
	assert.Equal(t, []string{"tools.linter", "tools.teamtool"}, s.Overridden)
}

func TestLoadRejectsInvalidSettings(t *testing.T) {
	configDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), `
roles:
  architect: {models: [opus high], command: "both"}
  developer: {helpers: [ghost]}
  lead: {}
pipeline:
  development: [developer]
  standup: [lead]
  qa: [qa, tester]
review-rounds: 0
tools:
  t: {for: [nobody], check: x}
`)

	_, err := settings.Load(configDir, repo)

	require.Error(t, err)
	for _, want := range []string{
		"roles.architect has both models and command",
		"roles.developer.helpers: ghost is not in roles",
		"pipeline.standup is not a step",
		"pipeline.qa: tester is not in roles",
		"roles.lead needs models or command",
		`for "nobody"`,
		"review-rounds is at least 1",
	} {
		assert.Contains(t, err.Error(), want)
	}
}

func TestLoadRejectsUnknownKeys(t *testing.T) {
	configDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), "models: [a]\ntrackr: {}\n")

	_, err := settings.Load(configDir, repo)

	assert.ErrorContains(t, err, "trackr")
}

func TestLoadWithoutFilesNamesThePaths(t *testing.T) {
	configDir, repo := dirs(t)

	_, err := settings.Load(configDir, repo)

	assert.ErrorContains(t, err, settings.LocalFileName)
}

func TestLoadGivesRolesTheToolsMeantForThem(t *testing.T) {
	configDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), `
models: [sonnet high]
orchestrator: {skills: [mine]}
roles:
  reviewer-task: {command: "review {brief}"}
tools:
  reader: {for: [all], skill: reading, check: "true"}
  runner: {for: [qa], check: "true"}
`)

	s, err := settings.Load(configDir, repo)

	require.NoError(t, err)
	assert.Equal(t, []string{"reader", "runner"}, s.Roles["qa"].Tools)
	assert.Equal(t, []string{"reading"}, s.Roles["qa"].Skills)
	assert.Equal(t, []string{"reader"}, s.Roles["developer"].Tools)
	assert.Empty(t, s.Roles["reviewer-task"].Tools)
	assert.Empty(t, s.Roles["reviewer-task"].Skills)
	assert.Equal(t, []string{"reader"}, s.Orchestrator.Tools)
	assert.Equal(t, []string{"mine", "reading"}, s.Orchestrator.Skills)
}

func TestLoadKeepsTheHelpersOfSeatedRoles(t *testing.T) {
	configDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), `
models: [sonnet high]
roles:
  developer: {helpers: [writer, runner]}
  runner: {file: docs/runner.md, models: [haiku], helpers: [summarizer]}
  summarizer: {file: docs/summarizer.md}
  unused: {file: docs/unused.md}
pipeline:
  development: [developer, developer-second]
`)
	_, err := settings.Load(configDir, repo)
	assert.ErrorContains(t, err, "pipeline.development: developer-second is not in roles")

	write(t, filepath.Join(repo, settings.FileName), `
models: [sonnet high]
roles:
  developer: {helpers: [writer, runner]}
  runner: {file: docs/runner.md, models: [haiku], helpers: [summarizer]}
  summarizer: {file: docs/summarizer.md}
  unused: {file: docs/unused.md}
`)
	s, err := settings.Load(configDir, repo)

	require.NoError(t, err)
	assert.Contains(t, s.Roles, "writer")
	assert.Equal(t, []string{"haiku"}, s.Roles["runner"].Models)
	assert.Equal(t, []string{"sonnet high"}, s.Roles["summarizer"].Models)
	assert.NotContains(t, s.Roles, "unused")
}
