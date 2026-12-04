package check_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"halcyon/internal/apps"
	"halcyon/internal/check"
	"halcyon/internal/fixture"
	"halcyon/internal/hints"
	"halcyon/internal/proposals"
	"halcyon/internal/store"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func write(s *store.Store, fn func(tx *store.Tx) error) error {
	return s.Write(context.Background(), store.ActorCLI, "test", fn)
}

const hintFile = `{"id": "sector", "label": "Sector experience", "inbox": {"received": "2026-12-03", "from": "letter run", "status": "pending", "questions": []},
 "whyNotOnCv": "A description of sectors, not a record.",
 "hints": [{"key": "health", "fact": "Built data tools for a health client.", "canSay": "worked on health data products",
   "mustNotSay": ["Initrode"], "mustNotImply": ["that he is a clinician"], "fitsWhen": ["health postings"], "confidence": "confirmed", "evidence": ["chat"]}]}`

const talk = `{"id": "talk-2026", "label": "A talk", "document": "conversation", "lang": "en", "priority": 0.5,
  "records": [{"collection": "projects", "key": "lumen", "fields": {"name": "Lumen", "summary": {"en": "A demo.", "es": "Una demo."},
  "repository": "https://example.org/lumen", "languages": ["Go"], "role": "creator", "status": "active"}}]}`

type env struct {
	s        *store.Store
	app      *apps.Application
	hint     string // the hint's proposal
	proposal string
}

func setup(t *testing.T, edits ...fixture.Edit) *env {
	t.Helper()
	e := &env{s: fixture.Store(t, t.TempDir(), edits...)}
	must(t, write(e.s, func(tx *store.Tx) (err error) {
		if e.app, _, err = apps.Create(tx, apps.NewApplication{Company: "Hooli", Posting: []byte("Data engineer")}); err != nil {
			return err
		}
		if e.hint, _, err = hints.Propose(tx, []byte(hintFile), "sector.json"); err != nil {
			return err
		}
		p, err := proposals.Propose(tx, []byte(talk), "agent", "")
		if err == nil {
			e.proposal = p.ID
		}
		return err
	}))
	return e
}

func (e *env) letter(t *testing.T, body string, cs ...apps.Claim) *check.Result {
	t.Helper()
	var a *apps.Artifact
	must(t, write(e.s, func(tx *store.Tx) (err error) { a, err = apps.PutLetter(tx, e.app.ID, "en", body, cs); return err }))
	r, err := check.Check(e.s.R(), a.ID, fixture.Now)
	must(t, err)
	return r
}

func rules(r *check.Result) []string {
	var out []string
	for _, p := range r.Problems {
		out = append(out, p.Rule)
	}
	slices.Sort(out)
	return out
}

func cite(text string, targets ...string) apps.Claim { return apps.Claim{Text: text, Cite: targets} }

func TestCiteOrFrame(t *testing.T) {
	e := setup(t)
	r := e.letter(t, "Dear team,\n\nI have ten years of experience with data. Your mission matters.")
	if r.OK || !slices.Equal(rules(r), []string{"uncited-sentence"}) || !strings.Contains(r.Problems[0].Message, "I have ten years of experience") {
		t.Fatalf("an uncited claim: %+v", r.Problems)
	}
	body := "Dear team,\n\nI built search evaluation tools at Acme. I love your product."
	r = e.letter(t, body, cite("I built search evaluation tools at Acme.", "contributions/search-tool", "positions/acme"),
		apps.Claim{Text: "I love your product.", Framing: true})
	if !r.OK {
		t.Fatalf("a cited letter fails: %+v", r.Problems)
	}
	r = e.letter(t, body, cite("I built search evaluation tools at Acme.", "contributions/nope", "research/"+e.app.ID),
		apps.Claim{Text: "I love your product.", Framing: true, Cite: []string{"profile"}},
		cite("I led a team of forty.", "positions/acme"))
	want := []string{"cite-unknown", "cite-unknown", "claim-not-in-letter", "framing-with-cite"}
	if !slices.Equal(rules(r), want) {
		t.Fatalf("rules %v, want %v: %+v", rules(r), want, r.Problems)
	}
	if !strings.Contains(r.Problems[1].Message, "research/") {
		t.Fatalf("research must not be citable: %+v", r.Problems)
	}
}

func TestSpanishFirstPerson(t *testing.T) {
	for s, want := range map[string]bool{"Trabajé cinco años en datos.": true, "Así es la propuesta.": false, "Mi experiencia incluye Go.": true,
		"La empresa busca ingenieros.": false, "Construí herramientas.": true} {
		if got := check.IsFirstPerson(s, "es"); got != want {
			t.Errorf("IsFirstPerson(%q) = %v", s, got)
		}
	}
	if got := check.Sentences("Hi **there**. I did it! it continues. Next\n\nNew para"); len(got) != 4 || got[0] != "Hi there." || got[1] != "I did it! it continues." {
		t.Errorf("sentences %q", got)
	}
}

