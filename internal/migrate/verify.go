package migrate

import (
	"bytes"
	"errors"
	"fmt"
	"halcyon/internal/lang"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"halcyon/internal/canonical"
	"halcyon/internal/export"
	"halcyon/internal/legacy"
	"halcyon/internal/projection"
	"halcyon/internal/render"
	"halcyon/internal/store"
)

// FileDiff is the comparison of one export file with project-cv's.
type FileDiff struct {
	Name      string   `json:"name"`
	Gate      bool     `json:"gate"`      // part of Gate 1 (databank and views)
	Missing   string   `json:"missing"`   // "halcyon" or "project-cv" when one side lacks the file
	Identical bool     `json:"identical"` // byte for byte
	Diffs     []string `json:"diffs"`     // semantic differences (empty: equal up to member order)
}

// Equal reports whether the file matches semantically.
func (f FileDiff) Equal() bool { return f.Missing == "" && len(f.Diffs) == 0 }

// VerifyReport is the result of `halcyon migrate verify`.
type VerifyReport struct {
	GeneratedAt string     `json:"generatedAt"`
	Files       []FileDiff `json:"files"`
}

// GatePassed reports whether the databank and every view match project-cv's.
func (r *VerifyReport) GatePassed() bool {
	for _, f := range r.Files {
		if f.Gate && !f.Equal() {
			return false
		}
	}
	return true
}

// commandNames maps halcyon's commands in report messages back to project-cv's, so the reports can
// be compared for content.
var commandNames = strings.NewReplacer(
	"`halcyon reconcile --drafts`", "`npm run reconcile -- --drafts`",
	"`halcyon reconcile`", "`npm run reconcile`",
	"re-run `halcyon export`", "re-run `npm run build`",
)

// Verify rebuilds the exports from the store with the clock pinned to project-cv's last build and
// compares them, file by file, with project-cv/out/. It writes nothing outside a temporary directory.
func Verify(s *store.Store, paths legacy.Paths, limit int) (*VerifyReport, error) {
	outDir := filepath.Join(paths.ProjectCV, "out")
	raw, err := os.ReadFile(filepath.Join(outDir, "databank.json"))
	if err != nil {
		return nil, fmt.Errorf("project-cv has no export to compare with: %w", err)
	}
	var head struct {
		GeneratedAt string `json:"generatedAt"`
	}
	if v, err := canonical.Decode(raw); err == nil {
		head.GeneratedAt, _ = v.(map[string]any)["generatedAt"].(string)
	}
	now, err := time.Parse(time.RFC3339Nano, head.GeneratedAt)
	if err != nil {
		return nil, fmt.Errorf("project-cv out/databank.json: no usable generatedAt: %w", err)
	}

	pub, work, _, err := projection.FromStore(s.R(), now)
	if err != nil {
		var be *projection.BuildError
		if errors.As(err, &be) {
			return nil, fmt.Errorf("halcyon's build fails, so there is nothing to compare: %w", err)
		}
		return nil, err
	}
	tmp, err := os.MkdirTemp("", "halcyon-verify-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	// The schemas carry the $id prefix project-cv published with, whatever this store is configured to.
	legacySchema, _ := os.ReadFile(filepath.Join(outDir, "view.schema.json"))
	if _, err := export.Public(tmp, pub, export.SchemaBase(legacySchema)); err != nil {
		return nil, err
	}
	working, err := export.WorkingFiles(work)
	if err != nil {
		return nil, err
	}

	r := &VerifyReport{GeneratedAt: head.GeneratedAt}
	names := map[string]bool{"databank.json": true, "cv.json": true, "view.schema.json": true, "databank.schema.json": true}
	for _, side := range []string{tmp, outDir} {
		entries, _ := os.ReadDir(filepath.Join(side, "views"))
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".json") {
				names["views/"+e.Name()] = true
			}
		}
	}
	sorted := make([]string, 0, len(names))
	for n := range names {
		sorted = append(sorted, n)
	}
	sort.Strings(sorted)
	for _, name := range sorted {
		got, gerr := os.ReadFile(filepath.Join(tmp, name))
		want, werr := os.ReadFile(filepath.Join(outDir, name))
		r.Files = append(r.Files, compareJSON(name, name == "databank.json" || strings.HasPrefix(name, "views/"), got, gerr, want, werr, limit))
	}
	pw, perr := os.ReadFile(filepath.Join(outDir, "provenance.json"))
	r.Files = append(r.Files, compareJSON("provenance.json", false, working["provenance.json"], nil, pw, perr, limit))

	rep := FileDiff{Name: "report.md"}
	if want, err := os.ReadFile(filepath.Join(outDir, "report.md")); err != nil {
		rep.Missing = "project-cv"
	} else {
		got := commandNames.Replace(string(working["report.md"]))
		rep.Identical = got == string(want)
		if !rep.Identical {
			rep.Diffs = lineDiff(got, string(want), limit)
		}
	}
	r.Files = append(r.Files, rep)

	// The LaTeX of every view (Gate 2), in the language project-cv writes it in.
	for _, v := range pub.Views {
		name := "latex/" + v.Key + ".tex"
		f := FileDiff{Name: name, Gate: false}
		want, err := os.ReadFile(filepath.Join(outDir, name))
		if err != nil {
			f.Missing = "project-cv"
			r.Files = append(r.Files, f)
			continue
		}
		got, err := render.View(v.Export, render.LanguageOf(v.Export.View, lang.Main(pub.Languages)))
		if err != nil {
			return nil, err
		}
		f.Identical = texHeader.Replace(got) == string(want)
		if g, w := normalizeTex(got), normalizeTex(string(want)); g != w {
			f.Diffs = lineDiff(g, w, limit)
		}
		r.Files = append(r.Files, f)
	}
	return r, nil
}

