package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/hakastein/lgtm/internal/pipeline"
	"github.com/hakastein/lgtm/internal/workflow"
)

type queryer interface {
	Query(query string, args ...any) (*sql.Rows, error)
}

func (r *Reader) State(run int64) (*pipeline.State, error) {
	tx, err := r.db.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	return loadState(tx, run)
}

// BlockerGraph is the tasks of the run and their blockers as the transaction sees them.
func (tx *Tx) BlockerGraph() (*pipeline.BlockerGraph, error) {
	return loadBlockerGraph(tx.tx, tx.run)
}

func loadBlockerGraph(q queryer, run int64) (*pipeline.BlockerGraph, error) {
	rows, err := q.Query(`SELECT t.id, t.step,
			COUNT(v.seq),
			COALESCE((SELECT v2.outcome = '' FROM visits v2 WHERE v2.run = t.run AND v2.task = t.id ORDER BY v2.seq DESC LIMIT 1), 0)
		FROM tasks t
		LEFT JOIN visits v ON v.run = t.run AND v.task = t.id
		WHERE t.run = ?
		GROUP BY t.id, t.step`, run)
	if err != nil {
		return nil, err
	}
	tasks := map[string]*pipeline.TaskStatus{}
	for rows.Next() {
		var id string
		var hasOpen int
		s := &pipeline.TaskStatus{}
		if err := rows.Scan(&id, &s.Step, &s.VisitCount, &hasOpen); err != nil {
			rows.Close()
			return nil, err
		}
		s.HasOpen = hasOpen != 0
		tasks[id] = s
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = q.Query("SELECT task, blocker FROM task_blockers WHERE run = ? ORDER BY task, blocker", run)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var taskID, blocker string
		if err := rows.Scan(&taskID, &blocker); err != nil {
			rows.Close()
			return nil, err
		}
		if s := tasks[taskID]; s != nil {
			s.Blockers = append(s.Blockers, blocker)
		}
	}
	rows.Close()
	return &pipeline.BlockerGraph{Tasks: tasks}, rows.Err()
}

