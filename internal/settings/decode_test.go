package settings_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/machine"
	"github.com/hakastein/lgtm/internal/settings"
)

const baseConfig = `
prices: prices.json
worktree: .wt/{id}
models: [m]
roles:
  worker: {file: worker.md}
  checker: {file: checker.md}
pipeline:
  initial: work
  states:
    work:
      meta: {roles: [worker]}
      on: {DONE: check}
    check:
      meta: {roles: [checker]}
      on:
        PASS: done
        FAIL:
          - {target: work, guard: {type: limit, params: {max: 2}}}
          - done
    done: {type: final}
`

func writeBase(t *testing.T) (configDir, repo string) {
	t.Helper()
	configDir, repo = dirs(t)
	write(t, filepath.Join(configDir, "lgtm", settings.FileName), baseConfig)
	return configDir, repo
}

func TestLoadRefusesStrictDecodingViolationsNamingLayerAndPath(t *testing.T) {
	for name, tc := range map[string]struct {
		doc      string
		exact    string
		contains []string
	}{
		"unknown nested key": {
			doc:   "roles:\n  worker: {modls: [m]}\n",
			exact: "roles.worker: has invalid keys: modls",
		},
		"wrong type": {
			doc:   "limits:\n  h1: {daily: \"high\"}\n",
			exact: "limits.h1.daily: expected type 'float64', got unconvertible type 'string'",
		},
		"key in another case": {
			doc:   "Models: [a]\n",
			exact: "has invalid keys: Models",
		},
		"null in top-level list": {
			doc:      "models: [a, null]\n",
			contains: []string{"\n  models: ", "null"},
		},
		"null in nested list": {
			doc:      "roles:\n  worker: {skills: [s, null]}\n",
			contains: []string{"\n  roles.worker.skills: ", "null"},
		},
		"hyphen key at top level": {
			doc:   "\"-\": x\n",
			exact: "has invalid keys: -",
		},
		"hyphen key in nested struct": {
			doc:   "roles:\n  worker: {\"-\": x}\n",
			exact: "roles.worker: has invalid keys: -",
		},
		"fractional float for integer": {
			doc: `
pipeline:
  initial: check
  states:
    check:
      meta: {roles: [checker]}
      on:
        FAIL:
          - {target: done, guard: {type: limit, params: {max: 3.5}}}
          - done
    done: {type: final}
`,
			exact: "pipeline.states.check.on.FAIL.0.guard.params.max: 3.5 is not a whole number",
		},
		"NaN float": {
			doc:      "limits:\n  h1: {daily: .nan}\n",
			contains: []string{"\n  limits.h1.daily: "},
		},
		"positive Inf float": {
			doc:      "limits:\n  h1: {daily: .inf}\n",
			contains: []string{"\n  limits.h1.daily: "},
		},
		"negative Inf float": {
			doc:      "limits:\n  h1: {daily: -.inf}\n",
			contains: []string{"\n  limits.h1.daily: "},
		},
		"NaN for integer": {
			doc: `
pipeline:
  initial: check
  states:
    check:
      meta: {roles: [checker]}
      on:
        FAIL:
          - {target: done, guard: {type: limit, params: {max: .nan}}}
          - done
    done: {type: final}
`,
			contains: []string{"\n  pipeline.states.check.on.FAIL.0.guard.params.max: "},
		},
		"Inf for integer": {
			doc: `
pipeline:
  initial: check
  states:
    check:
      meta: {roles: [checker]}
      on:
        FAIL:
          - {target: done, guard: {type: limit, params: {max: .inf}}}
          - done
    done: {type: final}
`,
			contains: []string{"\n  pipeline.states.check.on.FAIL.0.guard.params.max: "},
		},
		"whole number beyond the integer": {
			doc: `
pipeline:
  initial: check
  states:
    check:
      meta: {roles: [checker]}
      on:
        FAIL:
          - {target: done, guard: {type: limit, params: {max: 9223372036854775808}}}
          - done
    done: {type: final}
`,
			exact: "pipeline.states.check.on.FAIL.0.guard.params.max: 9223372036854775808 is out of range",
		},
		"whole float beyond the integer": {
			doc: `
pipeline:
  initial: check
  states:
    check:
      meta: {roles: [checker]}
      on:
        FAIL:
          - {target: done, guard: {type: limit, params: {max: 100000000000000000000}}}
          - done
    done: {type: final}
`,
			exact: "pipeline.states.check.on.FAIL.0.guard.params.max: 1e+20 is out of range",
		},
		"timestamp for a map": {
			doc:   "limits: 2026-01-01\n",
			exact: "limits: 2026-01-01T00:00:00Z is a timestamp; quote it for a string",
		},
		"timestamp for a struct": {
			doc:   "orchestrator: 2026-01-01\n",
			exact: "orchestrator: 2026-01-01T00:00:00Z is a timestamp; quote it for a string",
		},
		"timestamp for a string": {
			doc:   "prices: 2026-01-01\n",
			exact: "prices: 2026-01-01T00:00:00Z is a timestamp; quote it for a string",
		},
		"brackets inside a name": {
			doc:   "tools:\n  \"lint[go]\": {for: [all], check: x, bogus: 1}\n",
			exact: "tools.lint[go]: has invalid keys: bogus",
		},
	} {
		t.Run(name, func(t *testing.T) {
			configDir, repo := writeBase(t)
			repoFile := filepath.Join(repo, settings.FileName)
			write(t, repoFile, tc.doc)

			_, err := settings.Load(configDir, repo)

			require.Error(t, err)
			if tc.exact != "" {
				assert.EqualError(t, err, repoFile+":\n  "+tc.exact)
				return
			}
			assert.True(t, strings.HasPrefix(err.Error(), repoFile+":\n  "), "got %q", err.Error())
			for _, sub := range tc.contains {
				assert.Contains(t, err.Error(), sub)
			}
		})
	}
}