// texHeader maps halcyon's generated-file comments back to project-cv's, the one accepted difference
// in the LaTeX (documented in Gate 2).
var texHeader = strings.NewReplacer(
	"% CV typeset from the databank — generated by halcyon, do not edit by hand.", "% CV typeset from out/databank.json — generated, do not edit by hand.",
	"% `halcyon ui`, or with `halcyon edit set styles/<key>/<field>`, and regenerate.", "% `npm run ui`, or in sources/06-styles.json, and regenerate.",
	"pdfcreator={halcyon}", "pdfcreator={cv-data — npm run build}",
)

// normalizeTex compares LaTeX modulo whitespace runs and the generated-file header.
func normalizeTex(s string) string {
	s = texHeader.Replace(s)
	lines := strings.Split(s, "\n")
	var out []string
	for _, l := range lines {
		if l = strings.Join(strings.Fields(l), " "); l != "" {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

func compareJSON(name string, gate bool, got []byte, gerr error, want []byte, werr error, limit int) FileDiff {
	f := FileDiff{Name: name, Gate: gate}
	switch {
	case gerr != nil:
		f.Missing = "halcyon"
		return f
	case werr != nil:
		f.Missing = "project-cv"
		return f
	}
	f.Identical = bytes.Equal(got, want)
	g, err1 := canonical.Decode(got)
	w, err2 := canonical.Decode(want)
	if err1 != nil || err2 != nil {
		f.Diffs = []string{fmt.Sprintf("unreadable JSON (halcyon: %v, project-cv: %v)", err1, err2)}
		return f
	}
	f.Diffs = canonical.Diff(g, w, limit)
	return f
}

// lineDiff lists the lines present on only one side (a rough diff, enough to point at the change).
func lineDiff(got, want string, limit int) []string {
	count := func(s string) map[string]int {
		m := map[string]int{}
		for _, l := range strings.Split(s, "\n") {
			m[l]++
		}
		return m
	}
	g, w, gAll := count(got), count(want), count(got)
	var out []string
	for _, l := range strings.Split(got, "\n") {
		if g[l] > w[l] {
			out = append(out, "+ "+l)
			g[l]--
		}
	}
	for _, l := range strings.Split(want, "\n") {
		if w[l] > gAll[l] {
			out = append(out, "- "+l)
			w[l]--
		}
	}
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}
