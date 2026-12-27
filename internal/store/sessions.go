package store

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/hakastein/smith/agent"
)

type Event struct {
	Time    time.Time
	Driver  string
	Run     int64
	Name    string
	Session string
	Journal string
	Cwd     string
	Payload []byte
}

func (c *Cache) Event(e Event) error {
	tx, err := c.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("INSERT INTO events (time, driver, payload, run, event, session, journal, cwd) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
		FormatTime(e.Time), e.Driver, e.Payload, e.Run, e.Name, e.Session, e.Journal, e.Cwd); err != nil {
		return err
	}
	if e.Journal != "" {
		if _, err := tx.Exec(`INSERT INTO sessions (journal, driver, run, id) VALUES (?, ?, ?, ?)
			ON CONFLICT (journal) DO UPDATE SET id = excluded.id WHERE sessions.id = ''`,
			e.Journal, e.Driver, e.Run, e.Session); err != nil {
			return err
		}
	}
	return tx.Commit()
}

type Session struct {
	Journal    string
	Driver     string
	Run        int64
	ID         string
	Parent     string
	Prompt     string
	First      time.Time
	Last       time.Time
	Next       int64
	Unrecorded []string
	Error      string
}

const sessionColumns = "journal, driver, run, id, parent, prompt, first, last, next, unrecorded, error"

func scanSession(row interface{ Scan(...any) error }) (Session, error) {
	var s Session
	var first, last, unrecorded string
	err := row.Scan(&s.Journal, &s.Driver, &s.Run, &s.ID, &s.Parent, &s.Prompt, &first, &last, &s.Next, &unrecorded, &s.Error)
	s.First, s.Last = ParseTime(first), ParseTime(last)
	if unrecorded != "" {
		s.Unrecorded = strings.Split(unrecorded, ",")
	}
	return s, err
}

func (r *Reader) Sessions(run int64) ([]Session, error) {
	query, args := "SELECT "+sessionColumns+" FROM sessions ORDER BY first, journal", []any{}
	if run != 0 {
		query, args = "SELECT "+sessionColumns+" FROM sessions WHERE run = ? ORDER BY first, journal", []any{run}
	}
	rows, err := r.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Session
	for rows.Next() {
		s, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// ClaimReminder reports whether the session is due a reminder, and counts it as given: since the last one its context
// has grown by step tokens, or has dropped by more than a fifth from one request to the next, which is taken for a
// compaction. It knows the requests already ingested.
func (c *Cache) ClaimReminder(journal string, step int64) (bool, error) {
	res, err := c.db.Exec(`WITH
		contexts AS (SELECT rowid AS n, time, input + cache_read + cache_write AS tokens FROM requests WHERE journal = ?1),
		changes AS (SELECT time, tokens, lag(tokens) OVER (ORDER BY time, n) AS tokens_before FROM contexts),
		last AS (SELECT time, tokens FROM contexts ORDER BY time DESC, n DESC LIMIT 1)
		UPDATE sessions SET reminded_at = last.time FROM last WHERE journal = ?1 AND (
			last.tokens >= ?2 + coalesce((SELECT tokens FROM contexts WHERE time = sessions.reminded_at ORDER BY n DESC LIMIT 1), 0)
			OR EXISTS (SELECT 1 FROM changes WHERE time > sessions.reminded_at AND tokens * 5 < tokens_before * 4))`, journal, step)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (c *Cache) Failed(journal string, err error) error {
	_, e := c.db.Exec("UPDATE sessions SET error = ? WHERE journal = ?", err.Error(), journal)
	return e
}

// Batch is what one reading of a session's journal gave.
type Batch struct {
	Session    string
	Prompt     string
	Prompts    []time.Time
	Requests   []Request
	Children   []string
	Unrecorded []string
	First      time.Time
	Last       time.Time
	Next       int64
}

type Request struct {
	ID    string
	Time  time.Time
	Model string
	Usage agent.Usage
	Cost  *float64
}

func (c *Cache) Read(s Session, j *Batch) (bool, error) {
	tx, err := c.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	for i, r := range j.Requests {
		id := r.ID
		if id == "" {
			id = fmt.Sprintf("%d@%d", s.Next, i)
		}
		var cost sql.NullFloat64
		if r.Cost != nil {
			cost = sql.NullFloat64{Float64: *r.Cost, Valid: true}
		}
		u := r.Usage
		if _, err := tx.Exec(`INSERT INTO requests (journal, id, time, model, input, output, cache_read, cache_write, cache_write_1h, reasoning, cost)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (journal, id) DO UPDATE SET time = excluded.time, model = excluded.model, input = excluded.input,
			output = excluded.output, cache_read = excluded.cache_read, cache_write = excluded.cache_write,
			cache_write_1h = excluded.cache_write_1h, reasoning = excluded.reasoning, cost = excluded.cost`,
			s.Journal, id, FormatTime(r.Time), r.Model, u.InputTokens, u.OutputTokens, u.CacheReadInputTokens,
			u.CacheCreationInputTokens, u.CacheCreation1hInputTokens, u.ReasoningOutputTokens, cost); err != nil {
			return false, err
		}
	}
	for _, p := range j.Prompts {
		if _, err := tx.Exec("INSERT OR IGNORE INTO prompts (journal, time) VALUES (?, ?)", s.Journal, FormatTime(p)); err != nil {
			return false, err
		}
	}
	first, last := s.First, s.Last
	if !j.First.IsZero() && (first.IsZero() || j.First.Before(first)) {
		first = j.First
	}
	if j.Last.After(last) {
		last = j.Last
	}
	id, prompt := s.ID, s.Prompt
	if id == "" {
		id = j.Session
	}
	if prompt == "" {
		prompt = j.Prompt
	}
	if _, err := tx.Exec("UPDATE sessions SET id = ?, prompt = ?, first = ?, last = ?, next = ?, unrecorded = ?, error = '' WHERE journal = ?",
		id, prompt, FormatTime(first), FormatTime(last), j.Next, strings.Join(j.Unrecorded, ","), s.Journal); err != nil {
		return false, err
	}
	added := false
	for _, child := range j.Children {
		res, err := tx.Exec("INSERT OR IGNORE INTO sessions (journal, driver, run, parent) VALUES (?, ?, ?, ?)", child, s.Driver, s.Run, s.Journal)
		if err != nil {
			return false, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			added = true
		}
	}
	return added, tx.Commit()
}
