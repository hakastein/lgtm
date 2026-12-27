package settings_test

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	"github.com/hakastein/lgtm/internal/settings"
)

const minimalSettings = "prices: prices.json\nmodels:\n  default: [m]\n"

func write(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
}

func dirs(t *testing.T) (personalDir, repo string) {
	t.Helper()
	return t.TempDir(), t.TempDir()
}

func TestLoadMergesPersonalRepoLocalRunAndTaskLayersAndRecordsLayersInOrder(t *testing.T) {
	personalDir, repo := dirs(t)
	personalFile := filepath.Join(personalDir, settings.FileName)
	repoFile := filepath.Join(repo, settings.FileName)
	localFile := filepath.Join(repo, settings.LocalFileName)

	write(t, personalFile, `
prices: prices.json
models:
  default: [sonnet high]
  architect: [opus high]
limits:
  claude: {seven_day: 95}
allowed-programs: [git]
`)
	write(t, repoFile, `
soul: SOUL.md
models:
  reviewer: [neon high]
`)
	write(t, localFile, `
models:
  reviewer: [opus high, neon high]
harnesses:
  qa: codex
allowed-programs: [git, go]
`)

	s, err := settings.Load(personalDir, repo,
		settings.Layer{Source: "run", Doc: []byte(`{"limits": {"claude": {"five_hour": 90}}}`)},
		settings.Layer{Source: "task T-1", Doc: []byte("models:\n  architect: [neon high]\nlimits:\n  claude: {seven_day: 80}\n")},
	)

	require.NoError(t, err)
	assert.Equal(t, "SOUL.md", s.Soul)
	assert.Equal(t, []settings.Model{{Name: "sonnet high"}}, s.Models["default"])
	assert.Equal(t, []settings.Model{{Name: "neon high"}}, s.Models["architect"])
	assert.Equal(t, []settings.Model{{Name: "opus high"}, {Name: "neon high"}}, s.Models["reviewer"])
	assert.Equal(t, "codex", s.Harnesses["qa"])
	assert.Equal(t, []string{"git", "go"}, s.AllowedPrograms)
	assert.Equal(t, map[string]float64{"five_hour": 90, "seven_day": 80}, s.Limits["claude"])
	assert.Equal(t, []string{personalFile, repoFile, localFile, "run", "task T-1"}, s.LayerSources)
}

func TestTheLocalFileRemovesRepositoryEntriesWithNull(t *testing.T) {
	personalDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), "prices: prices.json\nsoul: SOUL.md\nmodels:\n  default: [m]\n  reviewer: [a]\n")
	write(t, filepath.Join(repo, settings.LocalFileName), "soul: null\nmodels:\n  reviewer: null\n")

	s, err := settings.Load(personalDir, repo)

	require.NoError(t, err)
	assert.Empty(t, s.Soul)
	assert.NotContains(t, s.Models, "reviewer")
}

func TestLoadWithoutFilesNamesThePaths(t *testing.T) {
	personalDir, repo := dirs(t)

	_, err := settings.Load(personalDir, repo)

	for _, path := range settings.Paths(personalDir, repo) {
		assert.ErrorContains(t, err, path)
	}
}

func TestLoadRefusesRemovedOldKeysAsUnknownWithNoMigrationHint(t *testing.T) {
	for _, tc := range []struct {
		key string
		doc string
	}{
		{"pipeline", "pipeline:\n  initial: work\n  states:\n    work: {on: {DONE: done}}\n    done: {type: final}\n"},
		{"roles", "roles:\n  worker: {file: worker.md}\n"},
		{"tools", "tools:\n  lint: {for: [all], check: \"true\"}\n"},
		{"worktree", "worktree: .wt/{id}\n"},
		{"branch", "branch: feat\n"},
		{"orchestrator", "orchestrator:\n  soul: SOUL.md\n"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			personalDir, repo := dirs(t)
			write(t, filepath.Join(personalDir, settings.FileName), minimalSettings)
			repoFile := filepath.Join(repo, settings.FileName)
			write(t, repoFile, tc.doc)

			_, err := settings.Load(personalDir, repo)

			assert.EqualError(t, err, repoFile+":\n  has invalid keys: "+tc.key)
		})
	}
}

