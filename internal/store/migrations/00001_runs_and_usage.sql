-- IF NOT EXISTS: a database lgtm made before goose already has these tables.
-- +goose Up
CREATE TABLE IF NOT EXISTS runs (
  id      INTEGER PRIMARY KEY,
  repo    TEXT NOT NULL UNIQUE,
  started TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS tasks (
  run       INTEGER NOT NULL REFERENCES runs(id),
  id        TEXT NOT NULL,
  step      TEXT NOT NULL,
  round     INTEGER NOT NULL,
  from_step TEXT NOT NULL,
  PRIMARY KEY (run, id)
);
CREATE TABLE IF NOT EXISTS visits (
  run     INTEGER NOT NULL,
  task    TEXT NOT NULL,
  seq     INTEGER NOT NULL,
  step    TEXT NOT NULL,
  round   INTEGER NOT NULL,
  entered TEXT NOT NULL,
  left_at TEXT NOT NULL,
  outcome TEXT NOT NULL,
  PRIMARY KEY (run, task, seq),
  FOREIGN KEY (run, task) REFERENCES tasks(run, id)
);
CREATE TABLE IF NOT EXISTS calls (
  id      INTEGER PRIMARY KEY,
  run     INTEGER NOT NULL REFERENCES runs(id),
  time    TEXT NOT NULL,
  command TEXT NOT NULL,
  task    TEXT NOT NULL,
  driver  TEXT NOT NULL,
  session TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS events (
  id      INTEGER PRIMARY KEY,
  time    TEXT NOT NULL,
  driver  TEXT NOT NULL,
  payload BLOB NOT NULL,
  run     INTEGER NOT NULL REFERENCES runs(id),
  event   TEXT NOT NULL,
  session TEXT NOT NULL,
  journal TEXT NOT NULL,
  cwd     TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS sessions (
  journal    TEXT PRIMARY KEY,
  driver     TEXT NOT NULL,
  run        INTEGER NOT NULL REFERENCES runs(id),
  id         TEXT NOT NULL DEFAULT '',
  parent     TEXT NOT NULL DEFAULT '',
  prompt     TEXT NOT NULL DEFAULT '',
  first      TEXT NOT NULL DEFAULT '',
  last       TEXT NOT NULL DEFAULT '',
  next       INTEGER NOT NULL DEFAULT 0,
  unrecorded TEXT NOT NULL DEFAULT '',
  error      TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS requests (
  journal        TEXT NOT NULL REFERENCES sessions(journal),
  id             TEXT NOT NULL,
  time           TEXT NOT NULL,
  model          TEXT NOT NULL,
  input          INTEGER NOT NULL,
  output         INTEGER NOT NULL,
  cache_read     INTEGER NOT NULL,
  cache_write    INTEGER NOT NULL,
  cache_write_1h INTEGER NOT NULL,
  reasoning      INTEGER NOT NULL,
  cost           REAL,
  PRIMARY KEY (journal, id)
);
CREATE TABLE IF NOT EXISTS prompts (
  journal TEXT NOT NULL REFERENCES sessions(journal),
  time    TEXT NOT NULL,
  PRIMARY KEY (journal, time)
);
CREATE INDEX IF NOT EXISTS events_run ON events(run, driver);
CREATE INDEX IF NOT EXISTS sessions_run ON sessions(run);