func loadState(q queryer, run int64) (*pipeline.State, error) {
	rows, err := q.Query(`SELECT id, step, round, workflow, workflow_file, workflow_digest, start_state, reason, sdk_version, reroute_workflow
		FROM tasks WHERE run = ?`, run)
	if err != nil {
		return nil, err
	}
	tasks := map[string]*pipeline.Task{}
	for rows.Next() {
		var id string
		t := &pipeline.Task{}
		if err := rows.Scan(&id, &t.Step, &t.Round, &t.Workflow, &t.WorkflowFile, &t.WorkflowDigest, &t.StartStep, &t.Reason, &t.SDKVersion, &t.RerouteWorkflow); err != nil {
			rows.Close()
			return nil, err
		}
		tasks[id] = t
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	type visitKey struct {
		task string
		seq  int
	}
	visitIndex := map[visitKey]int{}
	rows, err = q.Query("SELECT task, seq, step, round, entered, left_at, outcome, commit_sha, worktree FROM visits WHERE run = ? ORDER BY task, seq", run)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var taskID, entered, left string
		var seq int
		var v pipeline.Visit
		if err := rows.Scan(&taskID, &seq, &v.Step, &v.Round, &entered, &left, &v.Outcome, &v.Commit, &v.Worktree); err != nil {
			rows.Close()
			return nil, err
		}
		v.Entered, v.Left = ParseTime(entered), ParseTime(left)
		if t := tasks[taskID]; t != nil {
			visitIndex[visitKey{taskID, seq}] = len(t.Visits)
			t.Visits = append(t.Visits, v)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = q.Query("SELECT task, visit_seq, from_state, transition_idx, to_state FROM visit_edges WHERE run = ? ORDER BY task, visit_seq, edge_seq", run)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var taskID string
		var visitSeq int
		var e pipeline.VisitEdge
		if err := rows.Scan(&taskID, &visitSeq, &e.From, &e.TransitionIdx, &e.To); err != nil {
			rows.Close()
			return nil, err
		}
		if t := tasks[taskID]; t != nil {
			if idx, ok := visitIndex[visitKey{taskID, visitSeq}]; ok {
				t.Visits[idx].Edges = append(t.Visits[idx].Edges, e)
			}
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	type briefKey struct {
		task     string
		visitSeq int
		briefSeq int
	}
	briefIndex := map[briefKey]int{}
	rows, err = q.Query(`SELECT task, visit_seq, seq, kind, parent_seq, slot, role, soul, resume_role, resume_in_workflow, interactive
		FROM visit_briefs WHERE run = ? ORDER BY task, visit_seq, seq`, run)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var taskID string
		var visitSeq int
		var parentSeq sql.NullInt64
		var slot, role sql.NullString
		var resumeInWorkflow, interactive int
		var b pipeline.VisitBrief
		if err := rows.Scan(&taskID, &visitSeq, &b.Seq, &b.Kind, &parentSeq, &slot, &role, &b.Soul, &b.ResumeRole, &resumeInWorkflow, &interactive); err != nil {
			rows.Close()
			return nil, err
		}
		if parentSeq.Valid {
			p := int(parentSeq.Int64)
			b.ParentSeq = &p
		}
		if slot.Valid {
			b.Slot = slot.String
		}
		if role.Valid {
			b.Role = role.String
		}
		b.ResumeInWorkflow = resumeInWorkflow != 0
		b.Interactive = interactive != 0
		if t := tasks[taskID]; t != nil {
			if vIdx, ok := visitIndex[visitKey{taskID, visitSeq}]; ok {
				briefIndex[briefKey{taskID, visitSeq, b.Seq}] = len(t.Visits[vIdx].Briefs)
				t.Visits[vIdx].Briefs = append(t.Visits[vIdx].Briefs, b)
			}
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = q.Query("SELECT task, visit_seq, brief_seq, kind, value FROM visit_brief_items WHERE run = ? ORDER BY task, visit_seq, brief_seq, seq", run)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var taskID string
		var visitSeq, briefSeq int
		var it pipeline.BriefItem
		if err := rows.Scan(&taskID, &visitSeq, &briefSeq, &it.Kind, &it.Value); err != nil {
			rows.Close()
			return nil, err
		}
		if t := tasks[taskID]; t != nil {
			if vIdx, ok := visitIndex[visitKey{taskID, visitSeq}]; ok {
				if bIdx, ok := briefIndex[briefKey{taskID, visitSeq, briefSeq}]; ok {
					t.Visits[vIdx].Briefs[bIdx].Items = append(t.Visits[vIdx].Briefs[bIdx].Items, it)
				}
			}
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = q.Query(`SELECT task, visit_seq, slot, seq, attempt, role, model, brief_path, answer_path, outcome, reason, reroute_workflow, superseded, reported_at
		FROM launch_reports WHERE run = ? ORDER BY task, visit_seq, seq, slot`, run)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var taskID, reportedAt string
		var visitSeq, superseded int
		var lr pipeline.LaunchReport
		if err := rows.Scan(&taskID, &visitSeq, &lr.Slot, &lr.Seq, &lr.Attempt, &lr.Role, &lr.Model, &lr.BriefPath, &lr.AnswerPath, &lr.Outcome, &lr.Reason, &lr.RerouteWorkflow, &superseded, &reportedAt); err != nil {
			rows.Close()
			return nil, err
		}
		lr.Superseded = superseded != 0
		lr.ReportedAt = ParseTime(reportedAt)
		if t := tasks[taskID]; t != nil {
			if vIdx, ok := visitIndex[visitKey{taskID, visitSeq}]; ok {
				t.Visits[vIdx].Reports = append(t.Visits[vIdx].Reports, lr)
			}
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = q.Query("SELECT task, blocker FROM task_blockers WHERE run = ? ORDER BY task, blocker", run)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var taskID, blocker string
		if err := rows.Scan(&taskID, &blocker); err != nil {
			rows.Close()
			return nil, err
		}
		if t := tasks[taskID]; t != nil {
			t.Blockers = append(t.Blockers, blocker)
		}
	}
	rows.Close()
	return pipeline.NewState(tasks), rows.Err()
}

// TaskSnapshot loads the frozen workflow modules and Graph stored for task.
func (r *Reader) TaskSnapshot(run int64, task string) (*workflow.Snapshot, error) {
	snap := &workflow.Snapshot{
		Modules: map[string]string{},
		Graph: workflow.Graph{
			Steps:       map[string]workflow.StepSpec{},
			Transitions: map[string][]workflow.TransitionSpec{},
		},
	}
	var hasWorktree int
	if err := r.db.QueryRow(`SELECT workflow, workflow_file, workflow_digest, start_state, sdk_version, has_worktree, entry_key
		FROM tasks WHERE run = ? AND id = ?`, run, task).Scan(
		&snap.Name, &snap.EntryFile, &snap.Digest, &snap.Graph.StartStep, &snap.SDKVersion, &hasWorktree, &snap.EntryKey); err != nil {
		return nil, err
	}
	snap.Graph.Name = snap.Name
	snap.Graph.HasWorktree = hasWorktree != 0

	rows, err := r.db.Query("SELECT path, content FROM task_workflow_modules WHERE run = ? AND task = ?", run, task)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var p, c string
		if err := rows.Scan(&p, &c); err != nil {
			rows.Close()
			return nil, err
		}
		snap.Modules[p] = c
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = r.db.Query("SELECT name, parent, kind, initial_state FROM task_states WHERE run = ? AND task = ? ORDER BY seq", run, task)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var st workflow.StepSpec
		var kind string
		if err := rows.Scan(&st.Name, &st.Parent, &kind, &st.StartStep); err != nil {
			rows.Close()
			return nil, err
		}
		st.Kind = workflow.StepKind(kind)
		snap.Graph.Order = append(snap.Graph.Order, st.Name)
		snap.Graph.Steps[st.Name] = st
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	type assignKey struct {
		state string
		seq   int
	}
	assignIdx := map[assignKey]int{}
	rows, err = r.db.Query("SELECT state, seq, slot, role FROM task_assignments WHERE run = ? AND task = ? ORDER BY state, seq", run, task)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var state string
		var seq int
		var a workflow.SlotSpec
		if err := rows.Scan(&state, &seq, &a.Slot, &a.Role); err != nil {
			rows.Close()
			return nil, err
		}
		st := snap.Graph.Steps[state]
		assignIdx[assignKey{state, seq}] = len(st.Slots)
		st.Slots = append(st.Slots, a)
		snap.Graph.Steps[state] = st
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = r.db.Query("SELECT state, assignment_seq, name, meaning FROM task_outcomes WHERE run = ? AND task = ? ORDER BY state, seq", run, task)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var state string
		var aSeq sql.NullInt64
		var o workflow.OutcomeSpec
		if err := rows.Scan(&state, &aSeq, &o.Name, &o.Meaning); err != nil {
			rows.Close()
			return nil, err
		}
		st := snap.Graph.Steps[state]
		if aSeq.Valid {
			if idx, ok := assignIdx[assignKey{state, int(aSeq.Int64)}]; ok {
				st.Slots[idx].Outcomes = append(st.Slots[idx].Outcomes, o)
			}
		} else {
			st.Outcomes = append(st.Outcomes, o)
		}
		snap.Graph.Steps[state] = st
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = r.db.Query("SELECT from_state, idx, to_state, outcome, label, limit_max, has_predicate FROM task_transitions WHERE run = ? AND task = ? ORDER BY from_state, idx", run, task)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var tr workflow.TransitionSpec
		var hasPred int
		if err := rows.Scan(&tr.From, &tr.Idx, &tr.To, &tr.Outcome, &tr.Label, &tr.LimitMax, &hasPred); err != nil {
			rows.Close()
			return nil, err
		}
		tr.HasPredicate = hasPred != 0
		snap.Graph.Transitions[tr.From] = append(snap.Graph.Transitions[tr.From], tr)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	return snap, rows.Err()
}

// RunTaskStates returns the stored steps and their slots for every task in run (used by report.Build).
func (r *Reader) RunTaskStates(run int64) (map[string][]workflow.StepSpec, error) {
	rows, err := r.db.Query("SELECT task, name, parent, kind, initial_state FROM task_states WHERE run = ? ORDER BY task, seq", run)
	if err != nil {
		return nil, err
	}
	out := map[string][]workflow.StepSpec{}
	type stKey struct{ task, name string }
	idxMap := map[stKey]int{}
	for rows.Next() {
		var taskID, kind string
		var st workflow.StepSpec
		if err := rows.Scan(&taskID, &st.Name, &st.Parent, &kind, &st.StartStep); err != nil {
			rows.Close()
			return nil, err
		}
		st.Kind = workflow.StepKind(kind)
		idxMap[stKey{taskID, st.Name}] = len(out[taskID])
		out[taskID] = append(out[taskID], st)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = r.db.Query("SELECT task, state, slot, role FROM task_assignments WHERE run = ? ORDER BY task, state, seq", run)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var taskID, state string
		var a workflow.SlotSpec
		if err := rows.Scan(&taskID, &state, &a.Slot, &a.Role); err != nil {
			rows.Close()
			return nil, err
		}
		if idx, ok := idxMap[stKey{taskID, state}]; ok {
			out[taskID][idx].Slots = append(out[taskID][idx].Slots, a)
		}
	}
	rows.Close()
	return out, rows.Err()
}

// SaveTask upserts the task and its visits/edges/briefs/reports without deleting historical visits.
func (tx *Tx) SaveTask(id string, t *pipeline.Task) error {
	if _, err := tx.tx.Exec(`INSERT INTO tasks (run, id, step, round, workflow, workflow_file, workflow_digest, start_state, reason, sdk_version, reroute_workflow)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (run, id) DO UPDATE SET
			step = excluded.step,
			round = excluded.round,
			reroute_workflow = excluded.reroute_workflow`,
		tx.run, id, t.Step, t.Round, t.Workflow, t.WorkflowFile, t.WorkflowDigest, t.StartStep, t.Reason, t.SDKVersion, t.RerouteWorkflow); err != nil {
		return err
	}
	return tx.upsertVisits(id, t.Visits)
}

func (tx *Tx) upsertVisits(id string, visits []pipeline.Visit) error {
	for seq, v := range visits {
		if _, err := tx.tx.Exec(`INSERT INTO visits (run, task, seq, step, round, entered, left_at, outcome, commit_sha, worktree)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (run, task, seq) DO UPDATE SET
				left_at = excluded.left_at,
				outcome = excluded.outcome,
				commit_sha = excluded.commit_sha,
				worktree = excluded.worktree`,
			tx.run, id, seq, v.Step, v.Round, FormatTime(v.Entered), FormatTime(v.Left), v.Outcome, v.Commit, v.Worktree); err != nil {
			return err
		}
		for edgeSeq, e := range v.Edges {
			if _, err := tx.tx.Exec(`INSERT INTO visit_edges (run, task, visit_seq, edge_seq, from_state, transition_idx, to_state)
				VALUES (?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT (run, task, visit_seq, edge_seq) DO NOTHING`,
				tx.run, id, seq, edgeSeq, e.From, e.TransitionIdx, e.To); err != nil {
				return err
			}
		}
		// Insert visit_briefs parent-first (helpers reference their parent_seq).
		for _, b := range v.Briefs {
			var parentSeq any
			if b.ParentSeq != nil {
				parentSeq = *b.ParentSeq
			}
			var slot, role any
			if b.Slot != "" {
				slot = b.Slot
			}
			if b.Role != "" {
				role = b.Role
			}
			if _, err := tx.tx.Exec(`INSERT INTO visit_briefs (run, task, visit_seq, seq, kind, parent_seq, slot, role, soul, resume_role, resume_in_workflow, interactive)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT (run, task, visit_seq, seq) DO NOTHING`,
				tx.run, id, seq, b.Seq, b.Kind, parentSeq, slot, role, b.Soul, b.ResumeRole, boolInt(b.ResumeInWorkflow), boolInt(b.Interactive)); err != nil {
				return err
			}
			for itemSeq, it := range b.Items {
				if _, err := tx.tx.Exec(`INSERT INTO visit_brief_items (run, task, visit_seq, brief_seq, seq, kind, value)
					VALUES (?, ?, ?, ?, ?, ?, ?)
					ON CONFLICT (run, task, visit_seq, brief_seq, seq) DO NOTHING`,
					tx.run, id, seq, b.Seq, itemSeq, it.Kind, it.Value); err != nil {
					return err
				}
			}
		}
		for _, lr := range v.Reports {
			if err := tx.UpsertLaunchReport(id, seq, lr); err != nil {
				return err
			}
		}
	}
	return nil
}

// CurrentVisit loads the task's currently open (last) visit, including its briefs and launch reports,
// inside the active transaction. Returns (0, nil, nil) when the task has no open visit.
func (tx *Tx) CurrentVisit(id string) (int, *pipeline.Visit, error) {
	var seq int
	var entered, left string
	var v pipeline.Visit
	err := tx.tx.QueryRow(`SELECT seq, step, round, entered, left_at, outcome, commit_sha, worktree
		FROM visits WHERE run = ? AND task = ? ORDER BY seq DESC LIMIT 1`, tx.run, id).Scan(
		&seq, &v.Step, &v.Round, &entered, &left, &v.Outcome, &v.Commit, &v.Worktree)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil, nil
	}
	if err != nil {
		return 0, nil, err
	}
	if v.Outcome != "" {
		return 0, nil, nil
	}
	v.Entered, v.Left = ParseTime(entered), ParseTime(left)

	briefIdx := map[int]int{}
	rows, err := tx.tx.Query(`SELECT seq, kind, parent_seq, slot, role, soul, resume_role, resume_in_workflow, interactive
		FROM visit_briefs WHERE run = ? AND task = ? AND visit_seq = ? ORDER BY seq`, tx.run, id, seq)
	if err != nil {
		return 0, nil, err
	}
	for rows.Next() {
		var parentSeq sql.NullInt64
		var slot, role sql.NullString
		var resumeInWorkflow, interactive int
		var b pipeline.VisitBrief
		if err := rows.Scan(&b.Seq, &b.Kind, &parentSeq, &slot, &role, &b.Soul, &b.ResumeRole, &resumeInWorkflow, &interactive); err != nil {
			rows.Close()
			return 0, nil, err
		}
		if parentSeq.Valid {
			p := int(parentSeq.Int64)
			b.ParentSeq = &p
		}
		if slot.Valid {
			b.Slot = slot.String
		}
		if role.Valid {
			b.Role = role.String
		}
		b.ResumeInWorkflow = resumeInWorkflow != 0
		b.Interactive = interactive != 0
		briefIdx[b.Seq] = len(v.Briefs)
		v.Briefs = append(v.Briefs, b)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, nil, err
	}

	rows, err = tx.tx.Query("SELECT brief_seq, kind, value FROM visit_brief_items WHERE run = ? AND task = ? AND visit_seq = ? ORDER BY brief_seq, seq", tx.run, id, seq)
	if err != nil {
		return 0, nil, err
	}
	for rows.Next() {
		var briefSeq int
		var it pipeline.BriefItem
		if err := rows.Scan(&briefSeq, &it.Kind, &it.Value); err != nil {
			rows.Close()
			return 0, nil, err
		}
		if idx, ok := briefIdx[briefSeq]; ok {
			v.Briefs[idx].Items = append(v.Briefs[idx].Items, it)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, nil, err
	}

	rows, err = tx.tx.Query(`SELECT slot, seq, attempt, role, model, brief_path, answer_path, outcome, reason, reroute_workflow, superseded, reported_at
		FROM launch_reports WHERE run = ? AND task = ? AND visit_seq = ? ORDER BY seq, slot`, tx.run, id, seq)
	if err != nil {
		return 0, nil, err
	}
	for rows.Next() {
		var reportedAt string
		var superseded int
		var lr pipeline.LaunchReport
		if err := rows.Scan(&lr.Slot, &lr.Seq, &lr.Attempt, &lr.Role, &lr.Model, &lr.BriefPath, &lr.AnswerPath, &lr.Outcome, &lr.Reason, &lr.RerouteWorkflow, &superseded, &reportedAt); err != nil {
			rows.Close()
			return 0, nil, err
		}
		lr.Superseded = superseded != 0
		lr.ReportedAt = ParseTime(reportedAt)
		v.Reports = append(v.Reports, lr)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, nil, err
	}
	return seq, &v, nil
}

func (tx *Tx) UpsertLaunchReport(id string, visitSeq int, lr pipeline.LaunchReport) error {
	_, err := tx.tx.Exec(`INSERT INTO launch_reports (run, task, visit_seq, slot, seq, attempt, role, model, brief_path, answer_path, outcome, reason, reroute_workflow, superseded, reported_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (run, task, visit_seq, slot, seq) DO UPDATE SET
			attempt = excluded.attempt,
			role = excluded.role,
			model = excluded.model,
			brief_path = excluded.brief_path,
			answer_path = excluded.answer_path,
			outcome = excluded.outcome,
			reason = excluded.reason,
			reroute_workflow = excluded.reroute_workflow,
			superseded = excluded.superseded,
			reported_at = excluded.reported_at`,
		tx.run, id, visitSeq, lr.Slot, lr.Seq, lr.Attempt, lr.Role, lr.Model, lr.BriefPath, lr.AnswerPath, lr.Outcome, lr.Reason, lr.RerouteWorkflow, boolInt(lr.Superseded), FormatTime(lr.ReportedAt))
	return err
}

// RecordLaunchReport stores lr on (id, visitSeq) inside the active transaction.
// When lr.Seq <= 0, it allocates the next monotonic seq for (visitSeq, lr.Slot)
// from launch_reports before upserting and returns the stored seq.
func (tx *Tx) RecordLaunchReport(id string, visitSeq int, lr pipeline.LaunchReport) (int, error) {
	if lr.Seq <= 0 {
		if err := tx.tx.QueryRow(`SELECT COALESCE(MAX(seq), 0) + 1
			FROM launch_reports WHERE run = ? AND task = ? AND visit_seq = ? AND slot = ?`,
			tx.run, id, visitSeq, lr.Slot).Scan(&lr.Seq); err != nil {
			return 0, err
		}
	}
	if err := tx.UpsertLaunchReport(id, visitSeq, lr); err != nil {
		return 0, err
	}
	return lr.Seq, nil
}

// addBlockers does not validate: blockers must already have passed the pipeline.BlockerGraph checks.
func (tx *Tx) addBlockers(id string, blockers []string) error {
	for _, b := range blockers {
		if _, err := tx.tx.Exec(`INSERT INTO task_blockers (run, task, blocker) VALUES (?, ?, ?)
			ON CONFLICT (run, task, blocker) DO NOTHING`, tx.run, id, b); err != nil {
			return err
		}
	}
	return nil
}

// BlockTask adds blockers to a task that has not started.
func (tx *Tx) BlockTask(id string, blockers []string) error {
	g, err := tx.BlockerGraph()
	if err != nil {
		return err
	}
	clean, err := g.CheckBlock(id, blockers)
	if err != nil {
		return err
	}
	return tx.addBlockers(id, clean)
}

// StartTask stores t, which entered its start step, when the task has not started and all its blockers have ended.
func (tx *Tx) StartTask(id string, t *pipeline.Task) error {
	g, err := tx.BlockerGraph()
	if err != nil {
		return err
	}
	if err := g.CheckStart(id); err != nil {
		return err
	}
	return tx.SaveTask(id, t)
}

// CreateTask stores a new task with its visits and blockers, plus any non-nil snapshot and values.
// It refuses an ID the run already has and blockers that do not exist or close a dependency cycle.
func (tx *Tx) CreateTask(id string, t *pipeline.Task, snap *workflow.Snapshot, values []byte) error {
	var hasWorktree bool
	var entryKey string
	if snap != nil {
		hasWorktree = snap.Graph.HasWorktree
		entryKey = snap.EntryKey
	}
	res, err := tx.tx.Exec(`INSERT INTO tasks (run, id, step, round, workflow, workflow_file, workflow_digest, start_state, reason, sdk_version, reroute_workflow, has_worktree, entry_key)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (run, id) DO NOTHING`,
		tx.run, id, t.Step, t.Round, t.Workflow, t.WorkflowFile, t.WorkflowDigest, t.StartStep, t.Reason, t.SDKVersion, t.RerouteWorkflow, boolInt(hasWorktree), entryKey)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return fmt.Errorf("task %s exists", id)
	}
	if snap != nil {
		if err := tx.insertSnapshot(id, snap); err != nil {
			return err
		}
	}
	if err := tx.upsertVisits(id, t.Visits); err != nil {
		return err
	}
	if len(t.Blockers) > 0 {
		g, err := tx.BlockerGraph()
		if err != nil {
			return err
		}
		clean, err := g.CheckBlockers(id, t.Blockers)
		if err != nil {
			return err
		}
		if err := tx.addBlockers(id, clean); err != nil {
			return err
		}
	}
	if values == nil {
		return nil
	}
	return tx.SetValues(id, values)
}

func (tx *Tx) insertSnapshot(id string, snap *workflow.Snapshot) error {
	for _, p := range slices.Sorted(maps.Keys(snap.Modules)) {
		if _, err := tx.tx.Exec("INSERT INTO task_workflow_modules (run, task, path, content) VALUES (?, ?, ?, ?)",
			tx.run, id, p, snap.Modules[p]); err != nil {
			return err
		}
	}
	order := snap.Graph.Order
	if len(order) == 0 {
		order = slices.Sorted(maps.Keys(snap.Graph.Steps))
	}
	for seq, name := range order {
		st, ok := snap.Graph.Steps[name]
		if !ok {
			continue
		}
		if _, err := tx.tx.Exec(`INSERT INTO task_states (run, task, name, parent, kind, initial_state, seq)
			VALUES (?, ?, ?, ?, ?, ?, ?)`,
			tx.run, id, st.Name, st.Parent, string(st.Kind), st.StartStep, seq); err != nil {
			return err
		}
		outcomeSeq := 0
		for aSeq, a := range st.Slots {
			if _, err := tx.tx.Exec(`INSERT INTO task_assignments (run, task, state, seq, slot, role)
				VALUES (?, ?, ?, ?, ?, ?)`,
				tx.run, id, st.Name, aSeq, a.Slot, a.Role); err != nil {
				return err
			}
			for _, o := range a.Outcomes {
				if _, err := tx.tx.Exec(`INSERT INTO task_outcomes (run, task, state, seq, assignment_seq, name, meaning)
					VALUES (?, ?, ?, ?, ?, ?, ?)`,
					tx.run, id, st.Name, outcomeSeq, aSeq, o.Name, o.Meaning); err != nil {
					return err
				}
				outcomeSeq++
			}
		}
		for _, o := range st.Outcomes {
			if _, err := tx.tx.Exec(`INSERT INTO task_outcomes (run, task, state, seq, assignment_seq, name, meaning)
				VALUES (?, ?, ?, ?, NULL, ?, ?)`,
				tx.run, id, st.Name, outcomeSeq, o.Name, o.Meaning); err != nil {
				return err
			}
			outcomeSeq++
		}
	}
	for _, from := range slices.Sorted(maps.Keys(snap.Graph.Transitions)) {
		for _, tr := range snap.Graph.Transitions[from] {
			if _, err := tx.tx.Exec(`INSERT INTO task_transitions (run, task, from_state, idx, to_state, outcome, label, limit_max, has_predicate)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				tx.run, id, tr.From, tr.Idx, tr.To, tr.Outcome, tr.Label, tr.LimitMax, boolInt(tr.HasPredicate)); err != nil {
				return err
			}
		}
	}
	return nil
}

// DeleteTask deletes a task that blocks no other task and has not left its start step.
func (tx *Tx) DeleteTask(id string) error {
	g, err := tx.BlockerGraph()
	if err != nil {
		return err
	}
	if err := g.CheckDelete(id); err != nil {
		return err
	}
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

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
