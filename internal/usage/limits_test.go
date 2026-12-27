package usage_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/hakastein/smith/agent"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/settings"
	"github.com/hakastein/lgtm/internal/store"
	"github.com/hakastein/lgtm/internal/usage"
)

func TestTheOrchestratorHearsOfWindowsNearTheirLimitsAndRolesAtALimitAreHeld(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "lgtm.db"))
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	now := time.Now()
	windows := func(w map[string]float64) *agent.Limits {
		l := &agent.Limits{Windows: map[string]agent.Window{}}
		for name, used := range w {
			l.Windows[name] = agent.Window{UsedPercent: used}
		}
		return l
	}
	require.NoError(t, db.SaveSubscription("claude", "", now, windows(map[string]float64{"five_hour": 50, "seven_day": 87}), nil))
	require.NoError(t, db.SaveSubscription("codex", "", now, windows(map[string]float64{"seven_day": 96}), nil))
	s := &settings.Settings{Limits: map[string]map[string]float64{
		"claude":      {"five_hour": 90, "seven_day": 95},
		"codex":       {"seven_day": 95},
		"antigravity": {"five_hour": 90},
	}}

	readings, err := usage.Readings(db.Reader, s)
	require.NoError(t, err)
	warning := usage.Warning(readings)

	assert.Contains(t, warning, "claude seven_day 87% of 95%")
	assert.Contains(t, warning, "codex seven_day 96% of 95%")
	assert.NotContains(t, warning, "five_hour")
	assert.Empty(t, usage.Held(readings, "claude", "opus"))
	assert.NotEmpty(t, usage.Held(readings, "codex", "gpt"))
	assert.Equal(t, "not read yet", readings[0].Unread, "antigravity comes first and has no reading")
}

func TestALaunchIsHeldByTheQuotaItsModelSpends(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "lgtm.db"))
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	for quota, used := range map[string]float64{"gemini": 30, "claude/gpt": 100} {
		require.NoError(t, db.SaveSubscription("antigravity", quota, time.Now(),
			&agent.Limits{Windows: map[string]agent.Window{"five_hour": {UsedPercent: used}}}, nil))
	}
	s := &settings.Settings{
		Limits:    map[string]map[string]float64{"antigravity": {"five_hour": 90}},
		Models:    map[string][]settings.Model{"default": {{Name: "opus"}}, "qa": {{Name: "gemini-4-neon"}}},
		Harnesses: map[string]string{"default": "claude", "qa": "antigravity"},
	}

	readings, err := usage.Readings(db.Reader, s)
	require.NoError(t, err)

	assert.Empty(t, usage.Held(readings, "antigravity", "gemini-4-neon"))
	assert.Contains(t, usage.Held(readings, "antigravity", "opus"), "antigravity claude/gpt five_hour 100% of 90%")
	spent := usage.Spent(readings, s)
	require.Len(t, spent, 1, "no model of the settings spends the claude/gpt quota")
	assert.Equal(t, "gemini", spent[0].Quota)
	assert.Equal(t, 30.0, spent[0].Used)
}
