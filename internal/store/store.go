// Package store is halcyon's single store (career-store): one SQLite file inside the repository, a
// revision moved by triggers, an append-only log, immutable content-addressed documents, and a
// deterministic dump.
//
// Every write goes through Store.Write, which runs one IMMEDIATE transaction and appends one log row
// naming the actor of the entry point. Nothing else in halcyon opens a write transaction.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"halcyon/internal/canonical"

	_ "modernc.org/sqlite" // registers the "sqlite" driver
)

// Actor is the entry point a change came through.
type Actor string

const (
	ActorCLI       Actor = "cli"
	ActorMCP       Actor = "mcp"
	ActorUI        Actor = "ui"
	ActorBatch     Actor = "batch"
	ActorMigration Actor = "migration"
)

// Valid reports whether a is one of the five actors the log accepts.
func (a Actor) Valid() bool {
	switch a {
	case ActorCLI, ActorMCP, ActorUI, ActorBatch, ActorMigration:
		return true
	}
	return false
}

// Store is an open store file.
type Store struct {
	DB   *sql.DB
	Path string
	// Now is the clock used for log rows and timestamps; tests replace it.
	Now func() time.Time
}

// ErrNoStore means the store file does not exist yet (run `halcyon init`).
var ErrNoStore = errors.New("no store: run `halcyon init` first")

// DefaultPath is the store file inside a repository root (D7: inside the repo, gitignored).
func DefaultPath(root string) string { return filepath.Join(root, ".halcyon", "halcyon.db") }

// Init creates the store file with the current schema; it is a no-op on an existing store apart from
// running pending migrations.
func Init(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	return open(path)
}

// Open opens an existing store, running pending schema migrations first.
func Open(path string) (*Store, error) {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil, ErrNoStore
	}
	return open(path)
}

// OpenMemory opens a private in-memory store, for tests.
func OpenMemory() (*Store, error) {
	return openDSN(":memory:", "file::memory:?_txlock=immediate&_pragma=foreign_keys(1)")
}

func open(path string) (*Store, error) {
	dsn := "file:" + path + "?_txlock=immediate&_pragma=foreign_keys(1)&_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)"
	return openDSN(path, dsn)
}

func openDSN(path, dsn string) (*Store, error) {
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	if path == ":memory:" {
		db.SetMaxOpenConns(1) // every connection would otherwise be its own empty database
	}
	s := &Store{DB: db, Path: path, Now: func() time.Time { return time.Now().UTC() }}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.DB.Close() }

// SchemaVersion is the number of migrations applied.
func (s *Store) SchemaVersion() (int, error) {
	var v int
	err := s.DB.QueryRow(`PRAGMA user_version`).Scan(&v)
	return v, err
}

// migrate runs every pending migration inside one transaction (career-store: a failed migration
// leaves the store unchanged).
func (s *Store) migrate() error {
	ctx := context.Background()
	conn, err := s.DB.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	var v int
	if err := conn.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&v); err != nil {
		return err
	}
	if v > len(migrations) {
		return fmt.Errorf("store schema %d is newer than this binary (%d): update halcyon", v, len(migrations))
	}
	if v == len(migrations) {
		return nil
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i := v; i < len(migrations); i++ {
		if _, err := tx.ExecContext(ctx, migrations[i]); err != nil {
			return fmt.Errorf("schema migration %d: %w", i+1, err)
		}
	}
	// PRAGMA user_version is transactional in SQLite: it rolls back with the migration.
	if _, err := tx.ExecContext(ctx, fmt.Sprintf(`PRAGMA user_version = %d`, len(migrations))); err != nil {
		return err
	}
	return tx.Commit()
}

// Revision is the current store revision (D10).
func (s *Store) Revision(ctx context.Context) (int64, error) {
	var n int64
	err := s.DB.QueryRowContext(ctx, `SELECT n FROM revision WHERE id = 1`).Scan(&n)
	return n, err
}

// Tx is a write transaction opened by Store.Write.
type Tx struct {
	*sql.Tx
	s      *Store
	ctx    context.Context
	keys   []string
	detail []string
}

// Ctx is the context of the write.
func (tx *Tx) Ctx() context.Context { return tx.ctx }

// Now is the store clock.
func (tx *Tx) Now() time.Time { return tx.s.Now() }

// Touch records keys the operation affected, for the log row.
func (tx *Tx) Touch(keys ...string) { tx.keys = append(tx.keys, keys...) }

// Detail adds a free-text line to the log row.
func (tx *Tx) Detail(format string, args ...any) {
	tx.detail = append(tx.detail, fmt.Sprintf(format, args...))
}

// Exec is ExecContext with the write's context.
func (tx *Tx) Exec(query string, args ...any) (sql.Result, error) {
	return tx.Tx.ExecContext(tx.ctx, query, args...)
}

