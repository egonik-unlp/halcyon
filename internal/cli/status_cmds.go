package cli

import (
	"fmt"
	"io"
	"strings"
	"time"

	"halcyon/internal/status"
)

func init() {
	Register(&Command{Name: "status", Summary: "open work: packages waiting, blocked submissions, interviews ahead, reviews, matches, questions, recent activity",
		Usage: "status [--recent N] [--all]", Run: runStatus})
}

func runStatus(env *Env, args []string) error {
	fs := flags("status")
	recent := fs.Int("recent", 15, "")
	all := fs.Bool("all", false, "")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	s, err := env.Store()
	if err != nil {
		return err
	}
	st, err := status.Read(s.R(), time.Now(), status.Options{Root: env.Root, Recent: *recent})
	if err != nil {
		return err
	}
	return env.Print(st, func(w io.Writer) {
		limit := func(n int) int {
			if *all || n <= 10 {
				return n
			}
			return 10
		}
		more := func(shown, n int) {
			if shown < n {
				fmt.Fprintf(w, "  … %d more (--all)\n", n-shown)
			}
		}
		head := func(title string, n int) bool {
			if n == 0 {
				return false
			}
			fmt.Fprintf(w, "\n%s (%d)\n", title, n)
			return true
		}
		fmt.Fprintf(w, "store revision %d\n", st.Revision)
		if head("Blocked submissions", len(st.Blocked)) {
			for _, b := range st.Blocked {
				fmt.Fprintf(w, "  %-40s %s  %s\n", b.ID, b.Date, b.Reason)
			}
		}
		if head("Interviews and assessments ahead", len(st.Upcoming)) {
			for _, u := range st.Upcoming {
				fmt.Fprintf(w, "  %s  %-10s %-36s %s\n", u.Date, u.Type, u.ID, u.Note)
			}
		}
		if head("Packages not sent yet", len(st.Packages)) {
			n := limit(len(st.Packages))
			for _, p := range st.Packages[:n] {
				fmt.Fprintf(w, "  %-40s %-16s %s\n", p.ID, p.State, truncate(p.Detail, 90))
			}
			more(n, len(st.Packages))
		}
		items := func(title string, list []status.Item) {
			if head(title, len(list)) {
				n := limit(len(list))
				for _, it := range list[:n] {
					fmt.Fprintf(w, "  %-48s %s\n", it.ID, truncate(it.Text, 90))
				}
				more(n, len(list))
			}
		}
		items("Unconfirmed email matches", st.Matches)
		items("Proposals waiting for review", st.Proposals)
		items("Open questions", st.Questions)
		items("Candidates to approve or dismiss", st.NewCandidates)
		items("Approved candidates not applied to yet", st.ApprovedNotApplied)
		items("Inboxes", st.Inboxes)
		if head("Recent activity", len(st.Recent)) {
			for _, e := range st.Recent {
				fmt.Fprintf(w, "  %s %-9s %-24s %s\n", e.TS[:min(16, len(e.TS))], e.Actor, e.Op, truncate(strings.ReplaceAll(e.Detail, "\n", " "), 70))
			}
		}
		for _, r := range st.Reminders {
			fmt.Fprintf(w, "\nreminder: %s\n", r)
		}
	})
}
