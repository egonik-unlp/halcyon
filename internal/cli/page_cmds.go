package cli

import (
	"fmt"
	"io"
	"os"

	"halcyon/internal/pages"
	"halcyon/internal/search"
	"halcyon/internal/store"
	"halcyon/internal/voice"
)

func init() {
	Register(&Command{Name: "page", Summary: "wiki pages: the profile pages the commands read (targets, search), research pages, the voice page",
		Usage: "page list [--kind voice|research|profile]\n" +
			"       page show SLUG\n" +
			"       page set profile/search|profile/targets (--file F | -)   (after the owner agreed to the diff)",
		Run: runPage})
	Register(&Command{Name: "voice", Summary: "the owner's voice page (rules, observations, feedback); record feedback they gave explicitly",
		Usage: "voice [show] [--drafts]\n" +
			"       voice feedback --draft TEXT --comment TEXT [--edited TEXT] [--application APP] [--lang en|es]   (only on their yes)",
		Run: runVoice})
}

func runPage(env *Env, args []string) error {
	if len(args) == 0 {
		return UsageError{"page needs a subcommand"}
	}
	sub, args := args[0], args[1:]
	fs := flags("page " + sub)
	kind := fs.String("kind", "", "")
	file := fs.String("file", "", "")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	s, err := env.Store()
	if err != nil {
		return err
	}
	switch sub {
	case "list":
		ps, err := pages.List(s.R(), *kind)
		if err != nil {
			return err
		}
		return env.Print(ps, func(w io.Writer) {
			for _, p := range ps {
				fmt.Fprintf(w, "%-48s %-9s %s\n", p.Slug, p.Kind, p.Title)
			}
		})
	case "show":
		if len(pos) != 1 {
			return UsageError{"page show SLUG"}
		}
		p, err := pages.Get(s.R(), pos[0])
		if err != nil {
			return err
		}
		return env.Print(p, func(w io.Writer) { fmt.Fprint(w, p.Body) })
	case "set":
		if len(pos) != 1 {
			return UsageError{"page set SLUG (--file F | -)"}
		}
		var b []byte
		if *file == "" || *file == "-" {
			b, err = io.ReadAll(env.Stdin)
		} else {
			b, err = os.ReadFile(*file)
		}
		if err != nil {
			return err
		}
		if pos[0] == search.TargetsSlug {
			if _, err := search.ParseTargets(string(b)); err != nil {
				return fmt.Errorf("the fit-gate block no longer parses: %w", err)
			}
		}
		var p *pages.Page
		if err := s.Write(env.Ctx, env.actor(), "page set", func(tx *store.Tx) (err error) {
			p, err = pages.SetProfile(tx, pos[0], string(b))
			return err
		}); err != nil {
			return err
		}
		return env.Print(p, func(w io.Writer) { fmt.Fprintf(w, "wrote %s\n", p.Slug) })
	}
	return UsageError{fmt.Sprintf("unknown subcommand %q", sub)}
}

func runVoice(env *Env, args []string) error {
	sub := "show"
	if len(args) > 0 && (args[0] == "show" || args[0] == "feedback") {
		sub, args = args[0], args[1:]
	}
	fs := flags("voice " + sub)
	drafts := fs.Bool("drafts", false, "")
	draft := fs.String("draft", "", "")
	edited := fs.String("edited", "", "")
	comment := fs.String("comment", "", "")
	application := fs.String("application", "", "")
	lang := fs.String("lang", "", "")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 0 {
		return UsageError{fmt.Sprintf("unexpected %q", pos[0])}
	}
	s, err := env.Store()
	if err != nil {
		return err
	}
	if sub == "show" {
		p, err := voice.Read(s.R(), *drafts)
		if err != nil {
			return err
		}
		return env.Print(p, func(w io.Writer) {
			fmt.Fprintln(w, "Rules:")
			for _, r := range p.Rules {
				fmt.Fprintf(w, "  - %s\n", r.Text)
			}
			if len(p.Observations) > 0 {
				fmt.Fprintln(w, "\nObservations:")
				for _, o := range p.Observations {
					fmt.Fprintf(w, "  - %s\n", o.Text)
				}
			}
			if len(p.Feedback) > 0 {
				fmt.Fprintln(w, "\nFeedback:")
				for _, f := range p.Feedback {
					fmt.Fprintf(w, "  - %s: %s\n", f.CreatedAt[:10], f.Comment)
				}
			}
		})
	}
	var f *voice.Feedback
	if err := s.Write(env.Ctx, env.actor(), "voice feedback", func(tx *store.Tx) (err error) {
		f, err = voice.AddFeedback(tx, voice.Feedback{Application: *application, Draft: *draft, Edited: *edited, Comment: *comment, Lang: *lang})
		return err
	}); err != nil {
		return err
	}
	return env.Print(f, func(w io.Writer) { fmt.Fprintf(w, "recorded feedback %d\n", f.ID) })
}
