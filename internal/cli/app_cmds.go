package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"halcyon/internal/apps"
	"halcyon/internal/projection"
	"halcyon/internal/store"
)

func init() {
	Register(&Command{Name: "app", Summary: "applications: create, list, show, edit, record events, approve, check the submit gate",
		Usage: "app new --company NAME [--role R] [--url U] [--posting FILE|-] [--kind K]\n" +
			"       app list [--company NAME] [--open]\n" +
			"       app show ID\n" +
			"       app edit ID [--role R] [--status draft|done] [--channel C] [--languages en,es] [--formats markdown,pdf] [--allow CLIENT,…]\n" +
			"       app event ID TYPE [--date YYYY-MM-DD | --date-unknown] [--source KIND] [--message-id M --inbox I] [--note N] [--documents a,b] [--evidence TEXT] [--evidence-file F] [--agreements FILE.json] [--channel C]\n" +
			"       app note ID EVENT TEXT\n" +
			"       app contact ID (--name N | --email E) [--role R] [--note N]   (adds or updates; the sweep follows their mail)\n" +
			"       app contact ID --remove NAME|EMAIL\n" +
			"       app research ID (--file F | -) [--title T]\n" +
			"       app letter ID LANG --file LETTER.md [--claims CLAIMS.json]\n" +
			"       app cv ID LANG --selection SELECTION.json\n" +
			"       app answers ID draft|sent LANG --file ANSWERS.md [--claims CLAIMS.json]\n" +
			"       app approve ID [--note N]\n" +
			"       app gate ID\n" +
			"       app files ID --out DIR",
		Run: runApp})
}

