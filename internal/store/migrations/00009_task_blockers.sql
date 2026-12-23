-- +goose Up
CREATE TABLE task_blockers (
  run     INTEGER NOT NULL,
  task    TEXT NOT NULL,
  blocker TEXT NOT NULL,
  PRIMARY KEY (run, task, blocker),
  CHECK (task != blocker),
  FOREIGN KEY (run, task) REFERENCES tasks(run, id) ON DELETE CASCADE,
  FOREIGN KEY (run, blocker) REFERENCES tasks(run, id) ON DELETE RESTRICT
);
CREATE INDEX task_blockers_blocker ON task_blockers(run, blocker);
