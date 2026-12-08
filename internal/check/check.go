// Package check is the rule that holds every output together (spec citation-check): each sentence about
// The owner in a letter, an adjusted CV summary or a form answer cites something in the store, or it is
// framing; and nothing sent discloses what it must not. It is project-cover-letter's `cl check`, over the
// store instead of a databank snapshot and files.
package check

import (
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"halcyon/internal/apps"
	"halcyon/internal/domain"
	"halcyon/internal/hints"
	"halcyon/internal/projection"
	"halcyon/internal/proposals"
	"halcyon/internal/reconcile"
	"halcyon/internal/render"
	"halcyon/internal/store"
	"halcyon/internal/views"
	"halcyon/internal/words"
)

// Problem is one failed rule.
type Problem struct {
	Rule    string `json:"rule"`
	Message string `json:"message"`
}

// Reminder is a cited hint's mustNotImply list: judgement calls for the review step, not decided here.
type Reminder struct {
	Hint         string   `json:"hint"`
	MustNotImply []string `json:"mustNotImply"`
}

// Result is the verdict on one artifact at one revision.
type Result struct {
	OK          bool       `json:"ok"`
	Artifact    string     `json:"artifact"`
	Application string     `json:"application"`
	Kind        string     `json:"kind"`
	Lang        string     `json:"lang"`
	Revision    int64      `json:"revision"`
	CheckedAt   string     `json:"checkedAt"`
	Problems    []Problem  `json:"problems"`
	Reminders   []Reminder `json:"reviewReminders"`
	Pages       int        `json:"pages,omitempty"`
	// baselines are the fingerprints of the records cited, kept on the first check after a write.
	baselines map[string]string
}

// Context is what a check reads besides the artifact: the working databank, the public projection (for
// tailored CVs), every hint and every proposal. Load it once to check many artifacts.
type Context struct {
	Data      *domain.CV
	records   map[string]any // the working databank as JSON, for citation lookup
	Public    *projection.PublicSet
	PublicErr error
	Hints     []*hints.Hint
	Proposals []*proposals.Proposal
	Built     *reconcile.Built
	Now       time.Time
}

// Load reads a check context from the store.
func Load(q store.Queryer, now time.Time) (*Context, error) {
	pub, working, built, err := projection.FromStore(q, now)
	c := &Context{Public: pub, PublicErr: err, Built: built, Now: now}
	if working == nil || working.Data == nil {
		if err == nil {
			err = fmt.Errorf("the databank does not validate")
		}
		return nil, fmt.Errorf("cannot check against the databank: %w", err)
	}
	c.Data = working.Data
	b, err := json.Marshal(working.Data)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &c.records); err != nil {
		return nil, err
	}
	if c.Hints, err = hints.All(q); err != nil {
		return nil, err
	}
	if c.Proposals, err = proposals.List(q, ""); err != nil {
		return nil, err
	}
	return c, nil
}

// Record looks a citation up in the working databank: `<collection>/<key>`, or a singleton's name
// (`profile`).
func (c *Context) Record(ref string) bool {
	_, _, ok := domain.FindRecord(c.records, ref)
	return ok
}

// Fingerprint is the cited record's current fingerprint (domain.RecordFingerprint).
func (c *Context) Fingerprint(ref string) (string, bool) {
	rec, coll, ok := domain.FindRecord(c.records, ref)
	if !ok {
		return "", false
	}
	return domain.RecordFingerprint(coll, rec), true
}

func (c *Context) hint(cite string) *hints.Hint {
	file, key, ok := hints.ParseRef(cite)
	if !ok {
		return nil
	}
	for _, h := range c.Hints {
		if h.File == file && h.Key == key {
			return h
		}
	}
	return nil
}

// Artifact checks one artifact of an application.
func (c *Context) Artifact(app *apps.Application, a *apps.Artifact) *Result {
	r := &Result{Artifact: a.ID, Application: app.ID, Kind: a.Kind, Lang: a.Lang, Revision: a.Revision,
		CheckedAt: store.Timestamp(c.Now), Problems: []Problem{}, Reminders: []Reminder{}, Pages: a.Pages}
	add := func(rule, format string, args ...any) {
		r.Problems = append(r.Problems, Problem{Rule: rule, Message: fmt.Sprintf(format, args...)})
	}
	switch a.Kind {
	case "letter", "answers":
		what := "the letter"
		if a.Kind == "answers" {
			what = "the answers"
		}
		c.claims(app, a.Claims, a.Body, what, true, r, add)
		for _, s := range Sentences(a.Body) {
			if IsFirstPerson(s, a.Lang) && !covered(s, a.Claims) {
				add("uncited-sentence", "%q speaks about the owner but has no claim entry (cite it, or declare it framing)", clip(s, 80))
			}
		}
		r.Problems = append(r.Problems, c.Disclosure(a.Body, app.ClientAllowances, what)...)
		if a.Kind == "letter" && a.Pages > 0 {
			if msg := render.OverBudget("the letter", a.Pages, render.LetterBudget); msg != "" {
				add("page-count", "%s", msg)
			}
		}
	case "cv":
		c.cv(app, a, r, add)
	default:
		add("artifact-kind", "%s is a %s; only letters, CVs and answers are checked", a.ID, a.Kind)
	}
	r.OK = len(r.Problems) == 0
	return r
}

