package ui_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"halcyon/internal/apps"
	"halcyon/internal/search"
	"halcyon/internal/store"
	"halcyon/internal/sweep"
)

// seedDashboard adds an application, a candidate and a pending sweep match to the fixture.
func seedDashboard(t *testing.T, s *store.Store) (appID, candID string) {
	t.Helper()
	err := s.Write(context.Background(), store.ActorMCP, "seed", func(tx *store.Tx) error {
		a, _, err := apps.Create(tx, apps.NewApplication{Company: "Acme", Role: "Data Engineer", Posting: []byte("# Data Engineer\n\nPython.")})
		if err != nil {
			return err
		}
		appID = a.ID
		if _, err := apps.AddEvent(tx, a.ID, apps.NewEvent{Type: "submitted", Date: "2026-12-01"}); err != nil {
			return err
		}
		out, err := search.Add(tx, []search.Posting{{Company: "Hooli", Role: "Backend Engineer", URL: "https://jobs.example/hooli/1",
			Site: "example", Location: "Remote", WorkMode: "remote", PostingText: "Go.", FitNote: "no flags"}})
		if err != nil {
			return err
		}
		candID = out[0].ID
		if _, err := tx.Exec(`INSERT INTO gmail_messages (inbox, message_id, date, sender, subject, snippet, disposition) VALUES ('u/1', 'm1', '2026-12-02', 'Acme', 'Interview invitation', 'Can we talk on Monday?', 'new')`); err != nil {
			return err
		}
		_, err = sweep.Propose(tx, []sweep.Reading{{Key: "u/1:m1", Proposal: &sweep.Proposal{AppID: a.ID, Type: "interview", Confidence: "high"}}})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return appID, candID
}

func runs(t *testing.T, s *store.Store) int {
	var n int
	if err := s.R().QueryRow(`SELECT count(*) FROM batch_runs`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// The Dashboard shows the board, the candidates, each application and the pending matches; confirming
// a match records the event and runs no model (spec web-ui).
func TestDashboardConfirmingAMatch(t *testing.T) {
	base, _, s := app(t)
	appID, candID := seedDashboard(t, s)

	r := call(t, "GET", base+"/api/dashboard", nil)
	if r.code != 200 || r.body["editable"] != true {
		t.Fatalf("state: %d %s", r.code, r.raw)
	}
	pending := r.body["sweep"].(map[string]any)["pending"].([]any)
	if len(pending) != 1 || pending[0].(map[string]any)["key"] != "u/1:m1" {
		t.Fatalf("pending %v", pending)
	}
	if n := r.body["stages"].(map[string]any)["submitted"]; n != float64(1) {
		t.Errorf("submitted: %v", n)
	}
	before := runs(t, s)

	r = call(t, "POST", base+"/api/edit/match", map[string]any{"key": "u/1:m1", "action": "confirm"})
	if r.code != 200 || r.body["appId"] != appID {
		t.Fatalf("confirm: %d %s", r.code, r.raw)
	}
	a, _ := apps.Get(s.R(), appID)
	if a.Stage == nil || a.Stage.Stage != "interview" || a.Stage.Event.Source.Kind != "email" {
		t.Fatalf("stage %+v", a.Stage)
	}
	if runs(t, s) != before {
		t.Error("confirming a match started a model run")
	}
	if r := call(t, "POST", base+"/api/edit/match", map[string]any{"key": "u/1:m1", "action": "unrelated"}); r.code != http.StatusConflict {
		t.Errorf("deciding a match twice: %d %s", r.code, r.raw)
	}

	// A candidate is dismissed only with a reason.
	if r := call(t, "POST", base+"/api/edit/candidate", map[string]any{"id": candID, "decision": "dismiss"}); r.code != http.StatusBadRequest {
		t.Errorf("dismiss without a reason: %d", r.code)
	}
	if r := call(t, "POST", base+"/api/edit/candidate", map[string]any{"id": candID, "decision": "dismiss", "reason": "on-site only"}); r.code != 200 || r.body["state"] != "dismissed" {
		t.Errorf("dismiss: %d %s", r.code, r.raw)
	}

	// An event and its note, from the dashboard; an approval is not an event here.
	r = call(t, "POST", base+"/api/edit/event", map[string]any{"appId": appID, "type": "offer", "date": "2026-12-09"})
	if r.code != 200 {
		t.Fatalf("event: %d %s", r.code, r.raw)
	}
	if r := call(t, "POST", base+"/api/edit/note", map[string]any{"appId": appID, "eventId": r.body["eventId"], "note": "verbal"}); r.code != 200 {
		t.Errorf("note: %d %s", r.code, r.raw)
	}
	if r := call(t, "POST", base+"/api/edit/event", map[string]any{"appId": appID, "type": "approved"}); r.code != http.StatusBadRequest {
		t.Errorf("approved as an event: %d", r.code)
	}
	var actor string
	s.R().QueryRow(`SELECT actor FROM log ORDER BY id DESC LIMIT 1`).Scan(&actor)
	if actor != "ui" {
		t.Errorf("logged as %q", actor)
	}
	if runs(t, s) != before {
		t.Error("a dashboard edit started a model run")
	}

	// The package view: only the files the projection lists are served; the local extras answer.
	if r := call(t, "GET", base+"/api/app/"+appID+"/file/posting.md", nil); r.code != http.StatusNotFound {
		t.Errorf("an unlisted file was served: %d", r.code)
	}
	if r := call(t, "GET", base+"/api/local/app/"+appID, nil); r.code != 200 || r.body["readyBlocker"] == nil {
		t.Errorf("local extras: %d %s", r.code, r.raw)
	}
	st := call(t, "GET", base+"/api/dashboard", nil)
	for _, x := range st.body["applications"].([]any) {
		if a := x.(map[string]any); a["id"] == appID {
			if posting, _ := a["posting"].(string); a["stage"] != "offer" || !strings.HasPrefix(posting, "# Data Engineer\n\nPython.") {
				t.Errorf("application %v / %v", a["stage"], a["posting"])
			}
		}
	}
}

// The dashboard records an application's people and shows them in the projection the companion gets.
func TestDashboardContacts(t *testing.T) {
	base, _, s := app(t)
	appID, _ := seedDashboard(t, s)
	if r := call(t, "POST", base+"/api/edit/contact", map[string]any{"appId": appID}); r.code != http.StatusBadRequest {
		t.Errorf("a contact with no name or email: %d", r.code)
	}
	if r := call(t, "POST", base+"/api/edit/contact", map[string]any{"appId": "nope", "name": "Dana"}); r.code != http.StatusNotFound {
		t.Errorf("an unknown application: %d", r.code)
	}
	r := call(t, "POST", base+"/api/edit/contact", map[string]any{"appId": appID, "name": "Dana Roe", "email": "dana@acme.example", "role": "recruiter"})
	if r.code != 200 {
		t.Fatalf("add: %d %s", r.code, r.raw)
	}
	contactsOf := func() []any {
		st := call(t, "GET", base+"/api/dashboard", nil)
		for _, x := range st.body["applications"].([]any) {
			if a := x.(map[string]any); a["id"] == appID {
				return a["contacts"].([]any)
			}
		}
		t.Fatal("no application")
		return nil
	}
	cs := contactsOf()
	if len(cs) != 1 || cs[0].(map[string]any)["email"] != "dana@acme.example" || cs[0].(map[string]any)["role"] != "recruiter" {
		t.Fatalf("contacts %v", cs)
	}
	if r := call(t, "POST", base+"/api/edit/contact", map[string]any{"appId": appID, "remove": "dana@acme.example"}); r.code != 200 {
		t.Fatalf("remove: %d %s", r.code, r.raw)
	}
	if cs := contactsOf(); len(cs) != 0 {
		t.Fatalf("still there: %v", cs)
	}
}

// The top bar counts what waits elsewhere: Inbox items (proposals and voice drafts) and sweep matches.
func TestTopBarSummary(t *testing.T) {
	base, _, s := app(t)
	r := call(t, "GET", base+"/api/summary", nil)
	if r.code != 200 || r.body["inbox"] != float64(0) || r.body["matches"] != float64(0) || r.body["push"] != nil {
		t.Fatalf("empty: %d %s", r.code, r.raw)
	}
	seedDashboard(t, s)
	propose(t, s, talkOld)
	if err := s.Write(context.Background(), store.ActorBatch, "voice compile", func(tx *store.Tx) error {
		_, err := tx.Exec(`INSERT INTO voice_rule_proposals (text, created_at) VALUES ('No em dashes.', 'now')`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	r = call(t, "GET", base+"/api/summary", nil)
	if r.body["inbox"] != float64(2) || r.body["matches"] != float64(1) || int64(r.body["revision"].(float64)) != r.rev || r.body["actor"] != "batch" {
		t.Fatalf("summary %s", r.raw)
	}
}
