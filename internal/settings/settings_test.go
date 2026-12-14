package settings_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/machine"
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
	assert.Equal(t, []string{"lead", "security-assessment"}, s.Workflows["task"].States["plan"].States["design-review"].Meta.Roles)
	assert.Equal(t, "pass: tests", s.Roles["reviewer-tests"].Assignment)
}

func TestLoadSeatsOnlyTheWorkflowsRoles(t *testing.T) {
	configDir, repo := dirs(t)
	write(t, filepath.Join(configDir, "lgtm", settings.FileName), "models: [sonnet high]\n")
	write(t, filepath.Join(repo, settings.FileName), `
roles:
  security-check: {models: [opus high, sonnet high]}
  reviewer-task: {command: "review {brief}"}
  reviewer-comments: {file: docs/agents/comments.md}
workflows:
  task:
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
workflows:
  task:
    initial: development
    states:
      development: {meta: {roles: [developer, architect]}, on: {DONE: standup}}
      standup: {meta: {roles: [lead]}}
      qa: {meta: {roles: [qa, tester]}}
  short:
    initial: scan
    states:
      scan: {meta: {roles: [scout]}, on: {DONE: done}}
      done: {type: final}
limits:
  claude: {seven_day: 120}
tools:
  t: {for: [nobody], check: x}
`)

	_, err := settings.Load(configDir, repo)

	require.Error(t, err)
	for _, want := range []string{
		"roles.architect: has both models and command",
		"roles.developer.helpers: ghost is not in roles",
		"workflows.task.states.standup: has no transitions",
		"workflows.task.states.qa.meta.roles: tester is not in roles",
		"workflows.short.states.scan.meta.roles: scout is not in roles",
		"roles.lead: needs models or command",
		"tools.t.for: nobody is not a role, orchestrator or all",
		"roles.developer.harness: is for a command role",
		"limits.claude.seven_day: must be at most 100",
	} {
		assert.Contains(t, err.Error(), want)
	}
}

