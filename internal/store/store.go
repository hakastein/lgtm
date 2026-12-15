package store

import (
	"context"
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

// Reader runs the queries of the database and no write: a command that only reads holds a Reader, so a write in it
// does not compile.
type Reader struct {
	db *sql.DB
}

// Close closes the database.
func (r *Reader) Close() error { return r.db.Close() }

// DB is the database with its writes, over the queries of its Reader.
type DB struct {
	*Reader
	*sql.DB
	Path string
}

// Close closes the database.
func (db *DB) Close() error { return db.DB.Close() }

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
	return &DB{Reader: &Reader{db: db}, DB: db, Path: path}, nil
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
