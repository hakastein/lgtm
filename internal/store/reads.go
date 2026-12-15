package store

import (
	"database/sql"
	"time"
)

// Started returns when the run began.
func (r *Reader) Started(run int64) (time.Time, error) {
	var started string
	err := r.db.QueryRow("SELECT started FROM runs WHERE id = ?", run).Scan(&started)
	return ParseTime(started), err
}

// HarnessSession names a session of a harness.
type HarnessSession struct {
	Driver  string
	Session string
}

// CallerSessions returns the sessions that called lgtm in the run.
func (r *Reader) CallerSessions(run int64) ([]HarnessSession, error) {
	rows, err := r.db.Query("SELECT DISTINCT driver, session FROM calls WHERE run = ? AND session != ''", run)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HarnessSession
	for rows.Next() {
		var s HarnessSession
		if err := rows.Scan(&s.Driver, &s.Session); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// Requests returns the requests of the run's sessions by journal, each journal's in time order.
func (r *Reader) Requests(run int64) (map[string][]Request, error) {
	rows, err := r.db.Query(`SELECT r.journal, r.id, r.time, r.model, r.input, r.output, r.cache_read, r.cache_write,
		r.cache_write_1h, r.reasoning, r.cost FROM requests r JOIN sessions s ON s.journal = r.journal WHERE s.run = ? ORDER BY r.time`, run)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]Request{}
	for rows.Next() {
		var journal, at string
		var q Request
		var cost sql.NullFloat64
		u := &q.Usage
		if err := rows.Scan(&journal, &q.ID, &at, &q.Model, &u.InputTokens, &u.OutputTokens, &u.CacheReadInputTokens,
			&u.CacheCreationInputTokens, &u.CacheCreation1hInputTokens, &u.ReasoningOutputTokens, &cost); err != nil {
			return nil, err
		}
		q.Time = ParseTime(at)
		if cost.Valid {
			q.Cost = &cost.Float64
		}
		out[journal] = append(out[journal], q)
	}
	return out, rows.Err()
}

// Prompts returns the times of the prompts of the run's sessions by journal, in time order.
func (r *Reader) Prompts(run int64) (map[string][]time.Time, error) {
	rows, err := r.db.Query(`SELECT p.journal, p.time FROM prompts p JOIN sessions s ON s.journal = p.journal WHERE s.run = ?
		ORDER BY p.time`, run)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]time.Time{}
	for rows.Next() {
		var journal, at string
		if err := rows.Scan(&journal, &at); err != nil {
			return nil, err
		}
		out[journal] = append(out[journal], ParseTime(at))
	}
	return out, rows.Err()
}

// DriverEvents counts the hook events of one harness.
type DriverEvents struct {
	Driver string
	Events int
	Last   time.Time
}

// EventsByDriver counts the hook events of the run by harness.
func (r *Reader) EventsByDriver(run int64) ([]DriverEvents, error) {
	rows, err := r.db.Query("SELECT driver, count(*), max(time) FROM events WHERE run = ? GROUP BY driver", run)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DriverEvents
	for rows.Next() {
		var d DriverEvents
		var last string
		if err := rows.Scan(&d.Driver, &d.Events, &last); err != nil {
			return nil, err
		}
		d.Last = ParseTime(last)
		out = append(out, d)
	}
	return out, rows.Err()
}

// HookStats is what the hooks of one harness recorded in every run.
type HookStats struct {
	Events int
	// Last is the time of the last event; zero with no events.
	Last time.Time
	// Sessions counts the recorded journals, Read those that gave a request, Failed those that could not be read.
	Sessions, Read, Failed int
	// LastError is one reason a journal could not be read.
	LastError string
}

// HookStats returns what the hooks of the harness recorded in every run.
func (r *Reader) HookStats(driver string) (HookStats, error) {
	var h HookStats
	var last string
	if err := r.db.QueryRow("SELECT count(*), coalesce(max(time), '') FROM events WHERE driver = ?", driver).Scan(&h.Events, &last); err != nil {
		return h, err
	}
	h.Last = ParseTime(last)
	err := r.db.QueryRow(`SELECT count(*),
		count(*) FILTER (WHERE EXISTS (SELECT 1 FROM requests r WHERE r.journal = s.journal)),
		count(*) FILTER (WHERE s.error != ''), coalesce(max(s.error), '')
		FROM sessions s WHERE s.driver = ?`, driver).Scan(&h.Sessions, &h.Read, &h.Failed, &h.LastError)
	return h, err
}
