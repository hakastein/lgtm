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
	require.NotEmpty(t, s.Roles)
	for name, role := range s.Roles {
		assert.Equal(t, []string{"sonnet high"}, role.Models, name)
	}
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
  initial: review
  states:
    review:
      meta: {roles: [reviewer-task, reviewer-comments, security-check]}
      on: {PASS: done}
    done: {type: final}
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
	assert.Equal(t, filepath.Join(repo, settings.FileName), s.Sources["roles.reviewer-task.command"])
	assert.NotContains(t, s.Sources, "roles.architect.file", "defaults are no source")
}

func TestTheLocalFileChangesAndRemovesRepositoryEntries(t *testing.T) {
	configDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), `
models: [sonnet high]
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
	assert.Equal(t, filepath.Join(repo, settings.LocalFileName), s.Sources["tools.linter.check"])
	assert.Equal(t, filepath.Join(repo, settings.FileName), s.Sources["tools.linter.for"])
}

func TestLoadRejectsInvalidSettings(t *testing.T) {
	configDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), `
roles:
  architect: {models: [opus high], command: "both"}
  developer: {helpers: [ghost], harness: codex}
  lead: {}
pipeline:
  initial: development
  states:
    development: {meta: {roles: [developer, architect]}, on: {DONE: standup}}
    standup: {meta: {roles: [lead]}}
    qa: {meta: {roles: [qa, tester]}}
limits:
  claude: {seven_day: 120}
tools:
  t: {for: [nobody], check: x}
`)

	_, err := settings.Load(configDir, repo)

	require.Error(t, err)
	for _, want := range []string{
		"roles.architect has both models and command",
		"roles.developer.helpers: ghost is not in roles",
		"pipeline.states.standup has no transitions",
		"pipeline.states.qa.meta.roles: tester is not in roles",
		"roles.lead needs models or command",
		`for "nobody"`,
		"roles.developer.harness is for a command role",
		"limits.claude.seven_day is a percent of the window",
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
  states:
    development: {meta: {roles: [developer, developer-second]}}
`)
	_, err := settings.Load(configDir, repo)
	assert.ErrorContains(t, err, "pipeline.states.development.meta.roles: developer-second is not in roles")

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

func TestTheTasksValuesGoOverTheRunsWhichGoOverTheFiles(t *testing.T) {
	configDir, repo := dirs(t)
	write(t, filepath.Join(configDir, "lgtm", settings.FileName), "models: [sonnet high]\nlimits: {claude: {seven_day: 95}}\n")

	s, err := settings.Load(configDir, repo,
		settings.Layer{Source: "run", Doc: []byte(`{"pipeline": {"initial": "design", "states": {"design": {"meta": {"roles": ["architect"]}, "on": {"DONE": "done"}}, "done": {"type": "final"}}}, "limits": {"claude": {"five_hour": 90}}}`)},
		settings.Layer{Source: "task T-1", Doc: []byte("roles: {architect: {models: [opus high]}}\nlimits: {claude: {seven_day: 80}}\n")})

	require.NoError(t, err)
	assert.Equal(t, []string{"design", "done"}, s.Pipeline.Order(), "the run's pipeline replaces the built-in one whole")
	assert.Equal(t, "run", s.Sources["pipeline.initial"])
	assert.NotContains(t, s.Roles, "lead")
	assert.Equal(t, []string{"opus high"}, s.Roles["architect"].Models)
	assert.Equal(t, map[string]float64{"five_hour": 90, "seven_day": 80}, s.Limits["claude"])
	assert.Equal(t, "run", s.Sources["limits.claude.five_hour"])
	assert.Equal(t, "task T-1", s.Sources["limits.claude.seven_day"])
}

func TestSourcesAreDerived(t *testing.T) {
	configDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), "models: [sonnet high]\nsources: {models: elsewhere}\n")

	_, err := settings.Load(configDir, repo)

	require.ErrorContains(t, err, "sources is derived")
}