// claims checks the claims of a text: each cites known, usable targets or is framing, and each is in
// the text.
func (c *Context) claims(app *apps.Application, cs []apps.Claim, text, what string, mustAppear bool, r *Result,
	add func(string, string, ...any)) {
	normText := normalize(text)
	reminders := map[string]bool{}
	for _, cl := range cs {
		label := fmt.Sprintf("%q", clip(cl.Text, 60))
		if mustAppear && !strings.Contains(normText, normalize(cl.Text)) {
			rule := "claim-not-in-text"
			if what == "the letter" {
				rule = "claim-not-in-letter" // the legacy name, so verdicts compare with cl check's
			}
			add(rule, "%s is in the claims but not in %s", label, what)
		}
		if cl.Framing {
			if len(cl.Cite) > 0 {
				add("framing-with-cite", "%s is marked framing but cites %s", label, strings.Join(cl.Cite, ", "))
			}
			continue
		}
		if len(cl.Cite) == 0 {
			add("cite-missing", "%s has no citation", label)
			continue
		}
		for _, cite := range cl.Cite {
			c.cite(app, cite, label, r, reminders, add)
		}
	}
}

func (c *Context) cite(app *apps.Application, cite, label string, r *Result, reminders map[string]bool, add func(string, string, ...any)) {
	if _, _, ok := hints.ParseRef(cite); ok {
		h := c.hint(cite)
		if h == nil {
			add("cite-unknown", "%s cites %s, which is not a hint", label, cite)
			return
		}
		if why := h.Unusable(); why != "" {
			add("hint-unusable", "%s cites %s, which is not usable (%s)", label, cite, why)
		}
		if len(h.MustNotImply) > 0 && !reminders[cite] {
			reminders[cite] = true
			r.Reminders = append(r.Reminders, Reminder{Hint: cite, MustNotImply: h.MustNotImply})
		}
		return
	}
	if ref, ok := strings.CutPrefix(cite, "proposal:"); ok {
		p, err := proposals.Resolve(c.Proposals, ref)
		switch {
		case err != nil:
			add("cite-unknown", "%s cites %s, which is not in the review queue", label, cite)
		case p.Status == "rejected":
			reason := ""
			if p.Reason != "" {
				reason = ": " + p.Reason
			}
			add("proposal-rejected", "%s cites %s, which was rejected%s", label, cite, reason)
		case p.Status != "accepted" && !c.allowed(app, p.ID):
			add("proposal-unreviewed", "%s cites %s (%s) without an allowance for this application", label, cite, p.Status)
		}
		return
	}
	fp, ok := c.Fingerprint(cite)
	if !ok {
		add("cite-unknown", "%s cites %s, which is not in the databank", label, cite)
		return
	}
	if r.baselines == nil {
		r.baselines = map[string]string{}
	}
	r.baselines[cite] = fp
}

func (c *Context) allowed(app *apps.Application, id string) bool {
	return slices.ContainsFunc(app.Unreviewed, func(u apps.Unreviewed) bool {
		p, err := proposals.Resolve(c.Proposals, u.Proposal)
		return err == nil && p.ID == id
	})
}

// cv checks a tailored CV: the selection against the databank and the base view (D17), the adjusted
// summary's citations, the disclosure rules over the summary (the body comes from the public
// projection), and the page budget.
func (c *Context) cv(app *apps.Application, a *apps.Artifact, r *Result, add func(string, string, ...any)) {
	sel, err := views.ParseSelection([]byte(a.Selection))
	if err != nil {
		add("selection-invalid", "%v", err)
		return
	}
	if c.Public == nil {
		add("databank", "the public projection does not build, so the CV cannot be checked: %v", c.PublicErr)
	} else {
		_, problems := projection.Tailored(c.Public, c.Data, projection.TailoredRequest{Key: strings.TrimPrefix(a.ID, app.ID+"/"),
			Selection: sel, Application: app.ID, Allowances: projection.Allowances{app.ID: app.ClientAllowances}})
		for _, p := range problems {
			add(p.Rule, "%s", p.Message)
		}
	}
	if s := sel.Summary; s != nil && strings.TrimSpace(s.Text) != "" {
		c.claims(app, []apps.Claim{{Text: s.Text, Cite: s.Cite}}, s.Text, "the summary", false, r, add)
		for _, p := range c.Disclosure(s.Text, app.ClientAllowances, "the summary") {
			if p.Rule != "private-client" { // projection.Tailored already reports it
				r.Problems = append(r.Problems, p)
			}
		}
	}
	if a.Pages > 0 {
		if msg := render.OverBudget("the CV", a.Pages, render.TailoredCVBudget); msg != "" {
			add("page-count", "%s", msg)
		}
	}
}

