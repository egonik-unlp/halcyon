package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"halcyon/internal/apps"
	"halcyon/internal/proposals"
	"halcyon/internal/store"
)

func init() {
	Register(&Command{Name: "proposals", Summary: "the review queue: list, show, propose, answer, accept (through reconciliation), reject, allow before review",
		Usage: "proposals [list] [--decided | --all]\n" +
			"       proposals show ID\n" +
			"       proposals propose FILE.json [--application APP] [--origin TEXT]\n" +
			"       proposals answer ID --question TEXT --answer TEXT\n" +
			"       proposals answer ID --gap TEXT [--answer COMMENT]   (keep it in the note; schema unchanged)\n" +
			"       proposals accept ID [--exclude collection/key,...]\n" +
			"       proposals reject ID --reason TEXT\n" +
			"       proposals reject --replaced [ID]\n" +
			"       proposals allow APP ID [--note TEXT]",
		Run: runProposals})
}

func proposalState(p *proposals.Proposal) string {
	switch {
	case p.Waiting() && len(p.ReplacedBy) > 0:
		return p.Status + ", replaced by " + strings.Join(p.ReplacedBy, ", ")
	case p.Status == "rejected" && p.Reason != "":
		return "rejected " + p.DecidedAt[:min(10, len(p.DecidedAt))] + ": " + p.Reason
	case !p.Waiting():
		return p.Status + " " + p.DecidedAt[:min(10, len(p.DecidedAt))]
	}
	return p.Status
}

