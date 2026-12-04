// Package search holds candidates (postings a search found, each decided by the owner), the fit gate and
// the standing answers (spec job-search). Candidates are a port of project-cover-letter's
// candidates.ts onto the store.
package search

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"

	"halcyon/internal/apps"
	"halcyon/internal/canonical"
	"halcyon/internal/store"
)

// States of a candidate. It stays `new` until the owner approves or dismisses it.
var States = []string{"new", "approved", "dismissed", "applied"}

// WorkModes of a posting.
var WorkModes = []string{"remote", "hybrid", "onsite", "unknown"}

// Source is one place a posting was found.
type Source struct {
	Site   string `json:"site"`
	URL    string `json:"url"`
	SeenAt string `json:"seenAt"`
}

// Details is what the owner needs to decide without opening the posting; every field is optional.
type Details struct {
	Summary      string   `json:"summary,omitempty"`
	Seniority    string   `json:"seniority,omitempty"`
	Salary       string   `json:"salary,omitempty"`
	Stack        []string `json:"stack,omitempty"`
	Requirements []string `json:"requirements,omitempty"`
	Matches      []string `json:"matches,omitempty"`
	Concerns     []string `json:"concerns,omitempty"`
	Suggestion   string   `json:"suggestion,omitempty"` // apply | maybe | skip: Claude's read; the owner still decides
	ReadOn       string   `json:"readOn,omitempty"`     // when the full posting was read
}

// Candidate is a posting a search found.
type Candidate struct {
	ID          string   `json:"id"`
	State       string   `json:"state"`
	Sources     []Source `json:"sources"`
	Company     string   `json:"company"`
	Role        string   `json:"role"`
	Location    string   `json:"location"`
	WorkMode    string   `json:"workMode"`
	PostingText string   `json:"postingText"`
	FitNote     string   `json:"fitNote"` // the fit gate's verdict: "no flags" or the flags it raised
	Reason      string   `json:"reason,omitempty"`
	AppID       string   `json:"appId,omitempty"`
	FirstSeen   string   `json:"firstSeen"`
	DecidedAt   string   `json:"decidedAt,omitempty"`
	Details
}

// HasDetails reports whether the posting itself was read and summarised, not just its result line.
func (c *Candidate) HasDetails() bool { return c.ReadOn != "" && c.Summary != "" }

func (d Details) validate() error {
	limits := []struct {
		name string
		v    string
		max  int
	}{{"summary", d.Summary, 800}, {"seniority", d.Seniority, 60}, {"salary", d.Salary, 120}}
	for _, l := range limits {
		if len([]rune(l.v)) > l.max {
			return fmt.Errorf("%s is longer than %d characters", l.name, l.max)
		}
	}
	lists := []struct {
		name      string
		v         []string
		max, each int
	}{{"stack", d.Stack, 20, 40}, {"requirements", d.Requirements, 12, 160}, {"matches", d.Matches, 8, 160}, {"concerns", d.Concerns, 8, 160}}
	for _, l := range lists {
		if len(l.v) > l.max {
			return fmt.Errorf("%s has more than %d items", l.name, l.max)
		}
		for _, x := range l.v {
			if strings.TrimSpace(x) == "" || len([]rune(x)) > l.each {
				return fmt.Errorf("%s items are 1 to %d characters", l.name, l.each)
			}
		}
	}
	if d.Suggestion != "" && !slices.Contains([]string{"apply", "maybe", "skip"}, d.Suggestion) {
		return fmt.Errorf("suggestion is apply, maybe or skip, got %q", d.Suggestion)
	}
	if d.ReadOn != "" {
		if _, err := time.Parse("2006-01-02", d.ReadOn); err != nil {
			return fmt.Errorf("readOn is YYYY-MM-DD, got %q", d.ReadOn)
		}
	}
	return nil
}

// ErrNotFound is an unknown candidate.
var ErrNotFound = errors.New("no such candidate")

const candColumns = `id, state, company, role, application_id, first_seen, decided_at, dismiss_reason, data_json`

func scanCandidate(r interface{ Scan(...any) error }) (*Candidate, error) {
	c := &Candidate{}
	var data string
	if err := r.Scan(&c.ID, &c.State, &c.Company, &c.Role, &c.AppID, &c.FirstSeen, &c.DecidedAt, &c.Reason, &data); err != nil {
		return nil, err
	}
	// data_json holds only what has no column (sources, posting, details), so decoding it last cannot
	// override a column.
	if err := json.Unmarshal([]byte(data), c); err != nil {
		return nil, fmt.Errorf("candidate %s: %w", c.ID, err)
	}
	return c, nil
}

