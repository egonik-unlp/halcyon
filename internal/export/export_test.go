package export_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"halcyon/internal/canonical"
	"halcyon/internal/export"
	"halcyon/internal/fixture"
	"halcyon/internal/projection"
)

func TestPublicAndWorkingOutputs(t *testing.T) {
	b := fixture.Build(t, nil)
	pub, err := projection.PublicFrom(b)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	written, err := export.Public(dir, pub, "https://example.org/cv/")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"databank.schema.json", "view.schema.json", "databank.json", "views/industry.json", "views/academic.json", "cv.json"}
	if !slices.Equal(written, want) {
		t.Fatalf("written %v, want %v", written, want)
	}
	for _, name := range written {
		raw, _ := os.ReadFile(filepath.Join(dir, name))
		text := string(raw)
		if strings.Contains(text, "555 0100") || strings.Contains(text, "Globex") {
			t.Errorf("%s carries private data", name)
		}
		if !strings.HasSuffix(text, "}\n") || !strings.HasPrefix(text, "{\n  \"") {
			t.Errorf("%s is not written as JSON.stringify(v, null, 2) would", name)
		}
	}
	cv, _ := os.ReadFile(filepath.Join(dir, "cv.json"))
	industry, _ := os.ReadFile(filepath.Join(dir, "views", "industry.json"))
	if string(cv) != string(industry) {
		t.Error("cv.json is not the default view")
	}

	work := t.TempDir()
	if _, err := export.Working(work, projection.WorkingFrom(b)); err != nil {
		t.Fatal(err)
	}
	prov, _ := os.ReadFile(filepath.Join(work, "provenance.json"))
	if !strings.Contains(string(prov), `"contributions/data-platform/client": "base"`) {
		t.Error("provenance does not record where the private client came from")
	}
	if st, _ := os.Stat(filepath.Join(work, "report.md")); st.Mode().Perm() != 0o600 {
		t.Errorf("report.md mode %v, want 0600", st.Mode().Perm())
	}
}

// The $id prefix is the owner's setting, and it can be recovered from a published schema.
func TestSchemaBase(t *testing.T) {
	for _, base := range []string{"https://example.org/cv/", ""} {
		b, err := canonical.MarshalIndent(export.ViewSchema(base, []string{"en", "es"}))
		if err != nil {
			t.Fatal(err)
		}
		want := base
		if want == "" {
			want = export.DefaultSchemaBase
		}
		if got := export.SchemaBase(b); got != want {
			t.Errorf("base %q: recovered %q", base, got)
		}
	}
}
