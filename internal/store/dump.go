package store

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"halcyon/internal/canonical"
)

// Dump layout (D16):
//
//	dump/schema.json        {"version": N}
//	dump/<table>.jsonl      one row per line, ordered by primary key, each line canonical()
//	dump/blobs/<sha256>     raw blob bytes (the blobs rows carry everything but the bytes)
//
// The dump is a working file: it holds private data in full and no export path reads it.

// dumpTables is every table the dump carries, in order.
func dumpTables() []string { return append([]string{"revision", "log"}, stateTables...) }

type column struct {
	name string
	typ  string
	pk   int
}

func tableColumns(q Queryer, table string) ([]column, error) {
	rows, err := q.Query(`SELECT name, type, pk FROM pragma_table_info(?)`, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var cols []column
	for rows.Next() {
		var c column
		if err := rows.Scan(&c.name, &c.typ, &c.pk); err != nil {
			return nil, err
		}
		cols = append(cols, c)
	}
	if len(cols) == 0 {
		return nil, fmt.Errorf("dump: no table %q", table)
	}
	return cols, rows.Err()
}

func orderBy(cols []column) string {
	var pks []column
	for _, c := range cols {
		if c.pk > 0 {
			pks = append(pks, c)
		}
	}
	sort.Slice(pks, func(i, j int) bool { return pks[i].pk < pks[j].pk })
	names := make([]string, len(pks))
	for i, c := range pks {
		names[i] = c.name
	}
	return strings.Join(names, ", ")
}

// Dump writes the whole store under dir, replacing any previous dump there. Two dumps of the same
// state are byte-identical.
func (s *Store) Dump(ctx context.Context, dir string) error {
	parent := filepath.Dir(filepath.Clean(dir))
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(parent, ".dump-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)

	// One read transaction, so every table is read at the same revision.
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := txQueryer{tx}

	version, err := s.SchemaVersion()
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(tmp, "schema.json"), []byte(canonical.String(map[string]any{"version": version})+"\n"), 0o644); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(tmp, "blobs"), 0o755); err != nil {
		return err
	}
	for _, table := range dumpTables() {
		if err := dumpTable(q, tmp, table); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}

	// Swap the new dump in. Only files the dump owns are ever removed.
	old := filepath.Join(parent, ".dump-old")
	_ = os.RemoveAll(old)
	if _, err := os.Stat(dir); err == nil {
		if err := checkOwnDump(dir); err != nil {
			return err
		}
		if err := os.Rename(dir, old); err != nil {
			return err
		}
	}
	if err := os.Rename(tmp, dir); err != nil {
		return err
	}
	return os.RemoveAll(old)
}

// checkOwnDump refuses to replace a directory that holds anything a dump would not have written.
func checkOwnDump(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		name := e.Name()
		if name == "blobs" && e.IsDir() || name == "schema.json" || strings.HasSuffix(name, ".jsonl") || name == ".gitattributes" {
			continue
		}
		return fmt.Errorf("dump: %s holds %q, which is not part of a dump; refusing to replace it", dir, name)
	}
	return nil
}

type txQueryer struct{ tx *sql.Tx }

func (q txQueryer) QueryRow(query string, args ...any) *sql.Row { return q.tx.QueryRow(query, args...) }
func (q txQueryer) Query(query string, args ...any) (*sql.Rows, error) {
	return q.tx.Query(query, args...)
}

func dumpTable(q Queryer, dir, table string) error {
	cols, err := tableColumns(q, table)
	if err != nil {
		return err
	}
	names := make([]string, len(cols))
	for i, c := range cols {
		names[i] = c.name
	}
	rows, err := q.Query(fmt.Sprintf(`SELECT %s FROM %s ORDER BY %s`, strings.Join(names, ", "), table, orderBy(cols)))
	if err != nil {
		return err
	}
	defer rows.Close()

	var buf bytes.Buffer
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			return err
		}
		row := make(map[string]any, len(cols))
		for i, c := range cols {
			v := vals[i]
			if table == "blobs" && c.name == "bytes" {
				sha, _ := row["sha256"].(string)
				if sha == "" {
					sha = fmt.Sprint(vals[0])
				}
				b, _ := v.([]byte)
				if err := os.WriteFile(filepath.Join(dir, "blobs", sha), b, 0o644); err != nil {
					return err
				}
				continue
			}
			switch x := v.(type) {
			case []byte:
				row[c.name] = string(x)
			case int64:
				row[c.name] = float64(x)
			default:
				row[c.name] = x
			}
		}
		buf.WriteString(canonical.String(row))
		buf.WriteByte('\n')
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, table+".jsonl"), buf.Bytes(), 0o644)
}