func TestLoadRefusesDerivedLayerSourcesKeyAsUnknown(t *testing.T) {
	personalDir, repo := dirs(t)
	write(t, filepath.Join(personalDir, settings.FileName), minimalSettings)
	repoFile := filepath.Join(repo, settings.FileName)
	write(t, repoFile, "LayerSources: [elsewhere]\n")

	_, err := settings.Load(personalDir, repo)

	require.EqualError(t, err, repoFile+":\n  has invalid keys: LayerSources")
}

func TestAllowedProgramsIsAcceptedOnlyInPersonalAndLocalLayers(t *testing.T) {
	t.Run("personal and local layers accepted", func(t *testing.T) {
		personalDir, repo := dirs(t)
		write(t, filepath.Join(personalDir, settings.FileName), minimalSettings+"allowed-programs: [git]\n")
		write(t, filepath.Join(repo, settings.LocalFileName), "allowed-programs: [git, go]\n")

		s, err := settings.Load(personalDir, repo)

		require.NoError(t, err)
		assert.Equal(t, []string{"git", "go"}, s.AllowedPrograms)
	})

	for name, doc := range map[string]string{
		"list":  "allowed-programs: [git]\n",
		"empty": "allowed-programs: []\n",
		"null":  "allowed-programs: null\n",
	} {
		t.Run("repo layer refused with "+name, func(t *testing.T) {
			personalDir, repo := dirs(t)
			write(t, filepath.Join(personalDir, settings.FileName), minimalSettings)
			repoFile := filepath.Join(repo, settings.FileName)
			write(t, repoFile, doc)

			_, err := settings.Load(personalDir, repo)

			require.Error(t, err)
			assert.Contains(t, err.Error(), repoFile)
			assert.Contains(t, err.Error(), "allowed-programs")
			assert.Contains(t, err.Error(), "personal")
			assert.Contains(t, err.Error(), "local")
		})

		t.Run("run layer refused with "+name, func(t *testing.T) {
			personalDir, repo := dirs(t)
			write(t, filepath.Join(personalDir, settings.FileName), minimalSettings)

			_, err := settings.Load(personalDir, repo, settings.Layer{Source: "run", Doc: []byte(doc)})

			require.Error(t, err)
			assert.Contains(t, err.Error(), "run")
			assert.Contains(t, err.Error(), "allowed-programs")
			assert.Contains(t, err.Error(), "personal")
			assert.Contains(t, err.Error(), "local")
		})

		t.Run("task layer refused with "+name, func(t *testing.T) {
			personalDir, repo := dirs(t)
			write(t, filepath.Join(personalDir, settings.FileName), minimalSettings)

			_, err := settings.Load(personalDir, repo, settings.Layer{Source: "task T-1", Doc: []byte(doc)})

			require.Error(t, err)
			assert.Contains(t, err.Error(), "task T-1")
			assert.Contains(t, err.Error(), "allowed-programs")
			assert.Contains(t, err.Error(), "personal")
			assert.Contains(t, err.Error(), "local")
		})
	}

	t.Run("empty program name refused even in local layer", func(t *testing.T) {
		personalDir, repo := dirs(t)
		write(t, filepath.Join(personalDir, settings.FileName), minimalSettings)
		write(t, filepath.Join(repo, settings.LocalFileName), "allowed-programs: [git, \"\"]\n")

		_, err := settings.Load(personalDir, repo)

		assert.Error(t, err)
	})
}

