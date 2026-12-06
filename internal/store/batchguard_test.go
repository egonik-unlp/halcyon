package store

import (
	"strings"
	"testing"
	"time"
)

// Task 6.2: under ActorBatch, a write that touches accepted facts, decisions or voice rules is refused
// and leaves nothing behind; drafts and pending proposals go through; other actors are unaffected,
// even on the same connection afterwards.
func TestBatchWritesOnlyProposals(t *testing.T) {
	s, err := OpenMemory() // one connection: the temp triggers must be gone for the next writer
	if err != nil {
		t.Fatal(err)
	}
	s.Now = fixedClock()
	defer s.Close()

	var doc Document
	if err := s.Write(ctx, ActorCLI, "seed", func(tx *Tx) (err error) {
		doc, _, err = tx.Ingest(NewDocument{Kind: "note", Bytes: []byte("a cv"), Authorship: AuthorSelf})
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO voice_observations (text, draft, created_at) VALUES ('kept', 0, 'x')`); err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO proposals (id, status, document_id) VALUES ('p-done', 'accepted', ?)`, doc.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	refused := map[string]string{
		"source":             `INSERT INTO sources (id, document_id, ord) VALUES ('s1', '` + doc.ID + `', 1)`,
		"claim":              `INSERT INTO claims (document_id, ord, collection, key, field, value_json) VALUES ('` + doc.ID + `', 1, 'jobs', 'a', 'title', '"x"')`,
		"decision":           `INSERT INTO decisions (path, choice, fingerprint, decided_at) VALUES ('jobs/a/title', 's1', 'f', 'x')`,
		"voice rule":         `INSERT INTO voice_rules (text, created_at) VALUES ('never say passionate', 'x')`,
		"accepted obs":       `INSERT INTO voice_observations (text, draft, created_at) VALUES ('x', 0, 'x')`,
		"promote obs":        `UPDATE voice_observations SET draft = 0`,
		"drop accepted obs":  `DELETE FROM voice_observations WHERE draft = 0`,
		"accepted rule prop": `INSERT INTO voice_rule_proposals (text, status, created_at) VALUES ('x', 'accepted', 'x')`,
		"accept proposal":    `INSERT INTO proposals (id, status, document_id) VALUES ('p2', 'accepted', '` + doc.ID + `')`,
		"reopen proposal":    `UPDATE proposals SET status = 'pending' WHERE id = 'p-done'`,
		"standing answer":    `INSERT INTO standing_answers (key, question, answer) VALUES ('k', 'q', 'a')`,
		"setting":            `INSERT INTO settings (key, value) VALUES ('k', 'v')`,
		"page":               `INSERT INTO pages (slug, kind, body_md, updated_at) VALUES ('voice', 'voice', 'x', 'x')`,
	}
	for name, q := range refused {
		before, _ := s.Revision(ctx)
		err := s.Write(ctx, ActorBatch, "try "+name, func(tx *Tx) error {
			// A permitted write first: the refusal must take it back too.
			if _, err := tx.Exec(`INSERT INTO voice_observations (text, draft, created_at) VALUES ('draft', 1, 'x')`); err != nil {
				return err
			}
			_, err := tx.Exec(q)
			return err
		})
		if err == nil || !strings.Contains(err.Error(), "batch may not write") {
			t.Errorf("%s: got %v, want a refusal", name, err)
		}
		if after, _ := s.Revision(ctx); after != before {
			t.Errorf("%s: revision moved %d → %d", name, before, after)
		}
	}

	allowed := []string{
		`INSERT INTO voice_observations (text, draft, created_at) VALUES ('draft', 1, 'x')`,
		`INSERT INTO voice_rule_proposals (text, created_at) VALUES ('x', 'x')`,
		`INSERT INTO proposals (id, status, document_id) VALUES ('p3', 'pending', '` + doc.ID + `')`,
		`UPDATE proposals SET notes = 'revised' WHERE id = 'p3'`,
		`DELETE FROM voice_observations WHERE draft = 1`,
		`INSERT INTO batch_runs (job, started_at) VALUES ('test', 'x')`,
	}
	if err := s.Write(ctx, ActorBatch, "drafts", func(tx *Tx) error {
		if _, _, err := tx.Ingest(NewDocument{Kind: "note", Bytes: []byte("a mail")}); err != nil {
			return err
		}
		for _, q := range allowed {
			if _, err := tx.Exec(q); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("batch drafts refused: %v", err)
	}

	// The guard lives only inside batch transactions.
	if err := s.Write(ctx, ActorCLI, "owner", func(tx *Tx) error {
		_, err := tx.Exec(`INSERT INTO voice_rules (text, created_at) VALUES ('mine', 'x')`)
		return err
	}); err != nil {
		t.Fatalf("owner write after batch: %v", err)
	}
	var n int
	if err := s.DB.QueryRow(`SELECT count(*) FROM sqlite_temp_master WHERE type = 'trigger'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("%d temp triggers left (err %v)", n, err)
	}
}

// WriteDrafts guards whatever the actor: an agent handing back a model's output through MCP cannot
// slip a rule in with its drafts.
func TestWriteDraftsIsGuarded(t *testing.T) {
	s := newStore(t)
	err := s.WriteDrafts(ctx, ActorMCP, "drafts", func(tx *Tx) error {
		if _, err := tx.Exec(`INSERT INTO voice_observations (text, draft, created_at) VALUES ('d', 1, 'x')`); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO voice_rules (text, created_at) VALUES ('r', 'x')`)
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "batch may not write voice rules") {
		t.Fatalf("got %v", err)
	}
	if err := s.WriteDrafts(ctx, ActorMCP, "drafts", func(tx *Tx) error {
		_, err := tx.Exec(`INSERT INTO voice_observations (text, draft, created_at) VALUES ('d', 1, 'x')`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	entries, _ := s.LogSince(ctx, time.Time{})
	if len(entries) != 1 || entries[0].Actor != "mcp" {
		t.Fatalf("log %+v", entries)
	}
}
