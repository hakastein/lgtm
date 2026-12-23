package settings_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/settings"
)

const baseConfig = `
prices: prices.json
models:
  default: [m]
`

func writeBase(t *testing.T) (personalDir, repo string) {
	t.Helper()
	personalDir, repo = dirs(t)
	write(t, filepath.Join(personalDir, settings.FileName), baseConfig)
	return personalDir, repo
}

func TestLoadRefusesStrictDecodingViolationsNamingLayerAndPath(t *testing.T) {
	for name, tc := range map[string]struct {
		doc      string
		exact    string
		contains []string
	}{
		"unknown top-level key": {
			doc:   "trackr: {}\n",
			exact: "has invalid keys: trackr",
		},
		"wrong type": {
			doc:   "limits:\n  h1: {daily: \"high\"}\n",
			exact: "limits.h1.daily: expected type 'float64', got unconvertible type 'string'",
		},
		"key in another case": {
			doc:   "Models:\n  default: [a]\n",
			exact: "has invalid keys: Models",
		},
		"null in list": {
			doc:      "hooks: [claude, null]\n",
			contains: []string{"\n  hooks: ", "null"},
		},
		"null in models list": {
			doc:      "models:\n  default: [a, null]\n",
			contains: []string{"\n  models.default: ", "null"},
		},
		"unknown key of a model": {
			doc:   "models:\n  default: [{model: a, efort: high}]\n",
			exact: "models.default.0: has invalid keys: efort",
		},
		"number for a model": {
			doc:   "models:\n  default: [5]\n",
			exact: "models.default.0: want a model name or {model, effort}, got 5",
		},
		"hyphen key at top level": {
			doc:   "\"-\": x\n",
			exact: "has invalid keys: -",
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
		"timestamp for a map": {
			doc:   "limits: 2026-01-01\n",
			exact: "limits: 2026-01-01T00:00:00Z is a timestamp; quote it for a string",
		},
		"timestamp for a string": {
			doc:   "prices: 2026-01-01\n",
			exact: "prices: 2026-01-01T00:00:00Z is a timestamp; quote it for a string",
		},
	} {
		t.Run(name, func(t *testing.T) {
			personalDir, repo := writeBase(t)
			repoFile := filepath.Join(repo, settings.FileName)
			write(t, repoFile, tc.doc)

			_, err := settings.Load(personalDir, repo)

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

func TestLoadRefusesBrokenLowerLayerHiddenByHigherLayer(t *testing.T) {
	personalDir, repo := writeBase(t)
	repoFile := filepath.Join(repo, settings.FileName)
	localFile := filepath.Join(repo, settings.LocalFileName)
	write(t, repoFile, "hooks: 5\n")
	write(t, localFile, "hooks: [claude]\n")

	_, err := settings.Load(personalDir, repo)

	require.Error(t, err)
	assert.Contains(t, err.Error(), repoFile+":\n  hooks: ")
	assert.NotContains(t, err.Error(), localFile)
}

func TestLoadGathersEveryProblemOfEveryLayerWithoutMerging(t *testing.T) {
	personalDir, repo := writeBase(t)
	repoFile := filepath.Join(repo, settings.FileName)
	localFile := filepath.Join(repo, settings.LocalFileName)
	write(t, repoFile, "limits:\n  h1: {daily: \"high\"}\nmodls: {}\n")
	write(t, localFile, "extra: 1\n")

	_, err := settings.Load(personalDir, repo, settings.Layer{
		Source: "run",
		Doc:    []byte("limits:\n  h1: {weekly: \"wide\"}\n"),
	})

	want := strings.Join([]string{
		repoFile + ":",
		"  has invalid keys: modls",
		"  limits.h1.daily: expected type 'float64', got unconvertible type 'string'",
		localFile + ":",
		"  has invalid keys: extra",
		"run:",
		"  limits.h1.weekly: expected type 'float64', got unconvertible type 'string'",
	}, "\n")
	assert.EqualError(t, err, want)
}

func TestLoadStopsBeforeMergeAndValidationWhenALayerFailsDecode(t *testing.T) {
	personalDir, repo := writeBase(t)
	write(t, filepath.Join(repo, settings.FileName), "prices: \"\"\n")
	localFile := filepath.Join(repo, settings.LocalFileName)
	write(t, localFile, "extra: 1\n")

	_, err := settings.Load(personalDir, repo)

	assert.EqualError(t, err, localFile+":\n  has invalid keys: extra")
}

func TestLoadRemovesNulledMapAndPrunesSourcesEvenWhenLaterLayerSetsItAgain(t *testing.T) {
	personalDir, repo := writeBase(t)
	write(t, filepath.Join(repo, settings.FileName), "limits:\n  claude: {five_hour: 90, seven_day: 95}\n")
	write(t, filepath.Join(repo, settings.LocalFileName), "limits:\n  claude: null\n")

	removed, err := settings.Load(personalDir, repo)
	require.NoError(t, err)
	assert.NotContains(t, removed.Limits, "claude")
	assert.NotContains(t, removed.Sources, "limits.claude")
	assert.NotContains(t, removed.Sources, "limits.claude.five_hour")
	assert.NotContains(t, removed.Sources, "limits.claude.seven_day")

	restored, err := settings.Load(personalDir, repo, settings.Layer{
		Source: "run",
		Doc:    []byte("limits:\n  claude: {five_hour: 80}\n"),
	})
	require.NoError(t, err)
	assert.Equal(t, map[string]float64{"five_hour": 80}, restored.Limits["claude"])
	assert.Equal(t, "run", restored.Sources["limits.claude.five_hour"])
	assert.NotContains(t, restored.Sources, "limits.claude.seven_day")
}

func TestValuesGathersAllBadFilesAndPairsWithoutApplyingAny(t *testing.T) {
	dir := t.TempDir()
	bad1 := filepath.Join(dir, "bad1.yaml")
	bad2 := filepath.Join(dir, "bad2.yaml")
	write(t, bad1, "modls: {}\n")
	write(t, bad2, "limits:\n  h1: {daily: \"bad\"}\n")

	doc, err := settings.Values(
		[]byte(`{"models": {"default": ["keep"]}}`),
		[]string{bad1, bad2},
		[]string{"limts.x=1", "hooks=[claude, null]"},
	)

	assert.Nil(t, doc)
	require.Error(t, err)
	msg := err.Error()
	for _, want := range []string{
		bad1 + ":\n  has invalid keys: modls",
		bad2 + ":\n  limits.h1.daily: expected type 'float64', got unconvertible type 'string'",
		"limts.x=1:\n  has invalid keys: limts",
		"hooks=[claude, null]:\n  hooks: an item of the list is null",
	} {
		assert.Contains(t, msg, want)
	}
	assert.Less(t, strings.Index(msg, bad1+":"), strings.Index(msg, bad2+":"))
	assert.Less(t, strings.Index(msg, bad2+":"), strings.Index(msg, "limts.x=1:"))
	assert.Less(t, strings.Index(msg, "limts.x=1:"), strings.Index(msg, "hooks=[claude, null]:"))
}

func TestValuesLeavesBrokenBaseAloneForRepairByValuesAndUnset(t *testing.T) {
	broken := []byte(`{"bogus": 1, "hooks": 5}`)

	_, err := settings.Values(broken, nil, []string{"limts.x=1"})
	assert.EqualError(t, err, "limts.x=1:\n  has invalid keys: limts")

	step1, err := settings.Values(broken, nil, []string{"hooks=[claude]"})
	require.NoError(t, err)
	assert.JSONEq(t, `{"bogus": 1, "hooks": ["claude"]}`, string(step1))

	step2, err := settings.Unset(step1, []string{"bogus"})
	require.NoError(t, err)
	assert.JSONEq(t, `{"hooks": ["claude"]}`, string(step2))

	personalDir, repo := writeBase(t)
	s, err := settings.Load(personalDir, repo, settings.Layer{Source: "run", Doc: step2})
	require.NoError(t, err)
	assert.Equal(t, []string{"claude"}, s.Hooks)
}

func TestValidateRequiresPrices(t *testing.T) {
	for name, doc := range map[string]string{
		"empty string": "prices: \"\"\n",
		"null":         "prices: null\n",
	} {
		t.Run(name, func(t *testing.T) {
			personalDir, repo := writeBase(t)
			write(t, filepath.Join(repo, settings.FileName), doc)

			_, err := settings.Load(personalDir, repo)

			assert.EqualError(t, err, "settings:\n  prices: is required")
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
			personalDir, repo := writeBase(t)
			write(t, filepath.Join(repo, settings.FileName), "limits:\n  h1: {daily: "+tc.value+"}\n")

			_, err := settings.Load(personalDir, repo)

			if tc.want == "" {
				assert.NoError(t, err)
			} else {
				assert.EqualError(t, err, tc.want)
			}
		})
	}
}
