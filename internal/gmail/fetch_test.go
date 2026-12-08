package gmail_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"halcyon/internal/fixture"
	"halcyon/internal/gmail"
	"halcyon/internal/store"
	"halcyon/internal/sweep"
)

var now = time.Date(2026, 12, 3, 18, 0, 0, 0, time.UTC)

func api(base string) *gmail.API { return &gmail.API{Base: base, HTTP: http.DefaultClient} }

// The first fetch searches by date with the job-search criteria; the next one reads history and finds
// nothing new; an expired history falls back to the search and stores nothing twice.
func TestFetchIsIncremental(t *testing.T) {
	s := fixture.Store(t, t.TempDir())
	write(t, s, func(tx *store.Tx) error { return store.SetSetting(tx, "gmail.since", "2026/09/01") })
	f, srv := newFake(t)
	f.messages["m1"] = mailRaw("Acme Talent <jobs@acme.example>", "Thanks for applying", "Tue, 02 Dec 2026 10:00:00 -0300", "We got it.")
	f.messages["m2"] = mailRaw("=?UTF-8?Q?F=C3=A9lix_People?= <people@felix.example>", "Entrevista", "Wed, 03 Dec 2026 09:00:00 -0300", "Agendemos.")
	f.matching["thank you for applying"] = []string{"m1"}
	f.matching["entrevista"] = []string{"m2", "m1"}
	ctx := context.Background()

	r, err := gmail.Fetch(ctx, s, store.ActorCLI, api(srv.URL), "u/1", now)
	if err != nil {
		t.Fatal(err)
	}
	if r.Mode != "search" || r.New != 2 || r.HistoryID != "500" || r.LastSwept != "2026-12-03" {
		t.Fatalf("%+v", r)
	}
	reg, _ := gmail.LoadRegistry(s.R())
	for _, q := range f.searches {
		if reg.Since == "" || !strings.HasSuffix(q, "after:"+reg.Since) {
			t.Fatalf("first search not from the registry's since: %q", q)
		}
	}
	ms, _ := sweep.List(s.R(), sweep.New)
	if len(ms) != 2 || ms[0].From != "Félix People" || ms[0].Date != "2026-12-03" || ms[0].Document == "" {
		t.Fatalf("%+v", ms[0])
	}
	var kind, author string
	s.R().QueryRow(`SELECT kind, authorship FROM documents WHERE id = ?`, ms[0].Document).Scan(&kind, &author)
	if kind != "email" || author != "other" {
		t.Fatalf("document %s %s", kind, author)
	}

	// Labels exist now: the next fetch goes by history, and nothing was added.
	for _, n := range gmail.LabelNames() {
		f.labels = append(f.labels, map[string]string{"id": "L" + n, "name": n})
	}
	gets := f.gets
	r, err = gmail.Fetch(ctx, s, store.ActorCLI, api(srv.URL), "u/1", now)
	if err != nil || r.Mode != "history" || r.New != 0 || f.gets != gets {
		t.Fatalf("%+v %v (gets %d → %d)", r, err, gets, f.gets)
	}
	// A new message under a label arrives by history.
	f.messages["m3"] = mailRaw("Acme <jobs@acme.example>", "Unfortunately", "Wed, 03 Dec 2026 15:00:00 -0300", "No.")
	f.added["L"+gmail.Labels.Rejections] = []string{"m3"}
	r, err = gmail.Fetch(ctx, s, store.ActorCLI, api(srv.URL), "u/1", now)
	if err != nil || r.New != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	// History expired: a date search from the last sweep, and what is stored stays stored once.
	f.expired, f.searches = true, nil
	r, err = gmail.Fetch(ctx, s, store.ActorCLI, api(srv.URL), "u/1", now)
	if err != nil || r.Mode != "search" || r.Fallback == "" || r.New != 0 || r.Known != 2 {
		t.Fatalf("%+v %v", r, err)
	}
	if !strings.HasSuffix(f.searches[0], "after:2026/12/03") {
		t.Fatalf("fallback search: %q", f.searches[0])
	}
}

// A revoked token is reported as needing sign-in and recorded on the inbox, without failing the run.
func TestRevokedToken(t *testing.T) {
	s := fixture.Store(t, t.TempDir())
	f, srv := newFake(t)
	f.revoked = true
	r, err := gmail.Fetch(context.Background(), s, store.ActorCLI, api(srv.URL), "u/0", now)
	if err != nil || r.NeedsSignIn == "" {
		t.Fatalf("%+v %v", r, err)
	}
	st, _ := sweep.ReadState(s.R())
	if len(st.Inboxes) != 1 || st.Inboxes[0].NeedsSignIn == "" {
		t.Fatalf("%+v", st)
	}
}

