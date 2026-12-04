package store

import (
	"database/sql"
	"testing"

	_ "modernc.org/sqlite"
)

// TestDriverFeatures is the phase-0 spike (D2): FTS5 and JSON1 must be available.
func TestDriverFeatures(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE VIRTUAL TABLE f USING fts5(body)`); err != nil {
		t.Fatalf("fts5: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO f(body) VALUES ('reconciled bilingual databank')`); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM f WHERE f MATCH 'bilingual'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("fts5 match: n=%d err=%v", n, err)
	}
	var v string
	if err := db.QueryRow(`SELECT json_extract('{"a":{"b":"x"}}', '$.a.b')`).Scan(&v); err != nil || v != "x" {
		t.Fatalf("json1: v=%q err=%v", v, err)
	}
}