func TestValuesRefusesAllowedProgramsUnconditionally(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "allow.yaml")
	write(t, file, "allowed-programs: [git]\n")

	_, err := settings.Values(nil, []string{file}, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "allowed-programs")

	_, err = settings.Values(nil, nil, []string{"allowed-programs=[git]"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "allowed-programs")

	_, err = settings.Values(nil, nil, []string{"allowed-programs=null"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "allowed-programs")
}

func TestResolveModelsAndResolveHarnessFollowSpecificityPrecedence(t *testing.T) {
	personalDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), `
prices: prices.json
models:
  default: [m-default]
  reviewer: [m-role]
  review/reviewer: [m-step-role]
  review/task-check: [m-step-slot]
  feature/review/reviewer: [m-wf-step-role]
  feature/review/task-check: [m-wf-step-slot]
harnesses:
  qa: claude
  verify/qa: codex
  verify/qa-smoke: antigravity
  feature/verify/qa: claude
  feature/verify/qa-smoke: codex
`)

	s, err := settings.Load(personalDir, repo)
	require.NoError(t, err)

	assert.Equal(t, []settings.Model{{Name: "m-wf-step-slot"}}, s.ResolveModels("feature", "review", "task-check", "reviewer"))
	assert.Equal(t, []settings.Model{{Name: "m-wf-step-role"}}, s.ResolveModels("feature", "review", "other-slot", "reviewer"))
	assert.Equal(t, []settings.Model{{Name: "m-step-slot"}}, s.ResolveModels("bugfix", "review", "task-check", "reviewer"))
	assert.Equal(t, []settings.Model{{Name: "m-step-role"}}, s.ResolveModels("bugfix", "review", "other-slot", "reviewer"))
	assert.Equal(t, []settings.Model{{Name: "m-role"}}, s.ResolveModels("bugfix", "audit", "other-slot", "reviewer"))
	assert.Equal(t, []settings.Model{{Name: "m-default"}}, s.ResolveModels("bugfix", "audit", "other-slot", "developer"))

	assert.Equal(t, "codex", s.ResolveHarness("feature", "verify", "qa-smoke", "qa"))
	assert.Equal(t, "claude", s.ResolveHarness("feature", "verify", "other", "qa"))
	assert.Equal(t, "antigravity", s.ResolveHarness("bugfix", "verify", "qa-smoke", "qa"))
	assert.Equal(t, "codex", s.ResolveHarness("bugfix", "verify", "other", "qa"))
	assert.Equal(t, "claude", s.ResolveHarness("bugfix", "smoke", "other", "qa"))
	assert.Empty(t, s.ResolveHarness("bugfix", "smoke", "other", "developer"), "no entry and no default: the caller falls back to the orchestrator's harness")
}

func TestLoadValidatesModelsAndHarnessesSelectorsAndEntries(t *testing.T) {
	t.Run("accepts single model with slash because it is not in file names", func(t *testing.T) {
		personalDir, repo := dirs(t)
		write(t, filepath.Join(repo, settings.FileName), "prices: prices.json\nmodels:\n  default: [provider/model]\n")

		s, err := settings.Load(personalDir, repo)

		require.NoError(t, err)
		assert.Equal(t, []settings.Model{{Name: "provider/model"}}, s.Models["default"])
	})

	t.Run("accepts one model at two efforts, also beside a bare name", func(t *testing.T) {
		personalDir, repo := dirs(t)
		write(t, filepath.Join(repo, settings.FileName),
			"prices: prices.json\nmodels:\n  default: [{model: opus, effort: high}, {model: opus, effort: low}, {model: opus}, neon]\n")

		s, err := settings.Load(personalDir, repo)

		require.NoError(t, err)
		assert.Equal(t, []settings.Model{{Name: "opus", Effort: "high"}, {Name: "opus", Effort: "low"}, {Name: "opus"}, {Name: "neon"}},
			s.ResolveModels("task", "review", "reviewer", "reviewer"))
	})

	for name, doc := range map[string]string{
		"effort without a model":        "models:\n  default: [{effort: high}]\n",
		"blank effort":                  "models:\n  default: [{model: opus, effort: \" \"}]\n",
		"duplicate model and effort":    "models:\n  default: [{model: opus, effort: high}, {model: opus, effort: high}]\n",
		"multi-model effort with slash": "models:\n  default: [opus, {model: opus, effort: a/b}]\n",
		"empty model list":              "models:\n  default: []\n",
		"empty single model":            "models:\n  default: [\"\"]\n",
		"whitespace single model":       "models:\n  default: [\"   \"]\n",
		"duplicate models in list":      "models:\n  reviewer: [opus, opus]\n",
		"multi-model with slash":        "models:\n  reviewer: [opus, a/b]\n",
		"multi-model ending in .md":     "models:\n  reviewer: [opus, opus.md]\n",
		"multi-model leading dash":      "models:\n  reviewer: [opus, -h]\n",
		"selector too many segments":    "models:\n  a/b/c/d: [m]\n",
		"selector empty segment":        "models:\n  review/: [m]\n",
		"selector invalid segment":      "models:\n  ../x: [m]\n",
		"selector ending in .md":        "models:\n  notes.md: [m]\n",
		"selector segment ending in md": "models:\n  review/notes.md: [m]\n",
		"harnesses bad selector":        "harnesses:\n  a/b/c/d: claude\n",
		"harnesses segment ending md":   "harnesses:\n  notes.md: claude\n",
		"harnesses empty value":         "harnesses:\n  qa: \"\"\n",
	} {
		t.Run(name, func(t *testing.T) {
			personalDir, repo := dirs(t)
			write(t, filepath.Join(repo, settings.FileName), "prices: prices.json\n"+doc)

			_, err := settings.Load(personalDir, repo)

			assert.Error(t, err)
		})
	}
}

