package proposals_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"halcyon/internal/apps"
	"halcyon/internal/databank"
	"halcyon/internal/fixture"
	"halcyon/internal/proposals"
	"halcyon/internal/reconcile"
	"halcyon/internal/store"
)

func write(s *store.Store, fn func(tx *store.Tx) error) error {
	return s.Write(context.Background(), store.ActorCLI, "test", fn)
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func build(t *testing.T, s *store.Store) *reconcile.Built {
	t.Helper()
	l, err := databank.Load(s.R())
	must(t, err)
	return reconcile.Build(l.Sources, l.PerSource, l.Decisions, fixture.Now, l.Options(reconcile.Options{}))
}

func propose(t *testing.T, s *store.Store, raw, app string) *proposals.Proposal {
	t.Helper()
	var p *proposals.Proposal
	must(t, write(s, func(tx *store.Tx) (err error) { p, err = proposals.Propose(tx, []byte(raw), "agent", app); return err }))
	return p
}

const talk = `{"id": "talk-2026", "label": "A talk on tracing", "document": "conversation", "lang": "en", "priority": 0.5,
  "records": [{"collection": "projects", "key": "lumen", "fields": {"name": "Lumen", "summary": {"en": "A talk demo.", "es": "Una demo."},
  "repository": "https://example.org/lumen", "languages": ["Go"], "role": "creator", "status": "active"}}]}`

func hasProject(b *reconcile.Built, key string) bool {
	for _, p := range b.Data.Projects {
		if p.Key == key {
			return true
		}
	}
	return false
}

// A proposal never reaches the databank until accepted; accepting makes it a source.
func TestProposalWaitsForAcceptance(t *testing.T) {
	s := fixture.Store(t, t.TempDir())
	p := propose(t, s, talk, "")
	if p.Status != "pending" || p.Kind != "facts" || !strings.HasSuffix(p.ID, "-talk-2026") {
		t.Fatalf("proposal: %+v", p)
	}
	if hasProject(build(t, s), "lumen") {
		t.Fatal("a pending proposal reached the databank")
	}
	var res *proposals.AcceptResult
	must(t, write(s, func(tx *store.Tx) (err error) { res, err = proposals.Accept(tx, "talk-2026", nil); return err }))
	if res.Source != "talk-2026" || res.Proposal.Status != "accepted" || res.Proposal.DecidedAt == "" {
		t.Fatalf("accept: %+v %+v", res, res.Proposal)
	}
	if !hasProject(build(t, s), "lumen") {
		t.Fatal("accepted proposal not in the databank")
	}
	if err := write(s, func(tx *store.Tx) error { _, err := proposals.Accept(tx, p.ID, nil); return err }); err == nil {
		t.Fatal("accepted twice")
	}
}

// Open questions block accepting; answering them brings the proposal back to pending.
func TestQuestionsBlockAccepting(t *testing.T) {
	s := fixture.Store(t, t.TempDir())
	raw := strings.Replace(talk, `"priority"`, `"inbox": {"questions": ["Which year?"], "schemaGaps": []}, "priority"`, 1)
	p := propose(t, s, raw, "")
	if p.Status != "needs-answer" {
		t.Fatalf("status %s", p.Status)
	}
	err := write(s, func(tx *store.Tx) error { _, err := proposals.Accept(tx, p.ID, nil); return err })
	if err == nil || !strings.Contains(err.Error(), "open question") {
		t.Fatalf("accept with questions: %v", err)
	}
	must(t, write(s, func(tx *store.Tx) (err error) { p, err = proposals.Answer(tx, p.ID, "Which year?", "2026"); return err }))
	if p.Status != "pending" || len(p.Answered) != 1 {
		t.Fatalf("after answering: %+v", p)
	}
	gaps := strings.Replace(talk, `"priority"`, `"inbox": {"schemaGaps": ["talks have no collection"]}, "priority"`, 1)
	gaps = strings.Replace(gaps, "talk-2026", "talk-b", 1)
	g := propose(t, s, gaps, "")
	err = write(s, func(tx *store.Tx) error { _, err := proposals.Accept(tx, g.ID, nil); return err })
	if err == nil || !strings.Contains(err.Error(), "schema gap") {
		t.Fatalf("accept with schema gaps: %v", err)
	}
}

// depends_on orders acceptance; supersedes marks the older proposal as replaced, rejected in one action.
func TestRelations(t *testing.T) {
	s := fixture.Store(t, t.TempDir())
	a := propose(t, s, talk, "")
	dep := strings.Replace(strings.Replace(talk, "talk-2026", "talk-dep", 1), "lumen", "lumen-2", 1)
	dep = strings.Replace(dep, `"priority"`, `"relations": {"dependsOn": ["`+a.ID+`"]}, "priority"`, 1)
	b := propose(t, s, dep, "")
	err := write(s, func(tx *store.Tx) error { _, err := proposals.Accept(tx, b.ID, nil); return err })
	if err == nil || !strings.Contains(err.Error(), "accept "+a.ID+" first") {
		t.Fatalf("accepting before its dependency: %v", err)
	}

	newer := strings.Replace(talk, "talk-2026", "talk-v2", 1)
	newer = strings.Replace(newer, `"priority"`, `"relations": {"supersedes": ["`+a.ID+`"]}, "priority"`, 1)
	n := propose(t, s, newer, "")
	old, err := proposals.Get(s.R(), a.ID)
	must(t, err)
	if len(old.ReplacedBy) != 1 || old.ReplacedBy[0] != n.ID {
		t.Fatalf("replaced by: %v", old.ReplacedBy)
	}
	must(t, write(s, func(tx *store.Tx) error { _, err := proposals.RejectReplaced(tx, a.ID); return err }))
	decided, err := proposals.List(s.R(), "decided")
	must(t, err)
	if len(decided) != 1 || decided[0].Reason != "replaced by "+n.ID || decided[0].DecidedAt == "" {
		t.Fatalf("decided: %+v", decided)
	}
	if err := write(s, func(tx *store.Tx) error { _, err := proposals.Accept(tx, b.ID, nil); return err }); err == nil ||
		!strings.Contains(err.Error(), "rejected") {
		t.Fatalf("depending on a rejected proposal: %v", err)
	}
	if err := write(s, func(tx *store.Tx) error {
		_, err := proposals.Propose(tx, []byte(strings.Replace(talk, `"priority"`,
			`"relations": {"dependsOn": ["nope"]}, "priority"`, 1)), "agent", "")
		return err
	}); !errors.Is(err, proposals.ErrNotFound) {
		t.Fatalf("relation to an unknown proposal: %v", err)
	}
}

// An accepted fact that disagrees with a source opens a conflict question; a broken one is refused.
func TestAcceptGoesThroughReconciliation(t *testing.T) {
	s := fixture.Store(t, t.TempDir())
	conflict := `{"id": "start-date", "label": "Acme start", "document": "conversation", "lang": "en", "priority": 0.5,
	  "records": [{"collection": "positions", "key": "acme", "fields": {"period": {"start": "2019-06"}}}]}`
	p := propose(t, s, conflict, "")
	var res *proposals.AcceptResult
	must(t, write(s, func(tx *store.Tx) (err error) { res, err = proposals.Accept(tx, p.ID, nil); return err }))
	found := false
	for _, q := range build(t, s).Questions {
		if q.Path == "positions/acme/period" && q.Kind == "conflict" {
			found = true
		}
	}
	if !found || res.NewQuestions != 1 {
		t.Fatalf("no conflict question for the date (new questions %d)", res.NewQuestions)
	}

	broken := `{"id": "orphan", "label": "Orphan", "document": "conversation", "lang": "en", "priority": 0.5,
	  "records": [{"collection": "contributions", "key": "ghost", "fields": {"position": "nowhere", "title": {"en": "G", "es": "G"}}}]}`
	o := propose(t, s, broken, "")
	err := write(s, func(tx *store.Tx) error { _, err := proposals.Accept(tx, o.ID, nil); return err })
	var refused *proposals.BuildRefused
	if !errors.As(err, &refused) {
		t.Fatalf("broken proposal accepted: %v", err)
	}
	still, _ := proposals.Get(s.R(), o.ID)
	var n int
	s.DB.QueryRow(`SELECT count(*) FROM sources WHERE id = 'orphan'`).Scan(&n)
	if still.Status != "pending" || n != 0 {
		t.Fatalf("a refused accept left changes: %s, %d source(s)", still.Status, n)
	}
}

// Leaving records out of an accepted proposal.
func TestAcceptExcluding(t *testing.T) {
	s := fixture.Store(t, t.TempDir())
	two := strings.Replace(talk, `]}`, `, {"collection": "links", "key": "blog", "fields": {"platform": "Blog", "url": "https://example.org/blog"}}]}`, 1)
	p := propose(t, s, two, "")
	if err := write(s, func(tx *store.Tx) error { _, err := proposals.Accept(tx, p.ID, []string{"links/none"}); return err }); err == nil {
		t.Fatal("excluded an unknown record")
	}
	must(t, write(s, func(tx *store.Tx) error { _, err := proposals.Accept(tx, p.ID, []string{"links/blog"}); return err }))
	b := build(t, s)
	if !hasProject(b, "lumen") || len(b.Data.Links) != 1 {
		t.Fatalf("exclusion: lumen %v, %d links", hasProject(b, "lumen"), len(b.Data.Links))
	}
	got, _ := proposals.Get(s.R(), p.ID)
	if len(got.Excluded) != 1 || got.Excluded[0] != "links/blog" {
		t.Fatalf("excluded not kept: %v", got.Excluded)
	}
}

// Citing a pending proposal needs an allowance on that one application.
func TestUnreviewedAllowance(t *testing.T) {
	s := fixture.Store(t, t.TempDir())
	var one, two *apps.Application
	must(t, write(s, func(tx *store.Tx) (err error) {
		if one, _, err = apps.Create(tx, apps.NewApplication{Company: "Acme", Posting: []byte("x")}); err != nil {
			return err
		}
		two, _, err = apps.Create(tx, apps.NewApplication{Company: "Globex", Posting: []byte("y")})
		return err
	}))
	p := propose(t, s, talk, one.ID)
	if !strings.Contains(p.Origin, one.ID) {
		t.Fatalf("origin: %s", p.Origin)
	}
	must(t, write(s, func(tx *store.Tx) (err error) {
		one, err = proposals.Allow(tx, one.ID, "talk-2026", "the owner agreed")
		return err
	}))
	two, _ = apps.Get(s.R(), two.ID)
	if !proposals.Allowed(s.R(), one, p.ID) || proposals.Allowed(s.R(), two, p.ID) {
		t.Fatal("the allowance must hold for its application only")
	}
	if len(one.Unreviewed) != 1 || one.Unreviewed[0].Note != "the owner agreed" {
		t.Fatalf("allowance not recorded: %+v", one.Unreviewed)
	}
	// A legacy allowance by file id resolves to the proposal.
	legacy := []apps.Unreviewed{{Proposal: "talk-2026"}}
	must(t, write(s, func(tx *store.Tx) (err error) {
		two, err = apps.Edit(tx, two.ID, apps.Update{Unreviewed: &legacy})
		return err
	}))
	if !proposals.Allowed(s.R(), two, p.ID) {
		t.Fatal("a file-id allowance does not resolve")
	}
}

// emptyStore is a new store with only the languages set, as /onboard leaves it before the first
// proposal.
func emptyStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Init(t.TempDir() + "/halcyon.db")
	must(t, err)
	t.Cleanup(func() { s.Close() })
	s.Now = func() time.Time { return fixture.Now }
	must(t, write(s, func(tx *store.Tx) error { return store.SetSetting(tx, "languages", "en") }))
	return s
}