func splitList(s string) []string {
	if strings.TrimSpace(s) == "" {
		return []string{}
	}
	var out []string
	for _, x := range strings.Split(s, ",") {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}

func runApp(env *Env, args []string) error {
	if len(args) == 0 {
		return UsageError{"app needs a subcommand"}
	}
	sub, args := args[0], args[1:]
	fs := flags("app " + sub)
	company := fs.String("company", "", "")
	role := fs.String("role", "", "")
	url := fs.String("url", "", "")
	posting := fs.String("posting", "", "")
	kind := fs.String("kind", "", "")
	open := fs.Bool("open", false, "")
	status := fs.String("status", "", "")
	channel := fs.String("channel", "", "")
	languages := fs.String("languages", "", "")
	formats := fs.String("formats", "", "")
	allow := fs.String("allow", "", "")
	date := fs.String("date", "", "")
	dateUnknown := fs.Bool("date-unknown", false, "")
	source := fs.String("source", "", "")
	messageID := fs.String("message-id", "", "")
	inbox := fs.String("inbox", "", "")
	note := fs.String("note", "", "")
	documents := fs.String("documents", "", "")
	evidence := fs.String("evidence", "", "")
	evidenceFile := fs.String("evidence-file", "", "")
	agreements := fs.String("agreements", "", "")
	file := fs.String("file", "", "")
	title := fs.String("title", "", "")
	claimsFile := fs.String("claims", "", "")
	selection := fs.String("selection", "", "")
	outDir := fs.String("out", "", "")
	name := fs.String("name", "", "")
	email := fs.String("email", "", "")
	remove := fs.String("remove", "", "")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	s, err := env.Store()
	if err != nil {
		return err
	}
	need := func(n int, what string) error {
		if len(pos) != n {
			return UsageError{"app " + sub + " " + what}
		}
		return nil
	}

	switch sub {
	case "new":
		if err := need(0, "--company NAME"); err != nil {
			return err
		}
		in := apps.NewApplication{Company: *company, Role: *role, URL: *url, Kind: *kind}
		if *posting != "" {
			var b []byte
			if *posting == "-" {
				b, err = io.ReadAll(env.Stdin)
			} else {
				b, err = os.ReadFile(*posting)
			}
			if err != nil {
				return err
			}
			in.Posting = b
		}
		var a *apps.Application
		var earlier []apps.Earlier
		if err := s.Write(env.Ctx, env.actor(), "app new", func(tx *store.Tx) (err error) {
			a, earlier, err = apps.Create(tx, in)
			return err
		}); err != nil {
			return err
		}
		return env.Print(map[string]any{"application": a, "earlier": earlier}, func(w io.Writer) {
			fmt.Fprintf(w, "created %s\n", a.ID)
			if len(earlier) > 0 {
				fmt.Fprintf(w, "\nearlier applications to %s:\n", a.Company)
				for _, e := range earlier {
					fmt.Fprintf(w, "  %s  %-40s %s\n", e.ID, e.Role, e.Stage)
				}
			}
		})

	case "list":
		all, err := apps.List(s.R())
		if err != nil {
			return err
		}
		var out []*apps.Application
		for _, a := range all {
			if *company != "" && apps.Slugify(a.Company) != apps.Slugify(*company) {
				continue
			}
			if *open && a.Stage != nil && contains(apps.ClosedStages, a.Stage.Stage) {
				continue
			}
			out = append(out, a)
		}
		if out == nil {
			out = []*apps.Application{}
		}
		return env.Print(out, func(w io.Writer) {
			for _, a := range out {
				fmt.Fprintf(w, "%-48s %-28s %s\n", a.ID, truncate(a.Role, 28), apps.StageLabel(a.Stage))
			}
			fmt.Fprintf(w, "%d application(s)\n", len(out))
		})

	case "show":
		if err := need(1, "ID"); err != nil {
			return err
		}
		p, err := apps.Open(s.R(), pos[0])
		if err != nil {
			return err
		}
		return env.Print(p, func(w io.Writer) { printPackage(w, p) })

	case "edit":
		if err := need(1, "ID"); err != nil {
			return err
		}
		var u apps.Update
		if set["role"] {
			u.Role = role
		}
		if set["status"] {
			u.Status = status
		}
		if set["channel"] {
			u.Channel = channel
		}
		if set["languages"] {
			u.Languages = splitList(*languages)
		}
		if set["formats"] {
			u.Formats = splitList(*formats)
		}
		if set["allow"] {
			l := splitList(*allow)
			u.ClientAllowances = &l
		}
		var a *apps.Application
		if err := s.Write(env.Ctx, env.actor(), "app edit", func(tx *store.Tx) (err error) {
			a, err = apps.Edit(tx, pos[0], u)
			return err
		}); err != nil {
			return err
		}
		return env.Print(a, func(w io.Writer) { fmt.Fprintf(w, "updated %s\n", a.ID) })

	case "event":
		if err := need(2, "ID TYPE"); err != nil {
			return err
		}
		in := apps.NewEvent{Type: pos[1], Date: *date, DateUnknown: *dateUnknown, Note: *note,
			Source: apps.Source{Kind: *source, MessageID: *messageID, Inbox: *inbox}, Evidence: *evidence, Channel: *channel}
		if *documents != "" {
			in.Documents = splitList(*documents)
		}
		if *evidenceFile != "" {
			if in.EvidenceBytes, err = os.ReadFile(*evidenceFile); err != nil {
				return err
			}
			in.EvidenceName = *evidenceFile
		}
		if *agreements != "" {
			b, err := os.ReadFile(*agreements)
			if err != nil {
				return err
			}
			if err := json.Unmarshal(b, &in.Agreements); err != nil {
				return fmt.Errorf("%s: %w", *agreements, err)
			}
		}
		var e apps.Event
		if err := s.Write(env.Ctx, env.actor(), "app event", func(tx *store.Tx) (err error) {
			e, err = apps.AddEvent(tx, pos[0], in)
			return err
		}); err != nil {
			return err
		}
		return env.Print(e, func(w io.Writer) { fmt.Fprintf(w, "recorded %s %s on %s\n", e.ID, e.Type, pos[0]) })

	case "note":
		if err := need(3, "ID EVENT TEXT"); err != nil {
			return err
		}
		var e apps.Event
		if err := s.Write(env.Ctx, env.actor(), "app note", func(tx *store.Tx) (err error) {
			e, err = apps.SetEventNote(tx, pos[0], pos[1], pos[2])
			return err
		}); err != nil {
			return err
		}
		return env.Print(e, func(w io.Writer) { fmt.Fprintf(w, "noted %s/%s\n", pos[0], e.ID) })

	case "contact":
		if err := need(1, "ID (--name N | --email E) [--role R] [--note N] | --remove NAME|EMAIL"); err != nil {
			return err
		}
		var a *apps.Application
		var c apps.Contact
		if err := s.Write(env.Ctx, env.actor(), "app contact", func(tx *store.Tx) (err error) {
			if *remove != "" {
				a, err = apps.RemoveContact(tx, pos[0], *remove)
				return err
			}
			a, c, err = apps.SetContact(tx, pos[0], apps.Contact{Name: *name, Email: *email, Role: *role, Note: *note})
			return err
		}); err != nil {
			return err
		}
		out := map[string]any{"application": a.ID, "contacts": a.Contacts}
		if *remove == "" {
			out["contact"] = c
		}
		return env.Print(out, func(w io.Writer) {
			if *remove != "" {
				fmt.Fprintf(w, "removed %s from %s\n", *remove, a.ID)
			} else {
				fmt.Fprintf(w, "%s: contact %s\n", a.ID, contactLine(c))
			}
			fmt.Fprintln(w, "the Job Search filters changed: run `halcyon gmail sync`; the next `gmail fetch` searches back for their mail")
		})

	case "research", "letter", "cv", "answers":
		read := func(path string) ([]byte, error) {
			if path == "" || path == "-" {
				return io.ReadAll(env.Stdin)
			}
			return os.ReadFile(path)
		}
		var art *apps.Artifact
		var fn func(tx *store.Tx) error
		switch sub {
		case "research":
			if err := need(1, "ID (--file F | -)"); err != nil {
				return err
			}
			b, err := read(*file)
			if err != nil {
				return err
			}
			var r *apps.Research
			if err := s.Write(env.Ctx, env.actor(), "app research", func(tx *store.Tx) (err error) {
				r, err = apps.SetResearch(tx, pos[0], *title, string(b))
				return err
			}); err != nil {
				return err
			}
			return env.Print(r, func(w io.Writer) { fmt.Fprintf(w, "wrote %s\n", r.Slug) })
		case "letter":
			if err := need(2, "ID LANG --file LETTER.md"); err != nil {
				return err
			}
			b, err := read(*file)
			if err != nil {
				return err
			}
			cs, err := readClaims(*claimsFile)
			if err != nil {
				return err
			}
			fn = func(tx *store.Tx) (err error) {
				art, err = apps.PutLetter(tx, pos[0], pos[1], string(b), cs)
				return err
			}
		case "cv":
			if err := need(2, "ID LANG --selection SELECTION.json"); err != nil {
				return err
			}
			b, err := read(*selection)
			if err != nil {
				return err
			}
			fn = func(tx *store.Tx) (err error) { art, err = apps.PutCV(tx, pos[0], pos[1], b); return err }
		case "answers":
			if err := need(3, "ID draft|sent LANG --file ANSWERS.md [--claims CLAIMS.json]"); err != nil {
				return err
			}
			b, err := read(*file)
			if err != nil {
				return err
			}
			cs, err := readClaims(*claimsFile)
			if err != nil {
				return err
			}
			fn = func(tx *store.Tx) (err error) {
				art, err = apps.PutAnswers(tx, pos[0], pos[1], pos[2], string(b), cs)
				return err
			}
		}
		if err := s.Write(env.Ctx, env.actor(), "app "+sub, fn); err != nil {
			return err
		}
		return env.Print(art, func(w io.Writer) { fmt.Fprintf(w, "wrote %s at revision %d\n", art.ID, art.Revision) })

	case "approve":
		if err := need(1, "ID"); err != nil {
			return err
		}
		var e apps.Event
		if err := s.Write(env.Ctx, env.actor(), "app approve", func(tx *store.Tx) (err error) {
			e, err = apps.Approve(tx, pos[0], *note)
			return err
		}); err != nil {
			return err
		}
		return env.Print(e, func(w io.Writer) {
			fmt.Fprintf(w, "approved %s (%d artifact(s)); good for %s or until one changes\n", pos[0], len(e.Approval.Artifacts), apps.ApprovalMaxAge)
		})

	case "files":
		if err := need(1, "ID --out DIR"); err != nil {
			return err
		}
		if *outDir == "" {
			return UsageError{"app files needs --out DIR (a folder the browser can read)"}
		}
		pub, _, _, err := projection.FromStore(s.R(), time.Now())
		if err != nil {
			return err
		}
		name := ""
		if v := pub.Default(); v != nil {
			name = v.Profile.FullName
		}
		ups, err := apps.Uploads(s.R(), pos[0], name)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(*outDir, 0o755); err != nil {
			return err
		}
		var written []string
		for _, u := range ups {
			b, err := store.DocumentBytes(s.R(), u.Document)
			if err != nil {
				return err
			}
			path := filepath.Join(*outDir, u.Name)
			if err := os.WriteFile(path, b, 0o644); err != nil {
				return err
			}
			abs, _ := filepath.Abs(path)
			written = append(written, abs)
		}
		return env.Print(written, func(w io.Writer) {
			for _, p := range written {
				fmt.Fprintln(w, p)
			}
		})

	case "gate":
		if err := need(1, "ID"); err != nil {
			return err
		}
		why, err := apps.SubmitGate(s.R(), pos[0], time.Now())
		if err != nil {
			return err
		}
		if err := env.Print(map[string]any{"ok": why == "", "reason": why}, func(w io.Writer) {
			if why == "" {
				fmt.Fprintf(w, "%s may be submitted\n", pos[0])
			} else {
				fmt.Fprintln(w, why)
			}
		}); err != nil {
			return err
		}
		if why != "" {
			return errors.New("not approved for submission")
		}
		return nil
	}
	return UsageError{fmt.Sprintf("unknown subcommand %q", sub)}
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

func truncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

func printPackage(w io.Writer, p *apps.Package) {
	a := p.Application
	fmt.Fprintf(w, "%s — %s", a.ID, a.Company)
	if a.Role != "" {
		fmt.Fprintf(w, " — %s", a.Role)
	}
	fmt.Fprintf(w, "\nstatus %s · stage %s", a.Status, apps.StageLabel(a.Stage))
	if a.Channel != "" {
		fmt.Fprintf(w, " · via %s", a.Channel)
	}
	fmt.Fprintln(w)
	if a.Input.URL != "" {
		fmt.Fprintf(w, "posting %s\n", a.Input.URL)
	}
	if len(a.ClientAllowances) > 0 {
		fmt.Fprintf(w, "may name %s\n", strings.Join(a.ClientAllowances, ", "))
	}
	for _, c := range a.Contacts {
		fmt.Fprintf(w, "contact %s\n", contactLine(c))
	}
	if p.Research != nil {
		fmt.Fprintf(w, "research: %s\n", p.Research.Title)
	}
	if len(p.Artifacts) > 0 {
		fmt.Fprintln(w, "\nartifacts:")
		for _, x := range p.Artifacts {
			line := fmt.Sprintf("  %-28s %-7s %s  revision %d", strings.TrimPrefix(x.ID, a.ID+"/"), x.Kind, x.Lang, x.Revision)
			if x.Pages > 0 {
				line += fmt.Sprintf(", %d page(s)", x.Pages)
			}
			if len(x.Claims) > 0 {
				line += fmt.Sprintf(", %d claim(s)", len(x.Claims))
			}
			fmt.Fprintln(w, line)
		}
	}
	for _, e := range p.Submissions {
		d := e.Date
		if !e.DateKnown {
			d = "date unknown"
		}
		fmt.Fprintf(w, "\nsent %s", d)
		if len(e.Documents) > 0 {
			fmt.Fprintf(w, ": %s", strings.Join(e.Documents, ", "))
		}
		fmt.Fprintln(w)
		for _, ag := range e.Agreements {
			mark := "declined"
			if ag.Accepted {
				mark = "accepted"
			}
			fmt.Fprintf(w, "  terms: %s (%s) — %s\n", ag.Label, mark, ag.Summary)
		}
		if e.Evidence != nil {
			fmt.Fprintf(w, "  evidence: %s\n", strings.TrimSpace(e.Evidence.Text+" "+e.Evidence.File))
		}
	}
	if len(a.Events) > 0 {
		fmt.Fprintln(w, "\nevents:")
		for _, e := range apps.Chronological(a.Events) {
			d := e.Date
			if !e.DateKnown {
				d = "date unknown"
			}
			fmt.Fprintf(w, "  %-4s %-14s %-12s %s", e.ID, e.Type, d, e.Source.Kind)
			if e.Note != "" {
				fmt.Fprintf(w, " — %s", e.Note)
			}
			fmt.Fprintln(w)
		}
	}
	fmt.Fprintf(w, "\n%d file(s) in the package\n", len(p.Files))
}

// readClaims reads a claims file ({"claims": [{"text", "cite", "framing"}]}); no file is no claims.
func readClaims(path string) ([]apps.Claim, error) {
	if path == "" {
		return nil, nil
	}
	cb, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var wrapper struct {
		Claims []apps.Claim `json:"claims"`
	}
	if err := json.Unmarshal(cb, &wrapper); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return wrapper.Claims, nil
}

func contactLine(c apps.Contact) string {
	line := c.Name
	if c.Email != "" {
		if line != "" {
			line += " "
		}
		line += "<" + c.Email + ">"
	}
	if c.Role != "" {
		line += " (" + c.Role + ")"
	}
	if c.Note != "" {
		line += ": " + c.Note
	}
	return line
}