// ErrNotEmpty means restore was asked to write into a store that already holds data.
var ErrNotEmpty = errors.New("restore needs an empty store")

// Empty reports whether the store holds no state and no log.
func (s *Store) Empty(ctx context.Context) (bool, error) {
	for _, t := range append([]string{"log"}, stateTables...) {
		var n int
		if err := s.DB.QueryRowContext(ctx, fmt.Sprintf(`SELECT count(*) FROM %s`, t)).Scan(&n); err != nil {
			return false, err
		}
		if n > 0 {
			return false, nil
		}
	}
	rev, err := s.Revision(ctx)
	return rev == 0, err
}

// Restore rebuilds an empty store from a dump. It is the one write that bypasses Store.Write: it
// reproduces the dumped log and revision exactly instead of adding to them.
func (s *Store) Restore(ctx context.Context, dir string) error {
	empty, err := s.Empty(ctx)
	if err != nil {
		return err
	}
	if !empty {
		return ErrNotEmpty
	}
	var schema struct {
		Version int `json:"version"`
	}
	raw, err := os.ReadFile(filepath.Join(dir, "schema.json"))
	if err != nil {
		return fmt.Errorf("restore: %w", err)
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		return fmt.Errorf("restore: schema.json: %w", err)
	}
	if v, _ := s.SchemaVersion(); v != schema.Version {
		return fmt.Errorf("restore: dump has schema %d, this binary has %d", schema.Version, v)
	}

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `PRAGMA defer_foreign_keys = ON`); err != nil {
		return err
	}
	var revision float64
	for _, table := range dumpTables() {
		cols, err := tableColumns(txQueryer{tx}, table)
		if err != nil {
			return err
		}
		f, err := os.Open(filepath.Join(dir, table+".jsonl"))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1<<20), 1<<30)
		line := 0
		for sc.Scan() {
			line++
			var row map[string]any
			d := json.NewDecoder(bytes.NewReader(sc.Bytes()))
			d.UseNumber()
			if err := d.Decode(&row); err != nil {
				f.Close()
				return fmt.Errorf("restore: %s.jsonl:%d: %w", table, line, err)
			}
			if table == "revision" {
				n, _ := row["n"].(json.Number).Float64()
				revision = n
				continue
			}
			names := make([]string, 0, len(cols))
			args := make([]any, 0, len(cols))
			for _, c := range cols {
				var v any
				if table == "blobs" && c.name == "bytes" {
					sha, _ := row["sha256"].(string)
					b, err := os.ReadFile(filepath.Join(dir, "blobs", sha))
					if err != nil {
						f.Close()
						return fmt.Errorf("restore: blob %s: %w", sha, err)
					}
					v = b
				} else {
					v = fromDump(row[c.name], c.typ)
				}
				names = append(names, c.name)
				args = append(args, v)
			}
			ph := strings.TrimSuffix(strings.Repeat("?, ", len(names)), ", ")
			if _, err := tx.ExecContext(ctx, fmt.Sprintf(`INSERT INTO %s (%s) VALUES (%s)`, table, strings.Join(names, ", "), ph), args...); err != nil {
				f.Close()
				return fmt.Errorf("restore: %s.jsonl:%d: %w", table, line, err)
			}
		}
		f.Close()
		if err := sc.Err(); err != nil {
			return err
		}
	}
	if err := rebuildFTS(ctx, tx); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE revision SET n = ? WHERE id = 1`, int64(revision)); err != nil {
		return err
	}
	return tx.Commit()
}

func fromDump(v any, typ string) any {
	n, ok := v.(json.Number)
	if !ok {
		return v
	}
	if strings.EqualFold(typ, "INTEGER") {
		if i, err := n.Int64(); err == nil {
			return i
		}
	}
	f, _ := n.Float64()
	return f
}

// rebuildFTS refills the derived search index from documents and pages.
func rebuildFTS(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM fts`); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT d.id, b.mime, b.bytes FROM documents d JOIN blobs b ON b.sha256 = d.sha256 ORDER BY d.id`)
	if err != nil {
		return err
	}
	type item struct{ id, body string }
	var items []item
	for rows.Next() {
		var id, mt string
		var b []byte
		if err := rows.Scan(&id, &mt, &b); err != nil {
			rows.Close()
			return err
		}
		if IsText(mt) {
			items = append(items, item{id, string(b)})
		}
	}
	rows.Close()
	for _, it := range items {
		if _, err := tx.ExecContext(ctx, `INSERT INTO fts (ref, kind, body) VALUES (?, 'document', ?)`, it.id, it.body); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO fts (ref, kind, body) SELECT slug, 'page', body_md FROM pages ORDER BY slug`)
	return err
}