func accept(s *store.Store, id string) error {
	return write(s, func(tx *store.Tx) error { _, err := proposals.Accept(tx, id, nil); return err })
}

// The first proposal over an empty store is accepted although the databank does not validate yet:
// what it lacks was lacking before. A later proposal that adds a problem of its own is still refused.
func TestAcceptOverAnIncompleteDatabank(t *testing.T) {
	s := emptyStore(t)
	if b := build(t, s); b.Data != nil || len(b.Issues) == 0 {
		t.Fatalf("an empty databank validates: %v", b.Issues)
	}
	profile := `{"id": "onboard-cv", "label": "CV", "document": "d-cv", "lang": "en", "priority": 1,
	  "records": [{"collection": "profile", "key": "main", "fields": {"fullName": "Ada Example", "headline": {"en": "Backend engineer"}}}]}`
	must(t, accept(s, propose(t, s, profile, "").ID))
	before := build(t, s)
	if before.Data != nil {
		t.Fatal("the databank should still be incomplete")
	}

	breaks := `{"id": "onboard-bad-status", "label": "Bad status", "document": "d-cv", "lang": "en", "priority": 1,
	  "records": [{"collection": "projects", "key": "lumen", "fields": {"name": "Lumen", "summary": {"en": "A demo."},
	  "repository": "https://example.org/lumen", "languages": ["Go"], "role": "creator", "status": "no-such-status"}}]}`
	o := propose(t, s, breaks, "")
	err := accept(s, o.ID)
	var refused *proposals.BuildRefused
	if !errors.As(err, &refused) {
		t.Fatalf("a proposal that adds an issue was accepted: %v", err)
	}
	for _, d := range refused.Details {
		for _, i := range before.Issues {
			if d == i.Path+": "+i.Message {
				t.Errorf("an issue that was already there is reported: %s", d)
			}
		}
	}
	if len(refused.Details) != 1 || !strings.HasPrefix(refused.Details[0], "projects.0.status") {
		t.Fatalf("the refusal should name the bad status only: %q", refused.Details)
	}
}
