package reconcile_test

import (
	"strings"
	"testing"

	"halcyon/internal/canonical"
	"halcyon/internal/fixture"
	"halcyon/internal/reconcile"
)

func codes(ws []reconcile.Warning) map[string][]string {
	out := map[string][]string{}
	for _, w := range ws {
		out[w.Code] = append(out[w.Code], w.Path)
	}
	return out
}

func TestBuildFixture(t *testing.T) {
	b := fixture.Build(t, nil)
	if !b.OK() {
		t.Fatalf("fixture does not validate: %v", b.Issues)
	}
	conf := map[string]string{}
	for _, p := range b.Data.Positions {
		conf["positions/"+p.Key] = string(p.Confidence)
	}
	for _, p := range b.Data.Projects {
		conf["projects/"+p.Key] = string(p.Confidence)
	}
	want := map[string]string{"positions/acme": "disputed", "positions/initech": "single-source", "projects/halo": "confirmed", "projects/nimbus": "single-source"}
	for k, v := range want {
		if conf[k] != v {
			t.Errorf("%s confidence %q, want %q", k, conf[k], v)
		}
	}
	// Newest first.
	if b.Data.Positions[0].Key != "acme" {
		t.Errorf("positions order: %v", b.Data.Positions)
	}
	c := codes(b.Warnings)
	if len(c["unresolved-conflict"]) != 1 || c["unresolved-conflict"][0] != "positions/acme/role.en" {
		t.Errorf("conflict warnings: %v", c)
	}
	var conflict bool
	for _, q := range b.Questions {
		if q.Path == "positions/acme/role.en" && q.Kind == reconcile.KindConflict {
			conflict = true
		}
	}
	if !conflict {
		t.Errorf("no conflict question: %+v", b.Questions)
	}
	// Highest priority wins until someone decides.
	if b.Data.Positions[0].Role["en"] != "Engineer" {
		t.Errorf("role.en = %q", b.Data.Positions[0].Role["en"])
	}
	if len(c["unstyled-view"]) != 2 {
		t.Errorf("unstyled views: %v", c["unstyled-view"])
	}
}

func TestDecisionWinsUntilCandidatesChange(t *testing.T) {
	b := fixture.Build(t, nil)
	fp := b.Claims.FingerprintFor("positions/acme/role.en")
	ds := reconcile.Decisions{"positions/acme/role.en": {Path: "positions/acme/role.en", Source: "second", Fingerprint: fp}}
	b = fixture.Build(t, ds)
	if b.Data.Positions[0].Role["en"] != "Senior engineer" {
		t.Fatalf("decision ignored: %q", b.Data.Positions[0].Role["en"])
	}
	if c := codes(b.Warnings); len(c["unresolved-conflict"]) != 0 {
		t.Fatalf("still a conflict: %v", c)
	}
	// An unrelated change keeps the decision; a change to the candidates makes it stale.
	b = fixture.Build(t, ds, fixture.SetField("positions/initech/role.en", "Lead analyst"))
	if b.Data.Positions[0].Role["en"] != "Senior engineer" {
		t.Fatal("unrelated change invalidated the decision")
	}
	b = fixture.Build(t, ds, fixture.SetField("positions/acme/role.en", "Staff engineer"))
	c := codes(b.Warnings)
	if len(c["decision-stale"]) != 1 {
		t.Fatalf("stale decision not reported: %v", c)
	}
}

// TestStrictBilingual is task 1.3: a field missing a language blocks the build, names the field, and
// opens a translation question for it.
func TestStrictBilingual(t *testing.T) {
	b := fixture.Build(t, nil, fixture.SetField("contributions/search-tool/bullet.es", canonical.Undefined))
	if b.OK() {
		t.Fatal("build passed with a missing translation")
	}
	named := false
	for _, i := range b.Issues {
		if strings.HasSuffix(i.Path, "bullet.es") && strings.HasPrefix(i.Path, "contributions.") {
			named = true
		}
	}
	if !named {
		t.Fatalf("issues do not name the field: %v", b.Issues)
	}
	var q bool
	for _, x := range b.Questions {
		if x.Path == "contributions/search-tool/bullet.es" && x.Kind == reconcile.KindTranslation {
			q = true
		}
	}
	if !q {
		t.Fatalf("no translation question: %+v", b.Questions)
	}
	if c := codes(b.Warnings); len(c["untranslated"]) != 1 || c["untranslated"][0] != "contributions/search-tool/bullet" {
		t.Fatalf("untranslated: %v", c["untranslated"])
	}
	// Answering it (a hand translation) unblocks the build.
	tq := b.Questions[0]
	for _, x := range b.Questions {
		if x.Path == "contributions/search-tool/bullet.es" {
			tq = x
		}
	}
	ds := reconcile.Decisions{tq.Path: {Path: tq.Path, Source: reconcile.Custom, Value: "Construí herramientas.", HasValue: true, Fingerprint: tq.Fingerprint}}
	b = fixture.Build(t, ds, fixture.SetField("contributions/search-tool/bullet.es", canonical.Undefined))
	if !b.OK() {
		t.Fatalf("still blocked: %v", b.Issues)
	}
}

func TestChecks(t *testing.T) {
	b := fixture.Build(t, nil,
		fixture.SetField("positions/initech/period", map[string]any{"start": "2019-12", "end": "2017-03", "ongoing": false}),
		fixture.SetField("contributions/search-tool/position", "nowhere"),
		fixture.SetField("contributions/data-platform/bullet.en", "Built Globex's sensor platform."),
		fixture.AddRecord("awards", "prize", map[string]any{"title": map[string]any{"en": "Prize", "es": "Premio"}, "issuer": "X", "year": 2030}),
		fixture.SetField("sections/projects/group", "missing"),
		fixture.SetField("sections/projects/exclude", []any{"ghost"}),
	)
	c := codes(b.Warnings)
	for code, path := range map[string]string{
		"inverted-period":        "positions/initech",
		"unknown-position":       "contributions/search-tool/position",
		"client-named":           "contributions/data-platform/bullet.en",
		"unknown-group":          "sections/projects",
		"unknown-record":         "sections/projects",
		"unsectioned-collection": "awards",
		"coverage-gap":           "",
	} {
		got := c[code]
		if path == "" {
			if len(got) != 0 {
				t.Errorf("%s: %v", code, got)
			}
			continue
		}
		if len(got) == 0 || got[0] != path {
			t.Errorf("%s: got %v, want %s", code, got, path)
		}
	}
}
