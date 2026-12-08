package cli

import (
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"halcyon/internal/projection"
	"halcyon/internal/render"
)

func init() {
	Register(&Command{Name: "pdf", Summary: "typeset views as LaTeX and compile them (tectonic → latexmk → pdflatex → xelatex → lualatex)",
		Usage: "pdf [--view KEY] [--lang LANG] [--budget PAGES] [--no-compile] [--out out/latex]", Run: runPDF})
}

// viewDocuments are the documents of one view: one per configured language for a `both` view (named
// <key>.<lang>), or one named <key>; an explicit language always names <key>.<lang>.
func viewDocuments(v projection.View, lang string, configured []string) [][2]string {
	if lang != "" {
		return [][2]string{{v.Key + "." + lang, lang}}
	}
	langs := render.Languages(v.Export.View, configured)
	if len(langs) == 1 {
		return [][2]string{{v.Key, langs[0]}}
	}
	var out [][2]string
	for _, l := range langs {
		out = append(out, [2]string{v.Key + "." + l, l})
	}
	return out
}

func runPDF(env *Env, args []string) error {
	fs := flags("pdf")
	view := fs.String("view", "", "")
	lang := fs.String("lang", "", "")
	noCompile := fs.Bool("no-compile", false, "")
	budget := fs.Int("budget", 0, "")
	out := fs.String("out", filepath.Join("out", "latex"), "")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	dir := *out
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(env.Root, dir)
	}
	s, err := env.Store()
	if err != nil {
		return err
	}
	pub, _, _, err := projection.FromStore(s.R(), time.Now())
	if err != nil {
		return err
	}
	if *lang != "" && !slices.Contains(pub.Languages, *lang) {
		return UsageError{fmt.Sprintf("--lang is one of this store's languages (%s)", strings.Join(pub.Languages, ", "))}
	}
	var results []*render.Result
	found := false
	for _, v := range pub.Views {
		if *view != "" && v.Key != *view {
			continue
		}
		found = true
		for _, doc := range viewDocuments(v, *lang, pub.Languages) {
			src, err := render.View(v.Export, doc[1])
			if err != nil {
				return err
			}
			res, err := render.Typeset(dir, doc[0], src, !*noCompile)
			if err != nil {
				return err
			}
			results = append(results, res.InLanguage(doc[1]))
		}
	}
	if !found {
		return fmt.Errorf("no view %q", *view)
	}
	failed, over := 0, map[*render.Result]string{}
	for _, r := range results {
		if !r.OK {
			failed++
		} else if msg := render.OverBudget(filepath.Base(r.Tex), r.Pages, *budget); msg != "" {
			over[r] = msg
		}
	}
	if err := env.Print(results, func(w io.Writer) {
		for _, r := range results {
			rel, _ := filepath.Rel(env.Root, r.Tex)
			switch {
			case over[r] != "":
				fmt.Fprintf(w, "✗ %s → %s\n", rel, over[r])
			case r.PDF != "":
				fmt.Fprintf(w, "✓ %s → %d page(s) with %s\n", rel, r.Pages, r.Engine)
			case !r.OK:
				fmt.Fprintf(w, "✗ %s\n  %s\n", rel, r.Log)
			default:
				fmt.Fprintf(w, "  %s (not compiled)\n", rel)
			}
		}
	}); err != nil {
		return err
	}
	if failed > 0 {
		return fmt.Errorf("%d document(s) did not compile", failed)
	}
	if len(over) > 0 {
		return fmt.Errorf("%d document(s) over the %d-page budget", len(over), *budget)
	}
	return nil
}
