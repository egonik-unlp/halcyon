// Package push sends the dashboard projection to the companion (spec companion-site "Push by store
// revision", design D23), ported from project-cover-letter's push.ts.
//
// A push sends only what changed since the last one: files the companion does not hold, parts whose
// content changed (plan.go), then the manifest. When the store revision is the one already pushed, or
// the projection comes out the same, nothing is sent. It runs from three places: the Claude Code Stop
// hook (`halcyon push --if-changed`), the local web server after the revision settles, and the end of
// each batch run.
//
// The URL and the token live in .halcyon/secrets.json (D15), never in the store; what was last sent
// is in .halcyon/push.json. The package reaches the store only through the projection (D13).
package push

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"halcyon/internal/projection"
	"halcyon/internal/secrets"
)

// Source is what a push reads; projection.Companion is the real one.
type Source interface {
	Revision(ctx context.Context) (int64, error)
	Dashboard(now time.Time) (*projection.Dashboard, error)
	File(ref projection.FileRef) ([]byte, error)
}

// Config is where the companion is and the token its push routes take.
type Config struct {
	URL   string `json:"url"`
	Token string `json:"token"`
}

// MinToken is the shortest token the companion accepts.
const MinToken = 32

// LoadConfig reads the "push" section of .halcyon/secrets.json. ok is false when no URL is set:
// pushing is off. (No environment override: a test store or a second checkout must never push to the
// owner's companion because of a variable left in the shell.)
func LoadConfig(root string) (cfg Config, ok bool, err error) {
	f, err := secrets.Load(root)
	if err != nil {
		return cfg, false, err
	}
	if _, err := f.Get("push", &cfg); err != nil {
		return cfg, false, fmt.Errorf("%s, push: %w", secrets.Path(root), err)
	}
	if cfg.URL == "" {
		return cfg, false, nil
	}
	if cfg.URL, err = CheckURL(cfg.URL); err != nil {
		return cfg, false, err
	}
	if len(cfg.Token) < MinToken {
		return cfg, false, fmt.Errorf("the push token in %s is missing or shorter than %d characters (run `halcyon push setup`)", secrets.Path(root), MinToken)
	}
	return cfg, true, nil
}

// SaveConfig writes the "push" section of .halcyon/secrets.json.
func SaveConfig(root string, cfg Config) error {
	f, err := secrets.Load(root)
	if err != nil {
		return err
	}
	if err := f.Set("push", cfg); err != nil {
		return err
	}
	return f.Save()
}

// CheckURL accepts the companion's origin: https, or http on this machine (wrangler dev). It returns
// it without a trailing slash.
func CheckURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("push URL %q: expected https://host", raw)
	}
	local := u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1"
	if u.Scheme != "https" && !(u.Scheme == "http" && local) {
		return "", fmt.Errorf("push URL %q: the token and the data go over https only (http is for localhost)", raw)
	}
	if (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return "", fmt.Errorf("push URL %q: give only the origin, https://host", raw)
	}
	return u.Scheme + "://" + u.Host, nil
}

// NewToken is a fresh push token: 32 random bytes, hex.
func NewToken() string {
	b := make([]byte, 32)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// ── what was sent ──────────────────────────────────────────────────────────

// Record is .halcyon/push.json: what the companion at URL got last.
type Record struct {
	URL string `json:"url"`
	// Revision is the store revision last pushed, or found to need no push.
	Revision int64 `json:"revision"`
	// Shown is the revision the companion's dashboard was built from: the last push that sent
	// something. Revision moves past it when a later store change leaves the dashboard as it was.
	Shown     int64  `json:"shown,omitempty"`
	PushedAt  string `json:"pushedAt,omitempty"`
	CheckedAt string `json:"checkedAt,omitempty"`
	Head      string `json:"head"`
	// Applications and Candidates are the parts of the last manifest: the companion keeps them.
	Applications []string          `json:"applications"`
	Candidates   []string          `json:"candidates"`
	Apps         map[string]string `json:"apps"`
	Files        []string          `json:"files"`
}

func recordPath(root string) string { return filepath.Join(root, ".halcyon", "push.json") }

// ReadRecord reads .halcyon/push.json; a missing or unreadable one is empty.
func ReadRecord(root string) Record {
	var r Record
	if b, err := os.ReadFile(recordPath(root)); err == nil {
		if json.Unmarshal(b, &r) != nil {
			r = Record{}
		}
	}
	return r
}

func writeRecord(root string, r Record) error {
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	tmp := recordPath(root) + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, recordPath(root))
}

