package usage_test

import (
	"errors"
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

	readings, err := usage.Readings(db.Reader, s)
	require.NoError(t, err)
	warning := usage.Warning(readings)

	assert.Contains(t, warning, "claude seven_day 87% of 95%")
	assert.Contains(t, warning, "codex seven_day 96% of 95%")
	assert.NotContains(t, warning, "five_hour")
	assert.Empty(t, usage.Held(readings, "claude"))
	assert.NotEmpty(t, usage.Held(readings, "codex"))
	assert.Equal(t, "not read yet", readings[0].Unread, "antigravity comes first and has no reading")
}

func TestAWindowWithoutALimitIsShownAndHoldsNothing(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "lgtm.db"))
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	require.NoError(t, db.SaveSubscription("antigravity", time.Now(), &agent.Limits{Windows: map[string]agent.Window{
		"claude_gpt_five_hour": {UsedPercent: 100},
		"gemini_five_hour":     {UsedPercent: 30},
	}}, nil))
	s := &settings.Settings{Limits: map[string]map[string]float64{"antigravity": {"gemini_five_hour": 90}}}

	readings, err := usage.Readings(db.Reader, s)

	require.NoError(t, err)
	assert.Equal(t, []usage.Reading{
		{Harness: "antigravity", Window: "claude_gpt_five_hour", Used: 100},
		{Harness: "antigravity", Window: "gemini_five_hour", Used: 30, Limit: 90},
	}, readings)
	assert.Empty(t, usage.Held(readings, "antigravity"))
	assert.Empty(t, usage.Warning(readings))
}

func TestAHarnessWhoseProgramIsNotFoundHasAFailedReadingOnOneLine(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "lgtm.db"))
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	programs := map[string]usage.Program{"codex": {Err: errors.New("no codex\nhere")}}
	s := &settings.Settings{Limits: map[string]map[string]float64{"codex": {"seven_day": 95}}}

	require.NoError(t, usage.Refresh(db.Cache, programs, time.Now(), 0, true))
	readings, err := usage.Readings(db.Reader, s)

	require.NoError(t, err)
	require.Len(t, readings, 1)
	assert.Contains(t, readings[0].Unread, "no codex here")
}
