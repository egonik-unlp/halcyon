package store

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var ctx = context.Background()

func fixedClock() func() time.Time {
	t := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	return func() time.Time { t = t.Add(time.Second); return t }
}

func newStore(t *testing.T) *Store {
	t.Helper()
	s, err := Init(filepath.Join(t.TempDir(), ".halcyon", "halcyon.db"))
	if err != nil {
		t.Fatal(err)
	}
	s.Now = fixedClock()
	t.Cleanup(func() { s.Close() })
	return s
}

func TestInitCreatesSchema(t *testing.T) {
	s := newStore(t)
	v, err := s.SchemaVersion()
	if err != nil || v != len(migrations) {
		t.Fatalf("schema version %d err %v", v, err)
	}
	if _, err := os.Stat(s.Path); err != nil {
		t.Fatal(err)
	}
	// Re-opening an up-to-date store runs nothing and keeps the data.
	s.Close()
	s2, err := Open(s.Path)
	if err != nil {
		t.Fatal(err)
	}
	s2.Close()
}

func TestOpenMissingStore(t *testing.T) {
	if _, err := Open(filepath.Join(t.TempDir(), "nope.db")); err != ErrNoStore {
		t.Fatalf("got %v", err)
	}
}

func TestFailedMigrationLeavesStoreUnchanged(t *testing.T) {
	s := newStore(t)
	path := s.Path
	s.Close()

	saved := migrations
	defer func() { migrations = saved }()
	migrations = append(append([]string{}, saved...), `CREATE TABLE extra (x INTEGER) STRICT; INSERT INTO nowhere VALUES (1);`)
	if _, err := Open(path); err == nil {
		t.Fatal("broken migration did not fail")
	}
	migrations = saved
	s2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	var n int
	if err := s2.DB.QueryRow(`SELECT count(*) FROM sqlite_master WHERE name = 'extra'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("partial migration survived: n=%d err=%v", n, err)
	}
	if v, _ := s2.SchemaVersion(); v != len(saved) {
		t.Fatalf("user_version moved to %d", v)
	}
}

func TestRevisionMovesOnWriteNotOnRead(t *testing.T) {
	s := newStore(t)
	r0, _ := s.Revision(ctx)
	for _, actor := range []Actor{ActorCLI, ActorMCP, ActorUI, ActorBatch} {
		before, _ := s.Revision(ctx)
		err := s.Write(ctx, actor, "decide", func(tx *Tx) error {
			if actor == ActorBatch { // batch may not decide (batchguard.go): it records a run instead
				_, err := tx.Exec(`INSERT INTO batch_runs (job, started_at) VALUES ('test', ?)`, Timestamp(tx.Now()))
				tx.Touch("profile/main/birthPlace")
				return err
			}
			_, err := tx.Exec(`INSERT OR REPLACE INTO decisions (path, choice, fingerprint, decided_at) VALUES (?, '__omit__', 'manual', ?)`,
				"profile/main/birthPlace", Timestamp(tx.Now()))
			tx.Touch("profile/main/birthPlace")
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		after, _ := s.Revision(ctx)
		if after <= before {
			t.Fatalf("%s write did not move the revision (%d → %d)", actor, before, after)
		}
	}
	// Reads, including through a Write that changes nothing, leave it alone.
	r1, _ := s.Revision(ctx)
	if _, err := ListDocuments(s.R(), ""); err != nil {
		t.Fatal(err)
	}
	if err := s.Write(ctx, ActorCLI, "noop", func(tx *Tx) error {
		var n int
		return tx.QueryRow(`SELECT count(*) FROM decisions`).Scan(&n)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LogSince(ctx, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if r2, _ := s.Revision(ctx); r2 != r1 || r1 <= r0 {
		t.Fatalf("revision moved on read: %d → %d", r1, r2)
	}
	entries, _ := s.LogSince(ctx, time.Time{})
	if len(entries) != 4 {
		t.Fatalf("want 4 log rows (no-op not logged), got %d", len(entries))
	}
	for i, want := range []string{"cli", "mcp", "ui", "batch"} {
		if entries[i].Actor != want || entries[i].Keys[0] != "profile/main/birthPlace" {
			t.Fatalf("log row %d: %+v", i, entries[i])
		}
	}
}

func TestFailedWriteRollsBack(t *testing.T) {
	s := newStore(t)
	r0, _ := s.Revision(ctx)
	err := s.Write(ctx, ActorCLI, "half", func(tx *Tx) error {
		if _, err := tx.Exec(`INSERT INTO decisions (path, choice, fingerprint, decided_at) VALUES ('a/b/c', 'x', 'y', 'z')`); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO nowhere VALUES (1)`)
		return err
	})
	if err == nil {
		t.Fatal("expected error")
	}
	if r1, _ := s.Revision(ctx); r1 != r0 {
		t.Fatal("revision moved on a rolled-back write")
	}
	var n int
	s.DB.QueryRow(`SELECT count(*) FROM decisions`).Scan(&n)
	if n != 0 {
		t.Fatal("partial write survived")
	}
}