func TestTheRepositorySettingsFileLoadsWithItsSoul(t *testing.T) {
	reference, err := os.ReadFile(filepath.Join("..", "..", settings.FileName))
	require.NoError(t, err)
	skills, err := filepath.Abs(filepath.Join("..", "..", "skills"))
	require.NoError(t, err)

	personalDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), string(reference))
	write(t, filepath.Join(personalDir, settings.FileName),
		"models:\n  default: [m]\nskill-dirs: ["+strconv.Quote(skills)+"]\n")

	s, err := settings.Load(personalDir, repo)
	require.NoError(t, err)
	if s.Soul != "" {
		_, ok := s.File(repo, s.Soul)
		assert.True(t, ok, "soul %s", s.Soul)
	}
}

func TestValuesMergeFilesAndPairsOverTheValuesBefore(t *testing.T) {
	dir := t.TempDir()
	extra := filepath.Join(dir, "fast.yaml")
	write(t, extra, "models:\n  lead: [opus high]\nlimits:\n  codex: {seven_day: 90}\n")

	doc, err := settings.Values([]byte(`{"limits": {"claude": {"seven_day": 95}}, "models": {"default": ["opus high"]}}`),
		[]string{extra}, []string{"limits.claude.seven_day=80", "harnesses.qa=codex"})

	require.NoError(t, err)
	assert.JSONEq(t, `{
		"models": {"default": ["opus high"], "lead": ["opus high"]},
		"limits": {"claude": {"seven_day": 80}, "codex": {"seven_day": 90}},
		"harnesses": {"qa": "codex"}
	}`, string(doc))
}

func TestValuesApplyThePairsInTheOrderGiven(t *testing.T) {
	whole := `limits.claude={five_hour: 90, seven_day: 95}`
	narrow := `limits.claude.seven_day=80`

	for range 40 {
		later, err := settings.Values(nil, nil, []string{whole, narrow})
		require.NoError(t, err)
		assert.JSONEq(t, `{"limits": {"claude": {"five_hour": 90, "seven_day": 80}}}`, string(later))

		earlier, err := settings.Values(nil, nil, []string{narrow, whole})
		require.NoError(t, err)
		assert.JSONEq(t, `{"limits": {"claude": {"five_hour": 90, "seven_day": 95}}}`, string(earlier))
	}
}

func TestValuesRefuseAPairWithoutAValueNamingThePairAlone(t *testing.T) {
	_, err := settings.Values(nil, nil, []string{"limits.claude.seven_day"})

	require.Error(t, err)
	assert.EqualError(t, err, "limits.claude.seven_day:\n  want key=value")
	assert.NotContains(t, err.Error(), "--set")
}

func TestValuesRefuseAPairWhoseValueIsNotYAMLNamingThePairAlone(t *testing.T) {
	_, err := settings.Values(nil, nil, []string{"models.default=[a"})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "models.default=[a:\n  ")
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
	base := []byte(`{"limits": {"claude": {"seven_day": 80, "five_hour": 90}}, "models": {"default": ["m"], "lead": ["a"]}}`)

	doc, err := settings.Unset(base, []string{"limits.claude.seven_day", "models.lead"})

	require.NoError(t, err)
	assert.JSONEq(t, `{"limits": {"claude": {"five_hour": 90}}, "models": {"default": ["m"]}}`, string(doc))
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
	base := []byte(`{"soul": null, "limits": {"claude": {"seven_day": 80}}}`)

	doc, err := settings.Unset(base, []string{"limits.claude.seven_day"})

	require.NoError(t, err)
	assert.JSONEq(t, `{"soul": null}`, string(doc))
}