func TestValuesMergeFilesAndPairsOverTheValuesBefore(t *testing.T) {
	dir := t.TempDir()
	extra := filepath.Join(dir, "fast.yaml")
	write(t, extra, "roles: {lead: {models: [opus high]}}\nlimits: {codex: {seven_day: 90}}\n")

	doc, err := settings.Values([]byte(`{"limits": {"claude": {"seven_day": 95}}, "models": ["opus high"]}`),
		[]string{extra}, []string{"limits.claude.seven_day=80", "roles.lead.skills=[weighing, sizing]"})

	require.NoError(t, err)
	assert.JSONEq(t, `{
		"models": ["opus high"],
		"limits": {"claude": {"seven_day": 80}, "codex": {"seven_day": 90}},
		"roles": {"lead": {"models": ["opus high"], "skills": ["weighing", "sizing"]}}
	}`, string(doc))
}

func TestValuesRefuseAPairWithoutAValue(t *testing.T) {
	_, err := settings.Values(nil, nil, []string{"limits.claude.seven_day"})

	require.ErrorContains(t, err, "want key=value")
}

func TestUnsetRemovesTheKeyAndLeavesItsSiblings(t *testing.T) {
	base := []byte(`{"limits": {"claude": {"seven_day": 80, "five_hour": 90}}, "roles": {"lead": {"models": ["a"]}}, "models": ["m"]}`)

	doc, err := settings.Unset(base, []string{"limits.claude.seven_day", "models"})

	require.NoError(t, err)
	assert.JSONEq(t, `{"limits": {"claude": {"five_hour": 90}}, "roles": {"lead": {"models": ["a"]}}}`, string(doc))
}

func TestUnsetOfAKeyWithChildrenRemovesThemAll(t *testing.T) {
	base := []byte(`{"tools": {"t": {"check": true, "for": ["all"]}, "u": {"check": false}}}`)

	doc, err := settings.Unset(base, []string{"tools.t"})

	require.NoError(t, err)
	assert.JSONEq(t, `{"tools": {"u": {"check": false}}}`, string(doc))
}

func TestUnsetOfTheLastKeyLeavesNothing(t *testing.T) {
	base := []byte(`{"limits": {"claude": {"seven_day": 80}}}`)

	doc, err := settings.Unset(base, []string{"limits.claude.seven_day"})

	require.NoError(t, err)
	assert.Nil(t, doc)
}

func TestUnsetRefusesAKeyThatIsNotInTheValues(t *testing.T) {
	base := []byte(`{"limits": {"claude": {"seven_day": 80}}}`)

	for _, key := range []string{"nope", "limits.codex", "limits.claude.seven_day.deeper"} {
		_, err := settings.Unset(base, []string{key})

		assert.ErrorContains(t, err, key)
	}
}

func TestUnsetKeepsANullThatHidesAKeyOfTheLayersBelow(t *testing.T) {
	base := []byte(`{"models": null, "limits": {"claude": {"seven_day": 80}}}`)

	doc, err := settings.Unset(base, []string{"limits.claude.seven_day"})

	require.NoError(t, err)
	assert.JSONEq(t, `{"models": null}`, string(doc))
}

func TestTheRepositorysPipelineReplacesThePersonalOneWhole(t *testing.T) {
	configDir, repo := dirs(t)
	write(t, filepath.Join(configDir, "lgtm", settings.FileName), `
models: [sonnet high]
pipeline:
  initial: design
  states:
    design: {meta: {roles: [architect]}, on: {DONE: done, CHANGES_REQUESTED: done}}
    done: {type: final}
`)
	write(t, filepath.Join(repo, settings.FileName), `
pipeline:
  initial: development
  states:
    development: {meta: {roles: [developer]}, on: {DONE: landed}}
    landed: {type: final}
`)

	s, err := settings.Load(configDir, repo)

	require.NoError(t, err)
	assert.Equal(t, []string{"development", "landed"}, s.Pipeline.Order())
	assert.NotContains(t, s.Roles, "architect")
	assert.NotContains(t, s.Sources, "pipeline.states.design.on.DONE")
	assert.Equal(t, filepath.Join(repo, settings.FileName), s.Sources["pipeline.initial"])
}
