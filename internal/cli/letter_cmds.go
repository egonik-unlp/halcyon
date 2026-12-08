package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"halcyon/internal/domain"
	"halcyon/internal/projection"
	"halcyon/internal/render"
	"halcyon/internal/views"
)

func init() {
	Register(&Command{Name: "letter", Summary: "typeset cover letters on the letterhead from the databank, within one page",
		Usage: "letter render (--artifact APP/letter.LANG | --all | --file LETTER.md --recipient COMPANY --lang LANG [--application APP]) [--date YYYY-MM-DD] [--base VIEW] [--no-compile] [--record] [--out .halcyon/working/letters]",
		Run:   runLetter})
}

// LetterResult is one letter rendered (or refused).
type LetterResult struct {
	Name     string          `json:"name"`
	Lang     string          `json:"lang"`
	Tex      string          `json:"tex,omitempty"`
	PDF      string          `json:"pdf,omitempty"`
	Pages    int             `json:"pages"`
	Problems []views.Problem `json:"problems"`
	OK       bool            `json:"ok"`
}

type letterJob struct {
	name, app, dir, artifact string
	letter                   render.Letter
}

func runLetter(env *Env, args []string) error {
	fs := flags("letter")
	artifact := fs.String("artifact", "", "")
	all := fs.Bool("all", false, "")
	file := fs.String("file", "", "")
	recipient := fs.String("recipient", "", "")
	lang := fs.String("lang", "", "")
	application := fs.String("application", "", "")
	date := fs.String("date", "", "")
	base := fs.String("base", "", "")
	noCompile := fs.Bool("no-compile", false, "")
	record := fs.Bool("record", false, "")
	out := fs.String("out", filepath.Join(".halcyon", "working", "letters"), "")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 || pos[0] != "render" {
		return UsageError{"letter render (--artifact ID | --all | --file FILE)"}
	}
	picked := 0
	for _, set := range []bool{*file != "", *artifact != "", *all} {
		if set {
			picked++
		}
	}
	if picked != 1 {
		return UsageError{"give exactly one of --file, --artifact, --all"}
	}
	when := time.Now()
	if *date != "" {
		if when, err = time.Parse("2006-01-02", *date); err != nil {
			return UsageError{"--date is YYYY-MM-DD"}
		}
	}
	dir := *out
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(env.Root, dir)
	}
	s, err := env.Store()
	if err != nil {
		return err
	}
	pub, working, _, err := projection.FromStore(s.R(), time.Now())
	if err != nil {
		return err
	}
	view := pub.Default()
	if *base != "" {
		view = nil
		for _, v := range pub.Views {
			if v.Key == *base {
				view = v.Export
			}
		}
	}
	if view == nil {
		return fmt.Errorf("no view %q for the letterhead", *base)
	}

	var jobs []letterJob
	if *file != "" {
		if *recipient == "" || !slices.Contains(pub.Languages, *lang) {
			return UsageError{fmt.Sprintf("--file needs --recipient and --lang, one of this store's languages (%s)", strings.Join(pub.Languages, ", "))}
		}
		body, err := os.ReadFile(*file)
		if err != nil {
			return err
		}
		name := strings.TrimSuffix(filepath.Base(*file), filepath.Ext(*file))
		jobs = append(jobs, letterJob{name: name, app: *application, dir: dir,
			letter: render.Letter{Lang: *lang, Recipient: *recipient, Date: when, Body: string(body)}})
	} else {
		arts, err := loadArtifacts(s.R(), "letter", *artifact)
		if err != nil {
			return err
		}
		for _, a := range arts {
			jobs = append(jobs, letterJob{name: filepath.Base(a.ID), app: a.App, dir: filepath.Join(dir, a.App), artifact: a.ID,
				letter: render.Letter{Lang: a.Lang, Recipient: a.Company, Date: when, Body: a.Body}})
		}
	}
	var apps []string
	for _, j := range jobs {
		apps = append(apps, j.app)
	}
	allowances, err := loadAllowances(s.R(), apps)
	if err != nil {
		return err
	}

	results := make([]*LetterResult, len(jobs))
	runParallel(len(jobs), func(i int) {
		results[i] = renderLetter(view, working.Data, jobs[i], allowances, !*noCompile)
	})
	if *record {
		var items []recordItem
		for i, r := range results {
			items = append(items, recordItem{artifact: jobs[i].artifact, ok: r.OK, tex: r.Tex, pdf: r.PDF, pages: r.Pages})
		}
		if err := recordRenders(env, s, items); err != nil {
			return err
		}
	}
	failed := 0
	for _, r := range results {
		if !r.OK {
			failed++
		}
	}
	if err := env.Print(results, func(w io.Writer) {
		for _, r := range results {
			rel, _ := filepath.Rel(env.Root, r.Tex)
			switch {
			case r.OK && r.PDF != "":
				fmt.Fprintf(w, "✓ %s → %d page(s)\n", rel, r.Pages)
			case r.OK:
				fmt.Fprintf(w, "  %s (not compiled)\n", rel)
			default:
				fmt.Fprintf(w, "✗ %s\n", r.Name)
				for _, p := range r.Problems {
					fmt.Fprintf(w, "    %s: %s\n", p.Rule, p.Message)
				}
			}
		}
		if len(results) > 1 {
			fmt.Fprintf(w, "%d of %d letter(s) rendered within budget\n", len(results)-failed, len(results))
		}
	}); err != nil {
		return err
	}
	if failed > 0 {
		return fmt.Errorf("%d letter(s) have problems", failed)
	}
	return nil
}

func renderLetter(view *domain.ViewExport, private *domain.CV, j letterJob, a projection.Allowances, compile bool) *LetterResult {
	r := &LetterResult{Name: filepath.Join(j.app, j.name), Lang: j.letter.Lang}
	fail := func(rule, msg string) *LetterResult {
		r.Problems = append(r.Problems, views.Problem{Rule: rule, Message: msg})
		return r
	}
	if strings.TrimSpace(j.letter.Body) == "" {
		return fail("letter-empty", "the letter has no text")
	}
	for _, n := range projection.UnallowedClients(j.letter.Body, private, a, j.app) {
		fail("private-client", fmt.Sprintf("the letter names private client %q without an allowance for this application", n))
	}
	if len(r.Problems) > 0 {
		return r
	}
	j.letter.Letterhead = render.LetterheadFrom(view, j.letter.Lang)
	src, err := render.LetterTex(j.letter)
	if err != nil {
		return fail("render", err.Error())
	}
	res, err := render.Typeset(j.dir, j.name, src, compile)
	if err != nil {
		return fail("render", err.Error())
	}
	r.Tex, r.PDF, r.Pages = res.Tex, res.PDF, res.Pages
	if !res.OK {
		return fail("render", res.Log)
	}
	if msg := render.OverBudget("the letter", res.Pages, render.LetterBudget); msg != "" {
		return fail("page-budget", msg)
	}
	r.OK = true
	return r
}
