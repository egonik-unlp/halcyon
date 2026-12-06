package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"

	"halcyon/internal/projection"
	"halcyon/internal/push"
	"halcyon/internal/secrets"
)

// The companion's two commands (D23, spec companion-site). Neither has an MCP tool: a push sends the
// store's dashboard off this machine and runs on its own (Stop hook, web server, batch end), and an
// invite opens an account; both are the owner's to run.

func init() {
	Register(&Command{Name: "push", Summary: "send the dashboard to the companion if it changed; `push setup URL` once, `push status` to see where it stands",
		Usage: "push [--if-changed] [--dry-run] [--full] | push setup URL [--token-stdin | --new-token] | push status", Run: runPush})
	Register(&Command{Name: "invite", Summary: "a one-time link to create (or renew) a companion account",
		Usage: "invite", Run: runInvite})
}

func runPush(env *Env, args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "setup":
			return runPushSetup(env, args[1:])
		case "status":
			return runPushStatus(env, args[1:])
		}
	}
	fs := flags("push")
	ifChanged := fs.Bool("if-changed", false, "")
	dryRun := fs.Bool("dry-run", false, "")
	full := fs.Bool("full", false, "")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 0 {
		return UsageError{fmt.Sprintf("unknown argument %q", pos[0])}
	}
	if *ifChanged {
		// The Stop hook: quiet when there is nothing to do, including in a checkout with no store.
		if _, ok, err := push.LoadConfig(env.Root); err == nil && !ok {
			return env.Print(&push.Result{Status: push.Unconfigured}, func(io.Writer) {})
		}
	}
	s, err := env.Store()
	if err != nil {
		return err
	}
	res, err := push.Push(env.Ctx, env.Root, projection.Companion{Store: s}, push.Options{
		IfChanged: *ifChanged, DryRun: *dryRun, Full: *full, Wait: !*ifChanged,
	})
	if err != nil {
		return err
	}
	return env.Print(res, func(w io.Writer) {
		if line := res.Line(); line != "" {
			fmt.Fprintln(w, line)
			return
		}
		if *ifChanged {
			return // the hook says nothing when nothing was sent
		}
		switch res.Status {
		case push.Unconfigured:
			fmt.Fprintln(w, "the companion is not set up: run `halcyon push setup URL`")
		case push.Unchanged:
			fmt.Fprintln(w, "nothing to push: the companion has this dashboard")
		case push.Busy:
			fmt.Fprintln(w, "another push is running")
		}
	})
}

// PushSetup is what `push setup` reports. Token is there only when it was just made: it has to go to
// the Worker (`npx wrangler secret put PUSH_TOKEN`), and this is the one time it is shown.
type PushSetup struct {
	URL   string `json:"url"`
	Token string `json:"token,omitempty"`
	Kept  bool   `json:"keptToken"`
}

func runPushSetup(env *Env, args []string) error {
	fs := flags("push setup")
	fromStdin := fs.Bool("token-stdin", false, "")
	fresh := fs.Bool("new-token", false, "")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 || (*fromStdin && *fresh) {
		return UsageError{"push setup URL [--token-stdin | --new-token]"}
	}
	url, err := push.CheckURL(pos[0])
	if err != nil {
		return err
	}
	f, err := secrets.Load(env.Root)
	if err != nil {
		return err
	}
	var cur push.Config
	if _, err := f.Get("push", &cur); err != nil {
		return err
	}
	out := PushSetup{URL: url}
	token := cur.Token
	switch {
	case *fromStdin:
		line, err := bufio.NewReader(env.Stdin).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		token = strings.TrimSpace(line)
		if len(token) < push.MinToken {
			return fmt.Errorf("the token must be at least %d characters", push.MinToken)
		}
	case *fresh || len(token) < push.MinToken:
		token = push.NewToken()
		out.Token = token
	default:
		out.Kept = true
	}
	if err := push.SaveConfig(env.Root, push.Config{URL: url, Token: token}); err != nil {
		return err
	}
	return env.Print(out, func(w io.Writer) {
		fmt.Fprintf(w, "companion: %s (in %s)\n", url, secrets.Path(env.Root))
		switch {
		case out.Token != "":
			fmt.Fprintf(w, "\nNew push token, shown this once:\n\n  %s\n\nGive the Worker the same one:\n\n  cd companion && npx wrangler secret put PUSH_TOKEN\n\nthen `halcyon push` sends the dashboard and `halcyon invite` makes a sign-up link.\n", out.Token)
		case out.Kept:
			fmt.Fprintln(w, "kept the push token already set (--new-token makes another)")
		default:
			fmt.Fprintln(w, "push token saved")
		}
	})
}

// PushState is what `push status` reports.
type PushState struct {
	Configured bool   `json:"configured"`
	URL        string `json:"url,omitempty"`
	Revision   int64  `json:"revision"`
	Pushed     int64  `json:"pushedRevision"`
	PushedAt   string `json:"pushedAt,omitempty"`
	Pending    bool   `json:"pending"`
}

func runPushStatus(env *Env, args []string) error {
	if len(args) > 0 {
		return UsageError{"push status"}
	}
	cfg, ok, err := push.LoadConfig(env.Root)
	if err != nil {
		return err
	}
	s, err := env.Store()
	if err != nil {
		return err
	}
	rev, err := s.Revision(env.Ctx)
	if err != nil {
		return err
	}
	st := PushState{Configured: ok, Revision: rev}
	if ok {
		rec := push.ReadRecord(env.Root)
		if rec.URL == cfg.URL {
			st.Pushed, st.PushedAt = rec.Revision, rec.PushedAt
		}
		st.URL, st.Pending = cfg.URL, st.Pushed != rev || rec.Head == ""
	}
	return env.Print(st, func(w io.Writer) {
		if !st.Configured {
			fmt.Fprintln(w, "the companion is not set up: run `halcyon push setup URL`")
			return
		}
		fmt.Fprintf(w, "companion %s\n", st.URL)
		if st.PushedAt == "" {
			fmt.Fprintln(w, "never pushed")
		} else {
			fmt.Fprintf(w, "last push %s, at store revision %d\n", st.PushedAt, st.Pushed)
		}
		if st.Pending {
			fmt.Fprintf(w, "the store is at revision %d: the next push sends it if the dashboard changed\n", st.Revision)
		}
	})
}

func runInvite(env *Env, args []string) error {
	if len(args) > 0 {
		return UsageError{"invite"}
	}
	inv, err := push.Invite(env.Ctx, env.Root, nil)
	if err != nil {
		return err
	}
	return env.Print(inv, func(w io.Writer) {
		fmt.Fprintf(w, "%s\n\nOne use; it expires %s. Whoever opens it picks a username and a passkey (or a password); the account lasts 30 days, and a new invite renews it.\n", inv.Link, inv.ExpiresAt)
	})
}