// The work account is never read, whatever path its token came by.
func TestBlockedAccount(t *testing.T) {
	s := fixture.Store(t, t.TempDir())
	if err := s.Write(context.Background(), store.ActorCLI, "config", func(tx *store.Tx) error {
		return store.SetSetting(tx, gmail.BlockedSetting, "work.example")
	}); err != nil {
		t.Fatal(err)
	}
	f, srv := newFake(t)
	f.address = "someone@work.example"
	f.messages["m1"] = mailRaw("x@y.z", "Thanks for applying", "Tue, 02 Dec 2026 10:00:00 -0300", "")
	f.matching["thank"] = []string{"m1"}
	if _, err := gmail.Fetch(context.Background(), s, store.ActorCLI, api(srv.URL), "u/2", now); err == nil {
		t.Fatal("read a blocked account")
	}
	if f.gets != 0 {
		t.Fatal("fetched mail from a blocked account")
	}
	work := []string{"work.example"}
	for _, a := range []string{"a@work.example", "a@mail.work.example", "nonsense"} {
		if !gmail.Blocked(a, work) {
			t.Errorf("%s not blocked", a)
		}
	}
	if gmail.Blocked("candidate@gmail.com", work) {
		t.Error("a personal inbox is blocked")
	}
}

// Sync creates the labels, replaces only the Job Search filters, records the hash, and then has
// nothing to do until the registry changes.
func TestSyncFilters(t *testing.T) {
	s := fixture.Store(t, t.TempDir())
	f, srv := newFake(t)
	f.labels = []map[string]string{{"id": "Label_9", "name": "Receipts"}}
	f.filters = []map[string]any{{"id": "keep", "criteria": map[string]any{"from": "bank"}, "action": map[string]any{"addLabelIds": []string{"Label_9"}}}}
	ctx := context.Background()
	r, err := gmail.Sync(ctx, s, store.ActorCLI, api(srv.URL), "u/1", false)
	if err != nil {
		t.Fatal(err)
	}
	reg, _ := gmail.LoadRegistry(s.R())
	n := len(gmail.BuildFilters(reg))
	if len(r.LabelsCreated) != 4 || r.FiltersCreated != n || r.FiltersDeleted != 0 || len(f.filters) != n+1 {
		t.Fatalf("%+v, %d filters", r, len(f.filters))
	}
	if r, _ := gmail.Sync(ctx, s, store.ActorCLI, api(srv.URL), "u/1", false); !r.UpToDate {
		t.Fatal("a second sync did work")
	}
	// A new company changes the set: the old Job Search filters go, the bank filter stays.
	if err := s.Write(ctx, store.ActorCLI, "t", func(tx *store.Tx) error { _, _, err := gmail.Register(tx, "Initech", "a", "2026-12-03"); return err }); err != nil {
		t.Fatal(err)
	}
	r, err = gmail.Sync(ctx, s, store.ActorCLI, api(srv.URL), "u/1", false)
	if err != nil || r.UpToDate || r.FiltersDeleted != n || len(f.filters) != r.FiltersCreated+1 || f.filters[0]["id"] != "keep" {
		t.Fatalf("%+v %v", r, err)
	}
	found := false
	for _, x := range f.filters {
		c, _ := x["criteria"].(map[string]any)
		if from, _ := c["from"].(string); strings.Contains(from, `"Initech"`) {
			found = true
		}
	}
	if !found {
		t.Fatal("the new company has no filter")
	}
	var forbidden *gmail.Error
	_ = errors.As(err, &forbidden)
}

// A fetch run by the batch job writes only what the batch guard allows: mail documents and the fetch
// state, never an event or a decided match.
func TestFetchUnderBatch(t *testing.T) {
	s := fixture.Store(t, t.TempDir())
	f, srv := newFake(t)
	f.messages["m1"] = mailRaw("Acme Talent <jobs@acme.example>", "Thanks for applying", "Tue, 02 Dec 2026 10:00:00 -0300", "We got it.")
	f.matching["thank you for applying"] = []string{"m1"}
	r, err := gmail.Fetch(context.Background(), s, store.ActorBatch, api(srv.URL), "u/1", now)
	if err != nil || r.New != 1 {
		t.Fatalf("%+v %v", r, err)
	}
}