// ── push ───────────────────────────────────────────────────────────────────

// Options shape one push.
type Options struct {
	// IfChanged skips all work when the store revision is the one last pushed (the Stop hook).
	IfChanged bool
	// DryRun builds and compares, and says what would be sent; it touches neither the network nor
	// the record.
	DryRun bool
	// Full asks the companion what it holds instead of trusting the record, and sends the manifest
	// even when nothing changed.
	Full bool
	// Wait waits for a push already running instead of returning "busy".
	Wait bool
	Now  func() time.Time
	HTTP *http.Client
}

// Status is how a push ended.
type Status string

const (
	Unconfigured Status = "unconfigured" // no push URL: pushing is off
	Quiet        Status = "quiet"        // IfChanged and the revision was already pushed
	Busy         Status = "busy"         // another push is running
	Unchanged    Status = "unchanged"    // the projection is what was last sent: no request
	Pushed       Status = "pushed"
	WouldPush    Status = "would-push" // DryRun
)

// Result is what a push did.
type Result struct {
	Status      Status `json:"status"`
	Revision    int64  `json:"revision,omitempty"`
	ChangedApps int    `json:"changedApps"`
	Parts       int    `json:"parts"`
	Files       int    `json:"files"`
	Bytes       int64  `json:"bytes"`
	// Resynced: the companion lacked something the record said it held, so the push asked it
	// what it holds and sent again.
	Resynced bool `json:"resynced,omitempty"`
}

