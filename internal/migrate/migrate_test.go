package migrate

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"halcyon/internal/databank"
	"halcyon/internal/legacy"
	"halcyon/internal/reconcile"
	"halcyon/internal/store"
)

func newStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Init(filepath.Join(t.TempDir(), "halcyon.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func realPaths(t *testing.T) legacy.Paths {
	t.Helper()
	p := legacy.Default()
	if !p.Present() {
		t.Skip("legacy repositories not on this machine")
	}
	return p
}

// goldenNow is the clock the reconcile golden was generated with.
func goldenNow(t *testing.T) time.Time {
	b, err := os.ReadFile("../reconcile/testdata/legacy.golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var g struct {
		Now           string `json:"now"`
		OpenQuestions []struct {
			Path string `json:"path"`
		} `json:"openQuestions"`
	}
	json.Unmarshal(b, &g)
	now, _ := time.Parse(time.RFC3339, g.Now)
	return now
}

func countFiles(t *testing.T, dir, suffix string) int {
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range entries {
		if suffix == "/" && e.IsDir() || suffix != "/" && !e.IsDir() && strings.HasSuffix(e.Name(), suffix) {
			n++
		}
	}
	return n
}

// TestImportRealRepositories is Gate 0 on the live legacy data: counts match the sources, the legacy
// files are untouched, the stale decisions are exactly project-cv's, and no question project-cv
// reports as answered is open after import.
func TestImportRealRepositories(t *testing.T) {
	p := realPaths(t)
	s := newStore(t)
	before, err := Checksums(p)
	if err != nil {
		t.Fatal(err)
	}
	now := goldenNow(t)
	r, err := Import(s, Options{Paths: p, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	after, _ := Checksums(p)
	if d := DiffChecksums(before, after); len(d) > 0 {
		t.Fatalf("legacy repositories changed: %v", d)
	}
	if !r.Balanced() {
		t.Fatalf("read ≠ stored: %s", r.Summary())
	}

	want := map[string]int{
		"source":       countFiles(t, filepath.Join(p.ProjectCV, "sources"), ".json"),
		"proposal":     countFiles(t, filepath.Join(p.ProjectCV, "inbox"), ".json"),
		"hint-file":    countFiles(t, filepath.Join(p.CoverLetter, "inbox"), ".json"),
		"application":  countFiles(t, filepath.Join(p.CoverLetter, "data", "applications"), "/"),
		"candidate":    countFiles(t, filepath.Join(p.CoverLetter, "data", "candidates"), ".json"),
		"voice-sample": countFiles(t, filepath.Join(p.CoverLetter, "voice", "samples"), ".md"),
	}
	for kind, n := range want {
		if got := r.Counts[kind]; got == nil || got.Read != n || got.Stored != n {
			t.Errorf("%s: report %+v, legacy has %d", kind, got, n)
		}
	}
	tables := map[string]string{"source": "sources", "application": "applications", "candidate": "candidates"}
	for kind, table := range tables {
		var n int
		s.DB.QueryRow(`SELECT count(*) FROM ` + table).Scan(&n)
		if n != want[kind] {
			t.Errorf("%s rows %d, legacy has %d", table, n, want[kind])
		}
	}
	raw, _ := os.ReadFile(filepath.Join(p.ProjectCV, "decisions.json"))
	legacyDecisions, _ := reconcile.ParseDecisionsFile(raw)
	var nd, stale int
	s.DB.QueryRow(`SELECT count(*), coalesce(sum(stale), 0) FROM decisions`).Scan(&nd, &stale)
	if nd != len(legacyDecisions) || stale != len(r.StaleDecisions) {
		t.Errorf("decisions %d (stale %d), legacy %d (report stale %d)", nd, stale, len(legacyDecisions), len(r.StaleDecisions))
	}

	// Reconciling from the store opens exactly the questions project-cv has open.
	l, err := databank.Load(s.R())
	if err != nil {
		t.Fatal(err)
	}
	cs := reconcile.CollectClaims(l.PerSource, l.Decisions, now)
	res := reconcile.Resolve(cs, l.Decisions, l.Sources)
	drafts := map[string]bool{}
	for _, src := range l.Sources {
		if src.Draft {
			drafts[src.ID] = true
		}
	}
	open := reconcile.Questions(cs, l.Decisions, reconcile.QuestionOptions{IncludeTranslations: true, DraftSources: drafts, ResolvedValues: res.Values, Languages: []string{"en", "es"}})
	var g struct {
		OpenQuestions []struct {
			Path        string `json:"path"`
			Fingerprint string `json:"fingerprint"`
		} `json:"openQuestions"`
	}
	b, _ := os.ReadFile("../reconcile/testdata/legacy.golden.json")
	json.Unmarshal(b, &g)
	if len(open) != len(g.OpenQuestions) {
		t.Fatalf("open questions after import: %d, project-cv has %d", len(open), len(g.OpenQuestions))
	}
	for i, q := range open {
		if q.Path != g.OpenQuestions[i].Path || q.Fingerprint != g.OpenQuestions[i].Fingerprint {
			t.Errorf("open question %d: %s, project-cv %s", i, q.Path, g.OpenQuestions[i].Path)
		}
	}

	// A second import changes nothing at all.
	rev, _ := s.Revision(context.Background())
	r2, err := Import(s, Options{Paths: p, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if rev2, _ := s.Revision(context.Background()); rev2 != rev {
		t.Fatalf("re-import moved the revision %d → %d", rev, rev2)
	}
	for k, c := range r2.Counts {
		if c.Stored != 0 || c.Kept != 0 || c.Unchanged != c.Read {
			t.Errorf("re-import %s: %+v", k, c)
		}
	}
}

// copyTree copies the parts of a legacy repository the importer reads.
func copyTree(t *testing.T, src, dst string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		from := filepath.Join(src, part)
		filepath.WalkDir(from, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			rel, _ := filepath.Rel(src, p)
			target := filepath.Join(dst, rel)
			if d.IsDir() {
				return os.MkdirAll(target, 0o755)
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			os.MkdirAll(filepath.Dir(target), 0o755)
			return os.WriteFile(target, b, 0o644)
		})
	}
}

// TestReimportKeepsHalcyonChanges is the "the owner used the fallback for a day" scenario.
func TestReimportKeepsHalcyonChanges(t *testing.T) {
	real := realPaths(t)
	tmp := t.TempDir()
	p := legacy.Paths{ProjectCV: filepath.Join(tmp, "cv"), CoverLetter: filepath.Join(tmp, "cl")}
	copyTree(t, real.ProjectCV, p.ProjectCV, "sources", "inbox", "decisions.json", "README.md", "PRODUCT.md", "bio.md")
	copyTree(t, real.CoverLetter, p.CoverLetter, "data", "inbox", "voice", "profile", "eduardo_gonik_professional_profile_researched.md")
	s := newStore(t)
	now := goldenNow(t)
	if _, err := Import(s, Options{Paths: p, Now: now}); err != nil {
		t.Fatal(err)
	}

	// In halcyon: the owner changes one decision.
	const mine = "theses/doctoral/title.en"
	if err := s.Write(context.Background(), store.ActorCLI, "edit", func(tx *store.Tx) error {
		return databank.PutDecision(tx, reconcile.Decision{Path: mine, Source: reconcile.Custom, Value: "Changed in halcyon", HasValue: true, Fingerprint: "translated-from:86f07b39a03e"}, "cli")
	}); err != nil {
		t.Fatal(err)
	}

	// In project-cv: a new source, a new decision, and the same decision changed there too.
	os.WriteFile(filepath.Join(p.ProjectCV, "sources", "99-new.json"), []byte(`{"id":"fallback-day","label":"New","document":"x","lang":"en","priority":1,"records":[{"collection":"links","key":"new","fields":{"platform":"Mastodon","url":"https://example.org/@e"}}]}`), 0o644)
	raw, _ := os.ReadFile(filepath.Join(p.ProjectCV, "decisions.json"))
	var df map[string]any
	json.Unmarshal(raw, &df)
	ds := df["decisions"].(map[string]any)
	ds["links/new/platform"] = map[string]any{"path": "links/new/platform", "source": "fallback-day", "fingerprint": "abc", "decidedAt": "2026-12-04T00:00:00.000Z"}
	ds[mine].(map[string]any)["value"] = "Changed in project-cv"
	out, _ := json.Marshal(df)
	os.WriteFile(filepath.Join(p.ProjectCV, "decisions.json"), out, 0o644)

	r, err := Import(s, Options{Paths: p, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	var src, val string
	s.DB.QueryRow(`SELECT id FROM sources WHERE id = 'fallback-day'`).Scan(&src)
	s.DB.QueryRow(`SELECT value_json FROM decisions WHERE path = ?`, mine).Scan(&val)
	var n int
	s.DB.QueryRow(`SELECT count(*) FROM decisions WHERE path = 'links/new/platform'`).Scan(&n)
	if src != "fallback-day" || n != 1 {
		t.Fatalf("new source %q / decision %d not imported", src, n)
	}
	if val != `"Changed in halcyon"` {
		t.Fatalf("halcyon's decision was overwritten: %s", val)
	}
	if len(r.Collisions) != 1 || r.Collisions[0] != "decision "+mine {
		t.Fatalf("collisions: %v", r.Collisions)
	}
	if c := r.Counts["source"]; c.Stored != 1 || c.Unchanged != c.Read-1 {
		t.Fatalf("sources: %+v", c)
	}
}

func TestRelationsOf(t *testing.T) {
	items := []RelationItem{
		{Stem: "2026-12-01-a", ID: "a", Notes: "Replaces, and asks you to reject, 2026-12-01-b. Accept this after c; see also d-extra and d."},
		{Stem: "2026-12-01-b", ID: "b"},
		{Stem: "2026-12-01-c", ID: "c"},
		{Stem: "2026-12-01-d", ID: "d"},
	}
	got := map[string]string{}
	for _, m := range RelationsOf(items) {
		got[m.Other] = m.Kind
	}
	want := map[string]string{"2026-12-01-b": "supersedes_all", "2026-12-01-c": "depends_on", "2026-12-01-d": "related"}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: got %q want %q (all: %v)", k, got[k], v, got)
		}
	}
}

func TestGuideRulesAndAnswers(t *testing.T) {
	md := "# Voice guide\n\nintro\n\n## Where this comes from\n\n- not a rule\n\n## Register\n\n### English\n\n- First person, plain verbs.\n- Sentences of mixed length. He writes long sentences\n  when the thought needs them.\n\n### Español\n\n- Rioplatense.\n"
	rules := GuideRules(md)
	if len(rules) != 3 || rules[1].Lang != "en" || !strings.Contains(rules[1].Text, "when the thought") || rules[2].Lang != "es" {
		t.Fatalf("rules: %+v", rules)
	}
	answers := StandingAnswers("# Standing answers\n\nIt asks first. Last\nconfirmed by Ada on 2026-11-26.\n\n## Identity\n\n- **Phone:** +1 555 (Ada, 2026-12-02).\n- **Website:** https://x\n")
	if len(answers) != 2 || answers[0].Key != "phone" || answers[0].AgreedAt != "2026-12-02" || answers[1].AgreedAt != "2026-11-26" {
		t.Fatalf("answers: %+v", answers)
	}
}

// TestVerifyMatchesProjectCV is Gate 1: from the imported store, with the clock pinned to project-cv's
// last build, the databank and every view equal project-cv's out/.
func TestVerifyMatchesProjectCV(t *testing.T) {
	p := realPaths(t)
	if _, err := os.Stat(filepath.Join(p.ProjectCV, "out", "databank.json")); err != nil {
		t.Skip("project-cv has no out/")
	}
	s := newStore(t)
	if _, err := Import(s, Options{Paths: p, Now: goldenNow(t)}); err != nil {
		t.Fatal(err)
	}
	r, err := Verify(s, p, 20)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range r.Files {
		t.Logf("%-28s gate=%v equal=%v identical=%v missing=%q", f.Name, f.Gate, f.Equal(), f.Identical, f.Missing)
		for _, d := range f.Diffs {
			t.Logf("    %s", d)
		}
	}
	if !r.GatePassed() {
		t.Fatal("Gate 1: halcyon's exports differ from project-cv's")
	}
}
