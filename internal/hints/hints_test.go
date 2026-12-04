package hints_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"halcyon/internal/hints"
	"halcyon/internal/store"
)

func newStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	s.Now = func() time.Time { return time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC) }
	return s
}

const file = `{"id": "sector", "label": "Sector experience", "inbox": {"received": "2026-12-03", "from": "letter run", "status": "pending", "questions": []},
 "whyNotOnCv": "A description of sectors, not a record.",
 "hints": [{"key": "health", "fact": "Built data tools for a health client.", "canSay": "worked on health data products",
   "mustNotSay": ["Globex"], "mustNotImply": ["that he is a clinician"], "fitsWhen": ["health postings"], "confidence": "confirmed", "evidence": ["chat"]}]}`

func TestDescriptiveMustNotSay(t *testing.T) {
	s := newStore(t)
	bad := strings.Replace(file, `"mustNotSay": ["Globex"]`, `"mustNotSay": ["any client name"]`, 1)
	err := s.Write(context.Background(), store.ActorCLI, "t", func(tx *store.Tx) error {
		_, _, err := hints.Propose(tx, []byte(bad), "x.json")
		return err
	})
	if !errors.Is(err, hints.ErrInvalid) || !strings.Contains(err.Error(), "move it to mustNotImply") {
		t.Fatal(err)
	}
}

func TestOnlyAcceptedHintsAreUsable(t *testing.T) {
	s := newStore(t)
	var id string
	var warnings []hints.Problem
	outcome := strings.Replace(file, "Built data tools for a health client.", "Cut report time by 40% for a health client.", 1)
	if err := s.Write(context.Background(), store.ActorCLI, "t", func(tx *store.Tx) (err error) {
		id, warnings, err = hints.Propose(tx, []byte(outcome), "x.json")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0].Message, "propose it to the databank") {
		t.Fatalf("warnings %+v", warnings)
	}
	h, err := hints.Find(s.R(), "hint:sector#health")
	if err != nil {
		t.Fatal(err)
	}
	if h.Unusable() != "still pending review" || h.Proposal != id {
		t.Fatalf("%+v %q", h, h.Unusable())
	}
	if u, _ := hints.Usable(s.R()); len(u) != 0 {
		t.Fatal("a pending hint is usable")
	}
	s.Write(context.Background(), store.ActorCLI, "t", func(tx *store.Tx) error {
		_, err := tx.Exec(`UPDATE proposals SET status = 'accepted' WHERE id = ?`, id)
		return err
	})
	if u, _ := hints.Usable(s.R()); len(u) != 1 || u[0].Cite() != "hint:sector#health" || u[0].MustNotImply[0] != "that he is a clinician" {
		t.Fatalf("%+v", u)
	}
	if _, err := hints.Find(s.R(), "hint:sector#nope"); !errors.Is(err, hints.ErrUnknown) {
		t.Fatal(err)
	}
	// The same file twice is refused.
	if err := s.Write(context.Background(), store.ActorCLI, "t", func(tx *store.Tx) error {
		_, _, err := hints.Propose(tx, []byte(file), "x.json")
		return err
	}); err == nil {
		t.Fatal("a second copy was proposed")
	}
}
