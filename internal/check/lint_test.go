package check_test

import (
	"strings"
	"testing"

	"halcyon/internal/check"
	"halcyon/internal/databank"
	"halcyon/internal/fixture"
	"halcyon/internal/proposals"
	"halcyon/internal/store"
)

func findings(t *testing.T, s *store.Store, kind string) []check.Finding {
	t.Helper()
	r, err := check.Lint(s.R(), fixture.Now)
	must(t, err)
	var out []check.Finding
	for _, f := range r.Findings {
		if f.Kind == kind {
			out = append(out, f)
		}
	}
	return out
}

// A re-decided record under a written letter: lint lists the letter and the changed citation.
func TestLintStaleCitation(t *testing.T) {
	e := setup(t)
	r := e.letter(t, "I was an analyst at Initech.", cite("I was an analyst at Initech.", "positions/initech"))
	must(t, write(e.s, func(tx *store.Tx) error { return check.Save(tx, r) }))
	if f := findings(t, e.s, "stale-citation"); len(f) != 0 {
		t.Fatalf("fresh letter flagged: %+v", f)
	}
	must(t, write(e.s, func(tx *store.Tx) error {
		return databank.SetField(tx, "positions/initech/period", map[string]any{"start": "2016-03", "end": "2019-12", "ongoing": false}, "cli")
	}))
	f := findings(t, e.s, "stale-citation")
	if len(f) != 1 || f[0].Subject != r.Artifact || !strings.Contains(f[0].Message, "positions/initech") {
		t.Fatalf("stale citation: %+v", f)
	}
	// Re-checking keeps the baseline of the written letter; rewriting the letter takes a new one.
	r2, err := check.Check(e.s.R(), r.Artifact, fixture.Now)
	must(t, err)
	must(t, write(e.s, func(tx *store.Tx) error { return check.Save(tx, r2) }))
	if f := findings(t, e.s, "stale-citation"); len(f) != 1 {
		t.Fatalf("a re-check hid the change: %+v", f)
	}
	r3 := e.letter(t, "I was an analyst at Initech since 2016.", cite("I was an analyst at Initech since 2016.", "positions/initech"))
	must(t, write(e.s, func(tx *store.Tx) error { return check.Save(tx, r3) }))
	if f := findings(t, e.s, "stale-citation"); len(f) != 0 {
		t.Fatalf("a rewritten letter still flagged: %+v", f)
	}
}

func TestLintQueueAndHints(t *testing.T) {
	e := setup(t)
	newer := strings.Replace(talk, "talk-2026", "talk-v2", 1)
	newer = strings.Replace(newer, `"priority"`, `"relations": {"supersedes": ["`+e.proposal+`"]}, "priority"`, 1)
	must(t, write(e.s, func(tx *store.Tx) error { _, err := proposals.Propose(tx, []byte(newer), "agent", ""); return err }))
	if f := findings(t, e.s, "superseded-pending"); len(f) != 1 || f[0].Subject != e.proposal {
		t.Fatalf("superseded pending: %+v", f)
	}
	if f := findings(t, e.s, "hint-unused"); len(f) != 1 || f[0].Subject != "hint:sector#health" {
		t.Fatalf("unused hint: %+v", f)
	}
	e.letter(t, "I worked on health data products.", cite("I worked on health data products.", "hint:sector#health"))
	if f := findings(t, e.s, "hint-unused"); len(f) != 0 {
		t.Fatalf("a cited hint is unused: %+v", f)
	}
	if f := findings(t, e.s, "open-question"); len(f) == 0 {
		t.Fatal("the fixture's role conflict is not listed")
	}
}

func TestLintRecordInNoView(t *testing.T) {
	s := fixture.Store(t, t.TempDir(), fixture.AddRecord("certifications", "ccna", map[string]any{
		"name": "CCNA", "issuer": "Cisco", "date": "2015"}))
	var found bool
	for _, f := range findings(t, s, "record-in-no-view") {
		if f.Subject == "certifications/ccna" {
			found = true
		}
		if strings.HasPrefix(f.Subject, "positions/") {
			t.Fatalf("a shown record listed: %+v", f)
		}
	}
	if !found {
		t.Fatal("a record no view shows is not listed")
	}
}