func TestHintsAndProposals(t *testing.T) {
	e := setup(t)
	body := "I worked on health data products. I gave a talk on Lumen."
	cs := []apps.Claim{cite("I worked on health data products.", "hint:sector#health"), cite("I gave a talk on Lumen.", "proposal:talk-2026")}
	r := e.letter(t, body, cs...)
	if !slices.Equal(rules(r), []string{"hint-unusable", "proposal-unreviewed"}) {
		t.Fatalf("pending hint and proposal: %+v", r.Problems)
	}
	if len(r.Reminders) != 1 || r.Reminders[0].MustNotImply[0] != "that he is a clinician" {
		t.Fatalf("review reminders: %+v", r.Reminders)
	}
	must(t, write(e.s, func(tx *store.Tx) error {
		if _, err := proposals.Accept(tx, e.hint, nil); err != nil {
			return err
		}
		_, err := proposals.Allow(tx, e.app.ID, e.proposal, "")
		return err
	}))
	if r = e.letter(t, body+" ", cs...); !r.OK {
		t.Fatalf("accepted hint and allowed proposal: %+v", r.Problems)
	}
	must(t, write(e.s, func(tx *store.Tx) error { _, err := proposals.Reject(tx, e.proposal, "wrong year"); return err }))
	if r = e.letter(t, body, cs...); !slices.Equal(rules(r), []string{"proposal-rejected"}) || !strings.Contains(r.Problems[0].Message, "wrong year") {
		t.Fatalf("rejected proposal: %+v", r.Problems)
	}
}

func TestDisclosure(t *testing.T) {
	e := setup(t)
	body := "I built a sensor platform for Globex. Initrode was a client too."
	cs := []apps.Claim{cite("I built a sensor platform for Globex.", "contributions/data-platform"), {Text: "Initrode was a client too.", Framing: true}}
	r := e.letter(t, body, cs...)
	if !slices.Equal(rules(r), []string{"must-not-say", "private-client"}) {
		t.Fatalf("private client and mustNotSay: %+v", r.Problems)
	}
	allow := []string{"Globex", "Initrode"}
	must(t, write(e.s, func(tx *store.Tx) error {
		_, err := apps.Edit(tx, e.app.ID, apps.Update{ClientAllowances: &allow})
		return err
	}))
	if r = e.letter(t, body+" ", cs...); !r.OK {
		t.Fatalf("allowed clients: %+v", r.Problems)
	}

	g := setup(t, fixture.SetField("contributions/data-platform/disclosure", "generic-only"))
	allowed := []string{"Globex"}
	must(t, write(g.s, func(tx *store.Tx) error {
		_, err := apps.Edit(tx, g.app.ID, apps.Update{ClientAllowances: &allowed})
		return err
	}))
	copied := "I built the Globex ingestion pipeline for 364 sensors."
	r = g.letter(t, copied, cite(copied, "contributions/data-platform"))
	if !slices.Equal(rules(r), []string{"generic-only-client", "generic-only-overlap"}) || !strings.Contains(r.Problems[1].Message, "data-platform") {
		t.Fatalf("a copied generic-only detail: %+v", r.Problems)
	}
}

// A failing check blocks "done" and approval; fixing and re-checking clears it.
func TestFailingCheckBlocksThePackage(t *testing.T) {
	e := setup(t)
	r := e.letter(t, "I have ten years of experience.")
	must(t, write(e.s, func(tx *store.Tx) error { return check.Save(tx, r) }))
	done := "done"
	markDone := func(tx *store.Tx) error { _, err := apps.Edit(tx, e.app.ID, apps.Update{Status: &done}); return err }
	if err := write(e.s, markDone); err == nil || !strings.Contains(err.Error(), "check fails") {
		t.Fatalf("done with a failing check: %v", err)
	}
	r = e.letter(t, "I built search evaluation tools.", cite("I built search evaluation tools.", "contributions/search-tool"))
	if err := write(e.s, markDone); err == nil || !strings.Contains(err.Error(), "not checked") {
		t.Fatalf("done before re-checking: %v", err)
	}
	must(t, write(e.s, func(tx *store.Tx) error { return check.Save(tx, r) }))
	must(t, write(e.s, markDone))
}

func TestTailoredCV(t *testing.T) {
	e := setup(t)
	put := func(sel string) *check.Result {
		var a *apps.Artifact
		must(t, write(e.s, func(tx *store.Tx) (err error) { a, err = apps.PutCV(tx, e.app.ID, "en", []byte(sel)); return err }))
		r, err := check.Check(e.s.R(), a.ID, fixture.Now)
		must(t, err)
		return r
	}
	ok := put(`{"lang":"en","summary":{"text":"Engineer who built search evaluation tools.","cite":["contributions/search-tool"]},
		"sections":[{"section":"experience","items":[{"key":"positions/acme","contributions":["contributions/search-tool"]}]}]}`)
	if !ok.OK {
		t.Fatalf("a good CV fails: %+v", ok.Problems)
	}
	r := put(`{"lang":"en","summary":{"text":"Engineer who worked with Initrode."},"sections":[{"section":"experience","items":[{"key":"positions/acme"}]}]}`)
	got := rules(r)
	if !slices.Contains(got, "cite-missing") || !slices.Contains(got, "must-not-say") || !slices.Contains(got, "summary-new-fact") {
		t.Fatalf("summary problems: %v %+v", got, r.Problems)
	}
}
