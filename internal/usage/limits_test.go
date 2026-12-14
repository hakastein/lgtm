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
	require.NoError(t, db.SaveSubscription("claude", now, windows(map[string]float64{"five_hour": 50, "seven_day": 87}), nil))
	require.NoError(t, db.SaveSubscription("codex", now, windows(map[string]float64{"seven_day": 96}), nil))
	s := &settings.Settings{Limits: map[string]map[string]float64{
		"claude":      {"five_hour": 90, "seven_day": 95},
		"codex":       {"seven_day": 95},
		"antigravity": {"five_hour": 90},
	}}

	readings, err := usage.Readings(db, s)
	require.NoError(t, err)
	warning := usage.Warning(readings)

	assert.Contains(t, warning, "claude seven_day 87% of 95%")
	assert.Contains(t, warning, "codex seven_day 96% of 95%")
	assert.NotContains(t, warning, "five_hour")
	assert.Empty(t, usage.Held(readings, "claude"))
	assert.NotEmpty(t, usage.Held(readings, "codex"))
	assert.Equal(t, "not read yet", readings[0].Unread, "antigravity comes first and has no reading")
}

func TestTheSettingsNameTheHarnessesUsageReads(t *testing.T) {
	assert.Equal(t, settings.Harnesses, usage.Drivers())
}
