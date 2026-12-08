package cli

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"halcyon/internal/lang"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"halcyon/internal/canonical"
	"halcyon/internal/databank"
	"halcyon/internal/domain"
	"halcyon/internal/export"
	"halcyon/internal/projection"
	"halcyon/internal/reconcile"
	"halcyon/internal/render"
	"halcyon/internal/store"
)

func init() {
	Register(&Command{Name: "report", Summary: "list every open reconciliation question, without prompting",
		Usage: "report [--drafts] [--no-translations] [--only PREFIX]", Run: runReport})
	Register(&Command{Name: "reconcile", Summary: "answer open questions one by one (1-9 source · e edit · o omit · s skip · q quit)",
		Usage: "reconcile [--drafts] [--no-translations] [--only PREFIX]", Run: runReconcile})
	Register(&Command{Name: "edit", Summary: "edit the databank by hand (every edit is a decision)",
		Usage: "edit set <collection/key/field> <value|JSON> | edit omit <path> | edit revert <path> | edit add <collection> <key> | edit delete <collection> <key> [--restore]", Run: runEdit})
	Register(&Command{Name: "export", Summary: "write the public JSON exports (and the working report apart)",
		Usage: "export [--out out] [--working .halcyon/working]", Run: runExport})
}

// load reconciles the store's current state.
func load(env *Env, o reconcile.Options) (*store.Store, *reconcile.Built, error) {
	s, err := env.Store()
	if err != nil {
		return nil, nil, err
	}
	l, err := databank.Load(s.R())
	if err != nil {
		return nil, nil, err
	}
	return s, reconcile.Build(l.Sources, l.PerSource, l.Decisions, s.Now(), l.Options(o)), nil
}

func openQuestions(env *Env, args []string, name string) (*store.Store, *reconcile.Built, []reconcile.Question, error) {
	fs := flags(name)
	drafts := fs.Bool("drafts", false, "")
	all := fs.Bool("all", false, "")
	noTr := fs.Bool("no-translations", false, "")
	only := fs.String("only", "", "")
	if _, err := parse(fs, args); err != nil {
		return nil, nil, nil, err
	}
	s, b, err := load(env, reconcile.Options{NoTranslations: *noTr, IncludeDrafts: *drafts || *all})
	if err != nil {
		return nil, nil, nil, err
	}
	qs := []reconcile.Question{}
	for _, q := range b.Questions {
		if strings.HasPrefix(q.Path, *only) {
			qs = append(qs, q)
		}
	}
	return s, b, qs, nil
}

// palette colours terminal output, and does nothing when output is not a terminal.
type palette struct{ on bool }

func newPalette(w io.Writer) palette {
	f, ok := w.(*os.File)
	if !ok {
		return palette{}
	}
	st, err := f.Stat()
	return palette{on: err == nil && st.Mode()&os.ModeCharDevice != 0}
}

