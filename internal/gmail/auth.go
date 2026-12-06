package gmail

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"golang.org/x/oauth2"

	"halcyon/internal/secrets"
	"halcyon/internal/store"
)

// Scopes (D20): read mail, and manage labels and filters for the "Job Search" filter sync. Nothing
// here can send, delete or modify mail.
var Scopes = []string{
	"https://www.googleapis.com/auth/gmail.readonly",
	"https://www.googleapis.com/auth/gmail.labels",
	"https://www.googleapis.com/auth/gmail.settings.basic",
}

// Endpoint is Google's OAuth endpoint.
var Endpoint = oauth2.Endpoint{
	AuthURL:  "https://accounts.google.com/o/oauth2/auth",
	TokenURL: "https://oauth2.googleapis.com/token",
}

// BlockedSetting is the store setting listing mail domains whose accounts never get a token (a work
// account, say: email-sweep never reads it by any path). An authorization that comes back for one is
// discarded. Set it with `halcyon config gmail.blockedDomains example.com`.
const BlockedSetting = "gmail.blockedDomains"

// BlockedDomains reads the blocked domains from the store.
func BlockedDomains(q store.Queryer) []string { return store.SettingList(q, BlockedSetting) }

// Account is one authorized inbox in the secrets file.
type Account struct {
	Address      string        `json:"address"`
	Token        *oauth2.Token `json:"token"`
	AuthorizedAt string        `json:"authorizedAt"`
}

// Credentials are the "gmail" section of .halcyon/secrets.json: the desktop OAuth client the owner made
// in Google Cloud and one token per inbox. HALCYON_GMAIL_CLIENT_ID and HALCYON_GMAIL_CLIENT_SECRET
// override the client.
type Credentials struct {
	ClientID     string              `json:"clientId"`
	ClientSecret string              `json:"clientSecret"`
	Accounts     map[string]*Account `json:"accounts"`
	// Blocked are the blocked mail domains (BlockedDomains), set by the caller from the store; they
	// are configuration, not secrets, and are never written to the secrets file.
	Blocked []string `json:"-"`
}

const section = "gmail"

// LoadCredentials reads the gmail section of the secrets file.
func LoadCredentials(root string) (*secrets.File, *Credentials, error) {
	f, err := secrets.Load(root)
	if err != nil {
		return nil, nil, err
	}
	c := &Credentials{}
	if _, err := f.Get(section, c); err != nil {
		return nil, nil, err
	}
	if c.Accounts == nil {
		c.Accounts = map[string]*Account{}
	}
	if v := os.Getenv("HALCYON_GMAIL_CLIENT_ID"); v != "" {
		c.ClientID = v
	}
	if v := os.Getenv("HALCYON_GMAIL_CLIENT_SECRET"); v != "" {
		c.ClientSecret = v
	}
	return f, c, nil
}

// SaveCredentials writes the gmail section back (mode 0600). The client from the environment is not
// written unless it was already in the file.
func SaveCredentials(f *secrets.File, c *Credentials) error {
	stored := &Credentials{}
	_, _ = f.Get(section, stored)
	out := *c
	if os.Getenv("HALCYON_GMAIL_CLIENT_ID") != "" {
		out.ClientID = stored.ClientID
	}
	if os.Getenv("HALCYON_GMAIL_CLIENT_SECRET") != "" {
		out.ClientSecret = stored.ClientSecret
	}
	if err := f.Set(section, out); err != nil {
		return err
	}
	return f.Save()
}

// Config is the OAuth configuration for a redirect URL.
func (c *Credentials) Config(redirect string) (*oauth2.Config, error) {
	if c.ClientID == "" || c.ClientSecret == "" {
		return nil, errors.New("no Gmail OAuth client: run `halcyon gmail client --id ID --secret SECRET` with the desktop client from Google Cloud")
	}
	return &oauth2.Config{ClientID: c.ClientID, ClientSecret: c.ClientSecret, Endpoint: Endpoint, Scopes: Scopes, RedirectURL: redirect}, nil
}

