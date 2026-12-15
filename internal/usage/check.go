package usage

import (
	"fmt"
	"time"

	"github.com/hakastein/lgtm/internal/store"
)

type HookState struct {
	Line   string
	Failed bool
}

// Hooks are installed per user, so events of every repository count.
func Hooks(db *store.Reader, drivers []string) ([]HookState, error) {
	if len(drivers) == 0 {
		return []HookState{{Line: "--    hooks: none in the settings"}}, nil
	}
	var out []HookState
	for _, driver := range drivers {
		h, err := db.HookStats(driver)
		if err != nil {
			return nil, err
		}
		if h.Events == 0 {
			out = append(out, HookState{Line: fmt.Sprintf("FAIL  hooks.%s: no events", driver), Failed: true})
			continue
		}
		ago := time.Since(h.Last).Round(time.Second)
		line := fmt.Sprintf("hooks.%s: %d events, last %s ago; journals: %d with requests of %d", driver, h.Events, ago, h.Read, h.Sessions)
		switch {
		case h.Read == 0 && h.Failed > 0:
			out = append(out, HookState{Line: fmt.Sprintf("FAIL  %s; %d unreadable: %s", line, h.Failed, h.LastError), Failed: true})
		case h.Read == 0:
			out = append(out, HookState{Line: "FAIL  " + line + ": no journal gave a request", Failed: true})
		default:
			out = append(out, HookState{Line: "ok    " + line})
		}
	}
	return out, nil
}
