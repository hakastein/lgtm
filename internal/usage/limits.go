package usage

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/gofrs/flock"
	"github.com/hakastein/smith/agent"
	"github.com/hakastein/smith/drivers"

	"github.com/hakastein/lgtm/internal/settings"
	"github.com/hakastein/lgtm/internal/store"
)

// Margin is how many percentage points below its limit a window counts as near it.
const Margin = 10

// Refresh asks each of the harnesses for the windows of every quota of its subscription, unless the last reading of the
// quota is younger than maxAge, and records the readings in db, failed ones included.
//
// Readings are serialized across processes. With wait, Refresh waits for one already running; without it, Refresh
// returns at once and leaves the harnesses to the one running. The error is a database or lock failure, or a harness
// lgtm has no driver for; a harness that does not answer is a failed reading.
func Refresh(db *store.Cache, harnesses []string, now time.Time, maxAge time.Duration, wait bool) error {
	if len(harnesses) == 0 {
		return nil
	}
	lock := flock.New(db.Path + ".limits.lock")
	if wait {
		if err := lock.Lock(); err != nil {
			return err
		}
	} else if locked, err := lock.TryLock(); err != nil || !locked {
		return err
	}
	defer lock.Unlock()
	for _, name := range harnesses {
		d, err := get(name)
		if err != nil {
			return err
		}
		for _, q := range d.quotas {
			sub, err := db.Subscription(name, q.name)
			if err != nil {
				return err
			}
			if !sub.Checked.IsZero() && now.Sub(sub.Checked) < maxAge {
				continue
			}
			limits, failure := d.limits(context.Background(), drivers.Get(name).Defaults, nil, q.prefix)
			if err := db.SaveSubscription(name, q.name, now, limits, failure); err != nil {
				return err
			}
		}
	}
	return nil
}

// Reading is one window of a harness's subscription against the limit the settings give it.
type Reading struct {
	Harness, Window string
	// Quota names the quota the window belongs to; empty when all models of the harness share one.
	Quota string
	// Used and Limit are percents of the window.
	Used, Limit float64
	// ResetsAt is when the window resets; zero when the harness does not say.
	ResetsAt time.Time
	// Unread says why the window has no reading; empty when Used holds one.
	Unread string
}

// Near reports whether the window is read and within Margin of its limit or past it.
func (r Reading) Near() bool { return r.Unread == "" && r.Used >= r.Limit-Margin }

// Reached reports whether the window is read and at its limit or past it.
func (r Reading) Reached() bool { return r.Unread == "" && r.Used >= r.Limit }

// String formats the reading for the orchestrator and the owner: "claude seven_day 87% of 95%, resets …", with the
// quota after the harness when it has several.
func (r Reading) String() string {
	name := r.Harness + " " + r.Window
	if r.Quota != "" {
		name = r.Harness + " " + r.Quota + " " + r.Window
	}
	if r.Unread != "" {
		return name + ": " + r.Unread
	}
	line := fmt.Sprintf("%s %.0f%% of %.0f%%", name, r.Used, r.Limit)
	if !r.ResetsAt.IsZero() {
		line += ", resets " + r.ResetsAt.UTC().Format("2006-01-02 15:04 UTC")
	}
	return line
}

// Readings returns a Reading for every window s.Limits names in every quota of its harness, sorted by harness, quota
// and window, from the last readings in db. It reads no harness itself; Refresh does.
func Readings(db *store.Reader, s *settings.Settings) ([]Reading, error) {
	var out []Reading
	for _, harness := range slices.Sorted(maps.Keys(s.Limits)) {
		d, err := get(harness)
		if err != nil {
			return nil, err
		}
		for _, q := range d.quotas {
			sub, err := db.Subscription(harness, q.name)
			if err != nil {
				return nil, err
			}
			for _, window := range slices.Sorted(maps.Keys(s.Limits[harness])) {
				out = append(out, reading(sub, window, s.Limits[harness][window]))
			}
		}
	}
	return out, nil
}

func reading(sub store.Subscription, window string, limit float64) Reading {
	r := Reading{Harness: sub.Driver, Quota: sub.Quota, Window: window, Limit: limit}
	w, ok := windowOf(sub, window)
	switch {
	case ok:
		r.Used = w.UsedPercent
		if w.ResetsAt != nil {
			r.ResetsAt = time.Unix(*w.ResetsAt, 0)
		}
	case sub.Error != "":
		r.Unread = "not read: " + sub.Error
	case sub.Limits != nil:
		r.Unread = "the harness reports no such window"
	default:
		r.Unread = "not read yet"
	}
	return r
}

// Spent returns the readings of the quotas that the models of s spend. A harness that s gives no model keeps all of its
// readings.
func Spent(readings []Reading, s *settings.Settings) []Reading {
	var out []Reading
	for _, r := range readings {
		models := s.ModelsOn(r.Harness)
		if len(models) == 0 || slices.ContainsFunc(models, func(m settings.Model) bool {
			return byName[r.Harness].quotaOf(m.Name) == r.Quota
		}) {
			out = append(out, r)
		}
	}
	return out
}

func windowOf(sub store.Subscription, name string) (agent.Window, bool) {
	if sub.Limits == nil {
		return agent.Window{}, false
	}
	w, ok := sub.Limits.Windows[name]
	return w, ok
}

// Held returns why a launch of the model on the harness waits: the windows of the quota it spends at their limits,
// joined by "; ". It returns an empty string when none is.
func Held(readings []Reading, harness, model string) string {
	quota := byName[harness].quotaOf(model)
	var reached []string
	for _, r := range readings {
		if r.Harness == harness && r.Quota == quota && r.Reached() {
			reached = append(reached, r.String())
		}
	}
	return strings.Join(reached, "; ")
}

// Warning returns the note for the orchestrator's context on the windows near their limits, or an empty string
// when none is.
func Warning(readings []Reading) string {
	var lines []string
	for _, r := range readings {
		if r.Near() {
			lines = append(lines, "- "+r.String())
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return "lgtm: subscription windows near their limits:\n" + strings.Join(lines, "\n") +
		"\nAt a limit, lgtm task create, show and advance hold the launches that spend that window until the window resets: bring the work in progress to a point where it can wait."
}
