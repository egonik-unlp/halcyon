package sweep_test

import (
	"context"
	"strings"
	"testing"

	"halcyon/internal/apps"
	"halcyon/internal/fixture"
	"halcyon/internal/store"
	"halcyon/internal/sweep"
)

func write(s *store.Store, fn func(tx *store.Tx) error) error {
	return s.Write(context.Background(), store.ActorMCP, "test", fn)
}

func setup(t *testing.T) (*store.Store, map[string]string) {
	t.Helper()
	s := fixture.Store(t, t.TempDir())
	ids := map[string]string{}
	err := write(s, func(tx *store.Tx) error {
		for _, r := range []string{"Data Engineer", "ML Engineer"} {
			a, _, err := apps.Create(tx, apps.NewApplication{Company: "Acme", Role: r, Posting: []byte(r)})
			if err != nil {
				return err
			}
			ids[r] = a.ID
		}
		for i, subj := range []string{"Thanks for applying (Data Engineer)", "Your application at Acme", "Weekly newsletter", "Hooli: next steps"} {
			if _, err := tx.Exec(`INSERT INTO gmail_messages (inbox, message_id, date, sender, subject, snippet, disposition) VALUES ('u/1', ?, '2026-12-02', 'Acme', ?, 'text', 'new')`,
				string(rune('a'+i)), subj); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return s, ids
}

// The agent proposes; nothing changes an application until the owner confirms; a low-confidence match
// needs their pick; a decided message is never proposed again.
func TestProposeAndConfirm(t *testing.T) {
	s, ids := setup(t)
	readings := []sweep.Reading{
		{Key: "u/1:a", Proposal: &sweep.Proposal{AppID: ids["Data Engineer"], Type: "acknowledged", Confidence: "high"}},
		{Key: "u/1:b", Proposal: &sweep.Proposal{Candidates: []string{ids["Data Engineer"], ids["ML Engineer"]}, Type: "acknowledged", Confidence: "low"}},
		{Key: "u/1:c", Unrelated: true},
		{Key: "u/1:d", Proposal: &sweep.Proposal{NewApplication: &sweep.NewApplication{Company: "Hooli", Role: "SRE"}, Type: "interview", Confidence: "medium"}},
	}
	// One bad reading and nothing is recorded.
	bad := append(append([]sweep.Reading{}, readings...), sweep.Reading{Key: "u/1:a", Proposal: &sweep.Proposal{AppID: "nope", Type: "offer", Confidence: "high"}})
	if err := write(s, func(tx *store.Tx) error { _, err := sweep.Propose(tx, bad); return err }); err == nil || !strings.Contains(err.Error(), "no application nope") {
		t.Fatalf("bad readings: %v", err)
	}
	if ms, _ := sweep.List(s.R(), sweep.New); len(ms) != 4 {
		t.Fatalf("a failed propose changed %d messages", 4-len(ms))
	}
	var res *sweep.ProposeResult
	if err := write(s, func(tx *store.Tx) (err error) { res, err = sweep.Propose(tx, readings); return err }); err != nil {
		t.Fatal(err)
	}
	if len(res.Pending) != 3 || len(res.Unrelated) != 1 {
		t.Fatalf("%+v", res)
	}
	a, _ := apps.Get(s.R(), ids["Data Engineer"])
	if len(a.Events) != 0 {
		t.Fatal("a proposal changed an application")
	}
	// Confirming: the event carries the mail as its source.
	var c *sweep.Confirmed
	if err := write(s, func(tx *store.Tx) (err error) { c, err = sweep.Confirm(tx, "u/1:a", sweep.Correction{}); return err }); err != nil {
		t.Fatal(err)
	}
	a, _ = apps.Get(s.R(), ids["Data Engineer"])
	if len(a.Events) != 1 || a.Events[0].Source.Kind != "email" || a.Events[0].Source.MessageID != "a" || a.Events[0].Date != "2026-12-02" || c.Event.Type != "acknowledged" {
		t.Fatalf("%+v", a.Events)
	}
	// Low confidence: confirming without a pick is refused; with one, it goes there.
	if err := write(s, func(tx *store.Tx) error { _, err := sweep.Confirm(tx, "u/1:b", sweep.Correction{}); return err }); err == nil {
		t.Fatal("confirmed an ambiguous match without a pick")
	}
	if err := write(s, func(tx *store.Tx) error {
		_, err := sweep.Confirm(tx, "u/1:b", sweep.Correction{AppID: ids["ML Engineer"]})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// A new application from the mail.
	if err := write(s, func(tx *store.Tx) (err error) {
		c, err = sweep.Confirm(tx, "u/1:d", sweep.Correction{Create: true})
		return err
	}); err != nil || !c.Created {
		t.Fatalf("%+v %v", c, err)
	}
	// Proposing again on decided messages changes nothing and makes no second event.
	if err := write(s, func(tx *store.Tx) (err error) { res, err = sweep.Propose(tx, readings[:1]); return err }); err != nil || len(res.Decided) != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	if err := write(s, func(tx *store.Tx) error { _, err := sweep.Confirm(tx, "u/1:a", sweep.Correction{}); return err }); err == nil {
		t.Fatal("confirmed twice")
	}
	st, _ := sweep.ReadState(s.R())
	if st.Counts[sweep.Matched] != 3 || st.Counts[sweep.Unrelated] != 1 || st.Counts[sweep.Pending] != 0 {
		t.Fatalf("%+v", st.Counts)
	}
}

// A message left unconfirmed stays pending, listed for the UI.
func TestUnconfirmedStaysPending(t *testing.T) {
	s, ids := setup(t)
	if err := write(s, func(tx *store.Tx) error {
		_, err := sweep.Propose(tx, []sweep.Reading{{Key: "u/1:b", Proposal: &sweep.Proposal{Candidates: []string{ids["Data Engineer"], ids["ML Engineer"]}, Type: "rejected", Confidence: "low"}}})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	ms, _ := sweep.List(s.R(), sweep.Pending)
	if len(ms) != 1 || ms[0].Proposal == nil || len(ms[0].Proposal.Candidates) != 2 {
		t.Fatalf("%+v", ms)
	}
	if err := write(s, func(tx *store.Tx) error { _, err := sweep.MarkUnrelated(tx, "u/1:b"); return err }); err != nil {
		t.Fatal(err)
	}
	if ms, _ := sweep.List(s.R(), sweep.Pending); len(ms) != 0 {
		t.Fatal("still pending")
	}
}

// A message from an application's contact names that application; mail stored before addresses were
// kept is matched by the sender's name.
func TestContactOf(t *testing.T) {
	s, ids := setup(t)
	err := write(s, func(tx *store.Tx) error {
		if _, _, err := apps.SetContact(tx, ids["ML Engineer"], apps.Contact{Name: "Dana Roe", Email: "dana@talent.example"}); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO gmail_messages (inbox, message_id, date, sender, subject, disposition, data_json) VALUES
			('u/1', 'e', '2026-12-03', 'Dana R.', 'Chat?', 'new', '{"fromAddress":"dana@talent.example"}'),
			('u/1', 'f', '2026-12-03', 'Dana Roe', 'Old mail', 'new', '{}'),
			('u/1', 'g', '2026-12-03', 'Dana Roe', 'Someone else', 'new', '{"fromAddress":"dana.roe@other.example"}')`); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{"u/1:e": ids["ML Engineer"], "u/1:f": ids["ML Engineer"], "u/1:g": "", "u/1:a": ""} {
		m, err := sweep.Get(s.R(), key)
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		if len(m.ContactOf) == 1 {
			got = m.ContactOf[0].AppID
		}
		if got != want || len(m.ContactOf) > 1 {
			t.Fatalf("%s: contactOf %+v, want %q", key, m.ContactOf, want)
		}
	}
}