func TestLoadRejectsUnknownKeys(t *testing.T) {
	configDir, repo := dirs(t)
	file := filepath.Join(repo, settings.FileName)
	write(t, file, "models: [a]\ntrackr: {}\n")

	_, err := settings.Load(configDir, repo)

	require.EqualError(t, err, "settings:\n  trackr: unknown key (from "+file+")")

	write(t, file, "models: [a]\nworkflows: {task: {initial: done, states: {done: {type: final, on: {DONE: {target: done, Gaurd: x}}}}}}\n")

	_, err = settings.Load(configDir, repo)

	require.EqualError(t, err, "settings:\n  workflows.task.states.done.on.DONE.Gaurd: unknown key (from "+file+")")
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
workflows:
  task:
    states:
      development: {meta: {roles: [developer, developer-second]}}
`)
	_, err := settings.Load(configDir, repo)
	assert.ErrorContains(t, err, "workflows.task.states.development.meta.roles: developer-second is not in roles")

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
		settings.Layer{Source: "run", Doc: []byte(`{"workflows": {"task": {"initial": "design", "states": {"design": {"meta": {"roles": ["architect"]}, "on": {"DONE": "done"}}, "done": {"type": "final"}}}}, "limits": {"claude": {"five_hour": 90}}}`)},
		settings.Layer{Source: "task T-1", Doc: []byte("roles: {architect: {models: [opus high]}}\nlimits: {claude: {seven_day: 80}}\n")})

	require.NoError(t, err)
	assert.Equal(t, []string{"design", "done"}, s.Workflows["task"].Order(), "the run's task workflow replaces the built-in one whole")
	assert.Equal(t, "run", s.Sources["workflows.task.initial"])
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

	require.ErrorContains(t, err, "sources: is derived")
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

func TestTheRepositorysWorkflowReplacesThePersonalOneWhole(t *testing.T) {
	configDir, repo := dirs(t)
	write(t, filepath.Join(configDir, "lgtm", settings.FileName), `
models: [sonnet high]
workflows:
  task:
    initial: design
    states:
      design: {meta: {roles: [architect]}, on: {DONE: done, CHANGES_REQUESTED: done}}
      done: {type: final}
`)
	write(t, filepath.Join(repo, settings.FileName), `
workflows:
  task:
    initial: development
    states:
      development: {meta: {roles: [developer]}, on: {DONE: landed}}
      landed: {type: final}
`)

	s, err := settings.Load(configDir, repo)

	require.NoError(t, err)
	assert.Equal(t, []string{"development", "landed"}, s.Workflows["task"].Order())
	assert.NotContains(t, s.Roles, "architect")
	assert.NotContains(t, s.Sources, "workflows.task.states.design.on.DONE")
	assert.Equal(t, filepath.Join(repo, settings.FileName), s.Sources["workflows.task.initial"])
}

func TestASecondWorkflowKeepsTheBuiltInOneAndSeatsItsRoles(t *testing.T) {
	configDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), `
models: [sonnet high]
roles:
  scout: {file: docs/scout.md}
workflows:
  short:
    initial: scan
    states:
      scan: {meta: {roles: [scout]}, on: {DONE: done}}
      done: {type: final}
`)
	write(t, filepath.Join(repo, settings.LocalFileName), "workflow: short\n")

	s, err := settings.Load(configDir, repo)

	require.NoError(t, err)
	assert.Equal(t, "short", s.Workflow)
	assert.Equal(t, []string{"scan", "done"}, s.Workflows["short"].Order())
	assert.Contains(t, s.Workflows["task"].Order(), "design", "the built-in workflow stays beside the new one")
	assert.Contains(t, s.Roles, "scout")
	assert.Contains(t, s.Roles, "architect", "roles of every workflow are seated")
	assert.Equal(t, filepath.Join(repo, settings.FileName), s.Sources["workflows.short.initial"])
	assert.Equal(t, filepath.Join(repo, settings.LocalFileName), s.Sources["workflow"])
}

func TestNullRemovesAWorkflow(t *testing.T) {
	configDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), `
models: [sonnet high]
workflow: short
workflows:
  short:
    initial: development
    states:
      development: {meta: {roles: [developer]}, on: {DONE: done}}
      done: {type: final}
`)
	write(t, filepath.Join(repo, settings.LocalFileName), "workflows: {task: null}\n")

	s, err := settings.Load(configDir, repo)

	require.NoError(t, err)
	assert.NotContains(t, s.Workflows, "task")
	assert.NotContains(t, s.Roles, "architect")
}

func TestWorkflowNamesAWorkflowOfTheSettings(t *testing.T) {
	for name, doc := range map[string]string{
		"unknown": "models: [a]\nworkflow: nope\n",
		"removed": "models: [a]\nworkflows: {task: null}\n",
	} {
		t.Run(name, func(t *testing.T) {
			configDir, repo := dirs(t)
			write(t, filepath.Join(repo, settings.FileName), doc)

			_, err := settings.Load(configDir, repo)

			assert.ErrorContains(t, err, "is not in workflows")
		})
	}
}

func TestTheOldPipelineKeyIsRefusedWithWhereItWent(t *testing.T) {
	configDir, repo := dirs(t)
	file := filepath.Join(repo, settings.FileName)
	write(t, file, "models: [a]\npipeline:\n  initial: design\n")

	_, err := settings.Load(configDir, repo)

	require.ErrorContains(t, err, "pipeline: pipeline is now a workflow: move it to workflows.task")
	assert.ErrorContains(t, err, file)

	write(t, file, "models: [a]\n")

	_, err = settings.Load(configDir, repo, settings.Layer{Source: "run", Doc: []byte(`{"pipeline": {"initial": "plan"}}`)})

	require.ErrorContains(t, err, "pipeline: pipeline is now a workflow")
	assert.ErrorContains(t, err, "(from run)")
}

func TestAWorkflowNameIsLettersAndDigitsStartingWithALetter(t *testing.T) {
	configDir, repo := dirs(t)
	file := filepath.Join(repo, settings.FileName)
	write(t, file, `
models: [sonnet high]
workflows:
  0x1: {initial: done, states: {done: {type: final}}}
  2fast: {initial: done, states: {done: {type: final}}}
  my-flow: {initial: done, states: {done: {type: final}}}
`)

	_, err := settings.Load(configDir, repo)

	require.Error(t, err)
	for _, name := range []string{"1", "2fast", "my-flow"} {
		assert.ErrorContains(t, err, "workflows."+name+": a workflow name is letters and digits, starting with a letter", "0x1 is the number 1")
	}

	doc, err := settings.Values(nil, nil, []string{"workflows.0x1={initial: done, states: {done: {type: final}}}"})
	require.NoError(t, err)

	_, err = settings.Load(configDir, repo, settings.Layer{Source: "run", Doc: doc})

	assert.ErrorContains(t, err, "workflows.0x1: a workflow name is letters and digits, starting with a letter")
}

func TestAWorkflowNameMayHoldDigitsAfterALetter(t *testing.T) {
	configDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), `
models: [sonnet high]
workflows:
  short2:
    initial: scan
    states:
      scan: {meta: {roles: [developer]}, on: {DONE: done}}
      done: {type: final}
`)

	s, err := settings.Load(configDir, repo)

	require.NoError(t, err)
	assert.Equal(t, []string{"scan", "done"}, s.Workflows["short2"].Order())
}

func TestASettingsKeyIsExact(t *testing.T) {
	configDir, repo := dirs(t)
	file := filepath.Join(repo, settings.FileName)
	write(t, file, `
models: [file]
roles:
  architect: {File: architect.md}
workflows:
  task:
    initial: done
    states:
      done: {type: final}
      design: {meta: {roles: [architect]}, on: {DONE: {Target: done, target: done}}}
`)

	_, err := settings.Load(configDir, repo, settings.Layer{Source: "run", Doc: []byte(`{"Models": ["run"]}`)})

	require.EqualError(t, err, "settings:\n"+
		"  Models: unknown key (from run)\n"+
		"  roles.architect.File: unknown key (from "+file+")\n"+
		"  workflows.task.states.design.on.DONE.Target: unknown key (from "+file+")")
}

func TestAValueOfTheWrongTypeIsRefusedAtItsPath(t *testing.T) {
	configDir, repo := dirs(t)
	file := filepath.Join(repo, settings.FileName)
	write(t, file, "models: [a]\nlimits: {claude: {seven_day: lots}}\nroles: {architect: {file: {a: b}}}\n")

	_, err := settings.Load(configDir, repo)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "  limits.claude.seven_day: cannot unmarshal")
	assert.Contains(t, err.Error(), "  roles.architect.file: cannot unmarshal !!map")
}

func TestTheFieldsOfAWorkflowCarryTheirRules(t *testing.T) {
	configDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), `
models: [a]
workflows:
  task:
    initial: design
    states:
      design:
        meta: {roles: [architect], by: nobody}
        on:
          DONE:
            - {target: design, guard: {type: max, params: {max: 0}}}
            - done
      done: {type: fnal}
  empty: {}
`)

	_, err := settings.Load(configDir, repo)

	require.Error(t, err)
	for _, want := range []string{
		"workflows.task.states.design.meta.by: nobody is not one of owner orchestrator",
		"workflows.task.states.design.on.DONE.0.guard.type: must be limit, not max",
		"workflows.task.states.design.on.DONE.0.guard.params.max: must be at least 1",
		"workflows.task.states.done.type: must be final, not fnal",
		"workflows.empty.initial: is required",
		"workflows.empty.states: is required",
	} {
		assert.ErrorContains(t, err, want)
	}
}

func TestAWorkflowsRulesAcrossFieldsAreAtItsPath(t *testing.T) {
	configDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), `
models: [a]
workflows:
  short:
    initial: start
    states:
      done: {type: final}
  loop:
    initial: scan
    states:
      scan:
        meta: {roles: [architect]}
        on: {DONE: scan, PASS: done}
      done: {type: final}
`)

	_, err := settings.Load(configDir, repo)

	require.Error(t, err)
	assert.ErrorContains(t, err, "\n  workflows.loop: the loop ")
	assert.ErrorContains(t, err, "\n  workflows.short.initial: ")
}

func TestAHarnessIsOneLGTMReads(t *testing.T) {
	configDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), `
models: [a]
hooks: [claude, nope]
limits: {gemini: {seven_day: 90}}
roles:
  architect: {command: "review {brief}", harness: cursor}
`)

	_, err := settings.Load(configDir, repo)

	require.Error(t, err)
	for _, want := range []string{"hooks.1: nope", "limits.gemini: gemini", "roles.architect.harness: cursor"} {
		assert.ErrorContains(t, err, want+" is not one of antigravity, claude, codex")
	}
}

func TestDerivedSettingsAreNotSet(t *testing.T) {
	configDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), `
models: [a]
roles: {architect: {tools: [t]}}
orchestrator: {tools: [t]}
`)

	_, err := settings.Load(configDir, repo)

	require.Error(t, err)
	assert.ErrorContains(t, err, "roles.architect.tools: is derived")
	assert.ErrorContains(t, err, "orchestrator.tools: is derived")
}

func TestValuesGiveAWorkflowWholeFromTheLastThatSetsIt(t *testing.T) {
	dir := t.TempDir()
	first, second := filepath.Join(dir, "first.yaml"), filepath.Join(dir, "second.yaml")
	write(t, first, `
workflows:
  task:
    initial: development
    states:
      development: {on: {DONE: landed}}
      landed: {type: final}
  short:
    initial: scan
    states:
      scan: {on: {DONE: done}}
      done: {type: final}
`)
	write(t, second, `
workflows:
  task:
    initial: plan
    states:
      plan: {on: {DONE: done}}
      done: {type: final}
`)

	doc, err := settings.Values([]byte(`{"workflows": {"task": {"initial": "design", "states": {"design": {"on": {"DONE": "done"}}, "done": {"type": "final"}}}}}`),
		[]string{first, second}, []string{"workflows.short={initial: look, states: {look: {on: {DONE: end}}, end: {type: final}}}", "workflows.task.initial=done"})

	require.NoError(t, err)
	assert.JSONEq(t, `{"workflows": {
		"task": {"initial": "done", "states": {"plan": {"on": {"DONE": "done"}}, "done": {"type": "final"}}},
		"short": {"initial": "look", "states": {"look": {"on": {"DONE": "end"}}, "end": {"type": "final"}}}
	}}`, string(doc), "a deeper pair changes the workflow the files gave")
}

func TestALaterSetOfTheSameKeyReplacesIt(t *testing.T) {
	doc, err := settings.Values(nil, nil, []string{"roles.architect={skills: [extra]}", "roles.architect={models: [m]}"})
	require.NoError(t, err)
	assert.JSONEq(t, `{"roles": {"architect": {"models": ["m"]}}}`, string(doc), "within one call")

	first, err := settings.Values(nil, nil, []string{"roles.architect={skills: [extra]}"})
	require.NoError(t, err)
	second, err := settings.Values(first, nil, []string{"roles.architect={models: [m]}"})
	require.NoError(t, err)
	assert.JSONEq(t, `{"roles": {"architect": {"models": ["m"]}}}`, string(second), "over the values of an earlier call")
}

func TestValuesKeepTheNullThatRemovesAWorkflow(t *testing.T) {
	base := []byte(`{"workflows": {
		"short": {"initial": "scan", "states": {"scan": {"type": "final"}}},
		"long": {"initial": "scan", "states": {"scan": {"type": "final"}}}
	}}`)
	file := filepath.Join(t.TempDir(), "values.yaml")
	write(t, file, "workflows: {short: null}\n")

	fromFile, err := settings.Values(base, []string{file}, nil)
	require.NoError(t, err)
	fromSet, err := settings.Values(base, nil, []string{"workflows.long=null"})
	require.NoError(t, err)

	assert.JSONEq(t, `{"workflows": {"short": null, "long": {"initial": "scan", "states": {"scan": {"type": "final"}}}}}`, string(fromFile))
	assert.JSONEq(t, `{"workflows": {"short": {"initial": "scan", "states": {"scan": {"type": "final"}}}, "long": null}}`, string(fromSet))
}

func TestASetInsideAWorkflowNeedsTheWorkflowWholeInTheSameValues(t *testing.T) {
	configDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), "models: [a]\n")

	doc, err := settings.Values(nil, nil, []string{"workflows.task.initial=plan"})
	require.NoError(t, err)
	_, err = settings.Load(configDir, repo, settings.Layer{Source: "run", Doc: doc})
	require.ErrorContains(t, err, "workflows.task.states: is required (from run)", "the layer gives the workflow whole")

	base := []byte(`{"workflows": {"task": {"initial": "design", "states": {"design": {"meta": {"by": "owner"}, "on": {"DONE": "plan"}}, "plan": {"type": "final"}}}}}`)
	doc, err = settings.Values(base, nil, []string{"workflows.task.states.design.meta.by=orchestrator"})
	require.NoError(t, err)
	assert.JSONEq(t, `{"workflows": {"task": {"initial": "design", "states": {"design": {"meta": {"by": "orchestrator"}, "on": {"DONE": "plan"}}, "plan": {"type": "final"}}}}}`, string(doc))
	s, err := settings.Load(configDir, repo, settings.Layer{Source: "run", Doc: doc})
	require.NoError(t, err)
	assert.Equal(t, "orchestrator", s.Workflows["task"].States["design"].Meta.By)
}

func TestALimitIsAWholeNumberOfRoundsFrom1To1000(t *testing.T) {
	workflow := func(max string) string {
		return `
workflows:
  task:
    initial: design
    states:
      design:
        meta: {roles: [architect]}
        on:
          DONE:
            - {target: design, guard: {type: limit, params: {max: ` + max + `}}}
            - done
      done: {type: final}
`
	}
	const at = "  workflows.task.states.design.on.DONE.0.guard.params.max: "
	load := map[string]func(t *testing.T, max string) (*settings.Settings, error){
		"lgtm.yaml": func(t *testing.T, max string) (*settings.Settings, error) {
			configDir, repo := dirs(t)
			write(t, filepath.Join(repo, settings.FileName), "models: [a]\n"+workflow(max))
			return settings.Load(configDir, repo)
		},
		"-f": func(t *testing.T, max string) (*settings.Settings, error) {
			configDir, repo := dirs(t)
			write(t, filepath.Join(repo, settings.FileName), "models: [a]\n")
			file := filepath.Join(t.TempDir(), "values.yaml")
			write(t, file, workflow(max))
			doc, err := settings.Values(nil, []string{file}, nil)
			require.NoError(t, err)
			return settings.Load(configDir, repo, settings.Layer{Source: "run", Doc: doc})
		},
		"--set": func(t *testing.T, max string) (*settings.Settings, error) {
			configDir, repo := dirs(t)
			write(t, filepath.Join(repo, settings.FileName), "models: [a]\n")
			doc, err := settings.Values(nil, nil, []string{"workflows.task={initial: design, states: {design: {meta: {roles: [architect]}, on: {DONE: [{target: design, guard: {type: limit, params: {max: " + max + "}}}, done]}}, done: {type: final}}}"})
			require.NoError(t, err)
			return settings.Load(configDir, repo, settings.Layer{Source: "run", Doc: doc})
		},
	}
	for name, load := range load {
		t.Run(name, func(t *testing.T) {
			s, err := load(t, "1000.0")
			require.NoError(t, err, "a whole number however it is written")
			assert.Equal(t, machine.Rounds(1000), s.Workflows["task"].States["design"].On["DONE"][0].Guard.Params.Max)

			_, err = load(t, "1.5")
			require.ErrorContains(t, err, at)

			_, err = load(t, "1001")
			require.ErrorContains(t, err, at+"must be at most 1000")
		})
	}
}

func TestAHarnessOnARoleWithModelsIsOneProblem(t *testing.T) {
	configDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), "models: [a]\nroles: {architect: {models: [b], harness: zzz}}\n")

	_, err := settings.Load(configDir, repo)

	require.Error(t, err)
	assert.Equal(t, 1, strings.Count(err.Error(), "\n  "), err.Error())
	assert.ErrorContains(t, err, "  roles.architect.harness: ")
}