func TestLogIsAppendOnly(t *testing.T) {
	s := newStore(t)
	if err := s.Write(ctx, ActorCLI, "x", func(tx *Tx) error {
		_, err := tx.Exec(`INSERT INTO companies_registry (company) VALUES ('Acme')`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`UPDATE log SET op = 'edited'`); err == nil {
		t.Fatal("log row was edited")
	}
	if _, err := s.DB.Exec(`DELETE FROM log`); err == nil {
		t.Fatal("log was truncated")
	}
	if err := s.Write(ctx, Actor("robot"), "x", func(tx *Tx) error { return nil }); err == nil {
		t.Fatal("unknown actor accepted")
	}
}

func TestIngestIsIdempotentAndImmutable(t *testing.T) {
	s := newStore(t)
	var first, second Document
	var created1, created2 bool
	err := s.Write(ctx, ActorCLI, "ingest", func(tx *Tx) error {
		var err error
		first, created1, err = tx.Ingest(NewDocument{Kind: KindSample, Bytes: []byte("# Thesis\nI wrote this."), Path: "thesis.md", Authorship: AuthorSelf})
		if err != nil {
			return err
		}
		second, created2, err = tx.Ingest(NewDocument{Kind: KindSample, Bytes: []byte("# Thesis\nI wrote this."), Path: "copy.md", Authorship: AuthorOther})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if !created1 || created2 || first.ID != second.ID || second.Authorship != AuthorSelf {
		t.Fatalf("second ingest created a document: %+v %+v", first, second)
	}
	docs, _ := ListDocuments(s.R(), "")
	if len(docs) != 1 || !strings.HasPrefix(docs[0].Mime, "text/markdown") {
		t.Fatalf("docs: %+v", docs)
	}
	if _, err := s.DB.Exec(`UPDATE documents SET sha256 = 'x' WHERE id = ?`, first.ID); err == nil {
		t.Fatal("document content changed")
	}
	if _, err := s.DB.Exec(`UPDATE blobs SET bytes = x'00'`); err == nil {
		t.Fatal("blob changed")
	}

	// Correcting authorship changes the metadata, not the content, and is logged.
	if err := s.Write(ctx, ActorUI, "doc.authorship", func(tx *Tx) error { return tx.SetAuthorship(first.ID, AuthorAIAssisted) }); err != nil {
		t.Fatal(err)
	}
	d, _ := GetDocument(s.R(), first.ID)
	b, _ := DocumentBytes(s.R(), first.ID)
	if d.Authorship != AuthorAIAssisted || string(b) != "# Thesis\nI wrote this." {
		t.Fatalf("after authorship change: %+v %q", d, b)
	}
	log, _ := s.LogSince(ctx, time.Time{})
	if last := log[len(log)-1]; last.Op != "doc.authorship" || last.Actor != "ui" || last.Keys[0] != "document:"+first.ID {
		t.Fatalf("authorship change not logged: %+v", last)
	}
	var hits int
	s.DB.QueryRow(`SELECT count(*) FROM fts WHERE fts MATCH 'thesis'`).Scan(&hits)
	if hits != 1 {
		t.Fatalf("fts hits %d", hits)
	}
}

func populate(t *testing.T, s *Store) {
	t.Helper()
	err := s.Write(ctx, ActorMigration, "seed", func(tx *Tx) error {
		doc, _, err := tx.Ingest(NewDocument{Kind: KindSource, Bytes: []byte(`{"id":"cv-edu","records":[]}`), Path: "sources/01.json", Lang: "es"})
		if err != nil {
			return err
		}
		if _, _, err := tx.Ingest(NewDocument{Kind: KindFile, Bytes: []byte{0x25, 0x50, 0x44, 0x46, 0x00, 0xff}, Path: "cv.pdf"}); err != nil {
			return err
		}
		stmts := []struct {
			q    string
			args []any
		}{
			{`INSERT INTO sources (id, document_id, label, lang, priority, draft, exhaustive_json, ord) VALUES ('cv-edu', ?, 'CV', 'es', 2.5, 0, '["positions"]', 0)`, []any{doc.ID}},
			{`INSERT INTO claims (document_id, ord, collection, key, field, value_json, flag) VALUES (?, 0, 'profile', 'main', 'fullName', '"Ada Lovelace"', '')`, []any{doc.ID}},
			{`INSERT INTO claims (document_id, ord, collection, key, field, value_json, note) VALUES (?, 1, 'education', 'doctorate', 'gradeAverage', '8.21', 'línea\n"citada"')`, []any{doc.ID}},
			{`INSERT INTO decisions (path, choice, value_json, fingerprint, decided_at) VALUES ('theses/doctoral/title.en', '__custom__', '"Hf and Zr — α"', 'translated-from:86f07b39a03e', '2026-08-17T14:54:10.535Z')`, nil},
			{`INSERT INTO decisions (path, choice, value_json, fingerprint, decided_at) VALUES ('profile/main/birthPlace', '__omit__', NULL, 'manual', '2026-08-17T14:54:10.535Z')`, nil},
			{`INSERT INTO applications (id, company, created_at, data_json) VALUES ('2026-11-25-la-caja', 'La Caja', '2026-11-25T15:51:00.000Z', '{"languages":["es"]}')`, nil},
			{`INSERT INTO events (application_id, id, type, date, date_known, source_json) VALUES ('2026-11-25-la-caja', 'e1', 'submitted', '2026-11-25', 1, '{"kind":"apply"}')`, nil},
			{`INSERT INTO voice_rules (text, created_at) VALUES ('No "passionate".', '2026-11-25T00:00:00.000Z')`, nil},
			{`INSERT INTO pages (slug, kind, body_md, updated_at) VALUES ('voice', 'voice', '# Voice', '2026-11-25T00:00:00.000Z')`, nil},
		}
		for _, st := range stmts {
			if _, err := tx.Exec(st.q, st.args...); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func readTree(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		b, _ := os.ReadFile(p)
		rel, _ := filepath.Rel(dir, p)
		out[rel] = b
		return nil
	})
	return out
}

func TestDumpRoundTripIsByteIdentical(t *testing.T) {
	s := newStore(t)
	populate(t, s)
	d1 := filepath.Join(t.TempDir(), "dump")
	if err := s.Dump(ctx, d1); err != nil {
		t.Fatal(err)
	}
	// Dumping the same state again gives the same bytes.
	again := filepath.Join(t.TempDir(), "dump")
	if err := s.Dump(ctx, again); err != nil {
		t.Fatal(err)
	}

	s2 := newStore(t)
	if err := s2.Restore(ctx, d1); err != nil {
		t.Fatal(err)
	}
	if r1, _ := s.Revision(ctx); true {
		if r2, _ := s2.Revision(ctx); r1 != r2 {
			t.Fatalf("revision %d restored as %d", r1, r2)
		}
	}
	d2 := filepath.Join(t.TempDir(), "dump")
	if err := s2.Dump(ctx, d2); err != nil {
		t.Fatal(err)
	}
	a, b, c := readTree(t, d1), readTree(t, d2), readTree(t, again)
	if len(a) < 10 {
		t.Fatalf("dump has only %d files", len(a))
	}
	for name, content := range a {
		if !bytes.Equal(content, b[name]) {
			t.Errorf("%s differs after round trip:\n%s\n---\n%s", name, content, b[name])
		}
		if !bytes.Equal(content, c[name]) {
			t.Errorf("%s differs between two dumps of the same state", name)
		}
	}
	if len(a) != len(b) {
		t.Errorf("file count %d vs %d", len(a), len(b))
	}
	// The binary blob came through intact and the index was rebuilt.
	var hits int
	s2.DB.QueryRow(`SELECT count(*) FROM fts WHERE fts MATCH 'voice'`).Scan(&hits)
	if hits != 1 {
		t.Fatalf("fts not rebuilt: %d", hits)
	}
	// Restoring into a non-empty store is refused.
	if err := s2.Restore(ctx, d1); err != ErrNotEmpty {
		t.Fatalf("restore into non-empty store: %v", err)
	}
}

func TestDumpRefusesForeignDirectory(t *testing.T) {
	s := newStore(t)
	dir := filepath.Join(t.TempDir(), "dump")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("mine"), 0o644)
	if err := s.Dump(ctx, dir); err == nil {
		t.Fatal("dump replaced a directory it does not own")
	}
}

func TestParseSince(t *testing.T) {
	now := time.Date(2026, 12, 3, 15, 0, 0, 0, time.Local)
	y, _ := ParseSince("yesterday", now)
	if y.Day() != 2 || y.Hour() != 0 {
		t.Fatalf("yesterday = %v", y)
	}
	d, _ := ParseSince("7d", now)
	if d.Day() != 26 {
		t.Fatalf("7d = %v", d)
	}
	if _, err := ParseSince("whenever", now); err == nil {
		t.Fatal("nonsense accepted")
	}
}
