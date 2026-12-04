package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"halcyon/internal/gmail"
	"halcyon/internal/store"
	"halcyon/internal/sweep"
)

func init() {
	Register(&Command{Name: "gmail", Summary: "Gmail through the API: authorize inboxes, fetch new mail, the company registry and the Job Search filters",
		Usage: "gmail status\n" +
			"       gmail client --id ID --secret SECRET   (the desktop OAuth client from Google Cloud; kept in .halcyon/secrets.json)\n" +
			"       gmail auth INBOX [--address ADDRESS]   (opens Google's consent page; the token goes to .halcyon/secrets.json)\n" +
			"       gmail fetch [--inbox INBOX]\n" +
			"       gmail registry [--review]\n" +
			"       gmail set COMPANY (--query Q | --skip REASON | --clear)\n" +
			"       gmail filters [--xml FILE]\n" +
			"       gmail sync [--inbox INBOX] [--force]\n" +
			"       gmail imported --inbox INBOX   (after importing the XML by hand)",
		Run: runGmail})
	Register(&Command{Name: "sweep", Summary: "fetched mail: the agent proposes matches, the owner confirms them into events",
		Usage: "sweep [list] [--all | --disposition new|pending|matched|unrelated]\n" +
			"       sweep show KEY\n" +
			"       sweep propose (--file READINGS.json | -)\n" +
			"       sweep confirm KEY... [--app APP] [--type TYPE] [--create]\n" +
			"       sweep unrelated KEY...\n" +
			"       sweep state",
		Run: runSweep})
}

// gmailBase lets tests point halcyon at a fake Gmail.
func gmailBase() string { return os.Getenv("HALCYON_GMAIL_API") }

