package reconcile

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"halcyon/internal/legacy"
)

// legacyGolden is produced by project-cv's own TypeScript (merge.ts) with Date.now pinned, over the
// same sources and decisions.json this test reads. Regenerate it whenever those change.
type legacyGolden struct {
	Now              string            `json:"now"`
	ClaimPaths       []string          `json:"claimPaths"`
	PathFingerprints map[string]string `json:"pathFingerprints"`
	Questions        []struct {
		Path, Kind, Fingerprint string
	} `json:"questions"`
	OpenQuestions []struct {
		Path, Kind, Fingerprint string
	} `json:"openQuestions"`
	Derived   map[string]float64 `json:"derived"`
	Decisions map[string]struct {
		Decision string `json:"decision"`
		Current  string `json:"current"`
		Verified bool   `json:"verified"`
	} `json:"decisions"`
}

func loadLegacy(t *testing.T) (legacyGolden, []Source, Decisions, time.Time) {
	t.Helper()
	p := legacy.Default()
	if !p.Present() {
		t.Skip("legacy repositories not on this machine")
	}
	var g legacyGolden
	b, err := os.ReadFile("testdata/legacy.golden.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &g); err != nil {
		t.Fatal(err)
	}
	files, err := LoadSourcesDir(filepath.Join(p.ProjectCV, "sources"))
	if err != nil {
		t.Fatal(err)
	}
	var sources []Source
	for _, f := range files {
		sources = append(sources, f.Source)
	}
	db, err := os.ReadFile(filepath.Join(p.ProjectCV, "decisions.json"))
	if err != nil {
		t.Fatal(err)
	}
	decisions, err := ParseDecisionsFile(db)
	if err != nil {
		t.Fatal(err)
	}
	now, _ := time.Parse(time.RFC3339, g.Now)
	return g, sources, decisions, now
}

// TestLegacyFingerprints is Gate 0's fingerprint check: every claim path, every question and every one
// of the 152 legacy decisions fingerprints exactly as project-cv computes it.
func TestLegacyFingerprints(t *testing.T) {
	g, sources, decisions, now := loadLegacy(t)
	cs, err := Collect(sources, decisions, now)
	if err != nil {
		t.Fatal(err)
	}

	if len(cs.Order) != len(g.ClaimPaths) {
		t.Errorf("claim paths: got %d, want %d", len(cs.Order), len(g.ClaimPaths))
	}
	for i, p := range g.ClaimPaths {
		if i < len(cs.Order) && cs.Order[i] != p {
			t.Errorf("claim path order differs at %d: got %s want %s", i, cs.Order[i], p)
			break
		}
	}
	for path, want := range g.PathFingerprints {
		if got := cs.FingerprintFor(path); got != want {
			t.Errorf("fingerprint %s: got %s want %s", path, got, want)
		}
	}
	for path, want := range g.Derived {
		list := cs.ByPath[path]
		got := list[len(list)-1]
		if got.SourceID != DerivedSource || got.Value != want {
			t.Errorf("derived %s: got %v want %v", path, got.Value, want)
		}
	}

	res := Resolve(cs, decisions, sources)
	drafts := map[string]bool{}
	for _, s := range sources {
		if s.Draft {
			drafts[s.ID] = true
		}
	}
	all := Questions(cs, Decisions{}, QuestionOptions{IncludeTranslations: true, IncludeDrafts: true, DraftSources: drafts, ResolvedValues: res.Values, Languages: []string{"en", "es"}})
	if len(all) != len(g.Questions) {
		t.Errorf("questions: got %d want %d", len(all), len(g.Questions))
	}
	for i := range g.Questions {
		if i >= len(all) {
			break
		}
		w, q := g.Questions[i], all[i]
		if q.Path != w.Path || string(q.Kind) != w.Kind || q.Fingerprint != w.Fingerprint {
			t.Errorf("question %d: got %s %s %s want %s %s %s", i, q.Kind, q.Path, q.Fingerprint, w.Kind, w.Path, w.Fingerprint)
		}
	}
	open := Questions(cs, decisions, QuestionOptions{IncludeTranslations: true, DraftSources: drafts, ResolvedValues: res.Values, Languages: []string{"en", "es"}})
	if len(open) != len(g.OpenQuestions) {
		t.Errorf("open questions: got %d want %d", len(open), len(g.OpenQuestions))
	}
	for i := range g.OpenQuestions {
		if i < len(open) && (open[i].Path != g.OpenQuestions[i].Path || open[i].Fingerprint != g.OpenQuestions[i].Fingerprint) {
			t.Errorf("open question %d: got %s want %s", i, open[i].Path, g.OpenQuestions[i].Path)
		}
	}

	// The 152 decisions: same current fingerprint, same verified/stale split.
	qfp := map[string]string{}
	for _, q := range all {
		qfp[q.Path] = q.Fingerprint
	}
	verified := 0
	for path, want := range g.Decisions {
		current := cs.FingerprintFor(path)
		if !cs.Has(path) {
			if fp, ok := qfp[path]; ok {
				current = fp
			}
		}
		if current != want.Current {
			t.Errorf("decision %s: current fingerprint %s, project-cv computes %s", path, current, want.Current)
		}
		ok := current == decisions[path].Fingerprint
		if ok != want.Verified {
			t.Errorf("decision %s: verified=%v, project-cv says %v", path, ok, want.Verified)
		}
		if ok {
			verified++
		}
	}
	if len(g.Decisions) != len(decisions) {
		t.Errorf("decisions: golden has %d, decisions.json has %d", len(g.Decisions), len(decisions))
	}
	t.Logf("%d claim paths, %d questions (%d open), %d/%d decisions verified", len(cs.Order), len(all), len(open), verified, len(decisions))
}