// Disclosure applies the disclosure rules to a text that will be sent: a generic-only contribution's
// client is never named and its specific details are never quoted; a private client is never named
// without an allowance for this application; no hint's mustNotSay term appears, unless it is an
// allowed client.
func (c *Context) Disclosure(text string, allowances []string, what string) []Problem {
	var out []Problem
	allowed := map[string]bool{}
	for _, a := range allowances {
		allowed[normalize(a)] = true
	}
	textShingles := map[string]bool{}
	for _, s := range words.Shingles(quotes(text), 5) {
		textShingles[s] = true
	}
	for _, ct := range c.Data.Contributions {
		var terms []string
		if ct.Client != nil {
			for _, t := range strings.FieldsFunc(*ct.Client, func(r rune) bool { return r == ';' || r == ',' }) {
				if t = strings.TrimSpace(t); t != "" {
					terms = append(terms, t)
				}
			}
		}
		switch {
		case domain.EffectiveDisclosure(ct.Disclosure, ct.ClientVisibility) == "generic-only":
			for _, t := range terms {
				if ContainsTerm(text, t) {
					out = append(out, Problem{"generic-only-client", fmt.Sprintf("%s names %q from generic-only contribution %s", what, t, ct.Key)})
				}
			}
			private := privateText(ct)
			specific := words.SpecificTokens(private)
			var overlap []string
			for _, s := range words.Shingles(quotes(private), 5) {
				if !textShingles[s] {
					continue
				}
				if slices.ContainsFunc(strings.Fields(s), func(w string) bool { return specific[w] }) {
					overlap = append(overlap, s)
				}
			}
			if len(overlap) > 0 {
				more := ""
				if len(overlap) > 1 {
					more = fmt.Sprintf(" (+%d more)", len(overlap)-1)
				}
				out = append(out, Problem{"generic-only-overlap", fmt.Sprintf("%s quotes generic-only contribution %s: %q%s", what, ct.Key, overlap[0], more)})
			}
		case ct.ClientVisibility == "private":
			for _, t := range terms {
				if !allowed[normalize(t)] && ContainsTerm(text, t) {
					out = append(out, Problem{"private-client", fmt.Sprintf("%s names private client %q (contribution %s) without an allowance for this application", what, t, ct.Key)})
				}
			}
		}
	}
	for _, h := range c.Hints {
		for _, t := range h.MustNotSay {
			if !allowed[normalize(t)] && ContainsTerm(text, t) {
				out = append(out, Problem{"must-not-say", fmt.Sprintf("%s contains %q (mustNotSay of %s)", what, t, h.Cite())})
			}
		}
	}
	return out
}

// privateText is what a generic-only contribution keeps to itself: its summary, outcomes and evidence.
func privateText(ct domain.Contribution) string {
	var parts []string
	for _, b := range append([]domain.Bilingual{ct.Summary}, ct.Outcomes...) {
		for _, l := range slices.Sorted(maps.Keys(b)) {
			parts = append(parts, b[l])
		}
	}
	parts = append(parts, ct.Evidence...)
	return strings.Join(parts, " \n ")
}

// Check runs the check on one artifact, from the store.
func Check(q store.Queryer, artifactID string, now time.Time) (*Result, error) {
	c, err := Load(q, now)
	if err != nil {
		return nil, err
	}
	return c.CheckID(q, artifactID)
}

// CheckID checks one artifact with an already loaded context.
func (c *Context) CheckID(q store.Queryer, artifactID string) (*Result, error) {
	a, err := apps.GetArtifact(q, artifactID)
	if err != nil {
		return nil, err
	}
	app, err := apps.Get(q, a.Application)
	if err != nil {
		return nil, err
	}
	return c.Artifact(app, a), nil
}

// Save keeps a result on the artifact it checked (what apps.ReadyBlocker reads) and, the first time
// the artifact is checked after it was written, what each cited record looked like (lint compares
// them later).
func Save(tx *store.Tx, r *Result) error {
	if err := apps.SaveCheck(tx, r.Artifact, r.Revision, r); err != nil {
		return err
	}
	var n int
	if err := tx.QueryRow(`SELECT count(*) FROM citation_baselines WHERE artifact_id = ?`, r.Artifact).Scan(&n); err != nil || n > 0 {
		return err
	}
	targets := make([]string, 0, len(r.baselines))
	for t := range r.baselines {
		targets = append(targets, t)
	}
	slices.Sort(targets)
	for _, t := range targets {
		if _, err := tx.Exec(`INSERT INTO citation_baselines (artifact_id, target, fingerprint, origin) VALUES (?, ?, ?, 'check')`,
			r.Artifact, t, r.baselines[t]); err != nil {
			return err
		}
	}
	return nil
}