func loadWith(t *testing.T, files string) func(...settings.Layer) error {
	t.Helper()
	personalDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), files)
	return func(layers ...settings.Layer) error {
		_, err := settings.Load(personalDir, repo, layers...)
		return err
	}
}

func TestLayersGiveTheRunsDocumentBeforeTheTasksAndLeaveOutAMissingOne(t *testing.T) {
	v := settings.StoredValues{
		Run:   []byte(`{"models": {"default": ["run"]}}`),
		Tasks: map[string][]byte{"T-1": []byte(`{"models": {"default": ["task"]}}`)},
	}

	assert.Equal(t, []settings.Layer{{Source: "run", Doc: v.Run}}, v.Layers(""))
	assert.Equal(t, []settings.Layer{{Source: "run", Doc: v.Run}, {Source: "task T-1", Doc: v.Tasks["T-1"]}}, v.Layers("T-1"))
	assert.Equal(t, []settings.Layer{{Source: "run", Doc: v.Run}}, v.Layers("T-2"))
	assert.Equal(t, []settings.Layer{{Source: "task T-1", Doc: v.Tasks["T-1"]}}, settings.StoredValues{Tasks: v.Tasks}.Layers("T-1"))
	assert.Empty(t, settings.StoredValues{}.Layers(""))
	assert.Empty(t, settings.StoredValues{}.Layers("T-1"))
}

func TestCheckChangeProtectsScopesThatLoadedAndAllowsRepairingBrokenOnes(t *testing.T) {
	t.Run("removing run values refused when files alone lack prices", func(t *testing.T) {
		load := loadWith(t, "prices: \"\"\nmodels:\n  default: [m]\n")
		v := settings.StoredValues{Run: []byte(`{"prices": "p.json"}`)}

		err := v.CheckChange("", nil, load)

		require.Error(t, err)
		assert.Contains(t, err.Error(), "the run would no longer load")
		assert.Contains(t, err.Error(), "prices")
	})

	t.Run("run change refused when it breaks a task with values", func(t *testing.T) {
		personalDir, repo := dirs(t)
		write(t, filepath.Join(repo, settings.FileName), minimalSettings)
		load := func(layers ...settings.Layer) error {
			s, err := settings.Load(personalDir, repo, layers...)
			if err != nil {
				return err
			}
			if len(s.ResolveModels("task", "review", "rev", "reviewer")) == 0 {
				return errors.New("reviewer has no model")
			}
			return nil
		}
		v := settings.StoredValues{
			Run:   []byte(`{"models": {"reviewer": ["opus"]}}`),
			Tasks: map[string][]byte{"T-5": []byte(`{"models": {"default": null}}`)},
		}

		// Removing run values keeps the run valid via models.default, but breaks T-5 which nulled default.
		err := v.CheckChange("", nil, load)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "T-5")
		assert.Contains(t, err.Error(), "reviewer has no model")

		v2 := settings.StoredValues{
			Run:   []byte(`{"models": {"default": ["ok"]}}`),
			Tasks: map[string][]byte{"T-5": []byte(`{"models": {"default": ["t5"]}}`), "T-2": []byte(`{"models": {"default": ["t2"]}}`)},
		}
		err = v2.CheckChange("T-2", []byte(`{"limits": {"claude": {"five_hour": 120}}}`), load)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "T-2")
		assert.NoError(t, v2.CheckChange("T-2", nil, load))
	})

	t.Run("broken run or task blocks nothing and can be repaired", func(t *testing.T) {
		load := loadWith(t, minimalSettings)
		brokenRun := settings.StoredValues{Run: []byte(`{"limits": {"claude": {"five_hour": 150}}}`)}

		assert.NoError(t, brokenRun.CheckChange("", []byte(`{"limits": {"claude": {"five_hour": 90}}}`), load))
		assert.NoError(t, brokenRun.CheckChange("", nil, load))

		brokenTask := settings.StoredValues{
			Run:   []byte(`{"models": {"default": ["a"]}}`),
			Tasks: map[string][]byte{"T-1": []byte(`{"limits": {"claude": {"five_hour": 150}}}`)},
		}
		assert.NoError(t, brokenTask.CheckChange("", []byte(`{"models": {"default": ["b"]}}`), load))
		assert.NoError(t, brokenTask.CheckChange("T-1", nil, load))
	})

	t.Run("custom caller check enforced through load callback", func(t *testing.T) {
		personalDir, repo := dirs(t)
		write(t, filepath.Join(repo, settings.FileName), minimalSettings)
		known := map[string]bool{"claude": true}
		load := func(layers ...settings.Layer) error {
			s, err := settings.Load(personalDir, repo, layers...)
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
	})
}