var inboxKey = regexp.MustCompile(`^[a-z0-9][a-z0-9/._-]{0,31}$`)

// ValidInbox reports whether s can name an inbox (the sweep's keys are u/0 and u/1).
func ValidInbox(s string) bool { return inboxKey.MatchString(s) }

// Blocked reports whether an address belongs to an account that must never be read: one in a blocked
// domain (or a subdomain of one), or no address at all.
func Blocked(address string, domains []string) bool {
	_, domain, ok := strings.Cut(strings.ToLower(strings.TrimSpace(address)), "@")
	if !ok {
		return true
	}
	for _, d := range domains {
		d = strings.ToLower(strings.TrimSpace(d))
		if domain == d || strings.HasSuffix(domain, "."+d) {
			return true
		}
	}
	return false
}

// Flow is the desktop loopback authorization (D20): halcyon listens on 127.0.0.1, the owner opens the
// consent page, Google redirects back with a code, halcyon exchanges it (with PKCE).
type Flow struct {
	Creds *Credentials
	// Show is given the consent URL to open; the owner opens it in the browser of the account they mean.
	Show func(url string)
	// Base is the Gmail API base (tests point it at a fake).
	Base string
	// Timeout bounds the wait for the redirect.
	Timeout time.Duration
	// Exchange overrides the token exchange (tests).
	Exchange func(ctx context.Context, cfg *oauth2.Config, code, verifier string) (*oauth2.Token, error)
}

// Authorize runs the flow for one inbox and returns the account; it refuses blocked addresses and an
// address that differs from the one the inbox had.
func (fl *Flow) Authorize(ctx context.Context, inbox, wantAddress string) (*Account, error) {
	if !ValidInbox(inbox) {
		return nil, fmt.Errorf("inbox %q: use a short key such as u/0", inbox)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	defer ln.Close()
	redirect := fmt.Sprintf("http://127.0.0.1:%d/", ln.Addr().(*net.TCPAddr).Port)
	cfg, err := fl.Creds.Config(redirect)
	if err != nil {
		return nil, err
	}
	state := oauth2.GenerateVerifier()
	verifier := oauth2.GenerateVerifier()
	opts := []oauth2.AuthCodeOption{oauth2.AccessTypeOffline, oauth2.ApprovalForce, oauth2.S256ChallengeOption(verifier)}
	if wantAddress != "" {
		opts = append(opts, oauth2.SetAuthURLParam("login_hint", wantAddress))
	}
	type result struct {
		code string
		err  error
	}
	got := make(chan result, 1)
	srv := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case q.Get("state") != state:
			http.Error(w, "state mismatch", http.StatusBadRequest)
			return
		case q.Get("error") != "":
			fmt.Fprintf(w, "<p>halcyon: authorization refused (%s). You can close this tab.</p>", html.EscapeString(q.Get("error")))
			got <- result{err: fmt.Errorf("authorization refused: %s", q.Get("error"))}
		default:
			fmt.Fprint(w, "<p>halcyon: authorized. You can close this tab.</p>")
			got <- result{code: q.Get("code")}
		}
	})}
	go srv.Serve(ln)
	defer srv.Shutdown(context.Background())
	fl.Show(cfg.AuthCodeURL(state, opts...))

	timeout := fl.Timeout
	if timeout == 0 {
		timeout = 5 * time.Minute
	}
	var res result
	select {
	case res = <-got:
	case <-time.After(timeout):
		return nil, errors.New("no answer from the browser in time")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if res.err != nil {
		return nil, res.err
	}
	exchange := fl.Exchange
	if exchange == nil {
		exchange = func(ctx context.Context, cfg *oauth2.Config, code, verifier string) (*oauth2.Token, error) {
			return cfg.Exchange(ctx, code, oauth2.VerifierOption(verifier))
		}
	}
	tok, err := exchange(ctx, cfg, res.code, verifier)
	if err != nil {
		return nil, err
	}
	if tok.RefreshToken == "" {
		return nil, errors.New("Google returned no refresh token; revoke halcyon's access in the Google account and authorize again")
	}
	base := fl.Base
	if base == "" {
		base = DefaultBase
	}
	api := &API{Base: base, HTTP: cfg.Client(ctx, tok)}
	p, err := api.Profile(ctx)
	if err != nil {
		return nil, err
	}
	if Blocked(p.EmailAddress, fl.Creds.Blocked) {
		return nil, fmt.Errorf("%s is an account halcyon never reads; the token was discarded", p.EmailAddress)
	}
	if wantAddress != "" && !strings.EqualFold(p.EmailAddress, wantAddress) {
		return nil, fmt.Errorf("inbox %s is %s, but the browser authorized %s; the token was discarded", inbox, wantAddress, p.EmailAddress)
	}
	return &Account{Address: p.EmailAddress, Token: tok, AuthorizedAt: time.Now().UTC().Format(time.RFC3339)}, nil
}

