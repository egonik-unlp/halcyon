package cli

import (
	"fmt"
	"io"
	"os"
	"strings"

	"halcyon/internal/hints"
	"halcyon/internal/store"
)

func init() {
	Register(&Command{Name: "hints", Summary: "letter hints: list the usable ones, show one, propose a hint file for review",
		Usage: "hints [list] [--all]\n       hints show hint:FILE#KEY\n       hints propose FILE.json",
		Run:   runHints})
}

func runHints(env *Env, args []string) error {
	fs := flags("hints")
	all := fs.Bool("all", false, "")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	s, err := env.Store()
	if err != nil {
		return err
	}
	sub := "list"
	if len(pos) > 0 {
		sub = pos[0]
	}
	switch sub {
	case "list":
		var hs []*hints.Hint
		if *all {
			hs, err = hints.All(s.R())
		} else {
			hs, err = hints.Usable(s.R())
		}
		if err != nil {
			return err
		}
		return env.Print(hs, func(w io.Writer) {
			for _, h := range hs {
				state := "usable"
				if why := h.Unusable(); why != "" {
					state = why
				}
				fmt.Fprintf(w, "%-44s %-22s %s\n", h.Cite(), truncate(state, 22), truncate(h.CanSay, 60))
			}
			if len(hs) == 0 && !*all {
				fmt.Fprintln(w, "no usable hints (pending ones are listed with --all)")
			}
		})
	case "show":
		if len(pos) != 2 {
			return UsageError{"hints show hint:FILE#KEY"}
		}
		h, err := hints.Find(s.R(), pos[1])
		if err != nil {
			return err
		}
		return env.Print(h, func(w io.Writer) {
			fmt.Fprintf(w, "%s (%s, %s)\nfact: %s\ncan say: %s\n", h.Cite(), h.Status, h.Confidence, h.Fact, h.CanSay)
			if len(h.MustNotSay) > 0 {
				fmt.Fprintf(w, "must not say: %s\n", strings.Join(h.MustNotSay, "; "))
			}
			for _, m := range h.MustNotImply {
				fmt.Fprintf(w, "must not imply: %s\n", m)
			}
			if len(h.FitsWhen) > 0 {
				fmt.Fprintf(w, "fits when: %s\n", strings.Join(h.FitsWhen, "; "))
			}
			if why := h.Unusable(); why != "" {
				fmt.Fprintf(w, "not usable: %s\n", why)
			}
		})
	case "propose":
		if len(pos) != 2 {
			return UsageError{"hints propose FILE.json"}
		}
		raw, err := os.ReadFile(pos[1])
		if err != nil {
			return err
		}
		var id string
		var warnings []hints.Problem
		if err := s.Write(env.Ctx, env.actor(), "hints propose", func(tx *store.Tx) (err error) {
			id, warnings, err = hints.Propose(tx, raw, pos[1])
			return err
		}); err != nil {
			return err
		}
		return env.Print(map[string]any{"proposal": id, "warnings": warnings}, func(w io.Writer) {
			fmt.Fprintf(w, "proposed %s; it waits for review\n", id)
			for _, p := range warnings {
				fmt.Fprintf(w, "  warning %s: %s\n", p.Path, p.Message)
			}
		})
	}
	return UsageError{fmt.Sprintf("unknown subcommand %q", sub)}
}
