package lang

import (
	"strings"
	"testing"
	"time"
)

// Every entry carries everything the renderer and the UI read, so a configured language can never
// print a blank word.
func TestCatalogIsComplete(t *testing.T) {
	en := Must("en")
	for _, l := range catalog {
		if l.Name == "" || l.Babel == "" || l.PDF == "" || l.YearsIn == "" || l.dateFormat == nil {
			t.Errorf("%s: incomplete entry", l.Code)
		}
		for i, m := range l.Months {
			if m == "" || l.LongMonths[i] == "" {
				t.Errorf("%s: month %d has no name", l.Code, i+1)
			}
		}
		for _, k := range WordKeys {
			if l.Words[k] == "" {
				t.Errorf("%s: no word %q", l.Code, k)
			}
		}
		for k := range en.Metrics {
			if l.Metrics[k] == "" {
				t.Errorf("%s: no metric label %q", l.Code, k)
			}
		}
		for k := range en.Nouns {
			if l.Nouns[k] == "" {
				t.Errorf("%s: no noun %q", l.Code, k)
			}
		}
	}
}

func TestParse(t *testing.T) {
	got, err := Parse(" DE, en ")
	if err != nil || strings.Join(got, ",") != "de,en" || Main(got) != "de" {
		t.Fatalf("got %v %v", got, err)
	}
	for _, bad := range []string{"", "en,en", "en,xx", ","} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("%q: accepted", bad)
		}
	}
	if _, err := Parse("ja"); err == nil || !strings.Contains(err.Error(), "en, es, de, fr, pt, it") {
		t.Errorf("an unsupported code names the supported ones: %v", err)
	}
}

func TestLetterDateAndLabels(t *testing.T) {
	d := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	for code, want := range map[string]string{"en": "3 December 2026", "es": "3 de diciembre de 2026", "de": "3. Dezember 2026",
		"fr": "3 décembre 2026", "pt": "3 de dezembro de 2026", "it": "3 dicembre 2026"} {
		if got := Must(code).LetterDate(d); got != want {
			t.Errorf("%s: %q, want %q", code, got, want)
		}
	}
	if s, ok := Must("en").MetricLabel("positionsYears"); !ok || s != "years in positions" {
		t.Errorf("positionsYears: %q", s)
	}
	if s, ok := Must("de").MetricLabel("projectsCount"); !ok || s != "Projekte" {
		t.Errorf("projectsCount: %q", s)
	}
	if _, ok := Must("en").MetricLabel("nonsense"); ok {
		t.Error("an unknown count has a label")
	}
}