// Client is an authorized API for an inbox; save is called when the token was refreshed, so the new
// access token is kept.
func (c *Credentials) Client(ctx context.Context, inbox, base string) (*API, func() bool, error) {
	acc := c.Accounts[inbox]
	if acc == nil || acc.Token == nil {
		return nil, nil, &SignInError{Reason: "no token for " + inbox + ": run `halcyon gmail auth " + inbox + "`"}
	}
	if Blocked(acc.Address, c.Blocked) {
		return nil, nil, fmt.Errorf("%s is an account halcyon never reads", acc.Address)
	}
	cfg, err := c.Config("")
	if err != nil {
		return nil, nil, err
	}
	src := cfg.TokenSource(ctx, acc.Token)
	if base == "" {
		base = DefaultBase
	}
	before := acc.Token.AccessToken
	changed := func() bool {
		t, err := src.Token()
		if err != nil || t.AccessToken == before {
			return false
		}
		acc.Token = t
		return true
	}
	return &API{Base: base, HTTP: oauth2.NewClient(ctx, src)}, changed, nil
}

// FetchAll fetches new mail from one inbox, or from every authorized one when inbox is empty, writing
// under actor; an inbox that needs signing in again is reported in its result, not as an error.
// Refreshed tokens are saved back to the secrets file. base points the client at a fake Gmail in tests.
func FetchAll(ctx context.Context, root string, s *store.Store, actor store.Actor, inbox, base string, now time.Time) ([]*FetchResult, error) {
	f, c, err := LoadCredentials(root)
	if err != nil {
		return nil, err
	}
	c.Blocked = BlockedDomains(s.R())
	var inboxes []string
	if inbox != "" {
		inboxes = []string{inbox}
	} else {
		for k := range c.Accounts {
			inboxes = append(inboxes, k)
		}
		sort.Strings(inboxes)
	}
	if len(inboxes) == 0 {
		return nil, errors.New("no authorized inbox: run `halcyon gmail auth INBOX` first")
	}
	results := []*FetchResult{}
	refreshed := false
	for _, in := range inboxes {
		api, changed, err := c.Client(ctx, in, base)
		var se *SignInError
		if errors.As(err, &se) {
			results = append(results, &FetchResult{Inbox: in, NeedsSignIn: se.Reason})
			continue
		}
		if err != nil {
			return results, err
		}
		r, err := Fetch(ctx, s, actor, api, in, now)
		if err != nil {
			return results, fmt.Errorf("%s: %w", in, err)
		}
		results = append(results, r)
		refreshed = changed() || refreshed
	}
	if refreshed {
		if err := SaveCredentials(f, c); err != nil {
			return results, err
		}
	}
	return results, nil
}
