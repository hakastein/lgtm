package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/hakastein/smith/agent"
)

// Values returns the settings values given for the task of the run, or for the run itself when task is empty, as a
// JSON document. It returns nil and no error when none were given.
func (r *Reader) Values(run int64, task string) ([]byte, error) {
	var doc string
	err := r.db.QueryRow("SELECT doc FROM settings_values WHERE run = ? AND task = ?", run, task).Scan(&doc)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return []byte(doc), err
}

// TasksWithValues returns the tasks of the run that were given settings values of their own, sorted.
func (r *Reader) TasksWithValues(run int64) ([]string, error) {
	rows, err := r.db.Query("SELECT task FROM settings_values WHERE run = ? AND task != '' ORDER BY task", run)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var task string
		if err := rows.Scan(&task); err != nil {
			return nil, err
		}
		out = append(out, task)
	}
	return out, rows.Err()
}

// SetValues replaces the settings values of the task of the run, or of the run itself when task is empty. A nil doc
// removes them.
func (db *DB) SetValues(run int64, task string, doc []byte) error {
	if doc == nil {
		_, err := db.Exec("DELETE FROM settings_values WHERE run = ? AND task = ?", run, task)
		return err
	}
	_, err := db.Exec(`INSERT INTO settings_values (run, task, doc) VALUES (?, ?, ?)
		ON CONFLICT (run, task) DO UPDATE SET doc = excluded.doc`, run, task, string(doc))
	return err
}

// Subscription is the last reading of a harness's subscription windows.
type Subscription struct {
	// Driver names the harness.
	Driver string
	// Checked is when the windows were last asked for, whether or not the harness answered.
	Checked time.Time
	// Limits are the windows of the last reading that succeeded; nil before the first one.
	Limits *agent.Limits
	// Error is why the last reading failed; empty when it succeeded.
	Error string
}

// Subscription returns the last reading of the harness; its zero Checked means the harness was never read.
func (r *Reader) Subscription(driver string) (Subscription, error) {
	sub := Subscription{Driver: driver}
	var checked, limits string
	err := r.db.QueryRow("SELECT checked, limits, error FROM subscriptions WHERE driver = ?", driver).Scan(&checked, &limits, &sub.Error)
	if errors.Is(err, sql.ErrNoRows) {
		return sub, nil
	}
	if err != nil {
		return sub, err
	}
	sub.Checked = ParseTime(checked)
	if limits != "" {
		sub.Limits = &agent.Limits{}
		if err := json.Unmarshal([]byte(limits), sub.Limits); err != nil {
			return sub, err
		}
	}
	return sub, nil
}

// SaveSubscription records a reading of the harness made at checked: the windows it got, or the failure. A failed
// reading keeps the windows of the last one that succeeded.
func (db *DB) SaveSubscription(driver string, checked time.Time, limits *agent.Limits, failure error) error {
	if failure != nil {
		_, err := db.Exec(`INSERT INTO subscriptions (driver, checked, limits, error) VALUES (?, ?, '', ?)
			ON CONFLICT (driver) DO UPDATE SET checked = excluded.checked, error = excluded.error`,
			driver, FormatTime(checked), failure.Error())
		return err
	}
	data, err := json.Marshal(limits)
	if err != nil {
		return err
	}
	_, err = db.Exec(`INSERT INTO subscriptions (driver, checked, limits, error) VALUES (?, ?, ?, '')
		ON CONFLICT (driver) DO UPDATE SET checked = excluded.checked, limits = excluded.limits, error = ''`,
		driver, FormatTime(checked), string(data))
	return err
}

// Caller reports whether the session of the harness has called lgtm in the run.
func (r *Reader) Caller(run int64, driver, session string) (bool, error) {
	var n int
	err := r.db.QueryRow("SELECT count(*) FROM calls WHERE run = ? AND driver = ? AND session = ?", run, driver, session).Scan(&n)
	return n > 0, err
}
