package settings_test

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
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
prices: prices.json
worktree: .wt/{id}
roles:
  builder: {models: [m], command: "both"}
  checker: {helpers: [ghost], harness: h1}
  idle: {}
pipeline:
  initial: work
  states:
    work: {meta: {roles: [checker, builder]}, on: {DONE: review}}
    review: {meta: {roles: [idle]}}
    verify: {meta: {roles: [checker, ghost-role]}}
limits:
  h1: {daily: 120}
tools:
  t: {for: [nobody], check: x}
`)

	_, err := settings.Load(configDir, repo)

	require.Error(t, err)
	for _, want := range []string{
		"roles.builder.models: cannot be set together with command",
		"roles.checker.helpers: ghost is not in roles",
		"pipeline.states.review has no transitions",
		"pipeline.states.verify.meta.roles: ghost-role is not in roles",
		"roles.idle needs models or command",
		`"nobody" is not a role, orchestrator or all`,
		"roles.checker.harness: can be set only together with command",
		"limits.h1.daily: must be at most 100",
	} {
		assert.Contains(t, err.Error(), want)
	}
}

func TestLoadRejectsUnknownKeys(t *testing.T) {
	configDir, repo := dirs(t)
	write(t, filepath.Join(configDir, "lgtm", settings.FileName), baseConfig)
	repoFile := filepath.Join(repo, settings.FileName)
	write(t, repoFile, "trackr: {}\n")

	_, err := settings.Load(configDir, repo)

	assert.EqualError(t, err, repoFile+":\n  has invalid keys: trackr")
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

func TestDerivedFieldsAreRefusedAsUnknownKeys(t *testing.T) {
	for name, tc := range map[string]struct {
		extra string
		want  string
	}{
		"sources": {
			extra: "sources: {models: elsewhere}\n",
			want:  "has invalid keys: sources",
		},
		"seated role tools": {
			extra: "roles:\n  worker: {tools: [lint]}\n",
			want:  "roles.worker: has invalid keys: tools",
		},
		"unseated role tools": {
			extra: "roles:\n  unused: {tools: [lint]}\n",
			want:  "roles.unused: has invalid keys: tools",
		},
		"orchestrator tools": {
			extra: "orchestrator: {tools: [lint]}\n",
			want:  "orchestrator: has invalid keys: tools",
		},
	} {
		t.Run(name, func(t *testing.T) {
			configDir, repo := dirs(t)
			write(t, filepath.Join(configDir, "lgtm", settings.FileName), baseConfig)
			repoFile := filepath.Join(repo, settings.FileName)
			write(t, repoFile, tc.extra)

			_, err := settings.Load(configDir, repo)

			require.EqualError(t, err, repoFile+":\n  "+tc.want)
			assert.NotContains(t, err.Error(), "is derived")
		})
	}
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
	assert.EqualError(t, err, "limits.claude.seven_day:\n  want key=value")
	assert.NotContains(t, err.Error(), "--set")
}

func TestValuesRefuseAPairWhoseValueIsNotYAMLNamingThePairAlone(t *testing.T) {
	_, err := settings.Values(nil, nil, []string{"models=[a"})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "models=[a:\n  ")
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
	assert.Contains(t, err.Error(), "tools.t.for: is required")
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

const seating = `
roles:
  architect: {models: [opus high, sonnet high], helpers: [scribe]}
  scribe: {models: [haiku, sonnet]}
  reviewer: {models: [sonnet high]}
  checker: {command: "check {brief}"}
pipeline:
  initial: plan
  states:
    plan:
      initial: design
      states:
        design:
          meta: {roles: [architect]}
          on: {DONE: approval}
        approval:
          meta: {by: owner}
          on: {APPROVED: prepare}
        prepare:
          meta: {by: orchestrator}
          on: {DONE: approved}
        approved: {type: final}
      on: {approved: review}
    review:
      meta: {roles: [reviewer, checker]}
      on: {PASS: done}
    done: {type: final}
