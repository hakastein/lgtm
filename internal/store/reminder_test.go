package store_test

import (
	"testing"
	"time"

	"github.com/hakastein/smith/agent"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hakastein/lgtm/internal/store"
)

func TestAReminderIsDueEachTimeTheContextCrossesAStep(t *testing.T) {
	db := open(t)
	run := startRun(t, db)
	t0 := time.Now()
	require.NoError(t, db.Event(store.Event{Time: t0, Driver: "claude", Run: run, Name: "Stop", Session: "s1", Journal: "j1", Payload: []byte("{}")}))

	due, err := db.RemindAt("j1", 50)
	require.NoError(t, err)
	assert.False(t, due, "no request is read yet")

	for i, step := range []struct {
		name  string
		usage agent.Usage
		due   bool
	}{
		{"below the first step", agent.Usage{InputTokens: 40}, false},
		{"past the first step, cached tokens included", agent.Usage{InputTokens: 10, CacheReadInputTokens: 40, CacheCreationInputTokens: 10}, true},
		{"grown within the step", agent.Usage{InputTokens: 95}, false},
		{"past the second step", agent.Usage{InputTokens: 101}, true},
		{"compacted", agent.Usage{InputTokens: 20}, true},
		{"grown after the compaction", agent.Usage{InputTokens: 45}, false},
	} {
		at := t0.Add(time.Duration(i+1) * time.Minute)
		_, err := db.Read(store.Session{Journal: "j1", Run: run, Next: int64(i)},
			&store.Batch{Next: int64(i + 1), Requests: []store.Request{{ID: step.name, Time: at, Model: "m", Usage: step.usage}}})
		require.NoError(t, err)

		due, err := db.RemindAt("j1", 50)

		require.NoError(t, err)
		assert.Equal(t, step.due, due, step.name)
	}
}
