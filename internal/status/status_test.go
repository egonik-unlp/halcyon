package status_test

import (
	"context"
	"testing"
	"time"

	"halcyon/internal/apps"
	"halcyon/internal/fixture"
	"halcyon/internal/status"
	"halcyon/internal/store"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// A session ended with two blocked submissions and one interview scheduled: a new session sees both
// blocked submissions with their reasons, and the interview date.
func TestStatusAfterASession(t *testing.T) {
	s := fixture.Store(t, t.TempDir())
	ids := map[string]string{}
	must(t, s.Write(context.Background(), store.ActorCLI, "test", func(tx *store.Tx) error {
		for _, c := range []string{"Acme", "Globex", "Initech", "Hooli"} {
			a, _, err := apps.Create(tx, apps.NewApplication{Company: c, Posting: []byte("x")})
			if err != nil {
				return err
			}
			ids[c] = a.ID
		}
		for c, reason := range map[string]string{"Acme": "Workday requires an account", "Globex": "reCAPTCHA in its tab"} {
			if _, err := apps.AddEvent(tx, ids[c], apps.NewEvent{Type: "submit-blocked", Date: "2026-12-03", Note: reason, Source: apps.Source{Kind: "agent"}}); err != nil {
				return err
			}
		}
		for _, e := range []apps.NewEvent{{Type: "submitted", Date: "2026-12-01"}, {Type: "interview", Date: "2026-12-10", Note: "technical, 45 min"}} {
			e.Source = apps.Source{Kind: "manual"}
			if _, err := apps.AddEvent(tx, ids["Initech"], e); err != nil {
				return err
			}
		}
		_, err := apps.PutLetter(tx, ids["Hooli"], "en", "Dear team.", nil)
		return err
	}))
	st, err := status.Read(s.R(), time.Date(2026, 12, 3, 18, 0, 0, 0, time.UTC), status.Options{})
	must(t, err)
	reasons := map[string]string{}
	for _, b := range st.Blocked {
		reasons[b.Company] = b.Reason
	}
	if len(st.Blocked) != 2 || reasons["Acme"] != "Workday requires an account" || reasons["Globex"] != "reCAPTCHA in its tab" {
		t.Fatalf("blocked: %+v", st.Blocked)
	}
	if len(st.Upcoming) != 1 || st.Upcoming[0].Date != "2026-12-10" || st.Upcoming[0].Company != "Initech" {
		t.Fatalf("upcoming: %+v", st.Upcoming)
	}
	if len(st.Packages) != 1 || st.Packages[0].Company != "Hooli" || st.Packages[0].State != "not checked" {
		t.Fatalf("packages: %+v", st.Packages)
	}
	if len(st.Questions) == 0 || len(st.Recent) == 0 {
		t.Fatalf("questions %d, recent %d", len(st.Questions), len(st.Recent))
	}
}
