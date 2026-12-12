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
func Hooks(db *store.DB) ([]HookState, error) {
	var out []HookState
	seen := false
	for _, driver := range Drivers() {
		var events int
		var last string
		if err := db.QueryRow("SELECT count(*), coalesce(max(time), '') FROM events WHERE driver = ?", driver).Scan(&events, &last); err != nil {
			return nil, err
		}
		if events == 0 {
			out = append(out, HookState{Line: fmt.Sprintf("--    hooks.%s: no events", driver)})
			continue
		}
		seen = true
		var sessions, read, failed int
		var lastError string
		if err := db.QueryRow(`SELECT count(*),
			count(*) FILTER (WHERE EXISTS (SELECT 1 FROM requests r WHERE r.journal = s.journal)),
			count(*) FILTER (WHERE s.error != ''), coalesce(max(s.error), '')
			FROM sessions s WHERE s.driver = ?`, driver).Scan(&sessions, &read, &failed, &lastError); err != nil {
			return nil, err
		}
		ago := time.Since(store.ParseTime(last)).Round(time.Second)
		line := fmt.Sprintf("hooks.%s: %d events, last %s ago; journals: %d with requests of %d", driver, events, ago, read, sessions)
		switch {
		case read == 0 && failed > 0:
			out = append(out, HookState{Line: fmt.Sprintf("FAIL  %s; %d unreadable: %s", line, failed, lastError), Failed: true})
		case read == 0:
			out = append(out, HookState{Line: "FAIL  " + line + ": no journal gave a request", Failed: true})
		default:
			out = append(out, HookState{Line: "ok    " + line})
		}
	}
	if !seen {
		out = append(out, HookState{Line: "FAIL  hooks: no harness has sent lgtm hook an event", Failed: true})
	}
	return out, nil
}
