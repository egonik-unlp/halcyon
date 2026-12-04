package search_test

import (
	"context"
	"testing"
	"time"

	"halcyon/internal/apps"
	"halcyon/internal/search"
	"halcyon/internal/store"
)

var now = time.Date(2026, 12, 3, 15, 0, 0, 0, time.UTC)

func newStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	s.Now = func() time.Time { return now }
	return s
}

func write(t *testing.T, s *store.Store, fn func(tx *store.Tx) error) error {
	t.Helper()
	return s.Write(context.Background(), store.ActorCLI, "test", fn)
}

func add(t *testing.T, s *store.Store, ps ...search.Posting) []search.Outcome {
	t.Helper()
	var out []search.Outcome
	if err := write(t, s, func(tx *store.Tx) (err error) { out, err = search.Add(tx, ps); return err }); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestNormalizeURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://ar.linkedin.com/jobs/view/senior-data-engineer-at-acme-4489784078/?trk=x": "https://linkedin.com/jobs/view/4489784078",
		"https://www.linkedin.com/jobs/search/?currentJobId=123&keywords=go":               "https://linkedin.com/jobs/view/123",
		"https://WWW.Getonbrd.com/jobs/x/?utm_source=a&b=2&a=1#apply":                      "https://getonbrd.com/jobs/x?a=1&b=2",
		"not a url": "not a url",
	} {
		if got := search.NormalizeURL(in); got != want {
			t.Errorf("NormalizeURL(%q) = %q, want %q", in, got, want)
		}
	}
	if search.PostingKey("Mercado Libre", "Sr. Data Engineer") != search.PostingKey("mercadolibre", "sr data-engineer") {
		t.Fatal("posting keys differ")
	}
}

func TestSamePostingOnTwoBoards(t *testing.T) {
	s := newStore(t)
	li := search.Posting{Site: "linkedin", URL: "https://www.linkedin.com/jobs/view/42/", Company: "Acme", Role: "Data Engineer", FitNote: "no flags", WorkMode: "remote"}
	out := add(t, s, li)
	if out[0].Result != "added" || out[0].ID != "acme-data-engineer" {
		t.Fatalf("%+v", out)
	}
	gob := search.Posting{Site: "getonbrd", URL: "https://getonbrd.com/jobs/acme-de", Company: "ACME", Role: "Data engineer", FitNote: "no flags", PostingText: "Longer text here."}
	out = add(t, s, gob, li)
	if out[0].Result != "merged" || out[1].Result != "known" {
		t.Fatalf("%+v", out)
	}
	c, err := search.Get(s.R(), "acme-data-engineer")
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Sources) != 2 || c.PostingText != "Longer text here." {
		t.Fatalf("%+v", c)
	}
	// Undecided candidates cannot be applied to; a dismissal needs a reason.
	if search.ReadyToApply(c) == nil {
		t.Fatal("a new candidate is ready to apply")
	}
	if err := write(t, s, func(tx *store.Tx) error { _, err := search.Dismiss(tx, c.ID, "  "); return err }); err == nil {
		t.Fatal("dismissed without a reason")
	}
	// Approve, apply, and the same posting is now already applied.
	var appID string
	if err := write(t, s, func(tx *store.Tx) error {
		if _, err := search.Approve(tx, c.ID); err != nil {
			return err
		}
		a, _, err := apps.Create(tx, apps.NewApplication{Company: "Acme", Role: "Data Engineer", URL: "https://linkedin.com/jobs/view/42"})
		if err != nil {
			return err
		}
		appID = a.ID
		_, err = search.Link(tx, c.ID, a.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	out = add(t, s, search.Posting{Site: "x", URL: "https://www.linkedin.com/jobs/view/42", Company: "Acme", Role: "Data Engineer", FitNote: "no flags"},
		search.Posting{Site: "y", URL: "https://jobs.example.org/1", Company: "Acme", Role: "Data Engineer", FitNote: "no flags"})
	if out[0].Result != "already-applied" || out[0].AppID != appID || out[1].Result != "already-applied" {
		t.Fatalf("%+v", out)
	}
	// Split undoes a wrong merge.
	var to *search.Candidate
	if err := write(t, s, func(tx *store.Tx) (err error) { _, to, err = search.Split(tx, c.ID, gob.URL); return err }); err != nil {
		t.Fatal(err)
	}
	if to.State != "new" || len(to.Sources) != 1 || to.ID == c.ID {
		t.Fatalf("%+v", to)
	}
}

func TestDismissalReasons(t *testing.T) {
	s := newStore(t)
	var ps []search.Posting
	for _, co := range []string{"A", "B", "C", "D", "E", "F"} {
		ps = append(ps, search.Posting{Site: "s", URL: "https://x.org/" + co, Company: co, Role: "Dev", FitNote: "no flags"})
	}
	add(t, s, ps...)
	reasons := map[string]string{"a-dev": "Crypto", "b-dev": "crypto.", "c-dev": "crypto", "d-dev": "on-site Córdoba", "e-dev": " CRYPTO "}
	for id, r := range reasons {
		if err := write(t, s, func(tx *store.Tx) error { _, err := search.Dismiss(tx, id, r); return err }); err != nil {
			t.Fatal(err)
		}
	}
	got, err := search.DismissalReasons(s.R())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Count != 4 || got[1].Count != 1 {
		t.Fatalf("%+v", got)
	}
}
