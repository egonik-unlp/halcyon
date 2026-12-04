package cli

import (
	"fmt"
	"io"
	"time"

	"halcyon/internal/legacy"
	"halcyon/internal/migrate"
	"halcyon/internal/store"
)

func init() {
	Register(&Command{
		Name:    "migrate",
		Summary: "import project-cv and project-cover-letter (read-only), verify parity",
		Usage:   "migrate import [--project-cv DIR] [--cover-letter DIR] [--no-checksums] | migrate verify [--project-cv DIR]",
		Run:     runMigrate,
	})
}

func runMigrate(env *Env, args []string) error {
	if len(args) == 0 {
		return UsageError{"need a subcommand: import or verify"}
	}
	switch args[0] {
	case "import":
		return runMigrateImport(env, args[1:])
	case "verify":
		return runMigrateVerify(env, args[1:])
	}
	return UsageError{fmt.Sprintf("unknown subcommand %q", args[0])}
}

func runMigrateImport(env *Env, args []string) error {
	fs := flags("migrate import")
	p := legacy.Default()
	fs.StringVar(&p.ProjectCV, "project-cv", p.ProjectCV, "")
	fs.StringVar(&p.CoverLetter, "cover-letter", p.CoverLetter, "")
	noChecksums := fs.Bool("no-checksums", false, "")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	s, err := store.Init(StorePath(env.Root))
	if err != nil {
		return err
	}
	env.store = s

	var before map[string]string
	if !*noChecksums {
		if before, err = migrate.Checksums(p); err != nil {
			return err
		}
	}
	report, err := migrate.Import(s, migrate.Options{Paths: p, Now: time.Now()})
	if err != nil {
		return err
	}
	var touched []string
	if before != nil {
		after, err := migrate.Checksums(p)
		if err != nil {
			return err
		}
		touched = migrate.DiffChecksums(before, after)
	}
	out := map[string]any{"report": report, "legacyChanged": touched, "balanced": report.Balanced()}
	return env.Print(out, func(w io.Writer) { printReport(w, report, touched, before != nil) })
}

func printReport(w io.Writer, r *migrate.Report, touched []string, checked bool) {
	fmt.Fprintf(w, "%-16s %6s %7s %10s %5s\n", "kind", "read", "stored", "unchanged", "kept")
	for _, k := range r.Kinds() {
		c := r.Counts[k]
		mark := ""
		if c.Read != c.Stored+c.Unchanged+c.Kept {
			mark = "  ← mismatch"
		}
		fmt.Fprintf(w, "%-16s %6d %7d %10d %5d%s\n", k, c.Read, c.Stored, c.Unchanged, c.Kept, mark)
	}
	if len(r.StaleDecisions) > 0 {
		fmt.Fprintf(w, "\n%d legacy decision(s) are stale in project-cv too (stored stale; their questions stay open):\n", len(r.StaleDecisions))
		for _, p := range r.StaleDecisions {
			fmt.Fprintf(w, "  %s\n", p)
		}
	}
	if len(r.Unclassified) > 0 {
		fmt.Fprintf(w, "\n%d proposal mention(s) carry no relation keyword (stored as `related`; `halcyon proposals show ID` lists them):\n", len(r.Unclassified))
		for _, m := range r.Unclassified {
			fmt.Fprintf(w, "  %s → %s: %q\n", m.Proposal, m.Other, trim(m.Sentence, 110))
		}
	}
	if len(r.Collisions) > 0 {
		fmt.Fprintf(w, "\n%d item(s) changed both in legacy and in halcyon; halcyon's version was kept:\n", len(r.Collisions))
		for _, c := range r.Collisions {
			fmt.Fprintf(w, "  %s\n", c)
		}
	}
	for _, n := range r.Notes {
		fmt.Fprintf(w, "note: %s\n", n)
	}
	for _, s := range r.Skipped {
		fmt.Fprintf(w, "skipped: %s\n", s)
	}
	if checked {
		if len(touched) == 0 {
			fmt.Fprintln(w, "\nlegacy repositories unchanged (checksums of every file match)")
		} else {
			fmt.Fprintf(w, "\nWARNING: %d legacy file(s) changed during the import (another process?):\n", len(touched))
			for _, t := range touched {
				fmt.Fprintf(w, "  %s\n", t)
			}
		}
	}
}

func trim(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

func runMigrateVerify(env *Env, args []string) error {
	fs := flags("migrate verify")
	p := legacy.Default()
	fs.StringVar(&p.ProjectCV, "project-cv", p.ProjectCV, "")
	limit := fs.Int("limit", 20, "")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	if p.ProjectCV == "" {
		return UsageError{"which project-cv? pass --project-cv DIR or set HALCYON_PROJECT_CV"}
	}
	s, err := env.Store()
	if err != nil {
		return err
	}
	r, err := migrate.Verify(s, p, *limit)
	if err != nil {
		return err
	}
	if err := env.Print(r, func(w io.Writer) {
		fmt.Fprintf(w, "halcyon vs project-cv/out (clock pinned to %s)\n\n", r.GeneratedAt)
		for _, f := range r.Files {
			state := "equal"
			switch {
			case f.Missing != "":
				state = "missing in " + f.Missing
			case len(f.Diffs) > 0:
				state = fmt.Sprintf("%d difference(s)", len(f.Diffs))
			case f.Identical:
				state = "identical"
			default:
				state = "equal (member order differs)"
			}
			gate := "  "
			if f.Gate {
				gate = "G "
			}
			fmt.Fprintf(w, "  %s%-24s %s\n", gate, f.Name, state)
			for _, d := range f.Diffs {
				fmt.Fprintf(w, "        %s\n", d)
			}
		}
		if r.GatePassed() {
			fmt.Fprintln(w, "\nGate 1: the databank and every view (G) match project-cv.")
		} else {
			fmt.Fprintln(w, "\nGate 1: NOT passed — the databank or a view (G) differs.")
		}
	}); err != nil {
		return err
	}
	if !r.GatePassed() {
		return fmt.Errorf("the exports differ from project-cv's")
	}
	return nil
}