func TestLoadAcceptsWholeFloatForInteger(t *testing.T) {
	configDir, repo := writeBase(t)
	write(t, filepath.Join(repo, settings.FileName), `
pipeline:
  initial: work
  states:
    work:
      meta: {roles: [worker]}
      on: {DONE: check}
    check:
      meta: {roles: [checker]}
      on:
        PASS: done
        FAIL:
          - {target: work, guard: {type: limit, params: {max: 3.0}}}
          - done
    done: {type: final}
`)

	s, err := settings.Load(configDir, repo)

	require.NoError(t, err)
	assert.Equal(t, 3, s.Pipeline.Limit(machine.Edge{From: "check", Event: "FAIL", To: "work"}))
}

func TestLoadRefusesBrokenLowerLayerHiddenByHigherLayer(t *testing.T) {
	configDir, repo := writeBase(t)
	repoFile := filepath.Join(repo, settings.FileName)
	localFile := filepath.Join(repo, settings.LocalFileName)
	write(t, repoFile, "models: 5\n")
	write(t, localFile, "models: [a]\n")

	_, err := settings.Load(configDir, repo)

	require.Error(t, err)
	assert.Contains(t, err.Error(), repoFile+":\n  models: ")
	assert.NotContains(t, err.Error(), localFile)
}

func TestLoadGathersEveryProblemOfEveryLayerWithoutMerging(t *testing.T) {
	configDir, repo := writeBase(t)
	repoFile := filepath.Join(repo, settings.FileName)
	localFile := filepath.Join(repo, settings.LocalFileName)
	write(t, repoFile, `
roles:
  worker: {modls: [m]}
limits:
  h1: {daily: "high"}
pipeline:
  initial: work
  states:
    work:
      meta: {roles: [worker]}
      on: {DONE: check}
    check:
      meta: {roles: [checker]}
      on:
        PASS: done
        FAIL:
          - {target: work, guard: {type: limit, params: {max: 3.5}}}
          - done
    done: {type: final}
`)
	write(t, localFile, "extra: 1\n")

	_, err := settings.Load(configDir, repo, settings.Layer{
		Source: "run",
		Doc:    []byte("limits:\n  h1: {weekly: \"wide\"}\n"),
	})

	want := strings.Join([]string{
		repoFile + ":",
		"  limits.h1.daily: expected type 'float64', got unconvertible type 'string'",
		"  pipeline.states.check.on.FAIL.0.guard.params.max: 3.5 is not a whole number",
		"  roles.worker: has invalid keys: modls",
		localFile + ":",
		"  has invalid keys: extra",
		"run:",
		"  limits.h1.weekly: expected type 'float64', got unconvertible type 'string'",
	}, "\n")
	assert.EqualError(t, err, want)
}

