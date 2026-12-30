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

// Refresh asks each of the harnesses in programs for its subscription windows, unless its last reading is younger than
// maxAge, and records the readings in db, failed ones included. A program with an error is recorded without launching.
//
// Readings are serialized across processes. With wait, Refresh waits for one already running; without it, Refresh
// returns at once and leaves the harnesses to the one running. The error is a database or lock failure, or a harness
// lgtm has no driver for; a harness that does not answer is a failed reading.
func Refresh(db *store.Cache, programs map[string]Program, now time.Time, maxAge time.Duration, wait bool) error {
	if len(programs) == 0 {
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
	for _, name := range slices.Sorted(maps.Keys(programs)) {
		d, err := get(name)
		if err != nil {
			return err
		}
		sub, err := db.Subscription(name)
		if err != nil {
			return err
		}
		if !sub.Checked.IsZero() && now.Sub(sub.Checked) < maxAge {
			continue
		}
		p := programs[name]
		var limits *agent.Limits
		failure := p.Err
		if failure == nil {
			limits, failure = d.limits(context.Background(), drivers.Settings{Bin: p.Path}, nil, "")
		}
		if err := db.SaveSubscription(name, now, limits, failure); err != nil {
			return err
		}
	}
	return nil
}

// Reading is one window of a harness's subscription.
type Reading struct {
	Harness, Window string
	// Used and Limit are percents of the window; Limit is zero when the settings give the window none.
	Used, Limit float64
	// ResetsAt is when the window resets; zero when the harness does not say.
	ResetsAt time.Time
	// Unread says why the window has no reading; empty when Used holds one.
	Unread string
}

// Near reports whether the window is read and within Margin of its limit or past it.
func (r Reading) Near() bool { return r.Unread == "" && r.Limit > 0 && r.Used >= r.Limit-Margin }

// Reached reports whether the window is read and at its limit or past it.
func (r Reading) Reached() bool { return r.Unread == "" && r.Limit > 0 && r.Used >= r.Limit }

// String formats the reading for the orchestrator and the owner: "claude seven_day 87% of 95%, resets …".
func (r Reading) String() string {
	if r.Unread != "" {
		return fmt.Sprintf("%s %s: %s", r.Harness, r.Window, r.Unread)
	}
	line := fmt.Sprintf("%s %s %.0f%%", r.Harness, r.Window, r.Used)
	if r.Limit > 0 {
		line += fmt.Sprintf(" of %.0f%%", r.Limit)
	}
	if !r.ResetsAt.IsZero() {
		line += ", resets " + r.ResetsAt.UTC().Format("2006-01-02 15:04 UTC")
	}
	return line
}

// Readings returns a Reading for every window that s.Limits names or a harness in s.Limits reports, sorted by harness and
// window, from the last reading of each harness in db. It reads no harness itself; Refresh does.
func Readings(db *store.Reader, s *settings.Settings) ([]Reading, error) {
	var out []Reading
	for _, harness := range slices.Sorted(maps.Keys(s.Limits)) {
		sub, err := db.Subscription(harness)
		if err != nil {
			return nil, err
		}
		windows := map[string]bool{}
		for window := range s.Limits[harness] {
			windows[window] = true
		}
		var reported []string
		if sub.Limits != nil {
			reported = slices.Sorted(maps.Keys(sub.Limits.Windows))
		}
		for _, window := range reported {
			windows[window] = true
		}
		for _, window := range slices.Sorted(maps.Keys(windows)) {
			r := Reading{Harness: harness, Window: window, Limit: s.Limits[harness][window]}
			w, ok := windowOf(sub, window)
			switch {
			case ok:
				r.Used = w.UsedPercent
				if w.ResetsAt != nil {
					r.ResetsAt = time.Unix(*w.ResetsAt, 0)
				}
			case sub.Error != "":
				r.Unread = "not read: " + oneLine(sub.Error)
			case sub.Limits != nil:
				r.Unread = "the harness reports no such window, only " + strings.Join(reported, ", ")
			default:
				r.Unread = "not read yet"
			}
			out = append(out, r)
		}
	}
	return out, nil
}

func windowOf(sub store.Subscription, name string) (agent.Window, bool) {
	if sub.Limits == nil {
		return agent.Window{}, false
	}
	w, ok := sub.Limits.Windows[name]
	return w, ok
}

// Held returns why roles on the harness wait: its windows at their limits, joined by "; ". It returns an empty
// string when none is.
func Held(readings []Reading, harness string) string {
	var reached []string
	for _, r := range readings {
		if r.Harness == harness && r.Reached() {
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
		"\nAt a limit, lgtm task create, show and advance hold the roles on that harness until the window resets: bring the work in progress to a point where it can wait."
}