func runGmail(env *Env, args []string) error {
	if len(args) == 0 {
		return UsageError{"gmail needs a subcommand"}
	}
	sub, args := args[0], args[1:]
	fs := flags("gmail " + sub)
	id := fs.String("id", "", "")
	secret := fs.String("secret", "", "")
	address := fs.String("address", "", "")
	inbox := fs.String("inbox", "", "")
	review := fs.Bool("review", false, "")
	query := fs.String("query", "", "")
	skip := fs.String("skip", "", "")
	clear := fs.Bool("clear", false, "")
	xmlOut := fs.String("xml", "", "")
	force := fs.Bool("force", false, "")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if sub == "client" {
		if *id == "" || *secret == "" {
			return UsageError{"gmail client --id ID --secret SECRET"}
		}
		f, c, err := gmail.LoadCredentials(env.Root)
		if err != nil {
			return err
		}
		c.ClientID, c.ClientSecret = *id, *secret
		if err := gmail.SaveCredentials(f, c); err != nil {
			return err
		}
		return env.Print(map[string]any{"saved": true}, func(w io.Writer) { fmt.Fprintln(w, "saved the OAuth client in .halcyon/secrets.json") })
	}
	s, err := env.Store()
	if err != nil {
		return err
	}
	switch sub {
	case "status":
		_, c, err := gmail.LoadCredentials(env.Root)
		if err != nil {
			return err
		}
		tokens := map[string]bool{}
		for k, a := range c.Accounts {
			tokens[k] = a != nil && a.Token != nil
		}
		st, err := gmail.Inboxes(s.R(), tokens)
		if err != nil {
			return err
		}
		out := map[string]any{"client": c.ClientID != "", "inboxes": st}
		return env.Print(out, func(w io.Writer) {
			if c.ClientID == "" {
				fmt.Fprintln(w, "no OAuth client yet: halcyon gmail client --id … --secret …")
			}
			for _, i := range st {
				state := "authorized"
				switch {
				case !i.Authorized:
					state = "no token"
				case i.NeedsSignIn != "":
					state = "needs sign-in: " + i.NeedsSignIn
				}
				filters := "filters up to date"
				if !i.FiltersOK {
					filters = "filters need a sync"
				}
				fmt.Fprintf(w, "%-5s %-28s %-12s last swept %-10s %s\n", i.Inbox, i.Address, state, i.LastSwept, filters)
			}
		})

	case "auth":
		if len(pos) != 1 {
			return UsageError{"gmail auth INBOX"}
		}
		f, c, err := gmail.LoadCredentials(env.Root)
		if err != nil {
			return err
		}
		c.Blocked = gmail.BlockedDomains(s.R())
		want := *address
		if want == "" {
			s.R().QueryRow(`SELECT address FROM gmail_inboxes WHERE key = ?`, pos[0]).Scan(&want)
		}
		fl := &gmail.Flow{Creds: c, Base: gmailBase(), Show: func(url string) {
			fmt.Fprintf(env.Stderr, "Open this page in the browser signed in as %s and allow access:\n\n  %s\n\nWaiting for Google to send you back…\n", orAny(want), url)
		}}
		acc, err := fl.Authorize(env.Ctx, pos[0], want)
		if err != nil {
			return err
		}
		c.Accounts[pos[0]] = acc
		if err := gmail.SaveCredentials(f, c); err != nil {
			return err
		}
		if err := s.Write(env.Ctx, env.actor(), "gmail auth", func(tx *store.Tx) error {
			return gmail.RecordAuthorized(tx, pos[0], acc.Address, acc.AuthorizedAt)
		}); err != nil {
			return err
		}
		out := map[string]any{"inbox": pos[0], "address": acc.Address, "authorizedAt": acc.AuthorizedAt}
		return env.Print(out, func(w io.Writer) { fmt.Fprintf(w, "%s authorized as %s\n", pos[0], acc.Address) })

	case "fetch":
		f, c, err := gmail.LoadCredentials(env.Root)
		if err != nil {
			return err
		}
		c.Blocked = gmail.BlockedDomains(s.R())
		var inboxes []string
		if *inbox != "" {
			inboxes = []string{*inbox}
		} else {
			for k := range c.Accounts {
				inboxes = append(inboxes, k)
			}
			sort.Strings(inboxes)
		}
		if len(inboxes) == 0 {
			return errors.New("no authorized inbox: run `halcyon gmail auth INBOX` first")
		}
		results := []*gmail.FetchResult{}
		refreshed := false
		for _, in := range inboxes {
			api, changed, err := c.Client(env.Ctx, in, gmailBase())
			var se *gmail.SignInError
			if errors.As(err, &se) {
				results = append(results, &gmail.FetchResult{Inbox: in, NeedsSignIn: se.Reason})
				continue
			}
			if err != nil {
				return err
			}
			r, err := gmail.Fetch(env.Ctx, s, env.actor(), api, in, time.Now())
			if err != nil {
				return fmt.Errorf("%s: %w", in, err)
			}
			results = append(results, r)
			refreshed = changed() || refreshed
		}
		if refreshed {
			if err := gmail.SaveCredentials(f, c); err != nil {
				return err
			}
		}
		return env.Print(results, func(w io.Writer) {
			for _, r := range results {
				if r.NeedsSignIn != "" {
					fmt.Fprintf(w, "%s: needs sign-in (%s); run `halcyon gmail auth %s`\n", r.Inbox, r.NeedsSignIn, r.Inbox)
					continue
				}
				fmt.Fprintf(w, "%s (%s): %d new, %d known, by %s", r.Inbox, r.Address, r.New, r.Known, r.Mode)
				if r.Fallback != "" {
					fmt.Fprintf(w, " (%s)", r.Fallback)
				}
				fmt.Fprintln(w)
			}
		})

	case "registry":
		reg, err := gmail.LoadRegistry(s.R())
		if err != nil {
			return err
		}
		list := reg.Companies
		if *review {
			list = nil
			for _, e := range reg.Companies {
				if e.Review {
					list = append(list, e)
				}
			}
		}
		if list == nil {
			list = []gmail.Entry{}
		}
		return env.Print(map[string]any{"companies": list, "since": reg.Since, "imported": reg.Imported}, func(w io.Writer) {
			for _, e := range list {
				mark := " "
				if e.Review {
					mark = "?"
				}
				q := e.GmailQuery()
				if e.Skip != "" {
					q = "skipped: " + e.Skip
				}
				fmt.Fprintf(w, "%s %-32s %s\n", mark, e.Name, q)
			}
		})

	case "set":
		if len(pos) != 1 {
			return UsageError{"gmail set COMPANY (--query Q | --skip REASON | --clear)"}
		}
		var c gmail.Change
		n := 0
		if *query != "" {
			c.Query, n = query, n+1
		}
		if *skip != "" {
			c.Skip, n = skip, n+1
		}
		if *clear {
			c.Clear, n = true, n+1
		}
		if n != 1 {
			return UsageError{"give one of --query, --skip or --clear"}
		}
		var e gmail.Entry
		if err := s.Write(env.Ctx, env.actor(), "gmail set", func(tx *store.Tx) (err error) {
			e, err = gmail.SetCompany(tx, pos[0], c)
			return err
		}); err != nil {
			return err
		}
		return env.Print(e, func(w io.Writer) { fmt.Fprintf(w, "%s: %s\n", e.Name, orAny(e.GmailQuery())) })

	case "filters":
		reg, err := gmail.LoadRegistry(s.R())
		if err != nil {
			return err
		}
		fsets := gmail.BuildFilters(reg)
		xml := gmail.FiltersXML(fsets)
		out := map[string]any{"hash": gmail.FiltersHash(xml), "filters": fsets, "imported": reg.Imported}
		if *xmlOut != "" {
			if err := os.WriteFile(*xmlOut, []byte(xml), 0o644); err != nil {
				return err
			}
			out["file"] = *xmlOut
		}
		return env.Print(out, func(w io.Writer) {
			fmt.Fprintf(w, "%d filters, hash %s\n", len(fsets), out["hash"])
			for k, h := range reg.Imported {
				state := "up to date"
				if h != out["hash"] {
					state = "needs a sync"
				}
				fmt.Fprintf(w, "  %s: %s\n", k, state)
			}
		})

	case "sync":
		f, c, err := gmail.LoadCredentials(env.Root)
		if err != nil {
			return err
		}
		c.Blocked = gmail.BlockedDomains(s.R())
		var inboxes []string
		if *inbox != "" {
			inboxes = []string{*inbox}
		} else {
			for k := range c.Accounts {
				inboxes = append(inboxes, k)
			}
			sort.Strings(inboxes)
		}
		results := []*gmail.SyncResult{}
		for _, in := range inboxes {
			api, changed, err := c.Client(env.Ctx, in, gmailBase())
			if err != nil {
				return fmt.Errorf("%s: %w", in, err)
			}
			r, err := gmail.Sync(env.Ctx, s, env.actor(), api, in, *force)
			if err != nil {
				return fmt.Errorf("%s: %w", in, err)
			}
			if changed() {
				if err := gmail.SaveCredentials(f, c); err != nil {
					return err
				}
			}
			results = append(results, r)
		}
		return env.Print(results, func(w io.Writer) {
			for _, r := range results {
				if r.UpToDate {
					fmt.Fprintf(w, "%s: filters up to date (%s)\n", r.Inbox, r.Hash)
					continue
				}
				fmt.Fprintf(w, "%s: %d filters replaced by %d, labels created: %s\n", r.Inbox, r.FiltersDeleted, r.FiltersCreated, orAny(strings.Join(r.LabelsCreated, ", ")))
			}
		})

	case "imported":
		if *inbox == "" {
			return UsageError{"gmail imported --inbox INBOX"}
		}
		reg, err := gmail.LoadRegistry(s.R())
		if err != nil {
			return err
		}
		h := gmail.FiltersHash(gmail.FiltersXML(gmail.BuildFilters(reg)))
		if err := s.Write(env.Ctx, env.actor(), "gmail imported", func(tx *store.Tx) error { return gmail.MarkSynced(tx, *inbox, h) }); err != nil {
			return err
		}
		return env.Print(map[string]any{"inbox": *inbox, "hash": h}, func(w io.Writer) { fmt.Fprintf(w, "%s: filters %s recorded\n", *inbox, h) })
	}
	return UsageError{fmt.Sprintf("unknown subcommand %q", sub)}
}

