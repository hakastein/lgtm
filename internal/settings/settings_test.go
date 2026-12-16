package settings_test

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/settings"
)

const minimalWorkflow = `models: [m]
roles:
  worker: {file: worker.md}
pipeline:
  initial: work
  states:
    work: {meta: {roles: [worker]}, on: {DONE: done}}
    done: {type: final}
`

const minimalSettings = minimalWorkflow + "worktree: .wt/{id}\nprices: prices.json\n"

const noPipelineErr = "no pipeline in the settings; invoke the setup-lgtm skill to write one"

func write(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
}

func dirs(t *testing.T) (configDir, repo string) {
	t.Helper()
	return t.TempDir(), t.TempDir()
}

func TestLoadGivesRolesWithoutModelsTheTopLevelModels(t *testing.T) {
	configDir, repo := dirs(t)
	write(t, filepath.Join(configDir, "lgtm", settings.FileName), "models: [sonnet high]\n")
	write(t, filepath.Join(repo, settings.FileName), `
worktree: .wt/{id}
prices: prices.json
roles:
  worker: {file: worker.md}
  checker: {file: checker.md}
pipeline:
  initial: work
  states:
    work: {meta: {roles: [worker]}, on: {DONE: check}}
    check: {meta: {roles: [checker]}, on: {PASS: done}}
    done: {type: final}
`)

	s, err := settings.Load(configDir, repo)

	require.NoError(t, err)
	require.NotEmpty(t, s.Roles)
	for name, role := range s.Roles {
		assert.Equal(t, []string{"sonnet high"}, role.Models, name)
	}
}