// Line is the one line the hook and the server print, or "" for a push that sent nothing.
func (r *Result) Line() string {
	switch r.Status {
	case Pushed, WouldPush:
		what := "dashboard updated"
		if r.ChangedApps > 0 {
			what = fmt.Sprintf("%d application%s changed", r.ChangedApps, plural(r.ChangedApps))
		}
		verb := "pushed"
		if r.Status == WouldPush {
			verb = "would push"
		}
		return fmt.Sprintf("%s · %s · %d part%s, %d file%s, %d KiB", verb, what, r.Parts, plural(r.Parts), r.Files, plural(r.Files), (r.Bytes+1023)/1024)
	}
	return ""
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// ErrBusy is another push holding the lock.
var ErrBusy = errors.New("another push is running")

// Push sends the dashboard if it changed since the last push.
func Push(ctx context.Context, root string, src Source, opts Options) (*Result, error) {
	cfg, ok, err := LoadConfig(root)
	if err != nil {
		return nil, err
	}
	if !ok {
		return &Result{Status: Unconfigured}, nil
	}
	if !opts.DryRun {
		unlock, err := lock(root, opts.Wait)
		if errors.Is(err, ErrBusy) {
			return &Result{Status: Busy}, nil
		}
		if err != nil {
			return nil, err
		}
		defer unlock()
	}
	now := time.Now
	if opts.Now != nil {
		now = opts.Now
	}

	rec := ReadRecord(root)
	if rec.URL != cfg.URL {
		rec = Record{URL: cfg.URL} // another companion: it holds nothing we know of
	}
	rev, err := src.Revision(ctx)
	if err != nil {
		return nil, err
	}
	if opts.IfChanged && !opts.Full && rec.Revision == rev && rec.Head != "" {
		return &Result{Status: Quiet, Revision: rev}, nil
	}
	d, err := src.Dashboard(now())
	if err != nil {
		return nil, err
	}
	d.Revision = rev
	p, err := makePlan(d)
	if err != nil {
		return nil, err
	}
	res := &Result{Revision: rev, ChangedApps: changed(rec.Apps, p.apps)}

	if !opts.Full && rec.Head == p.headKey && slices.Equal(rec.Applications, p.manifest.Applications) && slices.Equal(rec.Candidates, p.manifest.Candidates) {
		res.Status = Unchanged
		if !opts.DryRun {
			rec.Revision, rec.CheckedAt = rev, stamp(now())
			if err := writeRecord(root, rec); err != nil {
				return nil, err
			}
		}
		return res, nil
	}
	if opts.DryRun {
		res.Status = WouldPush
		missing(p, set(rec.Files), set(append(rec.Applications, rec.Candidates...)), res)
		return res, nil
	}

	c := newClient(cfg, opts.HTTP)
	files, err := send(ctx, c, src, p, rec, opts.Full, res)
	if errors.Is(err, errStale) && !opts.Full {
		*res = Result{Revision: rev, ChangedApps: res.ChangedApps, Resynced: true}
		files, err = send(ctx, c, src, p, rec, true, res)
	}
	if err != nil {
		return nil, err
	}
	res.Status = Pushed
	at := stamp(now())
	if err := writeRecord(root, Record{
		URL: cfg.URL, Revision: rev, Shown: rev, PushedAt: at, CheckedAt: at, Head: p.headKey,
		Applications: p.manifest.Applications, Candidates: p.manifest.Candidates, Apps: p.apps, Files: files,
	}); err != nil {
		return nil, err
	}
	return res, nil
}

// send uploads what the companion lacks, then the manifest, and returns the files it now holds. With
// full it asks the companion what it holds; otherwise it takes the record's word.
func send(ctx context.Context, c *client, src Source, p *plan, rec Record, full bool, res *Result) ([]string, error) {
	heldFiles, heldParts := set(rec.Files), set(append(rec.Applications, rec.Candidates...))
	if full {
		h, err := c.held(ctx)
		if err != nil {
			return nil, err
		}
		heldFiles, heldParts = set(h.Files), set(h.Parts)
	}
	missing(p, heldFiles, heldParts, res)
	// Files first, then parts, then the manifest: the companion refuses anything that names what it
	// does not hold yet.
	for _, sha := range sortedKeys(p.files) {
		if heldFiles[sha] {
			continue
		}
		ref := p.files[sha]
		b, err := src.File(ref)
		if err != nil {
			return nil, err
		}
		if got := sha256.Sum256(b); hex.EncodeToString(got[:]) != sha {
			return nil, fmt.Errorf("file %s does not match its hash", sha)
		}
		if err := c.put(ctx, "/api/push/file/"+sha, ref.Type, b); err != nil {
			return nil, err
		}
		heldFiles[sha] = true
	}
	for _, pt := range p.parts {
		if heldParts[pt.SHA] {
			continue
		}
		if err := c.put(ctx, "/api/push/part/"+pt.SHA+"?of="+pt.Kind, "application/json", pt.Body); err != nil {
			return nil, err
		}
	}
	m, err := json.Marshal(p.manifest)
	if err != nil {
		return nil, err
	}
	if err := c.put(ctx, "/api/push/state", "application/json", m); err != nil {
		return nil, err
	}
	return sortedKeys(heldFiles), nil
}

// missing counts into res what a push sends given what the companion holds.
func missing(p *plan, heldFiles, heldParts map[string]bool, res *Result) {
	res.Parts, res.Files, res.Bytes = 0, 0, 0
	for sha, ref := range p.files {
		if !heldFiles[sha] {
			res.Files++
			res.Bytes += ref.Size
		}
	}
	for _, pt := range p.parts {
		if !heldParts[pt.SHA] {
			res.Parts++
			res.Bytes += int64(len(pt.Body))
		}
	}
}

// changed counts applications added, changed or gone.
func changed(before, after map[string]string) int {
	n := 0
	for id, h := range after {
		if before[id] != h {
			n++
		}
	}
	for id := range before {
		if _, ok := after[id]; !ok {
			n++
		}
	}
	return n
}

func set(list []string) map[string]bool {
	m := make(map[string]bool, len(list))
	for _, s := range list {
		m[s] = true
	}
	return m
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// ── invite ─────────────────────────────────────────────────────────────────

// Invitation is a one-time link to create, or renew, a companion account.
type Invitation struct {
	Link      string `json:"link"`
	ExpiresAt string `json:"expiresAt"`
}

// Invite makes a one-time code and sends the companion its SHA-256; the code itself stays here, in
// the link.
func Invite(ctx context.Context, root string, hc *http.Client) (*Invitation, error) {
	cfg, ok, err := LoadConfig(root)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New("the companion is not set up: run `halcyon push setup URL` first")
	}
	b := make([]byte, 24)
	rand.Read(b)
	code := base64.RawURLEncoding.EncodeToString(b)
	h := sha256.Sum256([]byte(code))
	body, _ := json.Marshal(map[string]string{"hash": hex.EncodeToString(h[:])})
	out, err := newClient(cfg, hc).do(ctx, http.MethodPut, "/api/push/invite", "application/json", body)
	if err != nil {
		return nil, err
	}
	var r struct {
		ExpiresAt string `json:"expiresAt"`
	}
	json.Unmarshal(out, &r)
	return &Invitation{Link: cfg.URL + "/invite#" + code, ExpiresAt: r.ExpiresAt}, nil
}
