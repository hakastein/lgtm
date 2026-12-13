package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	_ "modernc.org/sqlite"
)

const version = 2

const schema = `
CREATE TABLE runs (
  id      INTEGER PRIMARY KEY,
  repo    TEXT NOT NULL UNIQUE,
  started TEXT NOT NULL
);
CREATE TABLE tasks (
  run       INTEGER NOT NULL REFERENCES runs(id),
  id        TEXT NOT NULL,
  step      TEXT NOT NULL,
  round     INTEGER NOT NULL,
  from_step TEXT NOT NULL,
  PRIMARY KEY (run, id)
);
CREATE TABLE visits (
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
CREATE TABLE calls (
  id      INTEGER PRIMARY KEY,
  run     INTEGER NOT NULL REFERENCES runs(id),
  time    TEXT NOT NULL,
  command TEXT NOT NULL,
  task    TEXT NOT NULL,
  driver  TEXT NOT NULL,
  session TEXT NOT NULL
);
CREATE TABLE events (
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
CREATE TABLE sessions (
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
CREATE TABLE requests (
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
CREATE TABLE prompts (
  journal TEXT NOT NULL REFERENCES sessions(journal),
  time    TEXT NOT NULL,
  PRIMARY KEY (journal, time)
);
CREATE TABLE settings_values (
  run   INTEGER NOT NULL REFERENCES runs(id),
  task  TEXT NOT NULL,
  doc   TEXT NOT NULL,
  PRIMARY KEY (run, task)
);
CREATE TABLE subscriptions (
  driver  TEXT PRIMARY KEY,
  checked TEXT NOT NULL,
  limits  TEXT NOT NULL,
  error   TEXT NOT NULL
);
CREATE INDEX events_run ON events(run, driver);
CREATE INDEX sessions_run ON sessions(run);
`

// Fixed-width UTC: the text sorts as the time.
const TimeFormat = "2006-01-02T15:04:05.000Z"

func FormatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(TimeFormat)
}

func ParseTime(s string) time.Time {
	t, _ := time.Parse(TimeFormat, s)
	return t
}

type DB struct {
	*sql.DB
	Path string
}

func Path() (string, error) {
	dir := os.Getenv("XDG_DATA_HOME")
	if dir == "" && runtime.GOOS == "windows" {
		if dir = os.Getenv("LocalAppData"); dir == "" {
			return "", errors.New("%LocalAppData% is not set")
		}
	}
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(dir, "lgtm", "lgtm.db"), nil
}

func Open(path string) (*DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_txlock=immediate")
	if err != nil {
		return nil, err
	}
	var v int
	if err := db.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		db.Close()
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	switch v {
	case version:
	case 0:
		if err := create(db); err != nil {
			db.Close()
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	default:
		db.Close()
		return nil, fmt.Errorf("%s has schema version %d, this lgtm writes version %d: remove the file", path, v, version)
	}
	return &DB{DB: db, Path: path}, nil
}

func create(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var v int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	if v == version {
		return nil
	}
	if _, err := tx.Exec(schema); err != nil {
		return err
	}
	if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", version)); err != nil {
		return err
	}
	return tx.Commit()
}

func (db *DB) RunRepo(run int64) (string, error) {
	var repo string
	return repo, db.QueryRow("SELECT repo FROM runs WHERE id = ?", run).Scan(&repo)
}

func (db *DB) Run(repo string) (int64, error) {
	var id int64
	err := db.QueryRow("SELECT id FROM runs WHERE repo = ?", repo).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

func (db *DB) StartRun(repo string, now time.Time) (int64, error) {
	if _, err := db.Exec("INSERT OR IGNORE INTO runs (repo, started) VALUES (?, ?)", repo, FormatTime(now)); err != nil {
		return 0, err
	}
	return db.Run(repo)
}

func (db *DB) Call(run int64, now time.Time, command, task, driver, session string) error {
	_, err := db.Exec("INSERT INTO calls (run, time, command, task, driver, session) VALUES (?, ?, ?, ?, ?, ?)",
		run, FormatTime(now), command, task, driver, session)
	return err
}