func orAny(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

func runSweep(env *Env, args []string) error {
	sub := "list"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub, args = args[0], args[1:]
	}
	fs := flags("sweep " + sub)
	all := fs.Bool("all", false, "")
	disposition := fs.String("disposition", "", "")
	file := fs.String("file", "", "")
	app := fs.String("app", "", "")
	typ := fs.String("type", "", "")
	create := fs.Bool("create", false, "")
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
		var ds []string
		switch {
		case *all:
			ds = []string{sweep.New, sweep.Pending, sweep.Matched, sweep.Unrelated}
		case *disposition != "":
			ds = []string{*disposition}
		}
		ms, err := sweep.List(s.R(), ds...)
		if err != nil {
			return err
		}
		return env.Print(ms, func(w io.Writer) {
			for _, m := range ms {
				what := m.Disposition
				if m.Proposal != nil && m.Disposition == sweep.Pending {
					what = fmt.Sprintf("%s → %s %s (%s)", what, orAny(m.Proposal.AppID), m.Proposal.Type, m.Proposal.Confidence)
				}
				fmt.Fprintf(w, "%-24s %-10s %-24s %-50s %s\n", m.Key, m.Date, truncate(m.From, 24), truncate(m.Subject, 50), what)
			}
		})
	case "show":
		if len(pos) != 1 {
			return UsageError{"sweep show KEY"}
		}
		m, err := sweep.Get(s.R(), pos[0])
		if err != nil {
			return err
		}
		return env.Print(m, func(w io.Writer) {
			fmt.Fprintf(w, "%s  %s\nFrom: %s\nSubject: %s\n\n%s\n\n(full mail: halcyon doc cat %s)\n", m.Key, m.Date, m.From, m.Subject, m.Snippet, m.Document)
		})
	case "propose":
		var b []byte
		if *file == "" || *file == "-" {
			b, err = io.ReadAll(env.Stdin)
		} else {
			b, err = os.ReadFile(*file)
		}
		if err != nil {
			return err
		}
		var in struct {
			Messages []sweep.Reading `json:"messages"`
		}
		dec := json.NewDecoder(strings.NewReader(string(b)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&in); err != nil {
			return fmt.Errorf("readings: %w", err)
		}
		var res *sweep.ProposeResult
		if err := s.Write(env.Ctx, env.actor(), "sweep propose", func(tx *store.Tx) (err error) {
			res, err = sweep.Propose(tx, in.Messages)
			return err
		}); err != nil {
			return err
		}
		return env.Print(res, func(w io.Writer) {
			fmt.Fprintf(w, "%d pending, %d unrelated, %d already decided\n", len(res.Pending), len(res.Unrelated), len(res.Decided))
		})
	case "confirm", "unrelated":
		if len(pos) == 0 {
			return UsageError{"sweep " + sub + " KEY..."}
		}
		if sub == "confirm" && len(pos) > 1 && (*app != "" || *typ != "" || *create) {
			return UsageError{"--app, --type and --create apply to one message at a time"}
		}
		var out []any
		if err := s.Write(env.Ctx, env.actor(), "sweep "+sub, func(tx *store.Tx) error {
			for _, k := range pos {
				var v any
				var err error
				if sub == "confirm" {
					v, err = sweep.Confirm(tx, k, sweep.Correction{AppID: *app, Type: *typ, Create: *create})
				} else {
					v, err = sweep.MarkUnrelated(tx, k)
				}
				if err != nil {
					return err
				}
				out = append(out, v)
			}
			return nil
		}); err != nil {
			return err
		}
		return env.Print(out, func(w io.Writer) {
			for _, v := range out {
				switch x := v.(type) {
				case *sweep.Confirmed:
					fmt.Fprintf(w, "%s → %s %s (%s)\n", x.Key, x.Application, x.Event.Type, x.Event.ID)
				case *sweep.Message:
					fmt.Fprintf(w, "%s: unrelated\n", x.Key)
				}
			}
		})
	case "state":
		st, err := sweep.ReadState(s.R())
		if err != nil {
			return err
		}
		return env.Print(st, func(w io.Writer) {
			fmt.Fprintf(w, "new %d · pending %d · matched %d · unrelated %d\n", st.Counts[sweep.New], st.Counts[sweep.Pending], st.Counts[sweep.Matched], st.Counts[sweep.Unrelated])
			for _, i := range st.Inboxes {
				fmt.Fprintf(w, "  %s %s last swept %s", i.Inbox, i.Address, orAny(i.LastSwept))
				if i.NeedsSignIn != "" {
					fmt.Fprintf(w, " — needs sign-in: %s", i.NeedsSignIn)
				}
				fmt.Fprintln(w)
			}
		})
	}
	return UsageError{fmt.Sprintf("unknown subcommand %q", sub)}
}