// --- text helpers, ported from check.ts ---

var (
	quoteRe    = strings.NewReplacer("’", "'", "‘", "'", "`", "'", "´", "'", "“", `"`, "”", `"`)
	emphasisRe = regexp.MustCompile(`[*_#>]`)
	spaceRe    = regexp.MustCompile(`\s+`)
	paraRe     = regexp.MustCompile(`\n\s*\n`)
	markRe     = regexp.MustCompile(`[*_#]`)
)

func quotes(s string) string { return quoteRe.Replace(s) }

// normalize lower-cases a text and strips accents, markdown emphasis and extra whitespace, keeping
// punctuation: the form claims are matched against the text in.
func normalize(text string) string {
	d := norm.NFKD.String(text)
	var b strings.Builder
	for _, r := range d {
		if r < 0x300 || r > 0x36f {
			b.WriteRune(r)
		}
	}
	s := emphasisRe.ReplaceAllString(quotes(b.String()), "")
	return strings.TrimSpace(spaceRe.ReplaceAllString(strings.ToLower(s), " "))
}

// ContainsTerm reports whether a text contains a term as whole words, ignoring case, accents and
// punctuation ("AFALP's" contains "AFALP").
func ContainsTerm(text, term string) bool {
	t := strings.TrimSpace(words.Normalize(quotes(term)))
	if t == "" {
		return false
	}
	return strings.Contains(words.Normalize(quotes(text)), " "+t+" ")
}

// Sentences splits a Markdown text into sentences: blank lines are boundaries, and so is whitespace
// after . ! or ? when the next character is not a lower-case letter.
func Sentences(markdown string) []string {
	var out []string
	for _, para := range paraRe.Split(markdown, -1) {
		p := strings.TrimSpace(spaceRe.ReplaceAllString(para, " "))
		start := 0
		runes := []rune(p)
		for i := 1; i < len(runes)-1; i++ {
			if runes[i] == ' ' && strings.ContainsRune(".!?", runes[i-1]) && !(runes[i+1] >= 'a' && runes[i+1] <= 'z') {
				out = append(out, string(runes[start:i]))
				start = i + 1
			}
		}
		out = append(out, string(runes[start:]))
	}
	var clean []string
	for _, s := range out {
		if s = strings.TrimSpace(markRe.ReplaceAllString(s, "")); s != "" {
			clean = append(clean, s)
		}
	}
	return clean
}

var (
	enFirstPerson = regexp.MustCompile(`\b(i|i'm|i've|i'd|i'll|my|me|mine|myself)\b`)
	esFirstPerson = regexp.MustCompile(`(^|[^\p{L}])(yo|mi|mis|me|conmigo|mío|mía|míos|mías)($|[^\p{L}])`)
	esPreterite   = regexp.MustCompile(`\p{L}{2,}[éí]($|[^\p{L}])`)
	esNotVerbs    = map[string]bool{"qué": true, "café": true, "bebé": true, "porqué": true, "aquí": true, "allí": true, "así": true,
		"ahí": true, "rubí": true, "esquí": true, "tú": true, "sí": true, "mí": true, "ají": true, "maní": true, "colibrí": true,
		"frenesí": true, "jabalí": true, "iraní": true, "israelí": true, "marroquí": true, "baladí": true}
)

// IsFirstPerson reports whether a sentence speaks as the owner: a first-person pronoun or, in Spanish, a
// first-person preterite (trabajé, construí).
func IsFirstPerson(sentence, lang string) bool {
	lower := strings.ReplaceAll(strings.ReplaceAll(strings.ToLower(sentence), "’", "'"), "‘", "'")
	if lang == "en" {
		return enFirstPerson.MatchString(lower)
	}
	if esFirstPerson.MatchString(lower) {
		return true
	}
	for _, m := range esPreterite.FindAllString(lower, -1) {
		w := strings.TrimRightFunc(m, func(r rune) bool { return !unicode.IsLetter(r) })
		if !esNotVerbs[w] {
			return true
		}
	}
	return false
}

func covered(sentence string, cs []apps.Claim) bool {
	s := normalize(sentence)
	for _, c := range cs {
		t := normalize(c.Text)
		if strings.Contains(s, t) || strings.Contains(t, s) {
			return true
		}
	}
	return false
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