func TestLoadStopsBeforeMergeAndValidationWhenALayerFailsDecode(t *testing.T) {
	configDir, repo := writeBase(t)
	write(t, filepath.Join(repo, settings.FileName), "prices: \"\"\n")
	localFile := filepath.Join(repo, settings.LocalFileName)
	write(t, localFile, "extra: 1\n")

	_, err := settings.Load(configDir, repo)

	assert.EqualError(t, err, localFile+":\n  has invalid keys: extra")
}

func TestLoadRemovesNulledMapAndPrunesSourcesEvenWhenLaterLayerSetsItAgain(t *testing.T) {
	t.Run("null removes map and prunes sources, then later layer restores it", func(t *testing.T) {
		configDir, repo := writeBase(t)
		write(t, filepath.Join(repo, settings.FileName), `
tools:
  lint: {for: [all], check: "true", purpose: "check"}
`)
		write(t, filepath.Join(repo, settings.LocalFileName), `
tools:
  lint: null
`)

		removed, err := settings.Load(configDir, repo)
		require.NoError(t, err)
		assert.NotContains(t, removed.Tools, "lint")
		assert.NotContains(t, removed.Sources, "tools.lint")
		assert.NotContains(t, removed.Sources, "tools.lint.check")
		assert.NotContains(t, removed.Sources, "tools.lint.for")
		assert.NotContains(t, removed.Sources, "tools.lint.purpose")

		restored, err := settings.Load(configDir, repo, settings.Layer{
			Source: "run",
			Doc:    []byte("tools:\n  lint: {check: \"echo ok\", for: [worker]}\n"),
		})
		require.NoError(t, err)
		assert.Equal(t, settings.Tool{Check: "echo ok", For: []string{"worker"}}, restored.Tools["lint"])
		assert.Equal(t, "run", restored.Sources["tools.lint.check"])
		assert.Equal(t, "run", restored.Sources["tools.lint.for"])
		assert.NotContains(t, restored.Sources, "tools.lint", "a parent nulled by an earlier layer is not listed")
		assert.NotContains(t, restored.Sources, "tools.lint.purpose", "a key removed by null stays absent")
	})

	t.Run("parent set to empty map is not listed once a later layer fills it", func(t *testing.T) {
		configDir, repo := writeBase(t)
		write(t, filepath.Join(repo, settings.LocalFileName), "tools:\n  empty: {}\n")

		s, err := settings.Load(configDir, repo, settings.Layer{
			Source: "run",
			Doc:    []byte("tools:\n  empty: {check: \"true\", for: [all]}\n"),
		})
		require.NoError(t, err)
		assert.Equal(t, "run", s.Sources["tools.empty.check"])
		assert.Equal(t, "run", s.Sources["tools.empty.for"])
		assert.NotContains(t, s.Sources, "tools.empty", "a parent set to {} by an earlier layer is not listed")
	})
}

func TestLoadPipelineReplacesEarlierLayerWhole(t *testing.T) {
	configDir, repo := writeBase(t)
	repoFile := filepath.Join(repo, settings.FileName)
	write(t, repoFile, `
pipeline:
  initial: ship
  states:
    ship:
      meta: {roles: [checker]}
      on: {DONE: shipped}
    shipped: {type: final}
`)

	s, err := settings.Load(configDir, repo)

	require.NoError(t, err)
	assert.Equal(t, []string{"ship", "shipped"}, s.Pipeline.Order())
	assert.NotContains(t, s.Roles, "worker")
	assert.Contains(t, s.Roles, "checker")
	assert.Equal(t, repoFile, s.Sources["pipeline.initial"])
	assert.NotContains(t, s.Sources, "pipeline.states.work.on.DONE")
}

