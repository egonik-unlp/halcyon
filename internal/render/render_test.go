package render_test

import (
	"os"
	"strings"
	"testing"

	"halcyon/internal/domain"
	"halcyon/internal/fixture"
	"halcyon/internal/projection"
	"halcyon/internal/render"
)

func TestTexEscapes(t *testing.T) {
	cases := map[string]string{
		`50% & $5_x {a} #1 ~^ <b>|\`: `50\% \& \$5\_x \{a\} \#1 \textasciitilde{}\^{} \textless{}b\textgreater{}\textbar{}\textbackslash{}`,
		"α-Fe₂O₃ → 300 °C ± 5":       `$\alpha$-Fe₂O₃ $\rightarrow$ 300 \textdegree{}C $\pm$ 5`,
		"Skłodowska · “x” — y…":      "Sk{\\l}odowska \\textperiodcentered{} ``x'' \\textemdash{} y\\ldots{}",
		"a\u00a0b":                   "a~b",
	}
	for in, want := range cases {
		if got := render.Tex(in); got != want {
			t.Errorf("Tex(%q) = %q, want %q", in, got, want)
		}
	}
}

func industry(t *testing.T, edits ...fixture.Edit) *domain.ViewExport {
	t.Helper()
	p, err := projection.PublicFrom(fixture.Build(t, nil, edits...))
	if err != nil {
		t.Fatal(err)
	}
	return p.Views[0].Export
}

func TestLanguages(t *testing.T) {
	v := industry(t)
	if got := render.Languages(domain.View{Language: "both"}, fixture.Langs); len(got) != 2 {
		t.Fatalf("both: %v", got)
	}
	en, _ := render.View(v, "en")
	es, _ := render.View(v, "es")
	if !strings.Contains(en, `\usepackage[english]{babel}`) || !strings.Contains(en, "{Experience}") {
		t.Error("English document is not in English")
	}
	if !strings.Contains(es, `\usepackage[spanish,es-noshorthands,es-nolists]{babel}`) || !strings.Contains(es, "{Experiencia}") || !strings.Contains(es, "actualidad") {
		t.Error("Spanish document is not in Spanish")
	}
}

func TestEveryStyleVariantRenders(t *testing.T) {
	note := "Updated monthly"
	variants := []func(s *domain.Style){
		func(s *domain.Style) {
			s.EntryLayout = "date-column"
			s.SectionRule = "band"
			s.ContactLayout = "two-column"
		},
		func(s *domain.Style) {
			s.EntryLayout = "date-inline"
			s.EntryBullets = "rule"
			s.ContactLayout = "stacked"
		},
		func(s *domain.Style) {
			s.PageNumbers = "with-name"
			s.FooterNote = &note
			s.MastheadAlign = "center"
			s.Technologies = "tagged"
		},
		func(s *domain.Style) { s.SkillsLayout = "table"; s.Typeface = "source-sans"; s.NameCase = "smallcaps" },
		func(s *domain.Style) { s.SkillsLayout = "columns"; s.Typeface = "helvetica"; s.DateFormat = "numeric" },
	}
	v := industry(t)
	for i, f := range variants {
		s := render.StyleFor(nil, "industry")
		f(&s)
		v.Style = &s
		src, err := render.View(v, "en")
		if err != nil {
			t.Fatalf("variant %d: %v", i, err)
		}
		if !strings.HasSuffix(src, "\\end{document}\n") || strings.Contains(src, "<no value>") {
			t.Errorf("variant %d produced a broken document", i)
		}
	}
	// The private client of the fixture never reaches the LaTeX.
	src, _ := render.View(industry(t), "en")
	if strings.Contains(src, "Globex") || strings.Contains(src, "555 0100") {
		t.Fatal("private data in the LaTeX")
	}
}

func TestCompile(t *testing.T) {
	if len(render.Available()) == 0 || os.Getenv("HALCYON_SKIP_TEX") != "" {
		t.Skip("no TeX engine")
	}
	src, err := render.View(industry(t), "en")
	if err != nil {
		t.Fatal(err)
	}
	res, err := render.Typeset(t.TempDir(), "industry", src, true)
	if err != nil {
		t.Fatal(err)
	}
	if !res.OK || res.Pages != 1 {
		t.Fatalf("compile: %+v", res)
	}
	if msg := render.OverBudget("the letter", 2, render.LetterBudget); msg == "" {
		t.Fatal("a two-page letter is over budget")
	}
}

func TestFragmentURLsCompile(t *testing.T) {
	v := industry(t, fixture.SetField("projects/halo/demo", "https://halo.example.org/#code"))
	src, err := render.View(v, "en")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(src, `\href{https://halo.example.org/\#code}`) {
		t.Fatal("a fragment URL was not escaped")
	}
	if len(render.Available()) == 0 || os.Getenv("HALCYON_SKIP_TEX") != "" {
		t.Skip("no TeX engine")
	}
	if res, err := render.Typeset(t.TempDir(), "frag", src, true); err != nil || !res.OK {
		t.Fatalf("%v %s", err, res.Log)
	}
}
