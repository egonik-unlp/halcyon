package store

import (
	"path/filepath"
	"testing"
)

// Migration 4 (design L9): a store that already holds text gets `languages` from its claims, English
// first; an empty store gets nothing, since its owner chooses.
func TestLanguagesMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "halcyon.db")
	s, err := Init(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := Setting(s.R(), "languages"); ok {
		t.Fatal("an empty store got languages")
	}
	err = s.Write(ctx, ActorCLI, "seed", func(tx *Tx) error {
		doc, _, err := tx.Ingest(NewDocument{Kind: KindSource, Bytes: []byte("{}"), Path: "cv.json"})
		if err != nil {
			return err
		}
		for i, f := range []string{"role.es", "role.en", "organization", "headline.fr", "period.start", "label.xx"} {
			if _, err := tx.Exec(`INSERT INTO claims (document_id, ord, collection, key, field, value_json) VALUES (?, ?, 'positions', 'a', ?, '"x"')`, doc.ID, i, f); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// Back to schema 3, as a store written before the change.
	if _, err := s.DB.Exec(`PRAGMA user_version = 3`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if v, ok, _ := Setting(s.R(), "languages"); !ok || v != "en,es,fr" {
		t.Fatalf("languages = %q (set %v), want en,es,fr", v, ok)
	}
}
