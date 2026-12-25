package projection_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"

	"halcyon/internal/fixture"
	"halcyon/internal/projection"
	"halcyon/internal/store"
)

// The companion reads this file; its types are generated from it (companion/scripts/types.mjs).
var (
	schemaFile = filepath.Join("..", "..", "companion", "schema", "dashboard.schema.json")
	sampleFile = filepath.Join("..", "..", "companion", "schema", "dashboard.sample.json")
)

func schemaBytes(t *testing.T) []byte {
	b, err := json.MarshalIndent(projection.DashboardSchema(), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return append(b, '\n')
}

// The committed schema is the projection's: change a Dash* struct and this fails until the file is
// regenerated (`make schema`, which sets HALCYON_UPDATE_SCHEMA=1), and then the companion's types and
// type check follow it.
func TestDashboardSchemaIsCurrent(t *testing.T) {
	got := schemaBytes(t)
	if os.Getenv("HALCYON_UPDATE_SCHEMA") == "1" {
		if err := os.WriteFile(schemaFile, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(schemaFile)
	if err != nil {
		t.Fatalf("%v (run `make schema`)", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s is out of date with the projection: run `make schema`, then `npm run types` in companion/", schemaFile)
	}
}

func resolved(t *testing.T) *jsonschema.Resolved {
	var s jsonschema.Schema
	if err := json.Unmarshal(schemaBytes(t), &s); err != nil {
		t.Fatal(err)
	}
	rs, err := s.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	return rs
}

// What DashboardFromStore writes matches the schema, including the promise that arrays are never null:
// an empty store, and one with an application, events with evidence and terms, a candidate and a match
// (fixture.DashboardStore).
func TestDashboardMatchesItsSchema(t *testing.T) {
	rs := resolved(t)
	check := func(name string, s *store.Store) {
		t.Helper()
		d, err := projection.DashboardFromStore(s.R(), fixture.Now, false)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(d)
		var v any
		json.Unmarshal(b, &v)
		if err := rs.Validate(v); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	check("empty", fixture.Store(t, t.TempDir()))

	s, _ := fixture.DashboardStore(t, t.TempDir())
	check("seeded", s)

	// The seeded projection is also the companion's sample: its tests run their own validator on it, so
	// both sides agree on what a real push looks like. Written with the schema (`make schema`).
	if os.Getenv("HALCYON_UPDATE_SCHEMA") == "1" {
		d, err := projection.DashboardFromStore(s.R(), fixture.Now, false)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.MarshalIndent(d, "", "  ")
		if err := os.WriteFile(sampleFile, append(b, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// The schema refuses what the companion must never receive: an unknown member, a missing one, a null
// array.
func TestDashboardSchemaIsStrict(t *testing.T) {
	rs := resolved(t)
	base := func() map[string]any {
		return map[string]any{"generatedAt": "2026-12-04T00:00:00.000Z", "revision": 7, "editable": false, "languages": []any{"en"}, "stages": map[string]any{},
			"eventTypes": []any{}, "applications": []any{}, "candidates": []any{},
			"sweep": map[string]any{"pending": []any{}, "lastSwept": map[string]any{}}}
	}
	if err := rs.Validate(base()); err != nil {
		t.Fatalf("the minimal dashboard: %v", err)
	}
	for name, change := range map[string]func(map[string]any){
		"unknown member": func(d map[string]any) { d["research"] = "private notes" },
		"missing member": func(d map[string]any) { delete(d, "candidates") },
		"null array":     func(d map[string]any) { d["applications"] = nil },
		"wrong type":     func(d map[string]any) { d["editable"] = "no" },
	} {
		d := base()
		change(d)
		if rs.Validate(d) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
