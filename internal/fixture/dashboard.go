package fixture

import (
	"context"
	"testing"

	"halcyon/internal/apps"
	"halcyon/internal/search"
	"halcyon/internal/store"
	"halcyon/internal/sweep"
)

// DashboardStore is Store plus what the dashboard shows: an application with a submission (its
// evidence a file, its terms accepted) and an acknowledgement from mail, an empty application, a
// candidate, and a mail the sweep matched. It returns the first application's id. The companion's
// samples are written from it (`make schema`), so both sides test against the same output.
func DashboardStore(t testing.TB, dir string) (*store.Store, string) {
	t.Helper()
	s := Store(t, dir)
	var id string
	err := s.Write(context.Background(), store.ActorCLI, "seed", func(tx *store.Tx) error {
		a, _, err := apps.Create(tx, apps.NewApplication{Company: "Acme", Role: "Data Engineer", Posting: []byte("# Data Engineer")})
		if err != nil {
			return err
		}
		id = a.ID
		if _, err := apps.AddEvent(tx, a.ID, apps.NewEvent{Type: "submitted", Date: "2026-12-01", Evidence: "Thanks for applying",
			EvidenceName: "confirmation.png", EvidenceBytes: []byte("\x89PNG fake"),
			Agreements: []apps.Agreement{{Label: "Privacy", Text: "We keep your data.", Summary: "keeps data", Required: true, Accepted: true, DecidedBy: "owner"}}}); err != nil {
			return err
		}
		if _, err := apps.AddEvent(tx, a.ID, apps.NewEvent{Type: "acknowledged", DateUnknown: true, Source: apps.Source{Kind: "email", Inbox: "u/1", MessageID: "m0"}}); err != nil {
			return err
		}
		if _, _, err := apps.SetContact(tx, a.ID, apps.Contact{Name: "Dana Roe", Email: "dana@acme.example", Role: "recruiter"}); err != nil {
			return err
		}
		if _, _, err := apps.Create(tx, apps.NewApplication{Company: "Empty Co"}); err != nil {
			return err
		}
		if _, err := search.Add(tx, []search.Posting{{Company: "Hooli", Role: "Backend Engineer", URL: "https://jobs.example/hooli/1",
			Site: "example", PostingText: "Go.", FitNote: "no flags"}}); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO gmail_messages (inbox, message_id, date, sender, subject, snippet, disposition) VALUES ('u/1', 'm1', '2026-12-02', 'Acme', 'Interview', 'Monday?', 'new')`); err != nil {
			return err
		}
		_, err = sweep.Propose(tx, []sweep.Reading{
			{Key: "u/1:m1", Proposal: &sweep.Proposal{AppID: a.ID, Type: "interview", Confidence: "high"}},
		})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return s, id
}
