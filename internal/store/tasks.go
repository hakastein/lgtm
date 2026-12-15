package store

import (
	"database/sql"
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

func (db *DB) SaveTask(run int64, id string, t *pipeline.Task) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO tasks (run, id, step, round, verified_branch, verified_commit) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (run, id) DO UPDATE SET step = excluded.step, round = excluded.round,
			verified_branch = excluded.verified_branch, verified_commit = excluded.verified_commit`,
		run, id, t.Step, t.Round, t.VerifiedBranch, t.VerifiedCommit); err != nil {
		return err
	}
	if _, err := tx.Exec("DELETE FROM visits WHERE run = ? AND task = ?", run, id); err != nil {
		return err
	}
	if err := insertVisits(tx, run, id, t.Visits); err != nil {
		return err
	}
	return tx.Commit()
}

func insertVisits(tx *sql.Tx, run int64, id string, visits []pipeline.Visit) error {
	for seq, v := range visits {
		if _, err := tx.Exec("INSERT INTO visits (run, task, seq, step, round, entered, left_at, outcome) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
			run, id, seq, v.Step, v.Round, FormatTime(v.Entered), FormatTime(v.Left), v.Outcome); err != nil {
			return err
		}
	}
	return nil
}

// CreateTask stores a new task of the run with its visits and its values in one transaction; nil values store none.
// An ID the run already has is refused and nothing changes.
func (db *DB) CreateTask(run int64, id string, t *pipeline.Task, values []byte) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`INSERT INTO tasks (run, id, step, round, verified_branch, verified_commit) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (run, id) DO NOTHING`, run, id, t.Step, t.Round, t.VerifiedBranch, t.VerifiedCommit)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return fmt.Errorf("task %s exists", id)
	}
	if err := insertVisits(tx, run, id, t.Visits); err != nil {
		return err
	}
	if values != nil {
		if _, err := tx.Exec("INSERT INTO settings_values (run, task, doc) VALUES (?, ?, ?)", run, id, string(values)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// DeleteTask removes the task of the run with its visits and its values in one transaction.
func (db *DB) DeleteTask(run int64, id string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, query := range []string{
		"DELETE FROM visits WHERE run = ? AND task = ?",
		"DELETE FROM settings_values WHERE run = ? AND task = ?",
		"DELETE FROM tasks WHERE run = ? AND id = ?",
	} {
		if _, err := tx.Exec(query, run, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}
