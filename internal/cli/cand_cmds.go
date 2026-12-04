package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"halcyon/internal/search"
	"halcyon/internal/store"
)

func init() {
	Register(&Command{Name: "cand", Summary: "candidates: postings a search found, each approved or dismissed by the owner",
		Usage: "cand list [--state new|approved|dismissed|applied]\n" +
			"       cand show ID\n" +
			"       cand add (--file POSTINGS.json | -)\n" +
			"       cand enrich (--file ENTRIES.json | -)\n" +
			"       cand approve ID…\n" +
			"       cand dismiss ID REASON\n" +
			"       cand link ID APP\n" +
			"       cand split ID URL\n" +
			"       cand reasons",
		Run: runCand})
}

func runCand(env *Env, args []string) error {
	if len(args) == 0 {
		return UsageError{"cand needs a subcommand"}
	}
	sub, args := args[0], args[1:]
	fs := flags("cand " + sub)
	state := fs.String("state", "", "")
	file := fs.String("file", "", "")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	s, err := env.Store()
	if err != nil {
		return err
	}
	readJSON := func(dst any) error {
		var b []byte
		if *file == "" || *file == "-" {
			b, err = io.ReadAll(env.Stdin)
		} else {
			b, err = os.ReadFile(*file)
		}
		if err != nil {
			return err
		}
		return json.Unmarshal(b, dst)
	}
	switch sub {
	case "list":
		cs, err := search.List(s.R(), *state)
		if err != nil {
			return err
		}
		return env.Print(cs, func(w io.Writer) {
			for _, c := range cs {
				fmt.Fprintf(w, "%-9s %-56s %-20s %s\n", c.State, truncate(c.ID, 56), truncate(c.Company, 20), truncate(c.FitNote, 40))
			}
			fmt.Fprintf(w, "%d candidate(s)\n", len(cs))
		})
	case "show":
		if len(pos) != 1 {
			return UsageError{"cand show ID"}
		}
		c, err := search.Get(s.R(), pos[0])
		if err != nil {
			return err
		}
		return env.Print(c, func(w io.Writer) {
			fmt.Fprintf(w, "%s — %s — %s\n%s · %s · %s\nfit: %s\n", c.ID, c.Company, c.Role, c.State, c.WorkMode, c.Location, c.FitNote)
			if c.Reason != "" {
				fmt.Fprintf(w, "dismissed: %s\n", c.Reason)
			}
			if c.AppID != "" {
				fmt.Fprintf(w, "application: %s\n", c.AppID)
			}
			if c.Summary != "" {
				fmt.Fprintf(w, "\n%s\n", c.Summary)
			}
			for _, l := range []struct {
				name string
				v    []string
			}{{"stack", c.Stack}, {"requirements", c.Requirements}, {"matches", c.Matches}, {"concerns", c.Concerns}} {
				if len(l.v) > 0 {
					fmt.Fprintf(w, "%s: %s\n", l.name, strings.Join(l.v, "; "))
				}
			}
			for _, src := range c.Sources {
				fmt.Fprintf(w, "  %s %s (%s)\n", src.Site, src.URL, src.SeenAt)
			}
		})
	case "add":
		var ps []search.Posting
		if err := readJSON(&ps); err != nil {
			return err
		}
		var out []search.Outcome
		if err := s.Write(env.Ctx, env.actor(), "cand add", func(tx *store.Tx) (err error) { out, err = search.Add(tx, ps); return err }); err != nil {
			return err
		}
		return env.Print(out, func(w io.Writer) {
			for _, o := range out {
				ref := o.ID
				if o.AppID != "" {
					ref = o.AppID
				}
				fmt.Fprintf(w, "%-16s %s — %s (%s)\n", o.Result, o.Company, o.Role, ref)
			}
		})
	case "enrich":
		var es []search.Enrichment
		if err := readJSON(&es); err != nil {
			return err
		}
		var out []*search.Candidate
		if err := s.Write(env.Ctx, env.actor(), "cand enrich", func(tx *store.Tx) (err error) { out, err = search.Enrich(tx, es); return err }); err != nil {
			return err
		}
		return env.Print(out, func(w io.Writer) { fmt.Fprintf(w, "enriched %d candidate(s)\n", len(out)) })
	case "approve", "dismiss", "link", "split":
		var out any
		var fn func(tx *store.Tx) error
		switch {
		case sub == "approve" && len(pos) >= 1:
			fn = func(tx *store.Tx) error {
				var cs []*search.Candidate
				for _, id := range pos {
					c, err := search.Approve(tx, id)
					if err != nil {
						return err
					}
					cs = append(cs, c)
				}
				out = cs
				return nil
			}
		case sub == "dismiss" && len(pos) >= 2:
			fn = func(tx *store.Tx) (err error) {
				out, err = search.Dismiss(tx, pos[0], strings.Join(pos[1:], " "))
				return err
			}
		case sub == "link" && len(pos) == 2:
			fn = func(tx *store.Tx) (err error) { out, err = search.Link(tx, pos[0], pos[1]); return err }
		case sub == "split" && len(pos) == 2:
			fn = func(tx *store.Tx) error {
				from, to, err := search.Split(tx, pos[0], pos[1])
				out = map[string]any{"from": from, "to": to}
				return err
			}
		default:
			return UsageError{"see `halcyon help cand`"}
		}
		if err := s.Write(env.Ctx, env.actor(), "cand "+sub, fn); err != nil {
			return err
		}
		return env.Print(out, func(w io.Writer) { fmt.Fprintf(w, "%s: done (%s)\n", sub, strings.Join(pos[:1], "")) })
	case "reasons":
		rs, err := search.DismissalReasons(s.R())
		if err != nil {
			return err
		}
		return env.Print(rs, func(w io.Writer) {
			for _, r := range rs {
				fmt.Fprintf(w, "%3d  %s\n", r.Count, r.Reason)
			}
		})
	}
	return UsageError{fmt.Sprintf("unknown subcommand %q", sub)}
}
