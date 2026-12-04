package cli

import (
	"fmt"
	"io"
	"strings"
	"time"

	"halcyon/internal/apps"
	"halcyon/internal/check"
	"halcyon/internal/store"
)

func init() {
	Register(&Command{Name: "check", Summary: "cite-or-frame and disclosure check of letters, tailored CVs and answers; a passing check is what lets a package be marked done",
		Usage: "check (APP/letter.LANG | APP/cv.LANG | APP/answers-draft ... | --application APP | --all) [--kind letter|cv|answers] [--no-save]",
		Run:   runCheck})
}

func runCheck(env *Env, args []string) error {
	fs := flags("check")
	application := fs.String("application", "", "")
	all := fs.Bool("all", false, "")
	kind := fs.String("kind", "", "")
	noSave := fs.Bool("no-save", false, "")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if (len(pos) > 0) == (*application != "" || *all) || (*application != "" && *all) {
		return UsageError{"name artifacts, or --application APP, or --all"}
	}
	s, err := env.Store()
	if err != nil {
		return err
	}
	ids := pos
	if len(ids) == 0 {
		var list []*apps.Application
		if *all {
			if list, err = apps.List(s.R()); err != nil {
				return err
			}
		} else {
			a, err := apps.Get(s.R(), *application)
			if err != nil {
				return err
			}
			list = []*apps.Application{a}
		}
		for _, a := range list {
			arts, err := apps.Artifacts(s.R(), a.ID)
			if err != nil {
				return err
			}
			for _, art := range arts {
				if *kind == "" || art.Kind == *kind {
					ids = append(ids, art.ID)
				}
			}
		}
	}
	ctx, err := check.Load(s.R(), time.Now())
	if err != nil {
		return err
	}
	var results []*check.Result
	for _, id := range ids {
		r, err := ctx.CheckID(s.R(), id)
		if err != nil {
			return err
		}
		results = append(results, r)
	}
	if !*noSave && len(results) > 0 {
		if err := s.Write(env.Ctx, env.actor(), "check", func(tx *store.Tx) error {
			for _, r := range results {
				if err := check.Save(tx, r); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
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
			mark := "✓"
			if !r.OK {
				mark = "✗"
			}
			fmt.Fprintf(w, "%s %s (revision %d)\n", mark, r.Artifact, r.Revision)
			for _, p := range r.Problems {
				fmt.Fprintf(w, "  %-22s %s\n", p.Rule, p.Message)
			}
			for _, m := range r.Reminders {
				fmt.Fprintf(w, "  review: %s must not imply %s\n", m.Hint, strings.Join(m.MustNotImply, "; "))
			}
		}
		if len(results) == 0 {
			fmt.Fprintln(w, "nothing to check")
		}
	}); err != nil {
		return err
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d artifact(s) fail the check", failed, len(results))
	}
	return nil
}
