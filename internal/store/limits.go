package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/hakastein/smith/agent"
)

// Override returns the patch lgtm set saved for the task of the run, or for the run itself when task is empty. It
// returns nil and no error when there is none.
func (db *DB) Override(run int64, task string) ([]byte, error) {
	var patch string
	err := db.QueryRow("SELECT patch FROM overrides WHERE run = ? AND task = ?", run, task).Scan(&patch)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return []byte(patch), err
}

// OverriddenTasks returns the tasks of the run that have a patch of their own, sorted.
func (db *DB) OverriddenTasks(run int64) ([]string, error) {
	rows, err := db.Query("SELECT task FROM overrides WHERE run = ? AND task != '' ORDER BY task", run)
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

// SetOverride replaces the patch of the task of the run, or of the run itself when task is empty. A nil patch
// removes it.
func (db *DB) SetOverride(run int64, task string, patch []byte) error {
	if patch == nil {
		_, err := db.Exec("DELETE FROM overrides WHERE run = ? AND task = ?", run, task)
		return err
	}
	_, err := db.Exec(`INSERT INTO overrides (run, task, patch) VALUES (?, ?, ?)
		ON CONFLICT (run, task) DO UPDATE SET patch = excluded.patch`, run, task, string(patch))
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
func (db *DB) Subscription(driver string) (Subscription, error) {
	sub := Subscription{Driver: driver}
	var checked, limits string
	err := db.QueryRow("SELECT checked, limits, error FROM subscriptions WHERE driver = ?", driver).Scan(&checked, &limits, &sub.Error)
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

// Caller reports whether the session of the harness has called lgtm in the run. Only the orchestrator calls lgtm,
// so this tells the orchestrator's session from the roles'.
func (db *DB) Caller(run int64, driver, session string) (bool, error) {
	var n int
	err := db.QueryRow("SELECT count(*) FROM calls WHERE run = ? AND driver = ? AND session = ?", run, driver, session).Scan(&n)
	return n > 0, err
}
