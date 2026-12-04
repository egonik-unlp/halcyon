package cli

import (
	"fmt"
	"io"
	"time"

	"halcyon/internal/check"
)

func init() {
	Register(&Command{Name: "lint", Summary: "drift across the store: stale citations, records in no view, open questions, superseded proposals still pending, unused hints",
		Usage: "lint [--only KIND]   (KIND: stale-citation, record-in-no-view, open-question, superseded-pending, hint-unused)",
		Run:   runLint})
}

func runLint(env *Env, args []string) error {
	fs := flags("lint")
	only := fs.String("only", "", "")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	s, err := env.Store()
	if err != nil {
		return err
	}
	r, err := check.Lint(s.R(), time.Now())
	if err != nil {
		return err
	}
	if *only != "" {
		kept := []check.Finding{}
		for _, f := range r.Findings {
			if f.Kind == *only {
				kept = append(kept, f)
			}
		}
		r.Findings = kept
	}
	return env.Print(r, func(w io.Writer) {
		kind := ""
		for _, f := range r.Findings {
			if f.Kind != kind {
				kind = f.Kind
				fmt.Fprintf(w, "\n%s (%d)\n", kind, r.Counts[kind])
			}
			fmt.Fprintf(w, "  %-48s %s\n", f.Subject, f.Message)
		}
		if len(r.Findings) == 0 {
			fmt.Fprintln(w, "nothing to report")
		}
		if r.Unbaselined > 0 {
			fmt.Fprintf(w, "\n%d artifact(s) with citations have no baseline yet: run `halcyon check` on them\n", r.Unbaselined)
		}
	})
}