func TestHarnessesAcceptsDefaultAsTheLeastSpecificSelectorLikeModels(t *testing.T) {
	personalDir, repo := dirs(t)
	write(t, filepath.Join(repo, settings.FileName), `
prices: prices.json
models:
  default: [m]
harnesses:
  default: codex
  qa: claude
`)

	s, err := settings.Load(personalDir, repo)

	require.NoError(t, err)
	assert.Equal(t, "claude", s.ResolveHarness("feature", "verify", "qa", "qa"), "a role entry wins over default")
	assert.Equal(t, "codex", s.ResolveHarness("feature", "build", "developer", "developer"), "default answers for every other role")
}

func TestPersonalDirIsTheLgtmFolderInTheHomeDirectory(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	dir, err := settings.PersonalDir()

	require.NoError(t, err)
	assert.Equal(t, filepath.Join(home, ".lgtm"), dir)
}

func TestPathsPutThePersonalFileDirectlyInThePersonalDirectory(t *testing.T) {
	personalDir, repo := dirs(t)

	assert.Equal(t, []string{
		filepath.Join(personalDir, settings.FileName),
		filepath.Join(repo, settings.FileName),
		filepath.Join(repo, settings.LocalFileName),
	}, settings.Paths(personalDir, repo))
}

func TestLoadReadsThePersonalSettingsFromTheLgtmFolderOfTheHome(t *testing.T) {
	home, repo := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	personalDir, err := settings.PersonalDir()
	require.NoError(t, err)
	personalFile := filepath.Join(home, ".lgtm", settings.FileName)
	write(t, personalFile, "prices: prices.json\nmodels:\n  default: [from-home]\n")

	s, err := settings.Load(personalDir, repo)

	require.NoError(t, err)
	assert.Equal(t, []settings.Model{{Name: "from-home"}}, s.Models["default"])
	assert.Equal(t, []string{personalFile}, s.LayerSources)
}

func TestAModelIsPrintedTheWayASettingsFileWritesIt(t *testing.T) {
	out, err := yaml.Marshal([]settings.Model{{Name: "opus", Effort: "high"}, {Name: "neon"}})
	require.NoError(t, err)

	var printed []any
	require.NoError(t, yaml.Unmarshal(out, &printed))
	assert.Equal(t, []any{map[string]any{"model": "opus", "effort": "high"}, "neon"}, printed)
}

func TestAHarnessHasTheModelsOfTheSelectorsPutOnIt(t *testing.T) {
	model := func(name string) []settings.Model { return []settings.Model{{Name: name}} }
	s := &settings.Settings{
		Models:    map[string][]settings.Model{"default": model("base"), "qa": model("qa-model"), "review/qa": model("review-model")},
		Harnesses: map[string]string{"qa": "codex", "task/build/writer": "antigravity"},
	}

	assert.ElementsMatch(t, []string{"base", "base"}, names(s.ModelsOn("antigravity")), "its own selector and the default, which runs in any harness")
	assert.Subset(t, names(s.ModelsOn("codex")), []string{"qa-model", "review-model"}, "a step selector falls back to the harness of its role")

	s.Harnesses["default"] = "claude"
	assert.Equal(t, []string{"base"}, names(s.ModelsOn("claude")))
	assert.Equal(t, []string{"base"}, names(s.ModelsOn("antigravity")), "the writer runs the default model")
}

func names(models []settings.Model) []string {
	var out []string
	for _, m := range models {
		out = append(out, m.Name)
	}
	return out
}
