package domain

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"halcyon/internal/canonical"
	"halcyon/internal/legacy"
)

// TestSchemasMatchProjectCV is the typify part of Gate 1: halcyon's view and databank schemas are
// structurally identical to the ones project-cv publishes (same $defs, properties, required, enums,
// patterns), so code generated from them (typify on the personal site) yields the same types.
func TestSchemasMatchProjectCV(t *testing.T) {
	p := legacy.Default()
	// The $id is whatever project-cv published under; halcyon takes it from `export.schemaBase`.
	cases := []struct {
		file string
		got  func(id string) *OMap
	}{
		{"view.schema.json", func(id string) *OMap {
			return JSONSchema(ViewExport{}, id, "CvView",
				"One CV: a view's structure plus only the records that view shows. Describes out/cv.json and every file in out/views/.", enes)
		}},
		{"databank.schema.json", func(id string) *OMap {
			return JSONSchema(PublicDatabank{}, id, "Databank", "Every CV record, in no particular arrangement.", enes)
		}},
	}
	for _, c := range cases {
		b, err := os.ReadFile(filepath.Join(p.ProjectCV, "out", c.file))
		if err != nil {
			t.Skip("project-cv out/ not present")
		}
		want, _ := canonical.Decode(b)
		id, _ := want.(map[string]any)["$id"].(string)
		// Metrics stopped being project-cv's fixed academic set on purpose (add-onboarding, design M1):
		// no count is required, and any other count is a number.
		metrics := want.(map[string]any)["$defs"].(map[string]any)["Metrics"].(map[string]any)
		delete(metrics, "required")
		metrics["additionalProperties"] = map[string]any{"type": "number"}
		got, _ := canonical.Decode([]byte(canonical.String(c.got(id))))
		if !reflect.DeepEqual(normalizeSchema(got), normalizeSchema(want)) {
			gj, _ := json.MarshalIndent(got, "", " ")
			os.WriteFile(filepath.Join(t.TempDir(), c.file), gj, 0o644)
			diffSchemas(t, c.file, "", got, want)
		}
	}
}

// normalizeSchema makes `required` order-insensitive (zod lists it in shape order; so do we, but a
// set comparison is what matters to code generators).
func normalizeSchema(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, e := range x {
			if k == "required" {
				set := map[string]bool{}
				for _, r := range e.([]any) {
					set[r.(string)] = true
				}
				out[k] = set
				continue
			}
			out[k] = normalizeSchema(e)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = normalizeSchema(e)
		}
		return out
	}
	return v
}

func diffSchemas(t *testing.T, file, path string, got, want any) {
	gm, gok := got.(map[string]any)
	wm, wok := want.(map[string]any)
	if gok && wok {
		for k := range wm {
			if _, ok := gm[k]; !ok {
				t.Errorf("%s %s/%s: missing", file, path, k)
			}
		}
		for k := range gm {
			if _, ok := wm[k]; !ok {
				t.Errorf("%s %s/%s: extra", file, path, k)
				continue
			}
			diffSchemas(t, file, path+"/"+k, gm[k], wm[k])
		}
		return
	}
	if !reflect.DeepEqual(normalizeSchema(got), normalizeSchema(want)) {
		t.Errorf("%s %s: got %s want %s", file, path, canonical.String(got), canonical.String(want))
	}
}

var enes = []string{"en", "es"}

func TestValidateAndDecode(t *testing.T) {
	ok := map[string]any{"start": "2016-03", "end": nil, "ongoing": true, "extra": 1}
	p, issues := Decode[Period](ok, enes)
	if len(issues) > 0 || p.End != nil || p.Start != "2016-03" {
		t.Fatalf("period: %+v %v", p, issues)
	}
	_, issues = Decode[Bilingual](map[string]any{"en": "x"}, enes)
	if len(issues) != 1 || issues[0].Path != "es" {
		t.Fatalf("bilingual: %v", issues)
	}
	_, issues = Decode[Section](map[string]any{"key": "k", "view": "v", "label": map[string]any{"en": "a", "es": "b"}, "order": 1.5, "contains": []any{}, "collapsed": false, "visibility": "secret"}, enes)
	if len(issues) != 3 {
		t.Fatalf("section: %v", issues)
	}
}

// A single-language store's schema asks for that language alone, and decoding drops text in a language
// the store is not configured with (design L4).
func TestTextFollowsTheConfiguredLanguages(t *testing.T) {
	en := []string{"en"}
	s := canonical.String(JSONSchema(ViewExport{}, "", "", "", en))
	var root map[string]any
	if err := json.Unmarshal([]byte(s), &root); err != nil {
		t.Fatal(err)
	}
	text := root["$defs"].(map[string]any)["Bilingual"].(map[string]any)
	if canonical.String(text["required"]) != `["en"]` || len(text["properties"].(map[string]any)) != 1 {
		t.Fatalf("Bilingual for en: %s", canonical.String(text))
	}
	view := root["$defs"].(map[string]any)["View"].(map[string]any)["properties"].(map[string]any)["language"]
	if canonical.String(view) != `{"enum":["en","both"],"type":"string"}` {
		t.Fatalf("view language for en: %s", canonical.String(view))
	}

	label := map[string]any{"en": "Experience", "fr": "Expérience"}
	if issues := Validate(label, Bilingual{}, en); len(issues) != 0 {
		t.Fatalf("an extra language is not a schema issue: %v", issues)
	}
	b, issues := Decode[Bilingual](label, en)
	if len(issues) != 0 || len(*b) != 1 || (*b)["en"] != "Experience" {
		t.Fatalf("decode keeps only en: %v %v", b, issues)
	}
	if _, issues := Decode[Bilingual](map[string]any{"de": "Erfahrung"}, []string{"de", "en"}); len(issues) != 1 || issues[0].Path != "en" {
		t.Fatalf("de,en needs en: %v", issues)
	}
	if issues := Validate(map[string]any{"xx": "anything"}, Bilingual{}, nil); len(issues) != 0 {
		t.Fatalf("with no languages set, text is not checked: %v", issues)
	}
	if got := (Bilingual{"de": "Hallo", "en": ""}).Get("en", "de"); got != "Hallo" {
		t.Fatalf("Get falls back: %q", got)
	}
}

// {en, es} text serializes exactly as the former struct did, so fingerprints and dumps do not move.
func TestTextCanonicalIsUnchanged(t *testing.T) {
	got := canonical.String(ToGeneric(Bilingual{"es": "Hola", "en": "Hello"}))
	if got != `{"en":"Hello","es":"Hola"}` {
		t.Fatalf("got %s", got)
	}
	b, _ := json.Marshal(Bilingual{"es": "Hola", "en": "Hello"})
	if string(b) != `{"en":"Hello","es":"Hola"}` {
		t.Fatalf("json: %s", b)
	}
}
