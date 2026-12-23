package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/gofrs/flock"
	"github.com/pressly/goose/v3"
	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrations embed.FS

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

// Reader runs the queries of the database and no write.
type Reader struct {
	db *sql.DB
}

// Cache is the database as a command that only reads or records holds it: the queries of its Reader and the writes
// of recorders and caches, without a change of a run's state or a run start.
type Cache struct {
	*Reader
	Path string
}

func (c *Cache) Close() error {
	return c.db.Close()
}

// DB is the database with all its writes: Change and StartRun over a Cache.
type DB struct {
	*Cache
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
	if err := migrate(db, path); err != nil {
		db.Close()
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &DB{Cache: &Cache{Reader: &Reader{db: db}, Path: path}}, nil
}

func migrate(db *sql.DB, path string) error {
	lock := flock.New(path + ".migrate.lock")
	if err := lock.Lock(); err != nil {
		return err
	}
	defer lock.Unlock()
	dir, err := fs.Sub(migrations, "migrations")
	if err != nil {
		return err
	}
	p, err := goose.NewProvider(goose.DialectSQLite3, db, dir)
	if err != nil {
		return err
	}
	ctx := context.Background()
	current, last, err := p.GetVersions(ctx)
	if err != nil {
		return err
	}
	if current > last {
		return fmt.Errorf("schema version %d is newer than this LGTM knows (%d): update LGTM", current, last)
	}
	_, err = p.Up(ctx)
	return err
}

func (r *Reader) RunRepo(run int64) (string, error) {
	var repo string
	return repo, r.db.QueryRow("SELECT repo FROM runs WHERE id = ?", run).Scan(&repo)
}

func (r *Reader) Run(repo string) (int64, error) {
	var id int64
	err := r.db.QueryRow("SELECT id FROM runs WHERE repo = ?", repo).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

const (
	ActorOrchestrator = "orchestrator"
	ActorAgent        = "agent"
)

// Call is a call of a changing command, as the calls of a run record it.
type Call struct {
	Time    time.Time
	Command string
	// Task is the task the command names; empty when it names none.
	Task string
	// Driver and Session name the harness session that called; empty outside one.
	Driver, Session string
	// Actor is ActorOrchestrator or ActorAgent; empty defaults to ActorOrchestrator.
	Actor string
}

// StartRun starts the run of the repository when it has none, with the call's time as its start, and records the call
// in the same transaction. It returns the run, new or found.
func (db *DB) StartRun(repo string, call Call) (int64, error) {
	tx, err := db.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("INSERT OR IGNORE INTO runs (repo, started) VALUES (?, ?)", repo, FormatTime(call.Time)); err != nil {
		return 0, err
	}
	var run int64
	if err := tx.QueryRow("SELECT id FROM runs WHERE repo = ?", repo).Scan(&run); err != nil {
		return 0, err
	}
	if err := insertCall(tx, run, call); err != nil {
		return 0, err
	}
	return run, tx.Commit()
}

// TaskLockPath returns the per-task lock file path under the database directory.
// Hashing id avoids case-folding collisions and reserved filenames across platforms.
func TaskLockPath(dbPath string, run int64, id string) string {
	sum := sha256.Sum256([]byte(id))
	return filepath.Join(filepath.Dir(dbPath), "locks", fmt.Sprintf("%d-%x.lock", run, sum[:16]))
}

// LockTask serializes per-task lifecycle commands across processes without holding SQLite's write lock.
// Acquire LockTask strictly before DB.Change; lock files are never unlinked on unlock.
func (db *DB) LockTask(run int64, id string) (func() error, error) {
	path := TaskLockPath(db.Path, run, id)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	lock := flock.New(path)
	if err := lock.Lock(); err != nil {
		return nil, err
	}
	return lock.Unlock, nil
}

// Tx is a change of the state of a run. Only Change makes one, and it records the change's call before it commits,
// so a change without its call does not compile.
type Tx struct {
	tx  *sql.Tx
	run int64
}

// Change runs do on a Tx of the run and records the call; both commit together or not at all. do writes through its
// Tx only: a query on db inside it runs on another connection and does not see the change.
func (db *DB) Change(run int64, call Call, do func(*Tx) error) error {
	tx, err := db.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := do(&Tx{tx: tx, run: run}); err != nil {
		return err
	}
	if err := insertCall(tx, run, call); err != nil {
		return err
	}
	return tx.Commit()
}

func insertCall(tx *sql.Tx, run int64, call Call) error {
	actor := call.Actor
	if actor == "" {
		actor = ActorOrchestrator
	}
	_, err := tx.Exec("INSERT INTO calls (run, time, command, task, driver, session, actor) VALUES (?, ?, ?, ?, ?, ?, ?)",
		run, FormatTime(call.Time), call.Command, call.Task, call.Driver, call.Session, actor)
	return err
}
