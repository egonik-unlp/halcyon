package apps_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"halcyon/internal/apps"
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
	write(t, s, func(tx *store.Tx) error { return store.SetSetting(tx, "languages", "en,es") })
	return s
}

func write(t *testing.T, s *store.Store, fn func(tx *store.Tx) error) {
	t.Helper()
	if err := s.Write(context.Background(), store.ActorCLI, "test", fn); err != nil {
		t.Fatal(err)
	}
}

func create(t *testing.T, s *store.Store, in apps.NewApplication) (*apps.Application, []apps.Earlier) {
	t.Helper()
	var a *apps.Application
	var earlier []apps.Earlier
	write(t, s, func(tx *store.Tx) (err error) {
		a, earlier, err = apps.Create(tx, in)
		return err
	})
	return a, earlier
}

func event(t *testing.T, s *store.Store, id string, e apps.NewEvent) {
	t.Helper()
	write(t, s, func(tx *store.Tx) error { _, err := apps.AddEvent(tx, id, e); return err })
}

func TestSlugify(t *testing.T) {
	for in, want := range map[string]string{"Mercado Libre": "mercado-libre", "Ñandú S.A.": "nandu-s-a", "!!!": "company", "  Café—Bar  ": "cafe-bar"} {
		if got := apps.Slugify(in); got != want {
			t.Errorf("Slugify(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSecondApplicationToACompany(t *testing.T) {
	s := newStore(t)
	first, earlier := create(t, s, apps.NewApplication{Company: "Mercado Libre", Role: "Data Engineer", Posting: []byte("We need data.")})
	if len(earlier) != 0 || first.Input.Kind != "posting-text" || first.PostingDocument == "" || first.Input.File != "posting.md" {
		t.Fatalf("first: %+v %v", first, earlier)
	}
	event(t, s, first.ID, apps.NewEvent{Type: "submitted", Date: "2026-11-20"})
	event(t, s, first.ID, apps.NewEvent{Type: "rejected", Date: "2026-11-28"})
	second, _ := create(t, s, apps.NewApplication{Company: "mercado libre", Role: "ML Engineer", URL: "https://example.org/job"})
	if second.ID == first.ID || !strings.HasSuffix(second.ID, "-2") || second.Input.Kind != "posting-url" {
		t.Fatalf("second: %+v", second)
	}
	_, earlier = create(t, s, apps.NewApplication{Company: "Mercado  Libre"})
	if len(earlier) != 2 || earlier[0].Role != "Data Engineer" || earlier[0].Stage != "rejected (2026-11-28)" || earlier[1].Stage != "no events" {
		t.Fatalf("earlier: %+v", earlier)
	}
	// The posting is an immutable document in the package.
	b, err := store.DocumentBytes(s.R(), first.PostingDocument)
	if err != nil || string(b) != "We need data.\n" {
		t.Fatalf("posting %q %v", b, err)
	}
}

func TestStageIsDerived(t *testing.T) {
	s := newStore(t)
	a, _ := create(t, s, apps.NewApplication{Company: "Initech"})
	event(t, s, a.ID, apps.NewEvent{Type: "submitted", Date: "2026-11-20"})
	event(t, s, a.ID, apps.NewEvent{Type: "interview", Date: "2026-11-25"})
	// A late acknowledgement never undoes an interview.
	event(t, s, a.ID, apps.NewEvent{Type: "acknowledged", Date: "2026-11-26", Source: apps.Source{Kind: "email", MessageID: "m1", Inbox: "personal"}})
	got, err := apps.Get(s.R(), a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Stage == nil || got.Stage.Stage != "interview" || apps.AppliedOn(got) != "2026-11-20" {
		t.Fatalf("stage %+v", got.Stage)
	}
	// A rejection by email sets the stage and cites the mail.
	event(t, s, a.ID, apps.NewEvent{Type: "rejected", Date: "2026-11-30", Source: apps.Source{Kind: "email", MessageID: "m2", Inbox: "personal"}})
	got, _ = apps.Get(s.R(), a.ID)
	if got.Stage.Stage != "rejected" || got.Stage.Event.Source.MessageID != "m2" {
		t.Fatalf("stage %+v", got.Stage)
	}
	// Unknown dates keep their recording day for ordering.
	event(t, s, a.ID, apps.NewEvent{Type: "withdrawn", DateUnknown: true})
	got, _ = apps.Get(s.R(), a.ID)
	if apps.StageLabel(got.Stage) != "withdrawn (date unknown)" {
		t.Fatal(apps.StageLabel(got.Stage))
	}
	for _, bad := range []apps.NewEvent{
		{Type: "ghosted"},
		{Type: "submitted", Date: "2026-13-01"},
		{Type: "submitted", Date: "2026-11-01", DateUnknown: true},
		{Type: "rejected", Source: apps.Source{Kind: "email"}},
		{Type: "approved"},
	} {
		err := s.Write(context.Background(), store.ActorCLI, "test", func(tx *store.Tx) error { _, err := apps.AddEvent(tx, a.ID, bad); return err })
		if err == nil {
			t.Errorf("%+v was accepted", bad)
		}
	}
}

func TestApprovalDoesNotCarryOver(t *testing.T) {
	s := newStore(t)
	a, _ := create(t, s, apps.NewApplication{Company: "Acme"})
	b, _ := create(t, s, apps.NewApplication{Company: "Globex"})
	for _, id := range []string{a.ID, b.ID} {
		write(t, s, func(tx *store.Tx) error {
			_, err := tx.Exec(`INSERT INTO artifacts (id, application_id, kind, lang, body, revision, created_at) VALUES (?, ?, 'letter', 'en', 'Hi', 1, '')`, id+"/letter.en", id)
			return err
		})
	}
	// No passing check, no approval and no "done".
	if err := s.Write(context.Background(), store.ActorCLI, "test", func(tx *store.Tx) error { _, err := apps.Approve(tx, a.ID, ""); return err }); err == nil ||
		!strings.Contains(err.Error(), "not checked") {
		t.Fatalf("approved without a check: %v", err)
	}
	done := "done"
	write(t, s, func(tx *store.Tx) error {
		return apps.SaveCheck(tx, a.ID+"/letter.en", 1, map[string]any{"ok": false, "revision": 1})
	})
	if err := s.Write(context.Background(), store.ActorCLI, "test", func(tx *store.Tx) error {
		_, err := apps.Edit(tx, a.ID, apps.Update{Status: &done})
		return err
	}); err == nil || !strings.Contains(err.Error(), "check fails") {
		t.Fatalf("marked done with a failing check: %v", err)
	}
	write(t, s, func(tx *store.Tx) error {
		return apps.SaveCheck(tx, a.ID+"/letter.en", 1, map[string]any{"ok": true, "revision": 1})
	})
	write(t, s, func(tx *store.Tx) error { _, err := apps.Edit(tx, a.ID, apps.Update{Status: &done}); return err })
	write(t, s, func(tx *store.Tx) error { _, err := apps.Approve(tx, a.ID, "looks good"); return err })
	if why, _ := apps.SubmitGate(s.R(), a.ID, now); why != "" {
		t.Fatalf("A should be clear: %s", why)
	}
	if why, _ := apps.SubmitGate(s.R(), b.ID, now); why == "" {
		t.Fatal("an approval of A cleared B")
	}
	// A change after the approval, or an old approval, stops the submit step again.
	write(t, s, func(tx *store.Tx) error {
		_, err := tx.Exec(`UPDATE artifacts SET revision = 9, check_json = '{"ok":true,"revision":9}' WHERE id = ?`, a.ID+"/letter.en")
		return err
	})
	if why, _ := apps.SubmitGate(s.R(), a.ID, now); !strings.Contains(why, "changed after the approval") {
		t.Fatal(why)
	}
	write(t, s, func(tx *store.Tx) error { _, err := apps.Approve(tx, a.ID, ""); return err })
	if why, _ := apps.SubmitGate(s.R(), a.ID, now.Add(13*time.Hour)); !strings.Contains(why, "review it again") {
		t.Fatal(why)
	}
	// An approval is not a stage.
	got, _ := apps.Get(s.R(), a.ID)
	if got.Stage != nil {
		t.Fatalf("stage %+v", got.Stage)
	}
}

func TestEditKeepsUnknownMembers(t *testing.T) {
	s := newStore(t)
	a, _ := create(t, s, apps.NewApplication{Company: "Acme"})
	write(t, s, func(tx *store.Tx) error {
		_, err := tx.Exec(`UPDATE applications SET data_json = json_set(data_json, '$.snapshot', 'snap-1') WHERE id = ?`, a.ID)
		return err
	})
	allow := []string{"Globex"}
	write(t, s, func(tx *store.Tx) error {
		_, err := apps.Edit(tx, a.ID, apps.Update{ClientAllowances: &allow, Languages: []string{"en"}})
		return err
	})
	var data string
	s.R().QueryRow(`SELECT data_json FROM applications WHERE id = ?`, a.ID).Scan(&data)
	if !strings.Contains(data, `"snapshot":"snap-1"`) || !strings.Contains(data, `"clientAllowances":["Globex"]`) {
		t.Fatal(data)
	}
	if err := s.Write(context.Background(), store.ActorCLI, "t", func(tx *store.Tx) error {
		_, err := apps.Edit(tx, a.ID, apps.Update{Languages: []string{"fr"}})
		return err
	}); err == nil {
		t.Fatal("fr accepted")
	}
}

func TestPackage(t *testing.T) {
	s := newStore(t)
	a, _ := create(t, s, apps.NewApplication{Company: "Acme", Role: "Engineer", Posting: []byte("Build things.")})
	// Research: the owner's words are marked, and the notice is added.
	write(t, s, func(tx *store.Tx) error { return store.SetSetting(tx, apps.OwnerSetting, "Ada") })
	if err := s.Write(context.Background(), store.ActorCLI, "t", func(tx *store.Tx) error {
		_, err := apps.SetResearch(tx, a.ID, "", "## Ada's context\n- Prefers remote.\n")
		return err
	}); err == nil {
		t.Fatal("an unmarked statement under Ada's context was accepted")
	}
	write(t, s, func(tx *store.Tx) error {
		_, err := apps.SetResearch(tx, a.ID, "", "## Company\n- Builds rockets.\n\n## Ada's context\n- (Ada) Prefers remote.\n")
		return err
	})
	var rev1 int64
	write(t, s, func(tx *store.Tx) error {
		l, err := apps.PutLetter(tx, a.ID, "en", "Dear Acme,\n\nI build things.", []apps.Claim{
			{Text: "Dear Acme,", Framing: true}, {Text: "I build things.", Cite: []string{"positions/acme"}}})
		rev1 = l.Revision
		return err
	})
	sel := []byte(`{"lang":"en","sections":[{"section":"projects","items":[{"key":"projects/halo"}]}]}`)
	write(t, s, func(tx *store.Tx) error { _, err := apps.PutCV(tx, a.ID, "en", sel); return err })
	if err := s.Write(context.Background(), store.ActorCLI, "t", func(tx *store.Tx) error {
		_, err := apps.PutCV(tx, a.ID, "es", sel)
		return err
	}); err == nil {
		t.Fatal("an en selection stored as es")
	}
	// Writing the same letter again keeps its revision; a change moves it.
	write(t, s, func(tx *store.Tx) error {
		l, err := apps.PutLetter(tx, a.ID, "en", "Dear Acme,\n\nI build things.", []apps.Claim{
			{Text: "Dear Acme,", Framing: true}, {Text: "I build things.", Cite: []string{"positions/acme"}}})
		if err == nil && l.Revision != rev1 {
			t.Errorf("unchanged letter moved from revision %d to %d", rev1, l.Revision)
		}
		return err
	})
	write(t, s, func(tx *store.Tx) error {
		l, err := apps.PutLetter(tx, a.ID, "en", "Dear Acme,\n\nI build fast things.", nil)
		if err == nil && l.Revision <= rev1 {
			t.Errorf("changed letter kept revision %d", l.Revision)
		}
		return err
	})
	write(t, s, func(tx *store.Tx) error {
		return apps.RecordRender(tx, a.ID+"/letter.en", []byte("\\tex"), []byte("%PDF-1.5 x"), 1)
	})
	event(t, s, a.ID, apps.NewEvent{Type: "submitted", Date: "2026-12-03", Documents: []string{"letter.en.pdf"},
		Agreements: []apps.Agreement{{Label: "Privacy notice", Text: "We keep your data.", Summary: "They keep the CV.", Required: true, Accepted: true, DecidedBy: "standing-answer"}},
		Evidence:   "Thanks for applying", EvidenceName: "shot.png", EvidenceBytes: []byte("\x89PNG\r\n\x1a\nfake")})
	p, err := apps.Open(s.R(), a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if p.Research == nil || !strings.HasPrefix(p.Research.Body, apps.ResearchNotice("Ada")) || len(apps.SaidByOwner(p.Research.Body, "Ada")) != 1 {
		t.Fatalf("research %+v", p.Research)
	}
	if len(p.Artifacts) != 2 || p.Artifacts[1].Kind != "letter" || p.Artifacts[1].Pages != 1 || p.Artifacts[1].PDFDocument == "" {
		t.Fatalf("artifacts %+v", p.Artifacts)
	}
	names := map[string]bool{}
	for _, f := range p.Files {
		names[f.Name] = true
	}
	if !names["posting.md"] || !names["letter.en.pdf"] || !names["evidence/e1-shot.png"] {
		t.Fatalf("files %+v", p.Files)
	}
	if len(p.Submissions) != 1 || p.Submissions[0].Agreements[0].Label != "Privacy notice" || p.Submissions[0].Evidence.File != "evidence/e1-shot.png" {
		t.Fatalf("submissions %+v", p.Submissions)
	}
	// What was sent stays as sent.
	for _, fn := range []func(tx *store.Tx) error{
		func(tx *store.Tx) error { _, err := apps.PutLetter(tx, a.ID, "en", "Changed.", nil); return err },
		func(tx *store.Tx) error {
			return apps.RecordRender(tx, a.ID+"/letter.en", []byte("x"), []byte("%PDF"), 1)
		},
	} {
		if err := s.Write(context.Background(), store.ActorCLI, "t", fn); err == nil {
			t.Error("a submitted letter was changed")
		}
	}
	write(t, s, func(tx *store.Tx) error {
		_, err := apps.PutAnswers(tx, a.ID, "sent", "en", "Q: Why? A: Because.", nil)
		return err
	})
}

func TestUploads(t *testing.T) {
	s := newStore(t)
	a, _ := create(t, s, apps.NewApplication{Company: "Ñandú S.A."})
	sel := func(l string) []byte {
		return []byte(`{"lang":"` + l + `","sections":[{"section":"projects","items":[{"key":"projects/halo"}]}]}`)
	}
	write(t, s, func(tx *store.Tx) error {
		for _, l := range []string{"en", "es"} {
			if _, err := apps.PutCV(tx, a.ID, l, sel(l)); err != nil {
				return err
			}
			if err := apps.RecordRender(tx, a.ID+"/cv."+l, nil, []byte("%PDF "+l), 2); err != nil {
				return err
			}
		}
		if _, err := apps.PutLetter(tx, a.ID, "en", "Hi", nil); err != nil {
			return err
		}
		return apps.RecordRender(tx, a.ID+"/letter.en", nil, []byte("%PDF letter"), 1)
	})
	ups, err := apps.Uploads(s.R(), a.ID, "Ada Example")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, u := range ups {
		names = append(names, u.Name)
	}
	if strings.Join(names, "|") != "Ada-Example-CV-Nandu-S-A-EN.pdf|Ada-Example-CV-Nandu-S-A-ES.pdf|Ada-Example-Cover-Letter-Nandu-S-A.pdf" {
		t.Fatal(names)
	}
}

// A submission adds its company to the Gmail registry once (email-sweep "Company registry and filters").
func TestSubmittedRegistersTheCompany(t *testing.T) {
	s := newStore(t)
	a, _ := create(t, s, apps.NewApplication{Company: "Initech S.A.", Role: "Data", Posting: []byte("x")})
	event(t, s, a.ID, apps.NewEvent{Type: "acknowledged", Date: "2026-12-01"})
	var n int
	s.R().QueryRow(`SELECT count(*) FROM companies_registry`).Scan(&n)
	if n != 0 {
		t.Fatal("a non-submission registered the company")
	}
	event(t, s, a.ID, apps.NewEvent{Type: "submitted", Date: "2026-12-02"})
	b, _ := create(t, s, apps.NewApplication{Company: "INITECH", Role: "ML", Posting: []byte("y")})
	event(t, s, b.ID, apps.NewEvent{Type: "submitted", Date: "2026-12-03"})
	var name, from string
	s.R().QueryRow(`SELECT count(*), company, added_from FROM companies_registry`).Scan(&n, &name, &from)
	if n != 1 || name != "Initech" || from != a.ID {
		t.Fatalf("%d %q %q", n, name, from)
	}
}
