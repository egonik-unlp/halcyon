package databank_test

import (
	"context"
	"errors"
	"testing"

	"halcyon/internal/databank"
	"halcyon/internal/fixture"
	"halcyon/internal/reconcile"
	"halcyon/internal/store"
)

func build(t *testing.T, s *store.Store) *reconcile.Built {
	t.Helper()
	l, err := databank.Load(s.R())
	if err != nil {
		t.Fatal(err)
	}
	return reconcile.Build(l.Sources, l.PerSource, l.Decisions, fixture.Now, l.Options(reconcile.Options{}))
}

func write(t *testing.T, s *store.Store, fn func(tx *store.Tx) error) error {
	t.Helper()
	return s.Write(context.Background(), store.ActorCLI, "edit", fn)
}

func claimRows(t *testing.T, s *store.Store) (n int, docs int) {
	s.DB.QueryRow(`SELECT count(*) FROM claims`).Scan(&n)
	s.DB.QueryRow(`SELECT count(*) FROM documents`).Scan(&docs)
	return
}

// TestEditsAreDecisions is task 1.4: edits (custom, omit, record strike) are decisions; reverting
// brings the source value back, and documents and claims never change.
func TestEditsAreDecisions(t *testing.T) {
	s := fixture.Store(t, t.TempDir())
	claims0, docs0 := claimRows(t, s)

	if err := write(t, s, func(tx *store.Tx) error {
		return databank.SetField(tx, "positions/initech/role.en", "Data analyst", "cli")
	}); err != nil {
		t.Fatal(err)
	}
	b := build(t, s)
	if got := b.Data.Positions[1].Role["en"]; got != "Data analyst" {
		t.Fatalf("edit not applied: %q", got)
	}
	if b.Resolution.Provenance["positions/initech/role.en"] != "manual" {
		t.Fatal("edited field not marked manual")
	}

	// Omitting a required field is refused; an optional one is dropped.
	err := write(t, s, func(tx *store.Tx) error { return databank.OmitField(tx, "positions/initech/organization", "cli") })
	if !errors.Is(err, databank.ErrRequired) {
		t.Fatalf("omit of a required field: %v", err)
	}
	if err := write(t, s, func(tx *store.Tx) error {
		return databank.OmitField(tx, "contributions/search-tool/bullet.en", "cli")
	}); !errors.Is(err, databank.ErrRequired) {
		t.Fatalf("a language half is always required: %v", err)
	}
	if err := write(t, s, func(tx *store.Tx) error {
		return databank.OmitField(tx, "contributions/data-platform/client", "cli")
	}); err != nil {
		t.Fatal(err)
	}
	for _, c := range build(t, s).Data.Contributions {
		if c.Key == "data-platform" && c.Client != nil {
			t.Fatal("omitted client still present")
		}
	}

	// Revert: the source value is back.
	if err := write(t, s, func(tx *store.Tx) error {
		ok, err := databank.Revert(tx, "positions/initech/role.en")
		if !ok {
			t.Error("nothing reverted")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if got := build(t, s).Data.Positions[1].Role["en"]; got != "Analyst" {
		t.Fatalf("revert did not restore the source value: %q", got)
	}

	// Strike a record out, then restore it.
	if err := write(t, s, func(tx *store.Tx) error { return databank.DeleteRecord(tx, "projects", "nimbus", false, "cli") }); err != nil {
		t.Fatal(err)
	}
	if n := len(build(t, s).Data.Projects); n != 1 {
		t.Fatalf("struck record still there: %d projects", n)
	}
	if err := write(t, s, func(tx *store.Tx) error { return databank.DeleteRecord(tx, "projects", "nimbus", true, "cli") }); err != nil {
		t.Fatal(err)
	}
	if n := len(build(t, s).Data.Projects); n != 2 {
		t.Fatalf("restore failed: %d projects", n)
	}

	// A record added by hand is seeded and editable.
	if err := write(t, s, func(tx *store.Tx) error {
		return databank.AddRecord(tx, "links", "site", map[string]any{"platform": "Web", "url": "https://example.org"}, "cli")
	}); err != nil {
		t.Fatal(err)
	}
	if n := len(build(t, s).Data.Links); n != 2 {
		t.Fatalf("added record missing: %d links", n)
	}
	if err := write(t, s, func(tx *store.Tx) error { return databank.AddRecord(tx, "links", "gh", nil, "cli") }); err == nil {
		t.Fatal("adding an existing record must fail")
	}

	if c, d := claimRows(t, s); c != claims0 || d != docs0 {
		t.Fatalf("claims/documents changed: %d/%d → %d/%d", claims0, docs0, c, d)
	}
	var hist int
	s.DB.QueryRow(`SELECT count(*) FROM decision_history`).Scan(&hist)
	if hist == 0 {
		t.Fatal("no decision history kept")
	}
}

func TestAnswerQuestion(t *testing.T) {
	s := fixture.Store(t, t.TempDir())
	b := build(t, s)
	var q reconcile.Question
	for _, x := range b.Questions {
		if x.Path == "positions/acme/role.en" {
			q = x
		}
	}
	if err := write(t, s, func(tx *store.Tx) error {
		return databank.Answer(tx, reconcile.Decision{Path: q.Path, Source: "second", Fingerprint: q.Fingerprint}, "cli")
	}); err != nil {
		t.Fatal(err)
	}
	b = build(t, s)
	if b.Data.Positions[0].Role["en"] != "Senior engineer" {
		t.Fatal("answer not applied")
	}
	for _, x := range b.Questions {
		if x.Path == q.Path {
			t.Fatal("answered question still open")
		}
	}
	if err := write(t, s, func(tx *store.Tx) error {
		return databank.Answer(tx, reconcile.Decision{Path: q.Path, Source: reconcile.Custom, Fingerprint: q.Fingerprint}, "cli")
	}); err == nil {
		t.Fatal("custom answer without a value accepted")
	}
}
