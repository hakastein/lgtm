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

// The orchestrator hears about a window from this many percent below its limit.
const Margin = 10

// Without wait, a refresh already running makes this one a no-op.
func Refresh(db *store.DB, harnesses []string, now time.Time, maxAge time.Duration, wait bool) error {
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
		sub, err := db.Subscription(name)
		if err != nil {
			return err
		}
		if !sub.Checked.IsZero() && now.Sub(sub.Checked) < maxAge {
			continue
		}
		limits, failure := d.limits(context.Background(), drivers.Get(name).Defaults, nil, "")
		if err := db.SaveSubscription(name, now, limits, failure); err != nil {
			return err
		}
	}
	return nil
}

type Reading struct {
	Harness, Window string
	Used, Limit     float64
	ResetsAt        time.Time
	Unread          string
}

func (r Reading) Near() bool    { return r.Unread == "" && r.Used >= r.Limit-Margin }
func (r Reading) Reached() bool { return r.Unread == "" && r.Used >= r.Limit }

func (r Reading) String() string {
	if r.Unread != "" {
		return fmt.Sprintf("%s %s: %s", r.Harness, r.Window, r.Unread)
	}
	line := fmt.Sprintf("%s %s %.0f%% of %.0f%%", r.Harness, r.Window, r.Used, r.Limit)
	if !r.ResetsAt.IsZero() {
		line += ", resets " + r.ResetsAt.UTC().Format("2006-01-02 15:04 UTC")
	}
	return line
}

func Readings(db *store.DB, s *settings.Settings) ([]Reading, error) {
	var out []Reading
	for _, harness := range slices.Sorted(maps.Keys(s.Limits)) {
		sub, err := db.Subscription(harness)
		if err != nil {
			return nil, err
		}
		for _, window := range slices.Sorted(maps.Keys(s.Limits[harness])) {
			r := Reading{Harness: harness, Window: window, Limit: s.Limits[harness][window]}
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

func Held(readings []Reading, harness string) string {
	var reached []string
	for _, r := range readings {
		if r.Harness == harness && r.Reached() {
			reached = append(reached, r.String())
		}
	}
	return strings.Join(reached, "; ")
}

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
		"\nAt a limit, lgtm task and lgtm advance hold the roles on that harness until the window resets: bring the work in progress to a point where it can wait."
}
