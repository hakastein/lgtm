package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/hakastein/smith/agent"

	"github.com/hakastein/lgtm/internal/settings"
)

func (r *Reader) StoredValues(run int64) (settings.StoredValues, error) {
	v := settings.StoredValues{}
	rows, err := r.db.Query("SELECT task, doc FROM settings_values WHERE run = ?", run)
	if err != nil {
		return v, err
	}
	defer rows.Close()
	for rows.Next() {
		var task, doc string
		if err := rows.Scan(&task, &doc); err != nil {
			return v, err
		}
		if task == "" {
			v.Run = []byte(doc)
			continue
		}
		if v.Tasks == nil {
			v.Tasks = map[string][]byte{}
		}
		v.Tasks[task] = []byte(doc)
	}
	return v, rows.Err()
}

// SetValues replaces the values of the task, or of the run when task is empty. A nil doc removes them.
func (tx *Tx) SetValues(task string, doc []byte) error {
	if doc == nil {
		_, err := tx.tx.Exec("DELETE FROM settings_values WHERE run = ? AND task = ?", tx.run, task)
		return err
	}
	_, err := tx.tx.Exec(`INSERT INTO settings_values (run, task, doc) VALUES (?, ?, ?)
		ON CONFLICT (run, task) DO UPDATE SET doc = excluded.doc`, tx.run, task, string(doc))
	return err
}

// Subscription is the last reading of the windows of one quota of a harness's subscription.
type Subscription struct {
	// Driver names the harness.
	Driver string
	// Quota names the quota; empty for a harness whose models all share one.
	Quota string
	// Checked is when the windows were last asked for, whether or not the harness answered.
	Checked time.Time
	// Limits are the windows of the last reading that succeeded; nil before the first one.
	Limits *agent.Limits
	// Error is why the last reading failed; empty when it succeeded.
	Error string
}

// Subscription returns the last reading of the harness's quota; its zero Checked means the quota was never read.
func (r *Reader) Subscription(driver, quota string) (Subscription, error) {
	sub := Subscription{Driver: driver, Quota: quota}
	var checked, limits string
	err := r.db.QueryRow("SELECT checked, limits, error FROM subscriptions WHERE driver = ? AND quota = ?", driver, quota).Scan(&checked, &limits, &sub.Error)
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

// SaveSubscription records a reading of the harness's quota made at checked: the windows it got, or the failure. A
// failed reading keeps the windows of the last one that succeeded.
func (c *Cache) SaveSubscription(driver, quota string, checked time.Time, limits *agent.Limits, failure error) error {
	if failure != nil {
		_, err := c.db.Exec(`INSERT INTO subscriptions (driver, quota, checked, limits, error) VALUES (?, ?, ?, '', ?)
			ON CONFLICT (driver, quota) DO UPDATE SET checked = excluded.checked, error = excluded.error`,
			driver, quota, FormatTime(checked), failure.Error())
		return err
	}
	data, err := json.Marshal(limits)
	if err != nil {
		return err
	}
	_, err = c.db.Exec(`INSERT INTO subscriptions (driver, quota, checked, limits, error) VALUES (?, ?, ?, ?, '')
		ON CONFLICT (driver, quota) DO UPDATE SET checked = excluded.checked, limits = excluded.limits, error = ''`,
		driver, quota, FormatTime(checked), string(data))
	return err
}

// Caller reports whether the session of the harness has called a changing orchestrator command in the run.
func (r *Reader) Caller(run int64, driver, session string) (bool, error) {
	var n int
	err := r.db.QueryRow("SELECT count(*) FROM calls WHERE run = ? AND driver = ? AND session = ? AND actor = ?", run, driver, session, ActorOrchestrator).Scan(&n)
	return n > 0, err
}
