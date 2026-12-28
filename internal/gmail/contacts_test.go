package gmail_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"halcyon/internal/apps"
	"halcyon/internal/fixture"
	"halcyon/internal/gmail"
	"halcyon/internal/store"
	"halcyon/internal/sweep"
)

func filtersHash(t *testing.T, s *store.Store) (string, []gmail.Filter) {
	t.Helper()
	reg, err := gmail.LoadRegistry(s.R())
	if err != nil {
		t.Fatal(err)
	}
	fs := gmail.BuildFilters(reg)
	return gmail.FiltersHash(gmail.FiltersXML(fs)), fs
}

// An application's contacts join the Job Search filters as senders of their own; without contacts the
// filter set, and so its hash, is what it was before contacts existed.
func TestContactsJoinTheFilters(t *testing.T) {
	s := fixture.Store(t, t.TempDir())
	var id string
	write(t, s, func(tx *store.Tx) error {
		a, _, err := apps.Create(tx, apps.NewApplication{Company: "Acme", Role: "Data Engineer"})
		if err != nil {
			return err
		}
		id = a.ID
		_, _, err = gmail.Register(tx, "Acme", a.ID, "2026-12-01")
		return err
	})
	before, _ := filtersHash(t, s)

	write(t, s, func(tx *store.Tx) error {
		if _, _, err := apps.SetContact(tx, id, apps.Contact{Name: "Dana Roe", Email: "Dana.Roe@Talent.Example", Role: "recruiter"}); err != nil {
			return err
		}
		_, _, err := apps.SetContact(tx, id, apps.Contact{Name: "Sam Poe"})
		return err
	})
	reg, _ := gmail.LoadRegistry(s.R())
	if len(reg.Contacts) != 2 || reg.Contacts[0].Email != "dana.roe@talent.example" || reg.Contacts[0].AppID != id ||
		reg.Contacts[0].Company != "Acme" || reg.Contacts[0].AddedAt != "2026-12-03" || reg.Contacts[1].GmailQuery() != `from:"Sam Poe"` {
		t.Fatalf("%+v", reg.Contacts)
	}
	after, fs := filtersHash(t, s)
	if after == before {
		t.Fatal("contacts did not change the filter set")
	}
	last := fs[len(fs)-1]
	if last.From != `dana.roe@talent.example OR "Sam Poe"` || last.Label != gmail.Labels.Applications {
		t.Fatalf("contact filter %+v", last)
	}

	write(t, s, func(tx *store.Tx) error {
		if _, err := apps.RemoveContact(tx, id, "dana.roe@talent.example"); err != nil {
			return err
		}
		_, err := apps.RemoveContact(tx, id, "sam  POE")
		return err
	})
	if h, _ := filtersHash(t, s); h != before {
		t.Fatal("removing the contacts did not restore the filter set")
	}
	var data string
	s.R().QueryRow(`SELECT data_json FROM applications WHERE id = ?`, id).Scan(&data)
	if strings.Contains(data, "contacts") {
		t.Fatalf("an empty contact list is stored: %s", data)
	}
}

// Updating a contact by name keeps them one person; a new address counts as newly added.
func TestSetContactUpdates(t *testing.T) {
	s := fixture.Store(t, t.TempDir())
	write(t, s, func(tx *store.Tx) error {
		a, _, err := apps.Create(tx, apps.NewApplication{Company: "Acme"})
		if err != nil {
			return err
		}
		if _, _, err := apps.SetContact(tx, a.ID, apps.Contact{}); err == nil {
			t.Fatal("a contact with neither name nor email")
		}
		if _, _, err := apps.SetContact(tx, a.ID, apps.Contact{Email: "not an address"}); err == nil {
			t.Fatal("a malformed address")
		}
		if _, _, err := apps.SetContact(tx, a.ID, apps.Contact{Name: "Dana Roe", Role: "recruiter"}); err != nil {
			return err
		}
		got, c, err := apps.SetContact(tx, a.ID, apps.Contact{Name: "dana roe", Email: "dana@talent.example"})
		if err != nil {
			return err
		}
		if len(got.Contacts) != 1 || c.Email != "dana@talent.example" || c.Role != "recruiter" || c.Name != "dana roe" {
			t.Fatalf("%+v", got.Contacts)
		}
		return nil
	})
}

