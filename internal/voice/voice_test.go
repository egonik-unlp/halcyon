package voice_test

import (
	"context"
	"testing"

	"halcyon/internal/fixture"
	"halcyon/internal/pages"
	"halcyon/internal/store"
	"halcyon/internal/voice"
)

func write(s *store.Store, fn func(tx *store.Tx) error) error {
	return s.Write(context.Background(), store.ActorMCP, "test", fn)
}

// Feedback needs the draft and their comment; draft observations stay out of the page a run reads.
func TestVoicePage(t *testing.T) {
	s := fixture.Store(t, t.TempDir())
	err := write(s, func(tx *store.Tx) error {
		for _, q := range []string{
			`INSERT INTO pages (slug, kind, title, body_md, updated_at) VALUES ('voice', 'voice', 'Voice', '# Voice\n\n- Short sentences.\n', '')`,
			`INSERT INTO voice_rules (text, section, created_at, origin) VALUES ('Short sentences.', 'style', '', 'voice/GUIDE.md')`,
			`INSERT INTO voice_observations (text, cites_json, draft, created_at) VALUES ('Opens with the problem.', '["d-1"]', 0, '')`,
			`INSERT INTO voice_observations (text, cites_json, draft, created_at) VALUES ('Uses lists.', '["d-2"]', 1, '')`,
		} {
			if _, err := tx.Exec(q); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []voice.Feedback{{Draft: "x"}, {Comment: "y"}, {Draft: "x", Comment: "y", Lang: "fr"}, {Draft: "x", Comment: "y", Application: "nope"}} {
		if err := write(s, func(tx *store.Tx) error { _, err := voice.AddFeedback(tx, bad); return err }); err == nil {
			t.Errorf("%+v was recorded", bad)
		}
	}
	if err := write(s, func(tx *store.Tx) error {
		_, err := voice.AddFeedback(tx, voice.Feedback{Draft: "I am passionate.", Comment: "Not 'passionate'.", Lang: "en"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	p, err := voice.Read(s.R(), false)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Rules) != 1 || len(p.Observations) != 1 || p.Observations[0].Draft || len(p.Feedback) != 1 || p.Guide == "" {
		t.Fatalf("%+v", p)
	}
	if p, _ := voice.Read(s.R(), true); len(p.Observations) != 2 {
		t.Fatalf("drafts: %+v", p.Observations)
	}
}

// Only the profile pages may be replaced whole.
func TestOnlyProfilePagesAreReplaced(t *testing.T) {
	s := fixture.Store(t, t.TempDir())
	for _, slug := range []string{"voice", "research/acme", "profile/answers"} {
		if err := write(s, func(tx *store.Tx) error { _, err := pages.SetProfile(tx, slug, "# X\n"); return err }); err == nil {
			t.Errorf("%s was replaced", slug)
		}
	}
	if err := write(s, func(tx *store.Tx) error { _, err := pages.SetProfile(tx, "profile/search", "  \n"); return err }); err == nil {
		t.Error("an empty page was stored")
	}
	var p *pages.Page
	if err := write(s, func(tx *store.Tx) (err error) {
		p, err = pages.SetProfile(tx, "profile/search", "# Search\n\nLinkedIn.\n")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if p.Title != "Search" || p.Kind != "profile" {
		t.Fatalf("%+v", p)
	}
}