`

func loadSeating(t *testing.T, document string) *settings.Settings {
	t.Helper()
	configDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), "models: [top]\nworktree: .wt/{id}\nprices: prices.json\n"+document)
	s, err := settings.Load(configDir, repo)
	require.NoError(t, err)
	return s
}

func TestARoleWithTwoModelsNamesTheModelInItsFiles(t *testing.T) {
	s := loadSeating(t, seating)

	got, err := s.Roles["architect"].NameModel("sonnet high")

	require.NoError(t, err)
	assert.Equal(t, "sonnet high", got)
}

func TestARoleWithOneModelOrACommandNamesNoModelInItsFiles(t *testing.T) {
	s := loadSeating(t, seating)

	omitted, err := s.Roles["reviewer"].NameModel("")
	require.NoError(t, err)
	assert.Empty(t, omitted, "task write passes no --model for a single-model role")

	named, err := s.Roles["reviewer"].NameModel("sonnet high")
	require.NoError(t, err)
	assert.Empty(t, named)

	command, err := s.Roles["checker"].NameModel("")
	require.NoError(t, err)
	assert.Empty(t, command)
}

func TestNameModelRefusesAModelTheRoleDoesNotListAndAMissingOneWhenThereAreTwo(t *testing.T) {
	s := loadSeating(t, seating)

	_, err := s.Roles["architect"].NameModel("gpt")
	assert.Error(t, err)
	_, err = s.Roles["architect"].NameModel("")
	assert.Error(t, err)
	_, err = s.Roles["reviewer"].NameModel("gpt")
	assert.Error(t, err, "a model not among the role's models is refused even when the role has one")
	_, err = s.Roles["checker"].NameModel("sonnet high")
	assert.Error(t, err, "a command role lists no models")
}

func TestSeatNamesTheModelOfARoleSeatedAtTheStep(t *testing.T) {
	s := loadSeating(t, seating)

	two, err := s.Seat("design", "architect", "opus high")
	require.NoError(t, err)
	assert.Equal(t, "opus high", two, "a step inside a group is found by Seat")

	oneOmitted, err := s.Seat("review", "reviewer", "")
	require.NoError(t, err)
	assert.Empty(t, oneOmitted)

	oneNamed, err := s.Seat("review", "reviewer", "sonnet high")
	require.NoError(t, err)
	assert.Empty(t, oneNamed)

	command, err := s.Seat("review", "checker", "")
	require.NoError(t, err)
	assert.Empty(t, command)
}

func TestSeatRefusesARoleThatIsNotSeatedAtTheStepNamingBoth(t *testing.T) {
	s := loadSeating(t, seating)

	for _, c := range []struct{ step, role, model string }{
		{"review", "architect", "opus high"},
		{"design", "reviewer", ""},
		{"design", "scribe", "haiku"},
		{"approval", "architect", "opus high"},
		{"prepare", "architect", "opus high"},
		{"done", "architect", "opus high"},
		{"design", "ghost", ""},
	} {
		_, err := s.Seat(c.step, c.role, c.model)
		require.Error(t, err, "%+v", c)
		assert.Contains(t, err.Error(), c.role, "%+v", c)
		assert.Contains(t, err.Error(), c.step, "%+v", c)
	}

	_, err := s.Seat("nowhere", "architect", "opus high")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "nowhere")
}

func TestSeatRefusesAModelTheRoleDoesNotListAndAMissingOneWhenThereAreTwo(t *testing.T) {
	s := loadSeating(t, seating)

	_, err := s.Seat("design", "architect", "gpt")
	assert.Error(t, err)
	_, err = s.Seat("design", "architect", "")
	assert.Error(t, err)
	_, err = s.Seat("review", "reviewer", "gpt")
	assert.Error(t, err)
	_, err = s.Seat("review", "checker", "sonnet high")
	assert.Error(t, err)
}

func TestAHelperNamesItsModelThroughNameModelAlthoughItIsNotSeatedAtAStep(t *testing.T) {
	s := loadSeating(t, seating)

	_, err := s.Seat("design", "scribe", "haiku")
	require.Error(t, err)
	got, err := s.Roles["scribe"].NameModel("haiku")
	require.NoError(t, err)
	assert.Equal(t, "haiku", got)
	_, err = s.Roles["scribe"].NameModel("")
	assert.Error(t, err)
	_, err = s.Roles["scribe"].NameModel("gpt")
	assert.Error(t, err)
}

func TestARoleTakingTheTopLevelModelsNamesThemInItsFilesWhenThereAreTwo(t *testing.T) {
	configDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), "models: [one, two]\nworktree: .wt/{id}\nprices: prices.json\n"+`
roles:
  worker: {}
pipeline:
  initial: work
  states:
    work: {meta: {roles: [worker]}, on: {DONE: done}}
    done: {type: final}
