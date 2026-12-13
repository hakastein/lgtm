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
	if err := migrate(db, path); err != nil {
		db.Close()
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &DB{DB: db, Path: path}, nil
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
		return fmt.Errorf("schema version %d is newer than this lgtm knows (%d): update lgtm", current, last)
	}
	_, err = p.Up(ctx)
	return err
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