func TestLoadSeatsOnlyThePipelinesRoles(t *testing.T) {
	configDir, repo := dirs(t)
	write(t, filepath.Join(configDir, "lgtm", settings.FileName), `
models: [sonnet high]
worktree: .wt/{id}
prices: prices.json
roles:
  architect: {file: architect.md}
  lead: {file: lead.md}
  security-assessment: {file: security.md}
`)
	write(t, filepath.Join(repo, settings.FileName), `
roles:
  security-check: {models: [opus high, sonnet high]}
  reviewer-task: {command: "review {brief}"}
  reviewer-comments: {file: docs/agents/comments.md}
pipeline:
  initial: review
  states:
    review:
      meta: {roles: [architect, reviewer-task, reviewer-comments, security-check]}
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
	assert.Equal(t, filepath.Join(configDir, "lgtm", settings.FileName), s.Sources["roles.architect.file"])
}

func TestTheLocalFileChangesAndRemovesRepositoryEntries(t *testing.T) {
	configDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), minimalSettings+`
tools:
  teamtool: {for: [worker], check: "false"}
  linter: {for: [worker], check: lint --version}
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
	assert.Equal(t, []string{"worker"}, s.Tools["linter"].For)
	assert.Equal(t, filepath.Join(repo, settings.LocalFileName), s.Sources["tools.linter.check"])
	assert.Equal(t, filepath.Join(repo, settings.FileName), s.Sources["tools.linter.for"])
}

func TestLoadRejectsInvalidSettings(t *testing.T) {
	configDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), `
worktree: .wt/{id}
prices: prices.json
roles:
  architect: {models: [opus high], command: "both"}
  developer: {helpers: [ghost], harness: codex}
  lead: {}
  qa: {models: [m]}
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
	write(t, filepath.Join(repo, settings.FileName), minimalSettings+"trackr: {}\n")

	_, err := settings.Load(configDir, repo)

	assert.ErrorContains(t, err, "trackr")
}

func TestLoadWithoutFilesNamesThePaths(t *testing.T) {
	configDir, repo := dirs(t)

	_, err := settings.Load(configDir, repo)

	assert.ErrorContains(t, err, settings.LocalFileName)
}

func TestLoadRefusesSettingsWithoutAPipeline(t *testing.T) {
	for name, doc := range map[string]string{
		"omitted with models only": "models: [m]\n",
		"omitted with tools":       "models: [m]\ntools: {t: {for: [worker], check: \"true\"}}\n",
		"null":                     "models: [m]\nworktree: .wt/{id}\nprices: prices.json\npipeline: null\n",
		"empty":                    "models: [m]\nworktree: .wt/{id}\nprices: prices.json\npipeline: {}\n",
	} {
		t.Run(name, func(t *testing.T) {
			configDir, repo := dirs(t)
			write(t, filepath.Join(repo, settings.FileName), doc)

			_, err := settings.Load(configDir, repo)

			assert.EqualError(t, err, noPipelineErr)
		})
	}
}

func TestANullPipelineInALaterLayerHidesTheOneBelow(t *testing.T) {
	configDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), minimalSettings)
	write(t, filepath.Join(repo, settings.LocalFileName), "pipeline: null\n")

	_, err := settings.Load(configDir, repo)

	assert.EqualError(t, err, noPipelineErr)
}

func TestAPipelineWithInitialAndNoStatesIsReportedByMachineValidation(t *testing.T) {
	configDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), "models: [m]\nworktree: .wt/{id}\nprices: prices.json\npipeline: {initial: work}\n")

	_, err := settings.Load(configDir, repo)

	require.Error(t, err)
	assert.ErrorContains(t, err, "pipeline.states is empty")
	assert.NotContains(t, err.Error(), "setup-lgtm")
}

func TestAnOmittedWorktreeIsRefused(t *testing.T) {
	configDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), minimalWorkflow+"prices: prices.json\n")

	_, err := settings.Load(configDir, repo)

	assert.ErrorContains(t, err, "worktree")
}

func TestAnOmittedPricesIsRefused(t *testing.T) {
	configDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), minimalWorkflow+"worktree: .wt/{id}\n")

	_, err := settings.Load(configDir, repo)

	assert.ErrorContains(t, err, "prices")
}

func TestTheReferenceWorkflowLoadsAndEveryFileItNamesExists(t *testing.T) {
	reference, err := os.ReadFile(filepath.Join("..", "..", settings.FileName))
	require.NoError(t, err)
	skills, err := filepath.Abs(filepath.Join("..", "..", "skills"))
	require.NoError(t, err)

	configDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), string(reference))
	write(t, filepath.Join(configDir, "lgtm", settings.FileName),
		"models: [m]\nskill-dirs: ["+strconv.Quote(skills)+"]\n")

	s, err := settings.Load(configDir, repo)
	require.NoError(t, err)
	require.NotEmpty(t, s.Roles)
	for name, role := range s.Roles {
		if role.File != "" {
			_, ok := s.File(repo, role.File)
			assert.True(t, ok, "role %s file %s", name, role.File)
		}
	}
	for _, step := range s.Pipeline.Order() {
		state, ok := s.Pipeline.State(step)
		require.True(t, ok, step)
		if state.Meta.File != "" {
			_, found := s.File(repo, state.Meta.File)
			assert.True(t, found, "step %s file %s", step, state.Meta.File)
		}
	}
	_, ok := s.File(repo, s.Orchestrator.Soul)
	assert.True(t, ok, "soul %s", s.Orchestrator.Soul)
}

func TestLoadGivesRolesTheToolsMeantForThem(t *testing.T) {
	configDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), `
models: [sonnet high]
worktree: .wt/{id}
prices: prices.json
orchestrator: {skills: [mine]}
roles:
  worker: {file: worker.md}
  checker: {file: checker.md}
  cmd-check: {command: "review {brief}"}
pipeline:
  initial: work
  states:
    work: {meta: {roles: [worker, checker, cmd-check]}, on: {DONE: done}}
    done: {type: final}
tools:
  reader: {for: [all], skill: reading, check: "true"}
  runner: {for: [checker], check: "true"}
`)

	s, err := settings.Load(configDir, repo)

	require.NoError(t, err)
	assert.Equal(t, []string{"reader", "runner"}, s.Roles["checker"].Tools)
	assert.Equal(t, []string{"reading"}, s.Roles["checker"].Skills)
	assert.Equal(t, []string{"reader"}, s.Roles["worker"].Tools)
	assert.Empty(t, s.Roles["cmd-check"].Tools)
	assert.Empty(t, s.Roles["cmd-check"].Skills)
	assert.Equal(t, []string{"reader"}, s.Orchestrator.Tools)
	assert.Equal(t, []string{"mine", "reading"}, s.Orchestrator.Skills)
}

func TestLoadKeepsTheHelpersOfSeatedRoles(t *testing.T) {
	configDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), `
models: [sonnet high]
worktree: .wt/{id}
prices: prices.json
roles:
  developer: {helpers: [writer, runner]}
  writer: {file: docs/writer.md}
  runner: {file: docs/runner.md, models: [haiku], helpers: [summarizer]}
  summarizer: {file: docs/summarizer.md}
  unused: {file: docs/unused.md}
pipeline:
  initial: development
  states:
    development: {meta: {roles: [developer, developer-second]}, on: {DONE: done}}
    done: {type: final}
`)
	_, err := settings.Load(configDir, repo)
	assert.ErrorContains(t, err, "pipeline.states.development.meta.roles: developer-second is not in roles")

	write(t, filepath.Join(repo, settings.FileName), `
models: [sonnet high]
worktree: .wt/{id}
prices: prices.json
roles:
  developer: {helpers: [writer, runner]}
  writer: {file: docs/writer.md}
  runner: {file: docs/runner.md, models: [haiku], helpers: [summarizer]}
  summarizer: {file: docs/summarizer.md}
  unused: {file: docs/unused.md}
pipeline:
  initial: development
  states:
    development: {meta: {roles: [developer]}, on: {DONE: done}}
    done: {type: final}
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
	write(t, filepath.Join(configDir, "lgtm", settings.FileName), `
models: [sonnet high]
worktree: .wt/{id}
prices: prices.json
limits: {claude: {seven_day: 95}}
roles:
  architect: {file: a.md}
  lead: {file: l.md}
pipeline:
  initial: review
  states:
    review: {meta: {roles: [lead]}, on: {DONE: done}}
    done: {type: final}
`)

	s, err := settings.Load(configDir, repo,
		settings.Layer{Source: "run", Doc: []byte(`{"pipeline": {"initial": "design", "states": {"design": {"meta": {"roles": ["architect"]}, "on": {"DONE": "done"}}, "done": {"type": "final"}}}, "limits": {"claude": {"five_hour": 90}}}`)},
		settings.Layer{Source: "task T-1", Doc: []byte("roles: {architect: {models: [opus high]}}\nlimits: {claude: {seven_day: 80}}\n")})

	require.NoError(t, err)
	assert.Equal(t, []string{"design", "done"}, s.Pipeline.Order(), "the run's pipeline replaces the files' pipeline whole")
	assert.Equal(t, "run", s.Sources["pipeline.initial"])
	assert.NotContains(t, s.Roles, "lead")
	assert.Equal(t, []string{"opus high"}, s.Roles["architect"].Models)
	assert.Equal(t, map[string]float64{"five_hour": 90, "seven_day": 80}, s.Limits["claude"])
	assert.Equal(t, "run", s.Sources["limits.claude.five_hour"])
	assert.Equal(t, "task T-1", s.Sources["limits.claude.seven_day"])
}