func TestValuesGathersAllBadFilesAndPairsWithoutApplyingAny(t *testing.T) {
	dir := t.TempDir()
	bad1 := filepath.Join(dir, "bad1.yaml")
	bad2 := filepath.Join(dir, "bad2.yaml")
	write(t, bad1, "roles:\n  worker: {modls: [a]}\n")
	write(t, bad2, "limits:\n  h1: {daily: \"bad\"}\n")

	doc, err := settings.Values(
		[]byte(`{"models": ["keep"]}`),
		[]string{bad1, bad2},
		[]string{"limts.x=1", "models=[a, null]"},
	)

	assert.Nil(t, doc)
	require.Error(t, err)
	msg := err.Error()
	for _, want := range []string{
		bad1 + ":\n  roles.worker: has invalid keys: modls",
		bad2 + ":\n  limits.h1.daily: expected type 'float64', got unconvertible type 'string'",
		"limts.x=1:\n  has invalid keys: limts",
		"models=[a, null]:\n  models: an item of the list is null",
	} {
		assert.Contains(t, msg, want)
	}
	assert.Less(t, strings.Index(msg, bad1+":"), strings.Index(msg, bad2+":"))
	assert.Less(t, strings.Index(msg, bad2+":"), strings.Index(msg, "limts.x=1:"))
	assert.Less(t, strings.Index(msg, "limts.x=1:"), strings.Index(msg, "models=[a, null]:"))
}

func TestValuesGathersYAMLParseErrorAlongsideLaterBadPair(t *testing.T) {
	dir := t.TempDir()
	badSyntax := filepath.Join(dir, "broken.yaml")
	write(t, badSyntax, "models: [unclosed\n")

	doc, err := settings.Values(nil, []string{badSyntax}, []string{"limts.x=1"})

	assert.Nil(t, doc)
	require.Error(t, err)
	assert.Contains(t, err.Error(), badSyntax+":\n  ")
	assert.Contains(t, err.Error(), "limts.x=1:\n  has invalid keys: limts")
}

func TestValuesRefusesEarlierBadPairShadowedByLaterValidPair(t *testing.T) {
	doc, err := settings.Values(nil, nil, []string{"models=5", "models=[a]"})

	assert.Nil(t, doc)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "models=5:\n  models: ")
	assert.NotContains(t, err.Error(), "models=[a]")
}

func TestValuesRefusesPairUnderPipelineAndAcceptsWholeOrNull(t *testing.T) {
	stored := []byte(`{"pipeline": {"initial": "old", "states": {"old": {"meta": {"by": "owner"}, "on": {"DONE": "done"}}, "done": {"type": "final"}}}}`)

	for name, tc := range map[string]struct {
		base []byte
		pair string
	}{
		"initial over stored pipeline": {base: stored, pair: "pipeline.initial=check"},
		"initial with no base":         {base: nil, pair: "pipeline.initial=check"},
		"nested transition key":        {base: stored, pair: "pipeline.states.old.on.DONE=done"},
	} {
		t.Run(name, func(t *testing.T) {
			doc, err := settings.Values(tc.base, nil, []string{tc.pair})

			assert.Nil(t, doc)
			assert.EqualError(t, err, tc.pair+":\n  the pipeline is set whole: pipeline={…} or -f")
		})
	}

	whole, err := settings.Values(stored, nil, []string{
		"pipeline={initial: ship, states: {ship: {meta: {by: owner}, on: {DONE: done}}, done: {type: final}}}",
	})
	require.NoError(t, err)
	assert.JSONEq(t, `{"pipeline": {"initial": "ship", "states": {"ship": {"meta": {"by": "owner"}, "on": {"DONE": "done"}}, "done": {"type": "final"}}}}`, string(whole))

	cleared, err := settings.Values(stored, nil, []string{"pipeline=null"})
	require.NoError(t, err)
	assert.JSONEq(t, `{"pipeline": null}`, string(cleared))
}

