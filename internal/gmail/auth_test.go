package gmail_test

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"halcyon/internal/gmail"
	"halcyon/internal/secrets"
)

// browser plays the owner's browser: it follows the consent URL straight back to halcyon's loopback
// redirect with a code.
func browser(t *testing.T, seen *string) func(string) {
	return func(consent string) {
		*seen = consent
		u, err := url.Parse(consent)
		if err != nil {
			t.Error(err)
			return
		}
		q := u.Query()
		go func() {
			resp, err := http.Get(q.Get("redirect_uri") + "?code=the-code&state=" + url.QueryEscape(q.Get("state")))
			if err == nil {
				resp.Body.Close()
			}
		}()
	}
}

func exchange(_ context.Context, _ *oauth2.Config, code, verifier string) (*oauth2.Token, error) {
	if code != "the-code" || verifier == "" {
		return nil, os.ErrInvalid
	}
	return &oauth2.Token{AccessToken: "at", RefreshToken: "rt", Expiry: time.Now().Add(time.Hour)}, nil
}

func TestAuthorizeLoopback(t *testing.T) {
	f, srv := newFake(t)
	creds := &gmail.Credentials{ClientID: "id", ClientSecret: "secret", Accounts: map[string]*gmail.Account{}, Blocked: []string{"work.example"}}
	var consent string
	fl := &gmail.Flow{Creds: creds, Base: srv.URL, Show: browser(t, &consent), Exchange: exchange, Timeout: 5 * time.Second}
	acc, err := fl.Authorize(context.Background(), "u/1", "")
	if err != nil {
		t.Fatal(err)
	}
	if acc.Address != f.address || acc.Token.RefreshToken != "rt" {
		t.Fatalf("%+v", acc)
	}
	for _, want := range []string{"access_type=offline", "code_challenge_method=S256", "redirect_uri=http%3A%2F%2F127.0.0.1%3A",
		url.QueryEscape("https://www.googleapis.com/auth/gmail.readonly")} {
		if !strings.Contains(consent, want) {
			t.Errorf("consent URL lacks %s: %s", want, consent)
		}
	}
	// The work account, or another account than the inbox's, is refused and nothing is returned.
	f.address = "x@work.example"
	if acc, err := fl.Authorize(context.Background(), "u/2", ""); err == nil || acc != nil {
		t.Fatal("authorized the work account")
	}
	f.address = "other@example.com"
	if _, err := fl.Authorize(context.Background(), "u/1", "candidate@example.com"); err == nil {
		t.Fatal("authorized another account for the inbox")
	}
}

// Tokens live in .halcyon/secrets.json with mode 0600; a file others can read is refused.
func TestSecretsFile(t *testing.T) {
	root := t.TempDir()
	f, c, err := gmail.LoadCredentials(root)
	if err != nil {
		t.Fatal(err)
	}
	c.ClientID, c.ClientSecret = "id", "secret"
	c.Accounts["u/1"] = &gmail.Account{Address: "a@example.com", Token: &oauth2.Token{RefreshToken: "rt"}}
	if err := gmail.SaveCredentials(f, c); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(secrets.Path(root))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v %v", info.Mode(), err)
	}
	_, c2, err := gmail.LoadCredentials(root)
	if err != nil || c2.Accounts["u/1"].Token.RefreshToken != "rt" {
		t.Fatalf("%+v %v", c2, err)
	}
	if err := os.Chmod(secrets.Path(root), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := gmail.LoadCredentials(root); err == nil {
		t.Fatal("read a world-readable secrets file")
	}
	// The client from the environment is used but not written into the file.
	os.Chmod(secrets.Path(root), 0o600)
	t.Setenv("HALCYON_GMAIL_CLIENT_ID", "env-id")
	f, c, _ = gmail.LoadCredentials(root)
	if c.ClientID != "env-id" {
		t.Fatal(c.ClientID)
	}
	if err := gmail.SaveCredentials(f, c); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(root, ".halcyon", "secrets.json"))
	if strings.Contains(string(b), "env-id") {
		t.Fatal("the environment's client id was written to the file")
	}
}