func TestTheBranchIsEmptyUntilALayerNamesIt(t *testing.T) {
	assert.Empty(t, loadWorktree(t, "worktree: .wt/{id}\n").Branch)
}

func TestTheTasksBranchGoesOverTheRunsWhichGoesOverTheFiles(t *testing.T) {
	configDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), minimalSettings+"branch: main\n")
	run := settings.Layer{Source: "run", Doc: []byte("branch: release\n")}
	task := settings.Layer{Source: "task T-1", Doc: []byte("branch: 24-release-fix\n")}

	files, err := settings.Load(configDir, repo)
	require.NoError(t, err)
	withRun, err := settings.Load(configDir, repo, run)
	require.NoError(t, err)
	withTask, err := settings.Load(configDir, repo, run, task)
	require.NoError(t, err)

	assert.Equal(t, "main", files.Branch)
	assert.Equal(t, "release", withRun.Branch)
	assert.Equal(t, "24-release-fix", withTask.Branch)
	assert.Equal(t, "task T-1", withTask.Sources["branch"])
}

func TestSourcesAreDerived(t *testing.T) {
	configDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), minimalSettings+"sources: {models: elsewhere}\n")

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

func TestValuesApplyThePairsInTheOrderGiven(t *testing.T) {
	whole := `tools.t={check: "true", for: [all]}`
	narrow := `tools.t.check="false"`

	// A map would pick the winner at random, so the pairs are applied 40 times in both orders.
	for range 40 {
		later, err := settings.Values(nil, nil, []string{whole, narrow})
		require.NoError(t, err)
		assert.JSONEq(t, `{"tools": {"t": {"check": "false", "for": ["all"]}}}`, string(later))

		earlier, err := settings.Values(nil, nil, []string{narrow, whole})
		require.NoError(t, err)
		assert.JSONEq(t, `{"tools": {"t": {"check": "true", "for": ["all"]}}}`, string(earlier))
	}
}