func TestValuesPairReplacesItsKeyWholeWhileFileMergesAndReplacesPipelineWhole(t *testing.T) {
	t.Run("pair sets its key whole", func(t *testing.T) {
		base := []byte(`{"roles": {"checker": {"models": ["a"], "skills": ["s"]}, "worker": {"models": ["w"]}}}`)

		doc, err := settings.Values(base, nil, []string{"roles.checker={models: [b]}"})

		require.NoError(t, err)
		assert.JSONEq(t, `{"roles": {"checker": {"models": ["b"]}, "worker": {"models": ["w"]}}}`, string(doc))
	})

	t.Run("file merges maps and replaces pipeline whole", func(t *testing.T) {
		dir := t.TempDir()
		fileA := filepath.Join(dir, "a.yaml")
		fileB := filepath.Join(dir, "b.yaml")
		write(t, fileA, `
roles:
  checker: {models: [a], skills: [s]}
pipeline:
  initial: alpha
  states:
    alpha: {meta: {roles: [checker]}, on: {DONE: done}}
    done: {type: final}
`)
		write(t, fileB, `
roles:
  checker: {models: [b]}
pipeline:
  initial: beta
  states:
    beta: {meta: {roles: [checker]}, on: {DONE: finished}}
    finished: {type: final}
`)

		afterA, err := settings.Values(nil, []string{fileA}, nil)
		require.NoError(t, err)
		afterB, err := settings.Values(afterA, []string{fileB}, nil)
		require.NoError(t, err)

		assert.JSONEq(t, `{
			"roles": {"checker": {"models": ["b"], "skills": ["s"]}},
			"pipeline": {
				"initial": "beta",
				"states": {
					"beta": {"meta": {"roles": ["checker"]}, "on": {"DONE": "finished"}},
					"finished": {"type": "final"}
				}
			}
		}`, string(afterB))
	})
}

func TestValuesLeavesBrokenBaseAloneForRepairByValuesAndUnset(t *testing.T) {
	broken := []byte(`{"bogus": 1, "models": 5}`)

	_, err := settings.Values(broken, nil, []string{"limts.x=1"})
	assert.EqualError(t, err, "limts.x=1:\n  has invalid keys: limts")

	step1, err := settings.Values(broken, nil, []string{"models=[m]"})
	require.NoError(t, err)
	assert.JSONEq(t, `{"bogus": 1, "models": ["m"]}`, string(step1))

	step2, err := settings.Unset(step1, []string{"bogus"})
	require.NoError(t, err)
	assert.JSONEq(t, `{"models": ["m"]}`, string(step2))

	configDir, repo := writeBase(t)
	s, err := settings.Load(configDir, repo, settings.Layer{Source: "run", Doc: step2})
	require.NoError(t, err)
	assert.Equal(t, []string{"m"}, s.Models)

	empty, err := settings.Unset([]byte(`{"bogus": 1}`), []string{"bogus"})
	require.NoError(t, err)
	assert.Nil(t, empty)
}

func TestValidateRequiresPrices(t *testing.T) {
	for name, doc := range map[string]string{
		"empty string": "prices: \"\"\n",
		"null":         "prices: null\n",
	} {
		t.Run(name, func(t *testing.T) {
			configDir, repo := writeBase(t)
			write(t, filepath.Join(repo, settings.FileName), doc)

			_, err := settings.Load(configDir, repo)

			assert.EqualError(t, err, "settings:\n  prices: is required")
		})
	}
}

func TestValidateRequiresWorktree(t *testing.T) {
	for name, doc := range map[string]string{
		"empty string": "worktree: \"\"\n",
		"null":         "worktree: null\n",
	} {
		t.Run(name, func(t *testing.T) {
			configDir, repo := writeBase(t)
			write(t, filepath.Join(repo, settings.FileName), doc)

			_, err := settings.Load(configDir, repo)

			assert.EqualError(t, err, "settings:\n  worktree: is required")
		})
	}
}

func TestValidateLimitsRange(t *testing.T) {
	for name, tc := range map[string]struct {
		value string
		want  string
	}{
		"zero":      {value: "0", want: "settings:\n  limits.h1.daily: must be above 0"},
		"negative":  {value: "-5", want: "settings:\n  limits.h1.daily: must be above 0"},
		"above 100": {value: "120", want: "settings:\n  limits.h1.daily: must be at most 100"},
		"fraction":  {value: "0.5"},
		"at 100":    {value: "100"},
	} {
		t.Run(name, func(t *testing.T) {
			configDir, repo := writeBase(t)
			write(t, filepath.Join(repo, settings.FileName), "limits:\n  h1: {daily: "+tc.value+"}\n")

			_, err := settings.Load(configDir, repo)

			if tc.want == "" {
				assert.NoError(t, err)
			} else {
				assert.EqualError(t, err, tc.want)
			}
		})
	}
}

func TestValidateRoleModelsExcludedWithCommandGivesOneProblem(t *testing.T) {
	configDir, repo := writeBase(t)
	write(t, filepath.Join(repo, settings.FileName), `
roles:
  worker: {models: [m], command: "run {brief}"}
`)

	_, err := settings.Load(configDir, repo)

	assert.EqualError(t, err, "settings:\n  roles.worker.models: cannot be set together with command")
}

