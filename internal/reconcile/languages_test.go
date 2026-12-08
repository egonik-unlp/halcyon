package reconcile_test

import (
	"reflect"
	"strings"
	"testing"

	"halcyon/internal/domain"
	"halcyon/internal/fixture"
	"halcyon/internal/lang"
	"halcyon/internal/reconcile"
)

// buildIn reconciles one source in a store with the given languages.
func buildIn(t *testing.T, langs []string, records string) *reconcile.Built {
	t.Helper()
	src, err := reconcile.ParseSource([]byte(`{"id": "cv", "label": "CV", "document": "cv.md", "lang": "en", "priority": 1, "records": [` + records + `]}`))
	if err != nil {
		t.Fatal(err)
	}
	claims, err := reconcile.ExtractClaims(src)
	if err != nil {
		t.Fatal(err)
	}
	return reconcile.Build([]reconcile.Source{src}, [][]reconcile.Claim{claims}, reconcile.Decisions{}, fixture.Now, reconcile.Options{Languages: langs})
}

func translations(b *reconcile.Built) []reconcile.Question {
	var out []reconcile.Question
	for _, q := range b.Questions {
		if q.Kind == reconcile.KindTranslation {
			out = append(out, q)
		}
	}
	return out
}

// No member name of any databank type is a language code, so no data object can pass for text
// (design risk: IsBilingual by catalog).
func TestNoDataObjectLooksLikeText(t *testing.T) {
	seen := map[reflect.Type]bool{}
	var walk func(t reflect.Type)
	walk = func(rt reflect.Type) {
		for rt.Kind() == reflect.Pointer || rt.Kind() == reflect.Slice {
			rt = rt.Elem()
		}
		if rt.Kind() != reflect.Struct || seen[rt] {
			return
		}
		seen[rt] = true
		for i := 0; i < rt.NumField(); i++ {
			name, _, _ := strings.Cut(rt.Field(i).Tag.Get("json"), ",")
			if lang.Known(name) {
				t.Errorf("%s.%s is named like a language code", rt.Name(), name)
			}
			walk(rt.Field(i).Type)
		}
	}
	walk(reflect.TypeFor[domain.CV]())
	if reconcile.IsBilingual(map[string]any{"start": "2020", "end": nil, "ongoing": true}) {
		t.Error("a period passes for text")
	}
	if !reconcile.IsBilingual(map[string]any{"de": "Leitung", "fr": "Direction"}) {
		t.Error("German and French text is not text")
	}
}

const profile = `{"collection": "profile", "key": "main", "fields": {"givenName": "Ada", "familyName": "Lovelace", "fullName": "Ada Lovelace", "headline": %s}}`

func TestOneLanguage(t *testing.T) {
	b := buildIn(t, []string{"en"}, strings.Replace(profile, "%s", `{"en": "Backend engineer"}`, 1))
	if len(translations(b)) != 0 {
		t.Fatalf("an English-only store asks for translations: %v", translations(b))
	}
	for _, i := range b.Issues {
		if strings.HasPrefix(i.Path, "profile") {
			t.Errorf("profile issue: %v", i)
		}
	}
	if b.Raw["profile"].(map[string]any)["headline"].(map[string]any)["en"] != "Backend engineer" {
		t.Fatalf("headline: %v", b.Raw["profile"])
	}
}

func TestTranslationFromTheMainLanguage(t *testing.T) {
	b := buildIn(t, []string{"de", "en"}, strings.Replace(profile, "%s", `{"de": "Backend-Entwicklerin"}`, 1))
	qs := translations(b)
	if len(qs) != 1 || qs[0].Path != "profile/main/headline.en" || qs[0].Candidates[0].Value != "Backend-Entwicklerin" ||
		!strings.Contains(qs[0].Reason, "English") || !strings.Contains(qs[0].Reason, "German") {
		t.Fatalf("questions: %+v", qs)
	}
	if b.OK() {
		t.Fatal("a missing English headline does not block the build")
	}
	found := false
	for _, w := range b.Warnings {
		if w.Code == "untranslated" && w.Path == "profile/headline" {
			found = true
		}
	}
	if !found {
		t.Fatalf("no untranslated error: %v", b.Warnings)
	}
}

func TestUnconfiguredLanguageIsReported(t *testing.T) {
	b := buildIn(t, []string{"en"}, strings.Replace(profile, "%s", `{"en": "Engineer", "fr": "Ingénieure"}`, 1))
	var got []string
	for _, w := range b.Warnings {
		if w.Code == "unconfigured-language" {
			got = append(got, w.Path)
		}
	}
	if len(got) != 1 || got[0] != "profile/headline.fr" {
		t.Fatalf("warnings: %v", b.Warnings)
	}
	if b.Data != nil && b.Data.Profile.Headline["fr"] != "" {
		t.Fatal("the French text reached the databank")
	}
}

func TestLanguagesNotSetIsOneIssue(t *testing.T) {
	b := buildIn(t, nil, strings.Replace(profile, "%s", `{"en": "Engineer"}`, 1))
	if b.OK() || len(b.Issues) == 0 || b.Issues[0] != reconcile.LanguagesNotSet {
		t.Fatalf("issues: %v", b.Issues)
	}
	for _, i := range b.Issues[1:] {
		if strings.Contains(i.Path, "headline") {
			t.Errorf("a text issue while languages are not set: %v", i)
		}
	}
	if len(translations(b)) != 0 {
		t.Error("translation questions while languages are not set")
	}
}
