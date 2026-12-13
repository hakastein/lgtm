package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/hakastein/smith/agent"
)

// An empty task is the run's own patch.
func (db *DB) Override(run int64, task string) ([]byte, error) {
	var patch string
	err := db.QueryRow("SELECT patch FROM overrides WHERE run = ? AND task = ?", run, task).Scan(&patch)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return []byte(patch), err
}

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

func (db *DB) SetOverride(run int64, task string, patch []byte) error {
	if patch == nil {
		_, err := db.Exec("DELETE FROM overrides WHERE run = ? AND task = ?", run, task)
		return err
	}
	_, err := db.Exec(`INSERT INTO overrides (run, task, patch) VALUES (?, ?, ?)
		ON CONFLICT (run, task) DO UPDATE SET patch = excluded.patch`, run, task, string(patch))
	return err
}

type Subscription struct {
	Driver  string
	Checked time.Time
	Limits  *agent.Limits
	Error   string
}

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

// A failed reading keeps the windows read before.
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

// The session that called lgtm in the run is its orchestrator.
func (db *DB) Caller(run int64, driver, session string) (bool, error) {
	var n int
	err := db.QueryRow("SELECT count(*) FROM calls WHERE run = ? AND driver = ? AND session = ?", run, driver, session).Scan(&n)
	return n > 0, err
}