// Query is QueryContext with the write's context.
func (tx *Tx) Query(query string, args ...any) (*sql.Rows, error) {
	return tx.Tx.QueryContext(tx.ctx, query, args...)
}

// QueryRow is QueryRowContext with the write's context.
func (tx *Tx) QueryRow(query string, args ...any) *sql.Row {
	return tx.Tx.QueryRowContext(tx.ctx, query, args...)
}

// Write runs fn inside one transaction. If fn changed any state, one log row records the actor, the
// operation and the keys it touched; if it changed nothing, nothing is logged and the revision stays.
// Under ActorBatch (and in WriteDrafts) the transaction refuses writes to facts, decisions and the
// owner's state (batchguard.go).
func (s *Store) Write(ctx context.Context, actor Actor, op string, fn func(tx *Tx) error) error {
	return s.write(ctx, actor, op, actor == ActorBatch, fn)
}

// WriteDrafts is Write with the batch guard on whatever the actor: the transaction may add documents,
// pending proposals and drafts, and nothing the owner decides. Results an agent hands back from a
// model-driven job (a voice compile run in Claude Code) are written this way.
func (s *Store) WriteDrafts(ctx context.Context, actor Actor, op string, fn func(tx *Tx) error) error {
	return s.write(ctx, actor, op, true, fn)
}

func (s *Store) write(ctx context.Context, actor Actor, op string, guarded bool, fn func(tx *Tx) error) error {
	if !actor.Valid() {
		return fmt.Errorf("store: unknown actor %q", actor)
	}
	sqlTx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer sqlTx.Rollback()
	tx := &Tx{Tx: sqlTx, s: s, ctx: ctx}
	if guarded {
		if _, err := tx.Exec(batchGuardSQL()); err != nil {
			return fmt.Errorf("store: batch guard: %w", err)
		}
	}
	var before int64
	if err := tx.QueryRow(`SELECT n FROM revision WHERE id = 1`).Scan(&before); err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		return err
	}
	var after int64
	if err := tx.QueryRow(`SELECT n FROM revision WHERE id = 1`).Scan(&after); err != nil {
		return err
	}
	if after != before {
		keys := tx.keys
		if keys == nil {
			keys = []string{}
		}
		if _, err := tx.Exec(`INSERT INTO log (ts, actor, op, keys_json, detail) VALUES (?, ?, ?, ?, ?)`,
			Timestamp(s.Now()), string(actor), op, canonical.String(dedupe(keys)), strings.Join(tx.detail, "\n")); err != nil {
			return err
		}
	}
	if guarded {
		if _, err := tx.Exec(batchUnguardSQL()); err != nil {
			return err
		}
	}
	return sqlTx.Commit()
}

func dedupe(keys []string) []any {
	seen := map[string]bool{}
	out := []any{}
	for _, k := range keys {
		if !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	return out
}

// Timestamp formats t the way the store keeps times: RFC 3339, UTC, milliseconds.
func Timestamp(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

// LogEntry is one row of the operation log.
type LogEntry struct {
	ID     int64    `json:"id"`
	TS     string   `json:"ts"`
	Actor  string   `json:"actor"`
	Op     string   `json:"op"`
	Keys   []string `json:"keys"`
	Detail string   `json:"detail,omitempty"`
}

// LogSince returns every log row at or after t, oldest first.
func (s *Store) LogSince(ctx context.Context, t time.Time) ([]LogEntry, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, ts, actor, op, keys_json, detail FROM log WHERE ts >= ? ORDER BY id`, Timestamp(t))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LogEntry
	for rows.Next() {
		var e LogEntry
		var keys string
		if err := rows.Scan(&e.ID, &e.TS, &e.Actor, &e.Op, &keys, &e.Detail); err != nil {
			return nil, err
		}
		v, _ := canonical.Decode([]byte(keys))
		if list, ok := v.([]any); ok {
			for _, k := range list {
				if ks, ok := k.(string); ok {
					e.Keys = append(e.Keys, ks)
				}
			}
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// ParseSince understands "yesterday", "today", a duration ("24h", "90m", "7d") or a date / RFC 3339 time.
func ParseSince(arg string, now time.Time) (time.Time, error) {
	now = now.Local()
	day := func(t time.Time) time.Time { return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location()) }
	switch strings.ToLower(strings.TrimSpace(arg)) {
	case "", "all":
		return time.Time{}, nil
	case "today":
		return day(now), nil
	case "yesterday":
		return day(now).AddDate(0, 0, -1), nil
	}
	if strings.HasSuffix(arg, "d") {
		var n int
		if _, err := fmt.Sscanf(arg, "%dd", &n); err == nil {
			return now.AddDate(0, 0, -n), nil
		}
	}
	if d, err := time.ParseDuration(arg); err == nil {
		return now.Add(-d), nil
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, arg, now.Location()); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("cannot read %q as a time (try yesterday, 24h, 7d or 2026-12-01)", arg)
}