func runProposals(env *Env, args []string) error {
	fs := flags("proposals")
	decided := fs.Bool("decided", false, "")
	all := fs.Bool("all", false, "")
	application := fs.String("application", "", "")
	origin := fs.String("origin", "", "")
	question := fs.String("question", "", "")
	gap := fs.String("gap", "", "")
	answer := fs.String("answer", "", "")
	exclude := fs.String("exclude", "", "")
	reason := fs.String("reason", "", "")
	replaced := fs.Bool("replaced", false, "")
	note := fs.String("note", "", "")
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
	one := func(usage string) (string, error) {
		if len(pos) != 2 {
			return "", UsageError{usage}
		}
		return pos[1], nil
	}
	write := func(op string, fn func(tx *store.Tx) error) error { return s.Write(env.Ctx, env.actor(), op, fn) }
	switch sub {
	case "list":
		which := "waiting"
		if *decided {
			which = "decided"
		} else if *all {
			which = ""
		}
		ps, err := proposals.List(s.R(), which)
		if err != nil {
			return err
		}
		return env.Print(ps, func(w io.Writer) {
			for _, p := range ps {
				fmt.Fprintf(w, "%-48s %-6s %-40s %s\n", p.ID, p.Kind, truncate(proposalState(p), 40), truncate(p.Label, 60))
			}
			if len(ps) == 0 {
				fmt.Fprintln(w, "nothing waits for review (decided ones are listed with --decided)")
			}
		})
	case "show":
		id, err := one("proposals show ID")
		if err != nil {
			return err
		}
		p, err := proposals.Get(s.R(), id)
		if err != nil {
			return err
		}
		blocker := ""
		if p.Waiting() {
			if blocker, err = proposals.AcceptBlocker(s.R(), p); err != nil {
				return err
			}
		}
		raw, err := store.DocumentBytes(s.R(), p.Document)
		if err != nil {
			return err
		}
		return env.Print(map[string]any{"proposal": p, "acceptBlocker": blocker, "document": string(raw)}, func(w io.Writer) {
			fmt.Fprintf(w, "%s (%s, %s)\n%s\nfrom: %s, received %s\n", p.ID, p.Kind, proposalState(p), p.Label, p.Origin, p.Received)
			for _, q := range p.Questions {
				fmt.Fprintf(w, "open question: %s\n", q)
			}
			for _, g := range p.SchemaGaps {
				fmt.Fprintf(w, "schema gap: %s\n", g)
			}
			for _, a := range p.Answered {
				fmt.Fprintf(w, "answered: %s\n", a)
			}
			for _, r := range p.Relations {
				fmt.Fprintf(w, "%s %s\n", r.Kind, r.Other)
			}
			if p.AcceptedSource != "" {
				fmt.Fprintf(w, "accepted as source %s\n", p.AcceptedSource)
			}
			if len(p.Excluded) > 0 {
				fmt.Fprintf(w, "left out: %s\n", strings.Join(p.Excluded, ", "))
			}
			if blocker != "" {
				fmt.Fprintf(w, "cannot be accepted yet: %s\n", blocker)
			}
			fmt.Fprintf(w, "\n%s\n", strings.TrimSpace(string(raw)))
		})
	case "propose":
		file, err := one("proposals propose FILE.json [--application APP]")
		if err != nil {
			return err
		}
		raw, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		var p *proposals.Proposal
		if err := write("proposals propose", func(tx *store.Tx) (err error) {
			p, err = proposals.Propose(tx, raw, *origin, *application)
			return err
		}); err != nil {
			return err
		}
		return env.Print(p, func(w io.Writer) {
			fmt.Fprintf(w, "proposed %s (%s); nothing reaches the databank until it is accepted\n", p.ID, p.Status)
		})
	case "answer":
		id, err := one("proposals answer ID (--question TEXT --answer TEXT | --gap TEXT [--answer COMMENT])")
		if err != nil {
			return err
		}
		if (*question == "") == (*gap == "") {
			return errors.New("give --question or --gap, not both")
		}
		var p *proposals.Proposal
		if err := write("proposals answer", func(tx *store.Tx) (err error) {
			if *gap != "" {
				p, err = proposals.SettleGap(tx, id, *gap, *answer)
			} else {
				p, err = proposals.Answer(tx, id, *question, *answer)
			}
			return err
		}); err != nil {
			return err
		}
		return env.Print(p, func(w io.Writer) {
			fmt.Fprintf(w, "%s: %d open question(s) and %d schema gap(s) left; %s\n", p.ID, len(p.Questions), len(p.SchemaGaps), p.Status)
		})
	case "accept":
		id, err := one("proposals accept ID [--exclude collection/key,...]")
		if err != nil {
			return err
		}
		var res *proposals.AcceptResult
		if err := write("proposals accept", func(tx *store.Tx) (err error) {
			res, err = proposals.Accept(tx, id, splitList(*exclude))
			return err
		}); err != nil {
			return err
		}
		return env.Print(res, func(w io.Writer) {
			fmt.Fprintf(w, "accepted %s", res.Proposal.ID)
			if res.Source != "" {
				fmt.Fprintf(w, " as source %s", res.Source)
			}
			fmt.Fprintln(w)
			if res.NewQuestions > 0 {
				fmt.Fprintf(w, "%d new question(s) for reconciliation: run `halcyon reconcile`\n", res.NewQuestions)
			}
		})
	case "reject":
		var out []*proposals.Proposal
		switch {
		case *replaced:
			if len(pos) > 2 {
				return UsageError{"proposals reject --replaced [ID]"}
			}
			err = write("proposals reject", func(tx *store.Tx) error {
				targets := pos[1:]
				if len(targets) == 0 {
					waiting, err := proposals.List(tx, "waiting")
					if err != nil {
						return err
					}
					for _, p := range waiting {
						if len(p.ReplacedBy) > 0 {
							targets = append(targets, p.ID)
						}
					}
				}
				for _, id := range targets {
					r, err := proposals.RejectReplaced(tx, id)
					if err != nil {
						return err
					}
					out = append(out, r...)
				}
				return nil
			})
		default:
			id, uerr := one("proposals reject ID --reason TEXT")
			if uerr != nil {
				return uerr
			}
			if strings.TrimSpace(*reason) == "" {
				return UsageError{"a rejection needs --reason"}
			}
			err = write("proposals reject", func(tx *store.Tx) error {
				p, err := proposals.Reject(tx, id, *reason)
				out = append(out, p)
				return err
			})
		}
		if err != nil {
			return err
		}
		return env.Print(out, func(w io.Writer) {
			for _, p := range out {
				fmt.Fprintf(w, "rejected %s: %s\n", p.ID, p.Reason)
			}
			if len(out) == 0 {
				fmt.Fprintln(w, "no waiting proposal is replaced")
			}
		})
	case "allow":
		if len(pos) != 3 {
			return UsageError{"proposals allow APP ID [--note TEXT]"}
		}
		var a *apps.Application
		if err := write("proposals allow", func(tx *store.Tx) (err error) {
			a, err = proposals.Allow(tx, pos[1], pos[2], *note)
			return err
		}); err != nil {
			return err
		}
		return env.Print(a.Unreviewed, func(w io.Writer) {
			fmt.Fprintf(w, "%s may cite before review: ", a.ID)
			var ids []string
			for _, u := range a.Unreviewed {
				ids = append(ids, u.Proposal)
			}
			fmt.Fprintln(w, strings.Join(ids, ", "))
		})
	}
	return UsageError{fmt.Sprintf("unknown subcommand %q", sub)}
}