func TestValidateRoleModelsExcludedWithCommandForBracketedRoleName(t *testing.T) {
	configDir, repo := writeBase(t)
	write(t, filepath.Join(repo, settings.FileName), `
roles:
  "w[1]": {models: [m], command: "run {brief}"}
pipeline:
  initial: work
  states:
    work:
      meta: {roles: ["w[1]"]}
      on: {DONE: done}
    done: {type: final}
`)

	_, err := settings.Load(configDir, repo)

	assert.EqualError(t, err, "settings:\n  roles.w[1].models: cannot be set together with command")
}

func TestValidateRoleHarnessExcludedWithoutCommand(t *testing.T) {
	t.Run("without command", func(t *testing.T) {
		configDir, repo := writeBase(t)
		write(t, filepath.Join(repo, settings.FileName), `
roles:
  worker: {models: [m], harness: h1}
`)

		_, err := settings.Load(configDir, repo)

		assert.EqualError(t, err, "settings:\n  roles.worker.harness: can be set only together with command")
	})

	t.Run("with command", func(t *testing.T) {
		configDir, repo := writeBase(t)
		write(t, filepath.Join(repo, settings.FileName), `
roles:
  worker: {command: "run {brief}", harness: h1}
`)

		s, err := settings.Load(configDir, repo)

		require.NoError(t, err)
		assert.Equal(t, "h1", s.Roles["worker"].Harness)
	})
}

func TestValidateToolCheckRequired(t *testing.T) {
	for name, tc := range map[string]struct {
		doc  string
		want string
	}{
		"omitted": {
			doc:  "tools:\n  lint: {for: [all]}\n",
			want: "settings:\n  tools.lint.check: is required",
		},
		"empty": {
			doc:  "tools:\n  lint: {for: [all], check: \"\"}\n",
			want: "settings:\n  tools.lint.check: is required",
		},
		"brackets inside a name": {
			doc:  "tools:\n  \"lint[go]\": {for: [all]}\n",
			want: "settings:\n  tools.lint[go].check: is required",
		},
	} {
		t.Run(name, func(t *testing.T) {
			configDir, repo := writeBase(t)
			write(t, filepath.Join(repo, settings.FileName), tc.doc)

			_, err := settings.Load(configDir, repo)

			assert.EqualError(t, err, tc.want)
		})
	}
}

func TestValidateToolForRequired(t *testing.T) {
	for name, doc := range map[string]string{
		"omitted": "tools:\n  lint: {check: \"true\"}\n",
		"empty":   "tools:\n  lint: {check: \"true\", for: []}\n",
	} {
		t.Run(name, func(t *testing.T) {
			configDir, repo := writeBase(t)
			write(t, filepath.Join(repo, settings.FileName), doc)

			_, err := settings.Load(configDir, repo)

			assert.EqualError(t, err, "settings:\n  tools.lint.for: is required")
		})
	}
}

func TestValidateRoleTagRulesJudgeOnlySeatedRoles(t *testing.T) {
	t.Run("unseated roles are ignored", func(t *testing.T) {
		configDir, repo := writeBase(t)
		write(t, filepath.Join(repo, settings.FileName), `
roles:
  unused-both: {models: [m], command: "run {brief}"}
  unused-harness: {models: [m], harness: h1}
`)

		s, err := settings.Load(configDir, repo)

		require.NoError(t, err)
		assert.NotContains(t, s.Roles, "unused-both")
		assert.NotContains(t, s.Roles, "unused-harness")
	})

	t.Run("helper of a seated role is judged", func(t *testing.T) {
		configDir, repo := writeBase(t)
		write(t, filepath.Join(repo, settings.FileName), `
roles:
  worker: {helpers: [helper-both, helper-harness]}
  helper-both: {models: [m], command: "run {brief}"}
  helper-harness: {models: [m], harness: h1}
`)

		_, err := settings.Load(configDir, repo)

		assert.EqualError(t, err, strings.Join([]string{
			"settings:",
			"  roles.helper-both.models: cannot be set together with command",
			"  roles.helper-harness.harness: can be set only together with command",
		}, "\n"))
	})
}