func TestValuesRefuseAPairWithoutAValueNamingThePairAlone(t *testing.T) {
	_, err := settings.Values(nil, nil, []string{"limits.claude.seven_day"})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "limits.claude.seven_day: want key=value")
	assert.NotContains(t, err.Error(), "--set")
}

func TestValuesRefuseAPairWhoseValueIsNotYAMLNamingThePairAlone(t *testing.T) {
	_, err := settings.Values(nil, nil, []string{"models=[a"})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "models=[a")
	assert.NotContains(t, err.Error(), "--set")
}

func TestValuesAndUnsetReadTheValuesBeforeThemAlike(t *testing.T) {
	broken := []byte(`{"models": [`)

	_, set := settings.Values(broken, nil, []string{"limits.claude.seven_day=80"})
	_, unset := settings.Unset(broken, []string{"models"})

	require.Error(t, set)
	require.Error(t, unset)
	assert.EqualError(t, unset, set.Error())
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
worktree: .wt/{id}
prices: prices.json
roles:
  architect: {file: a.md}
  developer: {file: d.md}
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

// runTool is a complete tool; taskTool refines it with a `check` of its own and has no `for`, so it loads only over the run's.
const (
	runTool  = `{"tools": {"t": {"check": "true", "for": ["all"]}}}`
	taskTool = `{"tools": {"t": {"check": "false"}}}`
)

// loadWith is the load a caller of CheckChange passes: the settings files of the test with the layers over them.
func loadWith(t *testing.T, files string) func(...settings.Layer) error {
	t.Helper()
	configDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), files)
	return func(layers ...settings.Layer) error {
		_, err := settings.Load(configDir, repo, layers...)
		return err
	}
}

func TestLayersGiveTheRunsDocumentBeforeTheTasksAndLeaveOutAMissingOne(t *testing.T) {
	v := settings.StoredValues{Run: []byte(`{"models": ["run"]}`), Tasks: map[string][]byte{"T-1": []byte(`{"models": ["task"]}`)}}

	assert.Equal(t, []settings.Layer{{Source: "run", Doc: v.Run}}, v.Layers(""))
	assert.Equal(t, []settings.Layer{{Source: "run", Doc: v.Run}, {Source: "task T-1", Doc: v.Tasks["T-1"]}}, v.Layers("T-1"))
	assert.Equal(t, []settings.Layer{{Source: "run", Doc: v.Run}}, v.Layers("T-2"), "a task without values stands with the run")
	assert.Equal(t, []settings.Layer{{Source: "task T-1", Doc: v.Tasks["T-1"]}}, settings.StoredValues{Tasks: v.Tasks}.Layers("T-1"))
	assert.Empty(t, settings.StoredValues{}.Layers(""))
	assert.Empty(t, settings.StoredValues{}.Layers("T-1"))
}

func TestLayersLoadTheTasksValuesOverTheRunsOverTheFiles(t *testing.T) {
	configDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), `
models: [file]
worktree: .wt/{id}
prices: prices.json
roles:
  worker: {file: worker.md}
pipeline:
  initial: work
  states:
    work: {meta: {roles: [worker]}, on: {DONE: done}}
    done: {type: final}
`)
	v := settings.StoredValues{Run: []byte(`{"models": ["run"], "limits": {"claude": {"five_hour": 90}}}`),
		Tasks: map[string][]byte{"T-1": []byte(`{"models": ["task"]}`)}}

	forRun, err := settings.Load(configDir, repo, v.Layers("")...)
	require.NoError(t, err)
	forTask, err := settings.Load(configDir, repo, v.Layers("T-1")...)
	require.NoError(t, err)

	assert.Equal(t, []string{"run"}, forRun.Models)
	assert.Equal(t, []string{"task"}, forTask.Models)
	assert.Equal(t, 90.0, forTask.Limits["claude"]["five_hour"])
}

func TestRemovingTheRunsValuesIsRefusedWhenTheFilesAloneDoNotLoad(t *testing.T) {
	// The files alone name no price list: the run's values supply it, and so does every task without values of its own
	// (what such a task loads is the run's scope).
	load := loadWith(t, minimalWorkflow+"worktree: .wt/{id}\nprices: \"\"\n")
	v := settings.StoredValues{Run: []byte(`{"prices": "p.json"}`)}

	err := v.CheckChange("", nil, load)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "the run would no longer load")
	assert.Contains(t, err.Error(), "prices")
}