func (p palette) wrap(code, s string) string {
	if !p.on {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}
func (p palette) dim(s string) string    { return p.wrap("2", s) }
func (p palette) bold(s string) string   { return p.wrap("1", s) }
func (p palette) cyan(s string) string   { return p.wrap("36", s) }
func (p palette) yellow(s string) string { return p.wrap("33", s) }
func (p palette) green(s string) string  { return p.wrap("32", s) }

func sourceLabel(b *reconcile.Built, id string) string {
	if id == reconcile.DerivedSource {
		return "derived · counted from the databank"
	}
	for _, s := range b.Sources {
		if s.ID == id {
			return s.Label
		}
	}
	return id
}

func renderValue(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	text, err := canonical.Indent(canonical.Marshal(v))
	if err != nil || !strings.Contains(string(text), "\n") {
		return canonical.String(v)
	}
	lines := strings.Split(string(text), "\n")
	for i := range lines {
		lines[i] = "     " + lines[i]
	}
	return "\n" + strings.Join(lines, "\n")
}

func describeQuestion(p palette, b *reconcile.Built, q reconcile.Question) string {
	badges := map[reconcile.QuestionKind]string{
		reconcile.KindConflict: p.yellow("conflict"), reconcile.KindFlagged: p.cyan("needs review"),
		reconcile.KindTranslation: p.dim("translation"), reconcile.KindDraft: p.dim("drafted"),
	}
	badge, ok := badges[q.Kind]
	if !ok {
		badge = string(q.Kind)
	}
	lines := []string{p.bold(q.Path) + "  " + badge, "  " + q.Reason, ""}
	for i, c := range q.Candidates {
		// A translation question has nothing to pick: its candidate is the other language, shown so
		// it can be translated.
		marker := "  " + p.bold(strconv.Itoa(i+1)) + ")"
		if q.Kind == reconcile.KindTranslation {
			marker = p.dim("  ·")
		}
		lines = append(lines, marker+" "+renderValue(c.Value), "     "+p.dim(sourceLabel(b, c.SourceID)))
	}
	for _, c := range b.Claims.ByPath[q.Path] {
		if c.Note != "" {
			lines = append(lines, "", "  "+p.dim("note: "+c.Note))
			break
		}
	}
	return strings.Join(lines, "\n")
}

func kindCounts(qs []reconcile.Question) string {
	var order []reconcile.QuestionKind
	counts := map[reconcile.QuestionKind]int{}
	for _, q := range qs {
		if counts[q.Kind] == 0 {
			order = append(order, q.Kind)
		}
		counts[q.Kind]++
	}
	parts := make([]string, len(order))
	for i, k := range order {
		parts[i] = fmt.Sprintf("%d %s", counts[k], k)
	}
	return strings.Join(parts, ", ")
}

func runReport(env *Env, args []string) error {
	_, b, qs, err := openQuestions(env, args, "report")
	if err != nil {
		return err
	}
	type out struct {
		Questions []reconcile.Question `json:"questions"`
		Errors    int                  `json:"errors"`
		Warnings  int                  `json:"warnings"`
		Valid     bool                 `json:"valid"`
		// Issues are what keeps the databank from validating (a required field missing, the languages
		// not set): what /onboard reads to know which step comes next.
		Issues []domain.Issue `json:"issues"`
	}
	warns := 0
	for _, w := range b.Warnings {
		if w.Severity == "warn" {
			warns++
		}
	}
	res := out{Questions: qs, Errors: len(b.Errors()), Warnings: warns, Valid: b.OK(), Issues: b.Issues}
	if res.Issues == nil {
		res.Issues = []domain.Issue{}
	}
	return env.Print(res, func(w io.Writer) {
		p := newPalette(w)
		if len(qs) == 0 {
			fmt.Fprintln(w, p.green("Nothing open — every field is either agreed on or already decided."))
		} else {
			fmt.Fprintln(w, p.bold(fmt.Sprintf("%d open question(s): %s", len(qs), kindCounts(qs))))
			fmt.Fprintln(w)
			for _, q := range qs {
				fmt.Fprintf(w, "%s\n\n", describeQuestion(p, b, q))
			}
		}
		status := p.green("the databank validates")
		if !b.OK() {
			status = p.yellow(fmt.Sprintf("the databank does not validate (%d issue(s))", len(b.Issues)))
		}
		fmt.Fprintf(w, "%s · %d error(s), %d warning(s) — `halcyon export` writes the full report\n", status, res.Errors, res.Warnings)
	})
}

func runReconcile(env *Env, args []string) error {
	s, b, qs, err := openQuestions(env, args, "reconcile")
	if err != nil {
		return err
	}
	w := env.Stdout
	p := newPalette(w)
	if len(qs) == 0 {
		fmt.Fprintln(w, p.green("Nothing to reconcile — every field is agreed on or already decided."))
		fmt.Fprintln(w, p.dim("Run `halcyon export` to produce the export."))
		return nil
	}
	in := bufio.NewScanner(env.Stdin)
	ask := func(prompt string) (string, bool) {
		fmt.Fprint(w, prompt)
		if !in.Scan() {
			return "", false
		}
		return in.Text(), true
	}
	record := func(d reconcile.Decision) error {
		return s.Write(env.Ctx, env.actor(), "reconcile", func(tx *store.Tx) error { return databank.Answer(tx, d, string(env.actor())) })
	}

	fmt.Fprintln(w, p.bold(fmt.Sprintf("\nCV reconciliation — %d open question(s)\n", len(qs))))
	fmt.Fprintln(w, p.dim("  1-9 choose a source · e edit by hand · o omit the field · s skip for now · q quit\n"))
	answered := 0
	for i, q := range qs {
		fmt.Fprintf(w, "%s %s\n", p.dim(fmt.Sprintf("[%d/%d]", i+1, len(qs))), describeQuestion(p, b, q))
	loop:
		for {
			line, ok := ask("  > ")
			input := strings.ToLower(strings.TrimSpace(line))
			if !ok {
				input = "q"
			}
			switch {
			case input == "q":
				fmt.Fprintf(w, "\n%s %d question(s) still open.\n", p.green(fmt.Sprintf("Saved %d decision(s).", answered)), len(qs)-i)
				return nil
			case input == "s" || input == "":
				// Skipping is not recorded: the question comes back next time.
				break loop
			case input == "o":
				if err := record(reconcile.Decision{Path: q.Path, Source: reconcile.Omit, Fingerprint: q.Fingerprint}); err != nil {
					return err
				}
				answered++
				fmt.Fprintf(w, "  %s\n\n", p.dim("omitted from the export"))
				break loop
			case input == "e":
				var raw string
				if q.Kind == reconcile.KindTranslation {
					lang := q.Path[strings.LastIndex(q.Path, ".")+1:]
					raw, _ = ask("     " + lang + ": ")
				} else {
					raw, _ = ask("     new value " + p.dim("(JSON, or plain text)") + ": ")
				}
				raw = strings.TrimSpace(raw)
				if raw == "" {
					continue
				}
				var value any = raw
				if q.Kind != reconcile.KindTranslation {
					if v, err := canonical.Decode([]byte(raw)); err == nil {
						value = v
					}
				}
				if err := record(reconcile.Decision{Path: q.Path, Source: reconcile.Custom, Value: value, HasValue: true, Fingerprint: q.Fingerprint}); err != nil {
					return err
				}
				answered++
				fmt.Fprintf(w, "  %s %s\n\n", p.green("✓"), p.dim(canonical.String(value)))
				break loop
			default:
				n, err := strconv.Atoi(input)
				if err == nil && q.Kind != reconcile.KindTranslation && n >= 1 && n <= len(q.Candidates) {
					picked := q.Candidates[n-1]
					if err := record(reconcile.Decision{Path: q.Path, Source: picked.SourceID, Fingerprint: q.Fingerprint}); err != nil {
						return err
					}
					answered++
					fmt.Fprintf(w, "  %s %s\n\n", p.green("✓"), p.dim("from "+picked.SourceID))
					break loop
				}
				fmt.Fprintln(w, p.yellow("  Enter a number, or e / o / s / q."))
			}
		}
	}
	fmt.Fprintf(w, "\n%s Run %s to regenerate the export.\n", p.green(fmt.Sprintf("Saved %d decision(s).", answered)), p.bold("halcyon export"))
	return nil
}

func runEdit(env *Env, args []string) error {
	fs := flags("edit")
	restore := fs.Bool("restore", false, "")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) < 2 {
		return UsageError{"need a subcommand and a path"}
	}
	s, err := env.Store()
	if err != nil {
		return err
	}
	var fn func(tx *store.Tx) error
	switch pos[0] {
	case "set":
		if len(pos) != 3 {
			return UsageError{"edit set <path> <value>"}
		}
		var value any = pos[2]
		if v, err := canonical.Decode([]byte(pos[2])); err == nil {
			value = v
		}
		fn = func(tx *store.Tx) error { return databank.SetField(tx, pos[1], value, string(env.actor())) }
	case "omit":
		fn = func(tx *store.Tx) error { return databank.OmitField(tx, pos[1], string(env.actor())) }
	case "revert":
		fn = func(tx *store.Tx) error {
			ok, err := databank.Revert(tx, pos[1])
			if err == nil && !ok {
				return fmt.Errorf("no decision at %s", pos[1])
			}
			return err
		}
	case "add", "delete":
		if len(pos) != 3 {
			return UsageError{"edit " + pos[0] + " <collection> <key>"}
		}
		if pos[0] == "add" {
			fn = func(tx *store.Tx) error { return databank.AddRecord(tx, pos[1], pos[2], nil, string(env.actor())) }
		} else {
			fn = func(tx *store.Tx) error {
				return databank.DeleteRecord(tx, pos[1], pos[2], *restore, string(env.actor()))
			}
		}
	default:
		return UsageError{"unknown edit " + strconv.Quote(pos[0])}
	}
	if err := s.Write(env.Ctx, env.actor(), "edit "+pos[0], fn); err != nil {
		return err
	}
	return env.Print(map[string]any{"ok": true, "edit": pos[0], "path": strings.Join(pos[1:], "/")}, func(w io.Writer) {
		fmt.Fprintf(w, "%s %s\n", pos[0], strings.Join(pos[1:], " "))
	})
}

