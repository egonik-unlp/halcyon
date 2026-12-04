package search_test

import (
	"errors"
	"strings"
	"testing"

	"halcyon/internal/search"
	"halcyon/internal/store"
)

var targets = search.Targets{
	Remote:         true,
	Areas:          []search.Term{{Name: "CABA/GBA", Keywords: []string{"CABA", "GBA", "Buenos Aires", "AMBA"}}},
	Relocation:     []string{"relocation", "relocate", "reubicación"},
	AvoidedSectors: []search.Term{{Name: "crypto", Keywords: []string{"crypto", "web3", "blockchain"}}, {Name: "betting", Keywords: []string{"betting", "apuestas"}}},
	ExcludedStacks: []search.Term{{Name: "Rails", Keywords: []string{"Rails", "Ruby on Rails"}}},
	TooJunior:      []string{"junior", "jr", "trainee", "intern", "pasante"},
}

func TestFitGate(t *testing.T) {
	for _, c := range []struct {
		in   search.FitInput
		want string
	}{
		{search.FitInput{Company: "Acme", Role: "Data Engineer", WorkMode: "remote", Text: "Python and SQL."}, "no flags"},
		{search.FitInput{Role: "Backend Engineer", WorkMode: "hybrid", Location: "Rosario, Santa Fe"}, "hybrid in Rosario, Santa Fe"},
		{search.FitInput{Role: "Backend Engineer", WorkMode: "hybrid", Location: "Palermo, CABA"}, "no flags"},
		{search.FitInput{Role: "Backend Engineer", WorkMode: "onsite", Location: "Ciudad de Buenos Aires"}, "no flags"},
		{search.FitInput{Role: "Jr. Data Analyst", WorkMode: "remote"}, "too junior"},
		{search.FitInput{Role: "Ruby on Rails Developer", WorkMode: "remote"}, "Rails"},
		{search.FitInput{Role: "Backend", WorkMode: "remote", Text: "Rails app. We love Rails. Rails!"}, "Rails"},
		{search.FitInput{Role: "Backend", WorkMode: "remote", Text: "Some Rails exposure is a plus."}, "no flags"},
		{search.FitInput{Company: "Coinly", Role: "ML Engineer", WorkMode: "remote", Text: "A Web3 wallet. Relocation to Lisbon offered."}, "sector: crypto; relocation"},
		{search.FitInput{Role: "Analista de datos", WorkMode: "remote", Text: "Plataforma de apuestas deportivas"}, "sector: betting"},
		{search.FitInput{Role: "Internal tools engineer", WorkMode: "remote"}, "no flags"}, // "intern" is a whole word only
	} {
		if got := search.FitNote(search.FitGate(&targets, c.in)); got != c.want {
			t.Errorf("%+v: got %q, want %q", c.in, got, c.want)
		}
	}
}

func TestTargetsLiveInThePage(t *testing.T) {
	s := newStore(t)
	if _, err := search.LoadTargets(s.R()); !errors.Is(err, search.ErrNoTargets) {
		t.Fatalf("want ErrNoTargets, got %v", err)
	}
	if err := write(t, s, func(tx *store.Tx) error {
		_, err := tx.Exec(`INSERT INTO pages (slug, kind, title, body_md, updated_at) VALUES ('profile/targets', 'profile', 'Job targets', '# Job targets\n\n## Fit gate\n\nFlag things.\n', '')`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ { // the second write replaces the block instead of adding one
		if err := write(t, s, func(tx *store.Tx) error { return search.SetTargets(tx, targets) }); err != nil {
			t.Fatal(err)
		}
	}
	var body string
	s.R().QueryRow(`SELECT body_md FROM pages WHERE slug = 'profile/targets'`).Scan(&body)
	if strings.Count(body, "```fit-gate") != 1 || !strings.Contains(body, "Flag things.") {
		t.Fatal(body)
	}
	got, err := search.LoadTargets(s.R())
	if err != nil || got.CentreMentions != 3 || len(got.AvoidedSectors) != 2 {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := search.ParseTargets("```fit-gate\n{\"remote\": true, \"oops\": 1}\n```"); err == nil {
		t.Fatal("an unknown member was accepted")
	}
}

func TestStandingAnswersNeedConsent(t *testing.T) {
	s := newStore(t)
	for _, bad := range []search.StandingAnswer{
		{Question: "Notice period", Answer: "Immediately", Context: "Acme form"},
		{Question: "Notice period", Answer: "Immediately", AgreedAt: "2026-12-03"},
	} {
		if err := write(t, s, func(tx *store.Tx) error { _, err := search.PutStandingAnswer(tx, bad); return err }); err == nil {
			t.Errorf("%+v was stored", bad)
		}
	}
	if err := write(t, s, func(tx *store.Tx) error {
		_, err := search.PutStandingAnswer(tx, search.StandingAnswer{Question: "Notice period", Answer: "Immediately", AgreedAt: "2026-12-03", Context: "Acme form, notice question"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	all, _ := search.StandingAnswers(s.R())
	if len(all) != 1 || all[0].Key != "notice-period" || all[0].AgreedAt != "2026-12-03" {
		t.Fatalf("%+v", all)
	}
}

func TestAddRunsTheGate(t *testing.T) {
	s := newStore(t)
	if err := write(t, s, func(tx *store.Tx) error { return search.SetTargets(tx, targets) }); err != nil {
		t.Fatal(err)
	}
	add(t, s, search.Posting{Site: "s", URL: "https://x.org/1", Company: "Coinly", Role: "Data Engineer", WorkMode: "remote", PostingText: "A crypto exchange.", FitNote: "no flags"},
		search.Posting{Site: "s", URL: "https://x.org/2", Company: "Acme", Role: "Data Engineer", WorkMode: "hybrid", Location: "Córdoba", FitNote: "asks 8 years"})
	a, _ := search.Get(s.R(), "coinly-data-engineer")
	b, _ := search.Get(s.R(), "acme-data-engineer")
	if a.FitNote != "sector: crypto" || b.FitNote != "asks 8 years; hybrid in Córdoba" {
		t.Fatalf("%q / %q", a.FitNote, b.FitNote)
	}
}