`)
	s, err := settings.Load(configDir, repo)
	require.NoError(t, err)

	got, err := s.Seat("work", "worker", "two")
	require.NoError(t, err)
	assert.Equal(t, "two", got)

	_, err = s.Seat("work", "worker", "")
	assert.Error(t, err)
}

func TestLoadRefusesTwoModelsOneOfWhichCannotBeInAFileName(t *testing.T) {
	for _, bad := range []string{"a/b", "..", "-h", `a"b`, "a`b"} {
		configDir, repo := dirs(t)
		write(t, filepath.Join(repo, settings.FileName), "models: [top]\nworktree: .wt/{id}\nprices: prices.json\n"+strings.Replace(seating, "[opus high, sonnet high]", `[opus high, '`+bad+`']`, 1))

		_, err := settings.Load(configDir, repo)

		assert.Error(t, err, "role model %q", bad)
	}

	configDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), "models: [top]\nworktree: .wt/{id}\nprices: prices.json\n"+strings.Replace(seating, "[haiku, sonnet]", "[haiku, a/b]", 1))
	_, err := settings.Load(configDir, repo)
	assert.Error(t, err, "a helper with two models checks each model as a segment")
}

func TestLoadRefusesTopLevelModelsThatCannotBeInAFileNameForARoleOrHelperThatTakesThem(t *testing.T) {
	for name, doc := range map[string]string{
		"role":   strings.Replace(seating, "reviewer: {models: [sonnet high]}", "reviewer: {}", 1),
		"helper": strings.Replace(seating, "scribe: {models: [haiku, sonnet]}", "scribe: {}", 1),
	} {
		configDir, repo := dirs(t)
		write(t, filepath.Join(repo, settings.FileName), "models: [ok, a/b]\nworktree: .wt/{id}\nprices: prices.json\n"+doc)

		_, err := settings.Load(configDir, repo)

		assert.Error(t, err, name)
	}
}

func TestLoadAcceptsOneModelWhateverItsNameBecauseItIsNotInTheFileName(t *testing.T) {
	loadSeating(t, strings.Replace(seating, "reviewer: {models: [sonnet high]}", "reviewer: {models: [provider/model]}", 1))
}

func TestLoadRefusesASeatedRoleOrHelperThatCannotBeInAFileName(t *testing.T) {
	for name, document := range map[string]string{
		"role slash":          strings.NewReplacer("reviewer:", `"a/b":`, "[reviewer, checker]", `["a/b", checker]`).Replace(seating),
		"role dotdot":         strings.NewReplacer("reviewer:", `"..":`, "[reviewer, checker]", `["..", checker]`).Replace(seating),
		"role leading dash":   strings.NewReplacer("reviewer:", `"-h":`, "[reviewer, checker]", `["-h", checker]`).Replace(seating),
		"helper slash":        strings.NewReplacer("scribe:", `"a/b":`, "helpers: [scribe]", `helpers: ["a/b"]`).Replace(seating),
		"helper leading dash": strings.NewReplacer("scribe:", `"-h":`, "helpers: [scribe]", `helpers: ["-h"]`).Replace(seating),
	} {
		configDir, repo := dirs(t)
		write(t, filepath.Join(repo, settings.FileName), "models: [top]\nworktree: .wt/{id}\nprices: prices.json\n"+document)

		_, err := settings.Load(configDir, repo)

		assert.Error(t, err, name)
	}
}

func TestLoadRefusesALaunchNameThatReadsAsAnotherRole(t *testing.T) {
	configDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), `
models: [top]
worktree: .wt/{id}
prices: prices.json
roles:
  reviewer: {models: [opus, sonnet]}
  reviewer-opus: {models: [sonnet]}
pipeline:
  initial: review
  states:
    review: {meta: {roles: [reviewer, reviewer-opus]}, on: {PASS: done}}
    done: {type: final}
`)

	_, err := settings.Load(configDir, repo)

	require.Error(t, err)
	assert.ErrorContains(t, err, "roles.reviewer")
	assert.ErrorContains(t, err, "reviewer-opus")

	// With one model NameModel omits the model from the file name, so reviewer and reviewer-opus do not collide.
	loadSeating(t, `
roles:
  reviewer: {models: [opus]}
  reviewer-opus: {models: [sonnet]}
pipeline:
  initial: review
  states:
    review: {meta: {roles: [reviewer, reviewer-opus]}, on: {PASS: done}}
    done: {type: final}
`)

	// A multi-model helper whose launch name splits as another role is refused too.
	configDir, repo = dirs(t)
	write(t, filepath.Join(repo, settings.FileName), `
models: [top]
worktree: .wt/{id}
prices: prices.json
roles:
  worker: {models: [sonnet], helpers: [a]}
  a: {models: [b-c, d]}
  a-b: {models: [sonnet]}