func TestAChangeOfTheRunIsAcceptedWhenTheRunAndItsTasksStillLoad(t *testing.T) {
	load := loadWith(t, minimalSettings)
	v := settings.StoredValues{Run: []byte(runTool), Tasks: map[string][]byte{"T-1": []byte(taskTool)}}

	assert.NoError(t, v.CheckChange("", []byte(`{"tools": {"t": {"check": "true", "for": ["all"]}}, "models": ["x"]}`), load))
	assert.NoError(t, settings.StoredValues{}.CheckChange("", []byte(`{"models": ["x"]}`), load))
}

func TestAChangeOfTheRunIsRefusedWhenATaskWithValuesWouldStopLoadingAndNamesTheFirstByID(t *testing.T) {
	load := loadWith(t, minimalSettings)
	v := settings.StoredValues{Run: []byte(runTool), Tasks: map[string][]byte{"T-5": []byte(taskTool)}}

	err := v.CheckChange("", nil, load)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "task T-5 would no longer load")
	assert.Contains(t, err.Error(), "tools.t needs for")
	assert.NotContains(t, err.Error(), "the run")

	v.Tasks = map[string][]byte{"T-5": []byte(taskTool), "T-2": []byte(taskTool), "T-9": []byte(taskTool)}
	err = v.CheckChange("", nil, load)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "task T-2 would no longer load")
	assert.NotContains(t, err.Error(), "T-5")
}

func TestAChangeOfATaskIsRefusedWhenItBreaksTheTaskAndAcceptedWhenItRemovesItsValues(t *testing.T) {
	load := loadWith(t, minimalSettings)
	v := settings.StoredValues{Run: []byte(runTool), Tasks: map[string][]byte{"T-1": []byte(taskTool), "T-2": []byte(taskTool)}}

	err := v.CheckChange("T-1", []byte(`{"tools": {"t": {"for": ["nobody"]}}}`), load)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "task T-1 would no longer load")
	assert.NoError(t, v.CheckChange("T-1", nil, load), "the task stands with the run, which loads")
	assert.NoError(t, v.CheckChange("T-3", []byte(`{"models": ["x"]}`), load), "a task without values gets its first")
}

func TestAChangeOfATaskLeavesTheRunAndTheOtherTasksAlone(t *testing.T) {
	load := loadWith(t, minimalSettings)
	// The run's values lack `for`, so the run and T-2 do not load; T-1 supplies it.
	v := settings.StoredValues{Run: []byte(`{"tools": {"t": {"check": "true"}}}`),
		Tasks: map[string][]byte{"T-1": []byte(`{"tools": {"t": {"for": ["all"]}}}`), "T-2": []byte(`{"models": ["x"]}`)}}

	assert.NoError(t, v.CheckChange("T-1", []byte(`{"tools": {"t": {"for": ["all"]}}, "models": ["y"]}`), load))
}

func TestARunThatDoesNotLoadCanBeRepairedAndBlocksNothing(t *testing.T) {
	load := loadWith(t, minimalSettings)
	// The run's values name a tool without `for`.
	v := settings.StoredValues{Run: []byte(`{"tools": {"t": {"check": "true"}}}`)}

	assert.NoError(t, v.CheckChange("", []byte(runTool), load), "repaired by adding the key")
	assert.NoError(t, v.CheckChange("", nil, load), "repaired by removing everything")
	assert.NoError(t, v.CheckChange("", []byte(`{"tools": {"t": {"check": "false"}}}`), load), "still broken, stored without a refusal")
	assert.NoError(t, v.CheckChange("", []byte(`{"tools": {"t": {"check": "true"}}, "models": ["x"]}`), load), "another key beside the broken one")
}

