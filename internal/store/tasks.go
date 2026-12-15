package store

import (
	"fmt"

	"github.com/hakastein/lgtm/internal/pipeline"
)

func (r *Reader) State(run int64) (*pipeline.State, error) {
	rows, err := r.db.Query("SELECT id, step, round, verified_branch, verified_commit FROM tasks WHERE run = ?", run)
	if err != nil {
		return nil, err
	}
	tasks := map[string]*pipeline.Task{}
	for rows.Next() {
		var id string
		t := &pipeline.Task{}
		if err := rows.Scan(&id, &t.Step, &t.Round, &t.VerifiedBranch, &t.VerifiedCommit); err != nil {
			rows.Close()
			return nil, err
		}
		tasks[id] = t
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = r.db.Query("SELECT task, step, round, entered, left_at, outcome FROM visits WHERE run = ? ORDER BY task, seq", run)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var task, entered, left string
		var v pipeline.Visit
		if err := rows.Scan(&task, &v.Step, &v.Round, &entered, &left, &v.Outcome); err != nil {
			return nil, err
		}
		v.Entered, v.Left = ParseTime(entered), ParseTime(left)
		if t := tasks[task]; t != nil {
			t.Visits = append(t.Visits, v)
		}
	}
	return pipeline.NewState(tasks), rows.Err()
}

// SaveTask replaces the task's stored state with that of t: its step, visits, round, verified branch and verified
// commit.
func (tx *Tx) SaveTask(id string, t *pipeline.Task) error {
	if _, err := tx.tx.Exec(`INSERT INTO tasks (run, id, step, round, verified_branch, verified_commit) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (run, id) DO UPDATE SET step = excluded.step, round = excluded.round,
			verified_branch = excluded.verified_branch, verified_commit = excluded.verified_commit`,
		tx.run, id, t.Step, t.Round, t.VerifiedBranch, t.VerifiedCommit); err != nil {
		return err
	}
	if _, err := tx.tx.Exec("DELETE FROM visits WHERE run = ? AND task = ?", tx.run, id); err != nil {
		return err
	}
	return tx.insertVisits(id, t.Visits)
}

func (tx *Tx) insertVisits(id string, visits []pipeline.Visit) error {
	for seq, v := range visits {
		if _, err := tx.tx.Exec("INSERT INTO visits (run, task, seq, step, round, entered, left_at, outcome) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
			tx.run, id, seq, v.Step, v.Round, FormatTime(v.Entered), FormatTime(v.Left), v.Outcome); err != nil {
			return err
		}
	}
	return nil
}

// CreateTask stores a new task with its visits and its values; nil values store none. An ID the run already has is
// refused.
func (tx *Tx) CreateTask(id string, t *pipeline.Task, values []byte) error {
	res, err := tx.tx.Exec(`INSERT INTO tasks (run, id, step, round, verified_branch, verified_commit) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (run, id) DO NOTHING`, tx.run, id, t.Step, t.Round, t.VerifiedBranch, t.VerifiedCommit)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return fmt.Errorf("task %s exists", id)
	}
	if err := tx.insertVisits(id, t.Visits); err != nil {
		return err
	}
	if values == nil {
		return nil
	}
	return tx.SetValues(id, values)
}

// DeleteTask removes the task with its visits and its values.
func (tx *Tx) DeleteTask(id string) error {
	for _, query := range []string{
		"DELETE FROM visits WHERE run = ? AND task = ?",
		"DELETE FROM settings_values WHERE run = ? AND task = ?",
		"DELETE FROM tasks WHERE run = ? AND id = ?",
	} {
		if _, err := tx.tx.Exec(query, tx.run, id); err != nil {
			return err
		}
	}
	return nil
}
