-- +goose Up
ALTER TABLE calls ADD COLUMN actor TEXT NOT NULL DEFAULT 'orchestrator';

ALTER TABLE tasks ADD COLUMN workflow TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN workflow_file TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN workflow_digest TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN start_state TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN reason TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN sdk_version INTEGER NOT NULL DEFAULT 0;
ALTER TABLE tasks ADD COLUMN reroute_workflow TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN has_worktree INTEGER NOT NULL DEFAULT 0;
ALTER TABLE tasks ADD COLUMN entry_key TEXT NOT NULL DEFAULT '';

ALTER TABLE visits ADD COLUMN worktree TEXT NOT NULL DEFAULT '';

CREATE TABLE task_workflow_modules (
  run     INTEGER NOT NULL,
  task    TEXT NOT NULL,
  path    TEXT NOT NULL,
  content TEXT NOT NULL,
  PRIMARY KEY (run, task, path),
  FOREIGN KEY (run, task) REFERENCES tasks(run, id) ON DELETE CASCADE
);

CREATE TABLE task_states (
  run           INTEGER NOT NULL,
  task          TEXT NOT NULL,
  name          TEXT NOT NULL,
  parent        TEXT NOT NULL DEFAULT '',
  kind          TEXT NOT NULL,
  initial_state TEXT NOT NULL DEFAULT '',
  seq           INTEGER NOT NULL,
  PRIMARY KEY (run, task, name),
  FOREIGN KEY (run, task) REFERENCES tasks(run, id) ON DELETE CASCADE
);

CREATE TABLE task_assignments (
  run   INTEGER NOT NULL,
  task  TEXT NOT NULL,
  state TEXT NOT NULL,
  seq   INTEGER NOT NULL,
  slot  TEXT NOT NULL,
  role  TEXT NOT NULL,
  PRIMARY KEY (run, task, state, seq),
  FOREIGN KEY (run, task, state) REFERENCES task_states(run, task, name) ON DELETE CASCADE
);

CREATE TABLE task_outcomes (
  run            INTEGER NOT NULL,
  task           TEXT NOT NULL,
  state          TEXT NOT NULL,
  seq            INTEGER NOT NULL,
  assignment_seq INTEGER NULL,
  name           TEXT NOT NULL,
  meaning        TEXT NOT NULL,
  PRIMARY KEY (run, task, state, seq),
  FOREIGN KEY (run, task, state) REFERENCES task_states(run, task, name) ON DELETE CASCADE,
  FOREIGN KEY (run, task, state, assignment_seq) REFERENCES task_assignments(run, task, state, seq) ON DELETE CASCADE
);

CREATE TABLE task_transitions (
  run           INTEGER NOT NULL,
  task          TEXT NOT NULL,
  from_state    TEXT NOT NULL,
  idx           INTEGER NOT NULL,
  to_state      TEXT NOT NULL,
  outcome       TEXT NOT NULL DEFAULT '',
  label         TEXT NOT NULL DEFAULT '',
  limit_max     INTEGER NOT NULL DEFAULT 0,
  has_predicate INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (run, task, from_state, idx),
  FOREIGN KEY (run, task, from_state) REFERENCES task_states(run, task, name) ON DELETE CASCADE
);

CREATE TABLE task_checks (
  run     INTEGER NOT NULL,
  task    TEXT NOT NULL,
  seq     INTEGER NOT NULL,
  name    TEXT NOT NULL,
  program TEXT NOT NULL,
  PRIMARY KEY (run, task, seq),
  FOREIGN KEY (run, task) REFERENCES tasks(run, id) ON DELETE CASCADE
);

CREATE TABLE task_check_args (
  run       INTEGER NOT NULL,
  task      TEXT NOT NULL,
  check_seq INTEGER NOT NULL,
  arg_seq   INTEGER NOT NULL,
  arg       TEXT NOT NULL,
  PRIMARY KEY (run, task, check_seq, arg_seq),
  FOREIGN KEY (run, task, check_seq) REFERENCES task_checks(run, task, seq) ON DELETE CASCADE
);

CREATE TABLE task_data (
  run   INTEGER NOT NULL,
  task  TEXT NOT NULL,
  key   TEXT NOT NULL,
  value TEXT NOT NULL,
  PRIMARY KEY (run, task, key),
  FOREIGN KEY (run, task) REFERENCES tasks(run, id) ON DELETE CASCADE
);

CREATE TABLE visit_edges (
  run            INTEGER NOT NULL,
  task           TEXT NOT NULL,
  visit_seq      INTEGER NOT NULL,
  edge_seq       INTEGER NOT NULL,
  from_state     TEXT NOT NULL,
  transition_idx INTEGER NOT NULL,
  to_state       TEXT NOT NULL,
  PRIMARY KEY (run, task, visit_seq, edge_seq),
  FOREIGN KEY (run, task, visit_seq) REFERENCES visits(run, task, seq) ON DELETE CASCADE
);

CREATE TABLE visit_briefs (
  run               INTEGER NOT NULL,
  task              TEXT NOT NULL,
  visit_seq         INTEGER NOT NULL,
  seq               INTEGER NOT NULL,
  kind              TEXT NOT NULL,
  parent_seq        INTEGER NULL,
  slot              TEXT NULL,
  role              TEXT NULL,
  soul              TEXT NOT NULL DEFAULT '',
  command           TEXT NOT NULL DEFAULT '',
  keep              INTEGER NOT NULL DEFAULT 0,
  continue_role     TEXT NOT NULL DEFAULT '',
  continue_in_group INTEGER NOT NULL DEFAULT 0,
  continues_path    TEXT NOT NULL DEFAULT '',
  interactive       INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (run, task, visit_seq, seq),
  FOREIGN KEY (run, task, visit_seq) REFERENCES visits(run, task, seq) ON DELETE CASCADE,
  FOREIGN KEY (run, task, visit_seq, parent_seq) REFERENCES visit_briefs(run, task, visit_seq, seq) ON DELETE CASCADE
);

CREATE TABLE visit_brief_items (
  run       INTEGER NOT NULL,
  task      TEXT NOT NULL,
  visit_seq INTEGER NOT NULL,
  brief_seq INTEGER NOT NULL,
  seq       INTEGER NOT NULL,
  kind      TEXT NOT NULL,
  value     TEXT NOT NULL,
  PRIMARY KEY (run, task, visit_seq, brief_seq, seq),
  FOREIGN KEY (run, task, visit_seq, brief_seq) REFERENCES visit_briefs(run, task, visit_seq, seq) ON DELETE CASCADE
);

CREATE TABLE launch_reports (
  run              INTEGER NOT NULL,
  task             TEXT NOT NULL,
  visit_seq        INTEGER NOT NULL,
  slot             TEXT NOT NULL,
  seq              INTEGER NOT NULL,
  attempt          INTEGER NOT NULL,
  role             TEXT NOT NULL,
  model            TEXT NOT NULL DEFAULT '',
  brief_path       TEXT NOT NULL DEFAULT '',
  answer_path      TEXT NOT NULL DEFAULT '',
  outcome          TEXT NOT NULL DEFAULT '',
  reason           TEXT NOT NULL DEFAULT '',
  reroute_workflow TEXT NOT NULL DEFAULT '',
  superseded       INTEGER NOT NULL DEFAULT 0,
  reported_at      TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (run, task, visit_seq, slot, seq),
  FOREIGN KEY (run, task, visit_seq) REFERENCES visits(run, task, seq) ON DELETE CASCADE
);