func runExport(env *Env, args []string) error {
	fs := flags("export")
	out := fs.String("out", "out", "")
	working := fs.String("working", filepath.Join(".halcyon", "working"), "")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	abs := func(p string) string {
		if filepath.IsAbs(p) {
			return filepath.Clean(p)
		}
		return filepath.Join(env.Root, p)
	}
	outDir, workDir := abs(*out), abs(*working)
	if rel, err := filepath.Rel(outDir, workDir); err == nil && !strings.HasPrefix(rel, "..") {
		return UsageError{"the working outputs quote private data and may not be written inside the public export directory"}
	}
	s, err := env.Store()
	if err != nil {
		return err
	}
	pub, work, b, err := projection.FromStore(s.R(), time.Now())
	if err != nil {
		var be *projection.BuildError
		if errors.As(err, &be) && work != nil {
			// The report still helps decide what to fix.
			export.Working(workDir, work)
		}
		return err
	}
	written, err := export.Public(outDir, pub, store.SettingOr(s.R(), "export.schemaBase", ""))
	if err != nil {
		return err
	}
	// The LaTeX source of every view, as project-cv's build writes it (compiling is `halcyon pdf`).
	for _, v := range pub.Views {
		src, err := render.View(v.Export, render.LanguageOf(v.Export.View, lang.Main(pub.Languages)))
		if err != nil {
			return err
		}
		if _, err := render.Typeset(filepath.Join(outDir, "latex"), v.Key, src, false); err != nil {
			return err
		}
		written = append(written, "latex/"+v.Key+".tex")
	}
	wrote, err := export.Working(workDir, work)
	if err != nil {
		return err
	}
	raw, _ := json.Marshal(pub.Databank)
	var generic map[string]any
	json.Unmarshal(raw, &generic)
	records := 0
	for _, v := range generic {
		if l, ok := v.([]any); ok {
			records += len(l)
		}
	}
	errs := b.Errors()
	warns := 0
	for _, w := range b.Warnings {
		if w.Severity == "warn" {
			warns++
		}
	}
	res := map[string]any{"public": written, "working": wrote, "out": outDir, "workingDir": workDir, "records": records, "errors": errs, "warnings": warns}
	return env.Print(res, func(w io.Writer) {
		p := newPalette(w)
		fmt.Fprintf(w, "%s wrote %d file(s) to %s, and the report to %s\n", p.green("✓"), len(written), *out, *working)
		fmt.Fprintf(w, "  %d records · %d error(s), %d warning(s) — see %s\n", records, len(errs), warns, filepath.Join(*working, "report.md"))
		if len(errs) > 0 {
			fmt.Fprintln(w, "\n"+p.yellow("Open problems:"))
			for _, e := range errs {
				fmt.Fprintf(w, "  %s: %s\n", e.Path, e.Message)
			}
		}
	})
}
