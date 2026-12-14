package store

import (
	"github.com/hakastein/lgtm/internal/workflow"
)

func (db *DB) State(run int64) (*workflow.State, error) {
	rows, err := db.Query("SELECT id, step, round FROM tasks WHERE run = ?", run)
	if err != nil {
		return nil, err
	}
	tasks := map[string]*workflow.Task{}
	for rows.Next() {
		var id string
		t := &workflow.Task{}
		if err := rows.Scan(&id, &t.Step, &t.Round); err != nil {
			rows.Close()
			return nil, err
		}
		tasks[id] = t
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = db.Query("SELECT task, step, round, entered, left_at, outcome FROM visits WHERE run = ? ORDER BY task, seq", run)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var task, entered, left string
		var v workflow.Visit
		if err := rows.Scan(&task, &v.Step, &v.Round, &entered, &left, &v.Outcome); err != nil {
			return nil, err
		}
		v.Entered, v.Left = ParseTime(entered), ParseTime(left)
		if t := tasks[task]; t != nil {
			t.Visits = append(t.Visits, v)
		}
	}
	return workflow.NewState(tasks), rows.Err()
}

func (db *DB) SaveTask(run int64, id string, t *workflow.Task) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO tasks (run, id, step, round) VALUES (?, ?, ?, ?)
		ON CONFLICT (run, id) DO UPDATE SET step = excluded.step, round = excluded.round`,
		run, id, t.Step, t.Round); err != nil {
		return err
	}
	if _, err := tx.Exec("DELETE FROM visits WHERE run = ? AND task = ?", run, id); err != nil {
		return err
	}
	for seq, v := range t.Visits {
		if _, err := tx.Exec("INSERT INTO visits (run, task, seq, step, round, entered, left_at, outcome) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
			run, id, seq, v.Step, v.Round, FormatTime(v.Entered), FormatTime(v.Left), v.Outcome); err != nil {
			return err
		}
	}
	return tx.Commit()
}
