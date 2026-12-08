package reconcile_test

import (
	"strings"
	"testing"

	"halcyon/internal/canonical"
	"halcyon/internal/fixture"
	"halcyon/internal/projection"
	"halcyon/internal/reconcile"
	"halcyon/internal/render"
)

// The fixture's derived claims are the ones it always had: the two legacy counts it declares and
// whose records it does not have are still computed (design M2).
func TestFixtureDerivedClaimsUnchanged(t *testing.T) {
	b := fixture.Build(t, nil)
	var got []string
	for _, p := range b.Claims.Order {
		for _, c := range b.Claims.ByPath[p] {
			if c.SourceID == reconcile.DerivedSource {
				got = append(got, c.Field+"="+canonical.String(c.Value))
			}
		}
	}
	if strings.Join(got, ",") != "journalPublications=0,congressPresentations=0" {
		t.Fatalf("derived claims: %v", got)
	}
}

const engineer = `{"collection": "profile", "key": "main", "fields": {"givenName": "Mara", "familyName": "Lind", "fullName": "Mara Lind", "headline": {"en": "Backend engineer"}}},
 {"collection": "views", "key": "cv", "fields": {"label": {"en": "CV"}, "order": 1, "language": "en", "isDefault": true}},
 {"collection": "sections", "key": "experience", "fields": {"view": "cv", "label": {"en": "Experience"}, "order": 2, "contains": ["positions"], "collapsed": false, "visibility": "public"}},
 {"collection": "positions", "key": "acme", "fields": {"organization": "Acme", "role": {"en": "Engineer"}, "kind": "industry", "period": {"start": "2019-01", "end": null, "ongoing": true}, "technologies": ["Go"]}},
 {"collection": "positions", "key": "initech", "fields": {"organization": "Initech", "role": {"en": "Developer"}, "kind": "industry", "period": {"start": "2016-03", "end": "2018-12", "ongoing": false}, "technologies": ["Java"]}},
 {"collection": "projects", "key": "halo", "fields": {"name": "Halo", "summary": {"en": "A tracer."}, "repository": "https://example.org/halo", "languages": ["Go"], "role": "creator", "status": "active"}}`

// A career with no declared counts validates, has no metrics, and its CV prints without a metrics
// block or a warning asking for one (task 2.4).
func TestNoMetricsAtAll(t *testing.T) {
	b := buildIn(t, []string{"en"}, engineer)
	if !b.OK() {
		t.Fatalf("does not validate: %v", b.Issues)
	}
	if len(b.Data.Metrics) != 0 {
		t.Fatalf("metrics nobody asked for: %v", b.Data.Metrics)
	}
	for _, w := range b.Warnings {
		if strings.Contains(w.Path, "metrics") || strings.Contains(w.Message, "metrics") {
			t.Errorf("warning about metrics: %+v", w)
		}
	}
	var counts []string
	for _, d := range b.Derived {
		counts = append(counts, d.Name)
	}
	if strings.Join(counts, ",") != "journalPublications,congressPresentations,positionsCount,projectsCount,positionsYears" {
		t.Fatalf("the derived values on offer: %v", counts)
	}
	pub, err := projection.PublicFrom(b)
	if err != nil {
		t.Fatal(err)
	}
	tex, err := render.View(pub.Views[0].Export, "en")
	if err != nil || strings.Contains(tex, `\cvstat{`) {
		t.Fatalf("a metrics block printed (%v)", err)
	}
}

// A metrics section that names two counts shows those two, in that order, from the records alone.
func TestMetricsSectionChoosesItsCounts(t *testing.T) {
	b := buildIn(t, []string{"en"}, engineer+`,
 {"collection": "sections", "key": "numbers", "fields": {"view": "cv", "label": {"en": "In numbers"}, "order": 1, "contains": ["metrics"], "include": ["positionsYears", "projectsCount"], "collapsed": false, "visibility": "public"}}`)
	if !b.OK() {
		t.Fatalf("does not validate: %v", b.Issues)
	}
	if len(b.Data.Metrics) != 2 || b.Data.Metrics["projectsCount"] != 1 || b.Data.Metrics["positionsYears"] != 10.8 {
		t.Fatalf("metrics: %v", b.Data.Metrics)
	}
	for _, w := range b.Warnings {
		if w.Code == "unknown-record" {
			t.Errorf("a count name read as a missing record: %+v", w)
		}
	}
	pub, err := projection.PublicFrom(b)
	if err != nil {
		t.Fatal(err)
	}
	tex, _ := render.View(pub.Views[0].Export, "en")
	want := `\noindent \cvstat{10.8}{years in positions}\hfill{}\cvstat{1}{projects}\par`
	if !strings.Contains(tex, want) {
		t.Fatalf("metrics block: want %s in\n%s", want, tex)
	}
}
