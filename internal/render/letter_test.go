package render_test

import (
	"os"
	"strings"
	"testing"
	"time"

	"halcyon/internal/fixture"
	"halcyon/internal/render"
)

func TestLetterheadFromTheView(t *testing.T) {
	lh := render.LetterheadFrom(industry(t), "es")
	if lh.Name != "Ada Example" || lh.Headline != "Ingeniera de datos" {
		t.Fatalf("letterhead %+v", lh)
	}
	if strings.Join(lh.Contact, "|") != "ada@example.org" {
		t.Fatalf("contact %v: the public email only, never the private phone", lh.Contact)
	}
	// A site link and a location join the line.
	v := industry(t, fixture.AddRecord("links", "site", map[string]any{"platform": "Personal site", "url": "https://ada.github.io"}),
		fixture.SetField("profile/main/location", map[string]any{"city": "La Plata", "country": "Argentina"}))
	if got := strings.Join(render.LetterheadFrom(v, "en").Contact, "|"); got != "La Plata, Argentina|ada@example.org|ada.github.io" {
		t.Fatalf("contact %q", got)
	}
}

func TestMarkdownBody(t *testing.T) {
	got := render.MarkdownBody("Dear team,\nhello\n\nI built **fast** things for *you* & 50% less.\r\n\nBest,\nAda")
	want := "Dear team,\\\\\nhello\n\nI built \\textbf{fast} things for \\emph{you} \\& 50\\% less.\n\nBest,\\\\\nAda"
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	if render.LetterDate(time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC), "es") != "3 de diciembre de 2026" ||
		render.LetterDate(time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC), "en") != "3 December 2026" {
		t.Fatal("letter dates")
	}
}

func TestLetterCompilesWithinBudget(t *testing.T) {
	l := render.Letter{Lang: "en", Recipient: "Initech & Co", Date: fixture.Now, Letterhead: render.LetterheadFrom(industry(t), "en"),
		Body: "Dear Initech team,\n\nI build search evaluation tools.\n\nBest regards,"}
	src, err := render.LetterTex(l)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`\lettername{Ada Example}`, `\href{mailto:ada@example.org}`, `Initech \& Co\par`, "3 December 2026", "pdfcreator={halcyon}"} {
		if !strings.Contains(src, want) {
			t.Errorf("letter source lacks %q", want)
		}
	}
	if len(render.Available()) == 0 || os.Getenv("HALCYON_SKIP_TEX") != "" {
		t.Skip("no TeX engine")
	}
	res, err := render.Typeset(t.TempDir(), "letter.en", src, true)
	if err != nil || !res.OK {
		t.Fatalf("%v %s", err, res.Log)
	}
	if res.Pages != 1 || render.OverBudget("the letter", res.Pages, render.LetterBudget) != "" {
		t.Fatalf("pages %d", res.Pages)
	}
	if msg := render.OverBudget("the letter", 2, render.LetterBudget); !strings.Contains(msg, "budget is 1") {
		t.Fatal(msg)
	}
}
