package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"halcyon/internal/apps"
	"halcyon/internal/domain"
	"halcyon/internal/projection"
	"halcyon/internal/render"
	"halcyon/internal/store"
	"halcyon/internal/views"
)

func init() {
	Register(&Command{Name: "cv", Summary: "render tailored CVs: a selection over a base view, in its style, within two pages (D17)",
		Usage: "cv render (--selection FILE | --artifact APP/cv.LANG | --all) [--base VIEW] [--application APP] [--no-compile] [--record] [--out .halcyon/working/cv]",
		Run:   runCV})
}

// TailoredResult is one tailored CV rendered (or refused).
type TailoredResult struct {
	Name     string          `json:"name"`
	Lang     string          `json:"lang"`
	Tex      string          `json:"tex,omitempty"`
	PDF      string          `json:"pdf,omitempty"`
	Pages    int             `json:"pages"`
	Problems []views.Problem `json:"problems"`
	OK       bool            `json:"ok"`
}

type tailoredJob struct {
	name, app, dir, artifact string
	selection                []byte
}

func runCV(env *Env, args []string) error {
	fs := flags("cv")
	selFile := fs.String("selection", "", "")
	artifact := fs.String("artifact", "", "")
	all := fs.Bool("all", false, "")
	base := fs.String("base", "", "")
	application := fs.String("application", "", "")
	noCompile := fs.Bool("no-compile", false, "")
	record := fs.Bool("record", false, "")
	out := fs.String("out", filepath.Join(".halcyon", "working", "cv"), "")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 || pos[0] != "render" {
		return UsageError{"cv render (--selection FILE | --artifact ID | --all)"}
	}
	picked := 0
	for _, set := range []bool{*selFile != "", *artifact != "", *all} {
		if set {
			picked++
		}
	}
	if picked != 1 {
		return UsageError{"give exactly one of --selection, --artifact, --all"}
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

	var jobs []tailoredJob
	if *selFile != "" {
		raw, err := os.ReadFile(*selFile)
		if err != nil {
			return err
		}
		name := strings.TrimSuffix(strings.TrimSuffix(filepath.Base(*selFile), ".json"), ".selection")
		jobs = append(jobs, tailoredJob{name: name, app: *application, dir: dir, selection: raw})
	} else {
		arts, err := loadArtifacts(s.R(), "cv", *artifact)
		if err != nil {
			return err
		}
		for _, a := range arts {
			jobs = append(jobs, tailoredJob{name: filepath.Base(a.ID), app: a.App, dir: filepath.Join(dir, a.App), artifact: a.ID, selection: []byte(a.Selection)})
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

	results := make([]*TailoredResult, len(jobs))
	runParallel(len(jobs), func(i int) {
		results[i] = renderTailored(pub, working.Data, jobs[i], *base, allowances, !*noCompile)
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
			fmt.Fprintf(w, "%d of %d tailored CV(s) rendered within budget\n", len(results)-failed, len(results))
		}
	}); err != nil {
		return err
	}
	if failed > 0 {
		return fmt.Errorf("%d tailored CV(s) have problems", failed)
	}
	return nil
}

// storedArtifact is one application artifact as the store keeps it.
type storedArtifact struct {
	ID, App, Lang, Body, Selection, Company, CreatedAt string
}

// loadArtifacts reads the artifacts of one kind, or the one with the given id.
func loadArtifacts(q store.Queryer, kind, id string) ([]storedArtifact, error) {
	query := `SELECT a.id, a.application_id, a.lang, a.body, a.selection_json, p.company, a.created_at
		FROM artifacts a JOIN applications p ON p.id = a.application_id WHERE a.kind = ?`
	args := []any{kind}
	if id != "" {
		query += ` AND a.id = ?`
		args = append(args, id)
	}
	rows, err := q.Query(query+` ORDER BY a.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []storedArtifact
	for rows.Next() {
		var a storedArtifact
		if err := rows.Scan(&a.ID, &a.App, &a.Lang, &a.Body, &a.Selection, &a.Company, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		if id != "" {
			return nil, fmt.Errorf("no %s artifact %q", kind, id)
		}
		return nil, fmt.Errorf("no %s artifacts", kind)
	}
	return out, nil
}

// loadAllowances reads each application's client allowances.
func loadAllowances(q store.Queryer, ids []string) (projection.Allowances, error) {
	a := projection.Allowances{}
	for _, id := range ids {
		if _, done := a[id]; done || id == "" {
			continue
		}
		app, err := apps.Get(q, id)
		if err != nil {
			return nil, err
		}
		a[id] = app.ClientAllowances
	}
	return a, nil
}

// recordItem is one rendered artifact to keep in its application's package.
type recordItem struct {
	artifact, tex, pdf string
	ok                 bool
	pages              int
}

// recordRenders keeps the compiled, within-budget renders of application artifacts in their packages
// (apps.RecordRender), in one write. A submitted application keeps what it sent.
func recordRenders(env *Env, s *store.Store, items []recordItem) error {
	kept, refused := 0, 0
	err := s.Write(env.Ctx, env.actor(), "record renders", func(tx *store.Tx) error {
		for _, it := range items {
			if it.artifact == "" || !it.ok || it.pdf == "" {
				continue
			}
			tex, err := os.ReadFile(it.tex)
			if err != nil {
				return err
			}
			pdf, err := os.ReadFile(it.pdf)
			if err != nil {
				return err
			}
			if err := apps.RecordRender(tx, it.artifact, tex, pdf, it.pages); errors.Is(err, apps.ErrSent) {
				refused++
				continue
			} else if err != nil {
				return err
			}
			kept++
		}
		return nil
	})
	if err != nil {
		return err
	}
	if !env.JSON {
		fmt.Fprintf(env.Stderr, "recorded %d render(s) in their packages", kept)
		if refused > 0 {
			fmt.Fprintf(env.Stderr, "; %d submitted application(s) keep what they sent", refused)
		}
		fmt.Fprintln(env.Stderr)
	}
	return nil
}

// runParallel runs n jobs, four at a time (each may start a TeX engine).
func runParallel(n int, job func(i int)) {
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			job(i)
		}()
	}
	wg.Wait()
}

func renderTailored(pub *projection.PublicSet, private *domain.CV, j tailoredJob, base string, a projection.Allowances, compile bool) *TailoredResult {
	r := &TailoredResult{Name: filepath.Join(j.app, j.name)}
	fail := func(rule, msg string) *TailoredResult {
		r.Problems = append(r.Problems, views.Problem{Rule: rule, Message: msg})
		return r
	}
	sel, err := views.ParseSelection(j.selection)
	if err != nil {
		return fail("selection-invalid", err.Error())
	}
	r.Lang = sel.Lang
	v, problems := projection.Tailored(pub, private, projection.TailoredRequest{
		BaseView: base, Key: j.name, Selection: sel, Application: j.app, Allowances: a})
	if len(problems) > 0 {
		r.Problems = problems
		return r
	}
	src, err := render.View(v, sel.Lang)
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
	if msg := render.OverBudget("the CV", res.Pages, render.TailoredCVBudget); msg != "" {
		return fail("page-budget", msg)
	}
	r.OK = true
	return r
}