pipeline:
  initial: review
  states:
    review: {meta: {roles: [worker, a-b]}, on: {PASS: done}}
    done: {type: final}
`)

	_, err = settings.Load(configDir, repo)
	require.Error(t, err)
	assert.ErrorContains(t, err, "roles.a")
}

func TestLoadRefusesAModelListedTwiceInARoleOrInheritedFromTopLevel(t *testing.T) {
	for _, c := range []struct {
		name string
		doc  string
		want string
	}{
		{
			name: "seated role",
			doc: `
models: [top]
worktree: .wt/{id}
prices: prices.json
roles:
  reviewer: {models: [opus, opus]}
pipeline:
  initial: review
  states:
    review: {meta: {roles: [reviewer]}, on: {PASS: done}}
    done: {type: final}
`,
			want: "roles.reviewer.models: opus is listed twice",
		},
		{
			name: "inherited top-level models",
			doc: `
models: [opus, opus]
worktree: .wt/{id}
prices: prices.json
roles:
  reviewer: {}
pipeline:
  initial: review
  states:
    review: {meta: {roles: [reviewer]}, on: {PASS: done}}
    done: {type: final}
`,
			want: "roles.reviewer.models: opus is listed twice",
		},
		{
			name: "helper",
			doc: `
models: [top]
worktree: .wt/{id}
prices: prices.json
roles:
  reviewer: {models: [sonnet], helpers: [scribe]}
  scribe: {models: [opus, opus]}
pipeline:
  initial: review
  states:
    review: {meta: {roles: [reviewer]}, on: {PASS: done}}
    done: {type: final}
`,
			want: "roles.scribe.models: opus is listed twice",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			configDir, repo := dirs(t)
			write(t, filepath.Join(repo, settings.FileName), c.doc)

			_, err := settings.Load(configDir, repo)

			assert.ErrorContains(t, err, c.want)
		})
	}
}

func TestLoadRefusesALaunchNameEndingInMd(t *testing.T) {
	for _, c := range []struct {
		name string
		doc  string
		want string
	}{
		{
			name: "multi-model ending in .md",
			doc: `
models: [top]
worktree: .wt/{id}
prices: prices.json
roles:
  reviewer: {models: [opus, opus.md]}
pipeline:
  initial: review
  states:
    review: {meta: {roles: [reviewer]}, on: {PASS: done}}
    done: {type: final}
`,
			want: "roles.reviewer: launch name reviewer-opus.md ends in .md",
		},
		{
			name: "role ending in .md",
			doc: `
models: [top]
worktree: .wt/{id}
prices: prices.json
roles:
  notes.md: {models: [opus]}
pipeline:
  initial: review
  states:
    review: {meta: {roles: [notes.md]}, on: {PASS: done}}
    done: {type: final}
`,
			want: "roles.notes.md: launch name notes.md ends in .md",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			configDir, repo := dirs(t)
			write(t, filepath.Join(repo, settings.FileName), c.doc)

			_, err := settings.Load(configDir, repo)

			assert.ErrorContains(t, err, c.want)
		})
	}
}

func TestStepHelpersReturnsTransitiveHelpersBreadthFirstEachOnceExcludingSeatedRoles(t *testing.T) {
	s := loadSeating(t, `
roles:
  a: {helpers: [h1, h2, b]}
  b: {helpers: [h2, h3]}
  h1: {helpers: [h4, a]}
  h2: {helpers: [h4, h5]}
  h3: {helpers: [h1]}
  h4: {}
  h5: {}
pipeline:
  initial: plan
  states:
    plan:
      initial: work
      states:
        work: {meta: {roles: [a, b]}, on: {DONE: other}}
        other: {meta: {roles: [h3]}, on: {DONE: gate}}
        gate: {meta: {by: owner}, on: {PASS: ok}}
        ok: {type: final}
      on: {ok: done}
    done: {type: final}
`)

	assert.Equal(t, []string{"h1", "h2", "h3", "h4", "h5"}, s.StepHelpers("work"),
		"breadth-first across seated roles and transitive helpers, deduplicated, cycles broken, seated roles excluded")
	assert.Equal(t, []string{"h1", "h4", "a", "h2", "b", "h5"}, s.StepHelpers("other"),
		"a role seated at another step is still a helper here, while h3 itself is left out")
	assert.Empty(t, s.StepHelpers("gate"))
	assert.Empty(t, s.StepHelpers("done"))
	assert.Empty(t, s.StepHelpers("nowhere"))
}
