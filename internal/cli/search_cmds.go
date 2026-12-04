package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"halcyon/internal/search"
	"halcyon/internal/store"
)

func init() {
	Register(&Command{Name: "search", Summary: "the fit gate, the targets it reads, and standing answers",
		Usage: "search fit (--file POSTING.json | --role R [--company C] [--location L] [--mode remote|hybrid|onsite] [--text-file F])\n" +
			"       search targets [--set TARGETS.json]   (set only after the owner agreed)\n" +
			"       search answers [list]\n" +
			"       search answers add --question Q --answer A --agreed YYYY-MM-DD --context C [--key K] [--lang en|es] [--section S]\n" +
			"       search answers delete KEY",
		Run: runSearch})
}

func runSearch(env *Env, args []string) error {
	if len(args) == 0 {
		return UsageError{"search needs a subcommand"}
	}
	sub, args := args[0], args[1:]
	fs := flags("search " + sub)
	file := fs.String("file", "", "")
	role := fs.String("role", "", "")
	company := fs.String("company", "", "")
	location := fs.String("location", "", "")
	mode := fs.String("mode", "unknown", "")
	textFile := fs.String("text-file", "", "")
	set := fs.String("set", "", "")
	question := fs.String("question", "", "")
	answer := fs.String("answer", "", "")
	agreed := fs.String("agreed", "", "")
	context := fs.String("context", "", "")
	key := fs.String("key", "", "")
	lang := fs.String("lang", "", "")
	section := fs.String("section", "", "")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	s, err := env.Store()
	if err != nil {
		return err
	}
	switch sub {
	case "fit":
		in := search.FitInput{Company: *company, Role: *role, Location: *location, WorkMode: *mode}
		if *file != "" {
			b, err := os.ReadFile(*file)
			if err != nil {
				return err
			}
			if err := json.Unmarshal(b, &in); err != nil {
				return fmt.Errorf("%s: %w", *file, err)
			}
		} else if *role == "" {
			return UsageError{"search fit needs --file or --role"}
		}
		if *textFile != "" {
			b, err := os.ReadFile(*textFile)
			if err != nil {
				return err
			}
			in.Text = string(b)
		}
		t, err := search.LoadTargets(s.R())
		if err != nil {
			return err
		}
		flags := search.FitGate(t, in)
		return env.Print(map[string]any{"flags": flags, "fitNote": search.FitNote(flags)}, func(w io.Writer) {
			fmt.Fprintln(w, search.FitNote(flags))
		})
	case "targets":
		if *set != "" {
			b, err := os.ReadFile(*set)
			if err != nil {
				return err
			}
			t, err := search.ParseTargets("```fit-gate\n" + string(b) + "\n```")
			if err != nil {
				return err
			}
			if err := s.Write(env.Ctx, env.actor(), "search targets", func(tx *store.Tx) error { return search.SetTargets(tx, *t) }); err != nil {
				return err
			}
		}
		t, err := search.LoadTargets(s.R())
		if errors.Is(err, search.ErrNoTargets) && !env.JSON {
			fmt.Fprintln(env.Stdout, err)
			return nil
		} else if err != nil {
			return err
		}
		return env.Print(t, func(w io.Writer) {
			b, _ := json.MarshalIndent(t, "", "  ")
			fmt.Fprintln(w, string(b))
		})
	case "answers":
		op := "list"
		if len(pos) > 0 {
			op = pos[0]
		}
		switch op {
		case "list":
			all, err := search.StandingAnswers(s.R())
			if err != nil {
				return err
			}
			return env.Print(all, func(w io.Writer) {
				for _, a := range all {
					when := a.AgreedAt
					if when == "" {
						when = "no date"
					}
					fmt.Fprintf(w, "%-40s %s  %s\n", truncate(a.Key, 40), when, truncate(a.Answer, 70))
				}
			})
		case "add":
			var a search.StandingAnswer
			if err := s.Write(env.Ctx, env.actor(), "standing answer", func(tx *store.Tx) (err error) {
				a, err = search.PutStandingAnswer(tx, search.StandingAnswer{Key: *key, Question: *question, Answer: *answer,
					Lang: *lang, AgreedAt: *agreed, Context: *context, Section: *section})
				return err
			}); err != nil {
				return err
			}
			return env.Print(a, func(w io.Writer) { fmt.Fprintf(w, "kept %s\n", a.Key) })
		case "delete":
			if len(pos) != 2 {
				return UsageError{"search answers delete KEY"}
			}
			if err := s.Write(env.Ctx, env.actor(), "standing answer delete", func(tx *store.Tx) error { return search.DeleteStandingAnswer(tx, pos[1]) }); err != nil {
				return err
			}
			return env.Print(map[string]string{"deleted": pos[1]}, func(w io.Writer) { fmt.Fprintf(w, "deleted %s\n", pos[1]) })
		}
	}
	return UsageError{fmt.Sprintf("unknown subcommand %q", sub)}
}