// A sender added since an inbox's last sweep is searched back to its application's start, beside the
// history read; the found mail is stored once and the sweep names the application it belongs to.
func TestFetchSearchesBackForANewContact(t *testing.T) {
	s := fixture.Store(t, t.TempDir())
	var id string
	write(t, s, func(tx *store.Tx) error {
		a, _, err := apps.Create(tx, apps.NewApplication{Company: "Acme", Role: "Data Engineer"})
		if err != nil {
			return err
		}
		id = a.ID
		return store.SetSetting(tx, "gmail.since", "2026/09/01")
	})
	f, srv := newFake(t)
	for _, n := range gmail.LabelNames() {
		f.labels = append(f.labels, map[string]string{"id": "L" + n, "name": n})
	}
	ctx := context.Background()
	// The inbox was swept the day before: history only, nothing new, no search.
	if _, err := gmail.Fetch(ctx, s, store.ActorCLI, api(srv.URL), "u/0", fixture.Now.Add(-24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	// A recruiter's mail from before anyone knew them: no label, so no history.
	f.messages["r1"] = mailRaw("Dana Roe <dana@talent.example>", "Quick chat?", "Tue, 02 Dec 2026 10:00:00 -0300", "Are you free on Thursday?")
	f.matching["dana@talent.example"] = []string{"r1"}
	f.searches = nil
	r, err := gmail.Fetch(ctx, s, store.ActorCLI, api(srv.URL), "u/0", fixture.Now)
	if err != nil || r.New != 0 || len(f.searches) != 0 || len(r.Backfilled) != 0 {
		t.Fatalf("searched without a new sender: %+v %v %q", r, err, f.searches)
	}

	write(t, s, func(tx *store.Tx) error {
		_, _, err := apps.SetContact(tx, id, apps.Contact{Name: "Dana Roe", Email: "dana@talent.example"})
		return err
	})
	reg, _ := gmail.LoadRegistry(s.R())
	bf := gmail.BackfillQueries(reg, "2026-12-03")
	if len(bf) != 1 || bf[0].Query != "from:dana@talent.example after:2026/12/02" {
		t.Fatalf("%+v", bf)
	}
	if gmail.BackfillQueries(reg, "2026-12-05") != nil {
		t.Fatal("searched back for a contact added before the last sweep")
	}

	r, err = gmail.Fetch(ctx, s, store.ActorCLI, api(srv.URL), "u/0", fixture.Now)
	if err != nil || r.Mode != "history" || r.New != 1 || !slices.Equal(r.Backfilled, []string{"Dana Roe (" + id + ")"}) {
		t.Fatalf("%+v %v", r, err)
	}
	ms, _ := sweep.List(s.R(), sweep.New)
	if len(ms) != 1 || ms[0].FromAddress != "dana@talent.example" || len(ms[0].ContactOf) != 1 || ms[0].ContactOf[0].AppID != id {
		t.Fatalf("%+v", ms)
	}
	// Run again the same day: the search repeats, the mail is not stored twice.
	if r, err = gmail.Fetch(ctx, s, store.ActorCLI, api(srv.URL), "u/0", fixture.Now); err != nil || r.New != 0 || r.Known != 1 {
		t.Fatalf("%+v %v", r, err)
	}
}

// A company registered by a submission since the last sweep is searched back too: its
// acknowledgement often arrives before the filters are synced, and so before any label.
func TestBackfillANewCompany(t *testing.T) {
	reg := &gmail.Registry{Since: "2026/09/01", Companies: []gmail.Entry{
		{Name: "Old", AddedAt: "2026-11-01"},
		{Name: "Acme", AddedAt: "2026-12-03"},
		{Name: "Hooli", Query: "from:hooli.example OR from:hooli-jobs.example", AddedAt: "2026-12-03"},
		{Name: "Ready", Skip: "a common word", AddedAt: "2026-12-03"},
	}}
	got := gmail.BackfillQueries(reg, "2026-12-04") // a day of slack: sweep days are UTC, submission dates local
	want := []gmail.Backfill{
		{Who: "Acme", Query: `from:"Acme" after:2026/12/02`},
		{Who: "Hooli", Query: "(from:hooli.example OR from:hooli-jobs.example) after:2026/12/02"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("%+v", got)
	}
	if gmail.BackfillQueries(reg, "") != nil {
		t.Fatal("the first sweep searches everything already")
	}
}