// Get reads one candidate.
func Get(q store.Queryer, id string) (*Candidate, error) {
	row := q.QueryRow(`SELECT `+candColumns+` FROM candidates WHERE id = ?`, id)
	c, err := scanCandidate(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	return c, err
}

// List reads candidates in the order they were found, optionally only those in one state.
func List(q store.Queryer, state string) ([]*Candidate, error) {
	query := `SELECT ` + candColumns + ` FROM candidates`
	var args []any
	if state != "" {
		query += ` WHERE state = ?`
		args = append(args, state)
	}
	rows, err := q.Query(query+` ORDER BY first_seen, id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Candidate{}
	for rows.Next() {
		c, err := scanCandidate(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func save(tx *store.Tx, c *Candidate) error {
	if !slices.Contains(States, c.State) {
		return fmt.Errorf("unknown candidate state %q", c.State)
	}
	if c.State == "dismissed" && strings.TrimSpace(c.Reason) == "" {
		return errors.New("a dismissed candidate needs a reason")
	}
	if len(c.Sources) == 0 {
		return errors.New("a candidate needs a source")
	}
	if c.WorkMode == "" {
		c.WorkMode = "unknown"
	}
	if !slices.Contains(WorkModes, c.WorkMode) {
		return fmt.Errorf("work mode is remote, hybrid, onsite or unknown, got %q", c.WorkMode)
	}
	if err := c.Details.validate(); err != nil {
		return err
	}
	data := map[string]any{
		"sources": c.Sources, "location": c.Location, "workMode": c.WorkMode, "postingText": c.PostingText, "fitNote": c.FitNote,
	}
	var details map[string]any
	b, _ := json.Marshal(c.Details)
	_ = json.Unmarshal(b, &details)
	for k, v := range details {
		data[k] = v
	}
	b, _ = json.Marshal(data)
	generic, err := canonical.Decode(b)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO candidates (`+candColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET state = excluded.state, company = excluded.company, role = excluded.role,
		  application_id = excluded.application_id, first_seen = excluded.first_seen, decided_at = excluded.decided_at,
		  dismiss_reason = excluded.dismiss_reason, data_json = excluded.data_json`,
		c.ID, c.State, c.Company, c.Role, c.AppID, c.FirstSeen, c.DecidedAt, c.Reason, canonical.String(generic)); err != nil {
		return err
	}
	tx.Touch("candidate:" + c.ID)
	return nil
}

// Approve marks a candidate as one the owner wants to apply to.
func Approve(tx *store.Tx, id string) (*Candidate, error) {
	c, err := Get(tx, id)
	if err != nil {
		return nil, err
	}
	if c.State == "applied" {
		return nil, fmt.Errorf("candidate %s was already applied to (%s)", id, c.AppID)
	}
	c.State, c.Reason, c.DecidedAt = "approved", "", store.Timestamp(tx.Now())
	return c, save(tx, c)
}

var spacesRe = regexp.MustCompile(`\s+`)

// Dismiss sets a candidate aside, with the short reason the search learns from.
func Dismiss(tx *store.Tx, id, reason string) (*Candidate, error) {
	text := strings.TrimSpace(spacesRe.ReplaceAllString(reason, " "))
	if text == "" {
		return nil, errors.New("dismissing needs a short reason")
	}
	if len([]rune(text)) > 200 {
		return nil, errors.New("keep the reason under 200 characters")
	}
	c, err := Get(tx, id)
	if err != nil {
		return nil, err
	}
	if c.State == "applied" {
		return nil, fmt.Errorf("candidate %s was already applied to (%s)", id, c.AppID)
	}
	c.State, c.Reason, c.DecidedAt = "dismissed", text, store.Timestamp(tx.Now())
	return c, save(tx, c)
}

// ReadyToApply explains why a candidate cannot be applied to yet, or returns nil.
func ReadyToApply(c *Candidate) error {
	switch c.State {
	case "approved":
		return nil
	case "new":
		return fmt.Errorf("candidate %s is still new: approve or dismiss it first", c.ID)
	case "applied":
		return fmt.Errorf("candidate %s was already applied to (%s)", c.ID, c.AppID)
	default:
		return fmt.Errorf("candidate %s was dismissed (%s)", c.ID, c.Reason)
	}
}

// Link records that an approved candidate became an application.
func Link(tx *store.Tx, id, appID string) (*Candidate, error) {
	c, err := Get(tx, id)
	if err != nil {
		return nil, err
	}
	if err := ReadyToApply(c); err != nil {
		return nil, err
	}
	if _, err := apps.Get(tx, appID); err != nil {
		return nil, err
	}
	c.State, c.AppID = "applied", appID
	return c, save(tx, c)
}

// ── intake: normalisation and duplicates ────────────────────────────────────

var (
	trackingRe    = regexp.MustCompile(`(?i)^(utm_.*|trk.*|refid|trackingid|ref|src|source|lipi|eBP|recommendedFlavor|originalSubdomain|position|pageNum|origin|gh_src|lever-source.*|lever-origin)$`)
	linkedinSubRe = regexp.MustCompile(`^[a-z]{2}\.linkedin\.com$`)
	linkedinJobRe = regexp.MustCompile(`/jobs/view/(?:[^/]*-)?(\d+)`)
	marksRe       = regexp.MustCompile(`\p{Mn}+`)
	nonAlnumRe    = regexp.MustCompile(`[^a-z0-9]+`)
)

// NormalizeURL is a canonical form of a posting URL, so the same posting found twice compares equal:
// lower-case host without `www.`, no fragment, no trailing slash, no tracking parameters; a LinkedIn
// search URL with `currentJobId` becomes the posting's own /jobs/view/<id>.
func NormalizeURL(raw string) string {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return strings.ToLower(raw)
	}
	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	host = linkedinSubRe.ReplaceAllString(host, "linkedin.com")
	q := u.Query()
	if host == "linkedin.com" {
		id := q.Get("currentJobId")
		if id == "" {
			if m := linkedinJobRe.FindStringSubmatch(u.Path); m != nil {
				id = m[1]
			}
		}
		if id != "" {
			return "https://linkedin.com/jobs/view/" + id
		}
	}
	keep := url.Values{}
	for k, vs := range q {
		if trackingRe.MatchString(k) || k == "currentJobId" {
			continue
		}
		keep[k] = vs
	}
	query := ""
	if len(keep) > 0 {
		query = "?" + keep.Encode()
	}
	return "https://" + host + strings.TrimRight(u.EscapedPath(), "/") + query
}

func slug(text string) string {
	s := marksRe.ReplaceAllString(norm.NFKD.String(text), "")
	return strings.Trim(nonAlnumRe.ReplaceAllString(strings.ToLower(s), "-"), "-")
}

// PostingKey compares company and role loosely: "Mercado Libre|Sr. Data Engineer" equals
// "mercadolibre|sr-data-engineer".
func PostingKey(company, role string) string {
	return strings.ReplaceAll(slug(company), "-", "") + "|" + slug(role)
}

// Posting is one posting a search found.
type Posting struct {
	Site        string `json:"site"`
	URL         string `json:"url"`
	Company     string `json:"company"`
	Role        string `json:"role"`
	Location    string `json:"location"`
	WorkMode    string `json:"workMode"`
	PostingText string `json:"postingText"`
	FitNote     string `json:"fitNote"`
	Details
}

// Outcome is what intake did with one posting: added, merged into an open candidate, known (already
// a candidate), or already applied.
type Outcome struct {
	Result  string `json:"result"`
	ID      string `json:"id,omitempty"`
	AppID   string `json:"appId,omitempty"`
	State   string `json:"state,omitempty"`
	Site    string `json:"site,omitempty"`
	Company string `json:"company"`
	Role    string `json:"role"`
}

// MergeWindow is how far back the same company and role count as the same job.
const MergeWindow = 60 * 24 * time.Hour

func newID(tx *store.Tx, company, role string) (string, error) {
	base := slug(company) + "-" + slug(role)
	if len(base) > 60 {
		base = base[:60]
	}
	base = strings.TrimRight(base, "-")
	if base == "" {
		base = "posting"
	}
	id := base
	for n := 2; ; n++ {
		var one int
		err := tx.QueryRow(`SELECT 1 FROM candidates WHERE id = ?`, id).Scan(&one)
		if errors.Is(err, sql.ErrNoRows) {
			return id, nil
		} else if err != nil {
			return "", err
		}
		id = fmt.Sprintf("%s-%d", base, n)
	}
}

func parseTime(s string) time.Time {
	for _, layout := range []string{time.RFC3339, "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

// Add stores postings a search found. Each is matched, in order, against every candidate's and
// application's URL (a known posting is reported, not re-added), then against company and role from
// the last 60 days (the same job on another site is merged into an open candidate as a second source,
// recorded on a decided one without showing it again, or reported as already applied); otherwise it
// becomes a new candidate. All postings are checked before any is stored.
func Add(tx *store.Tx, postings []Posting) ([]Outcome, error) {
	targets, err := LoadTargets(tx)
	if errors.Is(err, ErrNoTargets) {
		targets = nil
	} else if err != nil {
		return nil, err
	}
	postings = slices.Clone(postings)
	for i := range postings {
		p := &postings[i]
		if targets != nil {
			p.FitNote = MergeFit(p.FitNote, FitGate(targets, FitInput{Company: p.Company, Role: p.Role, Location: p.Location, WorkMode: p.WorkMode, Text: p.PostingText}))
		}
		if p.Site == "" || p.URL == "" || p.Company == "" || p.Role == "" || p.FitNote == "" {
			return nil, fmt.Errorf("posting %d needs site, url, company, role and fitNote", i+1)
		}
		if p.WorkMode != "" && !slices.Contains(WorkModes, p.WorkMode) {
			return nil, fmt.Errorf("posting %d: work mode is remote, hybrid, onsite or unknown", i+1)
		}
		if err := p.Details.validate(); err != nil {
			return nil, fmt.Errorf("posting %d: %w", i+1, err)
		}
	}
	candidates, err := List(tx, "")
	if err != nil {
		return nil, err
	}
	applications, err := apps.List(tx)
	if err != nil {
		return nil, err
	}
	now := tx.Now()
	since := now.Add(-MergeWindow)
	seenAt := now.UTC().Format("2006-01-02")
	out := []Outcome{}
	for _, p := range postings {
		u := NormalizeURL(p.URL)
		who := Outcome{Company: p.Company, Role: p.Role}
		if i := slices.IndexFunc(applications, func(a *apps.Application) bool { return a.Input.URL != "" && NormalizeURL(a.Input.URL) == u }); i >= 0 {
			who.Result, who.AppID = "already-applied", applications[i].ID
			out = append(out, who)
			continue
		}
		if i := slices.IndexFunc(candidates, func(c *Candidate) bool {
			return slices.ContainsFunc(c.Sources, func(s Source) bool { return NormalizeURL(s.URL) == u })
		}); i >= 0 {
			who.Result, who.ID, who.State = "known", candidates[i].ID, candidates[i].State
			out = append(out, who)
			continue
		}
		key := PostingKey(p.Company, p.Role)
		if i := slices.IndexFunc(applications, func(a *apps.Application) bool {
			return PostingKey(a.Company, a.Role) == key && !parseTime(a.CreatedAt).Before(since)
		}); i >= 0 {
			who.Result, who.AppID = "already-applied", applications[i].ID
			out = append(out, who)
			continue
		}
		var open, closed *Candidate
		for _, c := range candidates {
			if PostingKey(c.Company, c.Role) != key || parseTime(c.FirstSeen).Before(since) {
				continue
			}
			if (c.State == "new" || c.State == "approved") && open == nil {
				open = c
			} else if (c.State == "dismissed" || c.State == "applied") && closed == nil {
				closed = c
			}
		}
		src := Source{Site: p.Site, URL: p.URL, SeenAt: seenAt}
		switch {
		case open == nil && closed != nil:
			closed.Sources = append(closed.Sources, src)
			if err := save(tx, closed); err != nil {
				return nil, err
			}
			who.Result, who.ID, who.State = "known", closed.ID, closed.State
		case open != nil:
			open.Sources = append(open.Sources, src)
			if len(p.PostingText) > len(open.PostingText) {
				open.PostingText = p.PostingText
			}
			if open.ReadOn == "" && p.ReadOn != "" {
				open.Details = p.Details
			}
			if err := save(tx, open); err != nil {
				return nil, err
			}
			who.Result, who.ID, who.Site = "merged", open.ID, p.Site
		default:
			id, err := newID(tx, p.Company, p.Role)
			if err != nil {
				return nil, err
			}
			c := &Candidate{ID: id, State: "new", Sources: []Source{src}, Company: p.Company, Role: p.Role,
				Location: p.Location, WorkMode: p.WorkMode, PostingText: p.PostingText, FitNote: p.FitNote,
				FirstSeen: seenAt, Details: p.Details}
			if err := save(tx, c); err != nil {
				return nil, err
			}
			candidates = append(candidates, c)
			who.Result, who.ID = "added", id
		}
		out = append(out, who)
	}
	return out, nil
}

// Enrichment fills in a candidate after reading its posting: given fields replace stored ones.
type Enrichment struct {
	ID          string  `json:"id"`
	PostingText *string `json:"postingText,omitempty"`
	FitNote     *string `json:"fitNote,omitempty"`
	Location    *string `json:"location,omitempty"`
	WorkMode    *string `json:"workMode,omitempty"`
	Details
}

// Enrich updates details on existing candidates; state, sources and decisions are never touched. All
// entries are checked before any is written.
func Enrich(tx *store.Tx, entries []Enrichment) ([]*Candidate, error) {
	var updated []*Candidate
	for i, e := range entries {
		c, err := Get(tx, e.ID)
		if err != nil {
			return nil, fmt.Errorf("entry %d: %w", i+1, err)
		}
		if e.PostingText != nil {
			c.PostingText = *e.PostingText
		}
		if e.FitNote != nil {
			if strings.TrimSpace(*e.FitNote) == "" {
				return nil, fmt.Errorf("entry %d: fitNote cannot be empty", i+1)
			}
			c.FitNote = *e.FitNote
		}
		if e.Location != nil {
			c.Location = *e.Location
		}
		if e.WorkMode != nil {
			c.WorkMode = *e.WorkMode
		}
		mergeDetails(&c.Details, e.Details)
		if err := c.Details.validate(); err != nil {
			return nil, fmt.Errorf("entry %d: %w", i+1, err)
		}
		updated = append(updated, c)
	}
	for _, c := range updated {
		if err := save(tx, c); err != nil {
			return nil, err
		}
	}
	return updated, nil
}

func mergeDetails(dst *Details, src Details) {
	if src.Summary != "" {
		dst.Summary = src.Summary
	}
	if src.Seniority != "" {
		dst.Seniority = src.Seniority
	}
	if src.Salary != "" {
		dst.Salary = src.Salary
	}
	if src.Stack != nil {
		dst.Stack = src.Stack
	}
	if src.Requirements != nil {
		dst.Requirements = src.Requirements
	}
	if src.Matches != nil {
		dst.Matches = src.Matches
	}
	if src.Concerns != nil {
		dst.Concerns = src.Concerns
	}
	if src.Suggestion != "" {
		dst.Suggestion = src.Suggestion
	}
	if src.ReadOn != "" {
		dst.ReadOn = src.ReadOn
	}
}

// Split undoes a wrong merge: one source moves out into a new candidate of its own.
func Split(tx *store.Tx, id, rawURL string) (from, to *Candidate, err error) {
	c, err := Get(tx, id)
	if err != nil {
		return nil, nil, err
	}
	target := NormalizeURL(rawURL)
	i := slices.IndexFunc(c.Sources, func(s Source) bool { return NormalizeURL(s.URL) == target })
	if i < 0 {
		return nil, nil, fmt.Errorf("candidate %s has no source %s", id, rawURL)
	}
	if len(c.Sources) == 1 {
		return nil, nil, fmt.Errorf("candidate %s has only one source; nothing to split", id)
	}
	src := c.Sources[i]
	newID, err := newID(tx, c.Company, c.Role)
	if err != nil {
		return nil, nil, err
	}
	n := *c
	n.ID, n.State, n.Sources, n.FirstSeen, n.Reason, n.AppID, n.DecidedAt = newID, "new", []Source{src}, src.SeenAt, "", "", ""
	c.Sources = slices.Delete(slices.Clone(c.Sources), i, i+1)
	if err := save(tx, c); err != nil {
		return nil, nil, err
	}
	if err := save(tx, &n); err != nil {
		return nil, nil, err
	}
	return c, &n, nil
}

// Reason is one dismissal reason, normalised and counted.
type Reason struct {
	Reason     string   `json:"reason"`
	Count      int      `json:"count"`
	Candidates []string `json:"candidates"`
}

var nonWordRe = regexp.MustCompile(`[^\p{L}\p{N}]+`)

// DismissalReasons counts dismissal reasons, most frequent first, so the agent can propose changes to
// the search profile (which change only with the owner's agreement).
func DismissalReasons(q store.Queryer) ([]Reason, error) {
	cs, err := List(q, "dismissed")
	if err != nil {
		return nil, err
	}
	groups := map[string]*Reason{}
	var order []string
	for _, c := range cs {
		if c.Reason == "" {
			continue
		}
		key := strings.TrimSpace(nonWordRe.ReplaceAllString(strings.ToLower(c.Reason), " "))
		g, ok := groups[key]
		if !ok {
			g = &Reason{Reason: strings.TrimSpace(c.Reason)}
			groups[key] = g
			order = append(order, key)
		}
		g.Candidates = append(g.Candidates, c.ID)
	}
	out := []Reason{}
	for _, k := range order {
		g := groups[k]
		g.Count = len(g.Candidates)
		out = append(out, *g)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Reason < out[j].Reason
	})
	return out, nil
}