func TestARunThatDoesNotLoadStillRefusesAChangeThatBreaksATaskThatLoaded(t *testing.T) {
	load := loadWith(t, minimalSettings)
	// The run's values lack `for` and do not load alone; T-1 supplies it and loads.
	v := settings.StoredValues{Run: []byte(`{"tools": {"t": {"check": "true"}}}`),
		Tasks: map[string][]byte{"T-1": []byte(`{"tools": {"t": {"for": ["all"]}}}`)}}

	err := v.CheckChange("", []byte(`{"tools": {"t": {"for": ["all"]}}}`), load)
	require.Error(t, err, "the run does not load before or after, and T-1 would lose `check`")
	assert.Contains(t, err.Error(), "task T-1 would no longer load")
	assert.NotContains(t, err.Error(), "the run")
	assert.NoError(t, v.CheckChange("", []byte(runTool), load), "repaired, and T-1 still loads")
	assert.NoError(t, v.CheckChange("", []byte(`{"tools": {"t": {"check": "x"}}, "models": ["x"]}`), load), "left broken, T-1 still loads")
}

func TestATaskThatDoesNotLoadBlocksNoChangeAndCanBeRepaired(t *testing.T) {
	load := loadWith(t, minimalSettings)
	// T-1 names a tool with no `for`, and the run has none to give.
	v := settings.StoredValues{Run: []byte(`{"models": ["a"]}`), Tasks: map[string][]byte{"T-1": []byte(`{"tools": {"t": {"check": "true"}}}`)}}

	assert.NoError(t, v.CheckChange("", []byte(`{"models": ["b"]}`), load), "a broken task does not block the run")
	assert.NoError(t, v.CheckChange("", nil, load))
	assert.NoError(t, v.CheckChange("T-1", []byte(runTool), load), "repaired")
	assert.NoError(t, v.CheckChange("T-1", nil, load), "repaired by removing its values")
	assert.NoError(t, v.CheckChange("T-1", []byte(`{"tools": {"t": {"check": "false"}}}`), load), "left broken")
}

func TestAChangeIsRefusedForAProblemOnlyTheCallersLoadFinds(t *testing.T) {
	configDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), minimalSettings)
	known := map[string]bool{"claude": true}
	load := func(layers ...settings.Layer) error {
		s, err := settings.Load(configDir, repo, layers...)
		if err != nil {
			return err
		}
		for harness := range s.Limits {
			if !known[harness] {
				return errors.New("limits." + harness + ": no such harness")
			}
		}
		return nil
	}
	v := settings.StoredValues{Run: []byte(`{"limits": {"claude": {"five_hour": 80}}}`)}

	assert.NoError(t, v.CheckChange("", []byte(`{"limits": {"claude": {"five_hour": 90}}}`), load))
	err := v.CheckChange("", []byte(`{"limits": {"claud": {"five_hour": 80}}}`), load)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "the run would no longer load")
	assert.Contains(t, err.Error(), "limits.claud: no such harness")
}

func loadWorktree(t *testing.T, document string) *settings.Settings {
	t.Helper()
	configDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), minimalWorkflow+"prices: prices.json\n"+document)
	s, err := settings.Load(configDir, repo)
	require.NoError(t, err)
	return s
}

func TestARelativeWorktreeIsTakenFromTheRunsDirectoryWithTheTaskIDPutIn(t *testing.T) {
	main := t.TempDir()
	s := loadWorktree(t, "worktree: .wt/{id}/tree\n")

	assert.Equal(t, filepath.Join(main, ".wt", "T-1", "tree"), s.TaskWorktree(main, "T-1"))
}

func TestADotWorktreeIsTheRunsOwnCheckout(t *testing.T) {
	main := t.TempDir()
	s := loadWorktree(t, "worktree: .\n")

	assert.Equal(t, main, s.TaskWorktree(main, "T-1"))
}

func TestAWorktreeFromHomeIsExpandedAndNotTakenFromTheRun(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	s := loadWorktree(t, "worktree: ~/trees/{id}\n")

	assert.Equal(t, filepath.Join(home, "trees", "T-1"), s.TaskWorktree(t.TempDir(), "T-1"))
}

func TestAnAbsoluteWorktreeIsKept(t *testing.T) {
	elsewhere := t.TempDir()
	s := loadWorktree(t, "worktree: "+filepath.ToSlash(filepath.Join(elsewhere, "{id}"))+"\n")

	assert.Equal(t, filepath.Join(elsewhere, "T-1"), s.TaskWorktree(t.TempDir(), "T-1"))
}

func TestAnEmptyWorktreeIsRefused(t *testing.T) {
	configDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), minimalWorkflow+"prices: prices.json\nworktree: \"\"\n")

	_, err := settings.Load(configDir, repo)

	assert.ErrorContains(t, err, "worktree")
}
