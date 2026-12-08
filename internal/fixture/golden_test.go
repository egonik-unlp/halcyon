package fixture_test

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"halcyon/internal/export"
	"halcyon/internal/fixture"
	"halcyon/internal/projection"
	"halcyon/internal/render"
)

// TestGoldens pins what the English and Spanish fixture produces end to end: the store dump, the public
// exports with their schemas, the LaTeX of every view in every language, and a letter in each language.
// They are the "byte-identical" criterion of the configurable-languages and optional-metrics work: a
// change to any of them has to be one that was meant. HALCYON_UPDATE_GOLDEN=1 rewrites them.
func TestGoldens(t *testing.T) {
	dir := t.TempDir()
	// The academic view gains a metrics section over hand-declared counts, so the metrics block is pinned
	// too (the plain fixture has none).
	s := fixture.Store(t, filepath.Join(dir, "store"),
		fixture.SetField("metrics/main/teachingYears", 4.5),
		fixture.SetField("metrics/main/grantsAsLead", 2),
		fixture.AddRecord("sections", "stats", map[string]any{"view": "academic", "label": map[string]any{"en": "In numbers", "es": "En números"},
			"order": 0, "contains": []any{"metrics"}, "collapsed": false, "visibility": "public"}))
	got := filepath.Join(dir, "got")
	ctx := context.Background()

	if err := s.Dump(ctx, filepath.Join(got, "dump")); err != nil {
		t.Fatal(err)
	}
	pub, _, _, err := projection.FromStore(s.R(), fixture.Now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := export.Public(filepath.Join(got, "out"), pub, ""); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) {
		t.Helper()
		p := filepath.Join(got, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, v := range pub.Views {
		for _, lang := range render.Languages(v.Export.View, pub.Languages) {
			src, err := render.View(v.Export, lang)
			if err != nil {
				t.Fatal(err)
			}
			write("latex/"+v.Key+"."+lang+".tex", src)
		}
	}
	for _, lang := range []string{"en", "es"} {
		src, err := render.LetterTex(render.Letter{
			Lang: lang, Recipient: "Hooli", Date: fixture.Now,
			Body:       "Dear Hooli team,\n\nThe **role** matches what I *built* at Acme.\n\nRegards,\nAda",
			Letterhead: render.LetterheadFrom(pub.Default(), lang),
		})
		if err != nil {
			t.Fatal(err)
		}
		write("latex/letter."+lang+".tex", src)
	}

	want := filepath.Join("testdata", "golden")
	if os.Getenv("HALCYON_UPDATE_GOLDEN") != "" {
		if err := os.RemoveAll(want); err != nil {
			t.Fatal(err)
		}
		if err := os.CopyFS(want, os.DirFS(got)); err != nil {
			t.Fatal(err)
		}
		return
	}
	compareTrees(t, got, want)
}

func files(t *testing.T, root string) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		out[filepath.ToSlash(rel)] = b
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func compareTrees(t *testing.T, got, want string) {
	t.Helper()
	g, w := files(t, got), files(t, want)
	var names []string
	for n := range g {
		names = append(names, n)
	}
	for n := range w {
		if _, ok := g[n]; !ok {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	for _, n := range names {
		gb, gok := g[n]
		wb, wok := w[n]
		switch {
		case !wok:
			t.Errorf("%s: produced but not in the goldens", n)
		case !gok:
			t.Errorf("%s: in the goldens but not produced", n)
		case !bytes.Equal(gb, wb):
			t.Errorf("%s: differs from the golden (HALCYON_UPDATE_GOLDEN=1 rewrites them; diff the result)", n)
		}
	}
}
