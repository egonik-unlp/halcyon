// Package hints is letter-only material (spec letter-hints): a plain fact, a safe phrasing and explicit
// limits, entering through the review queue as a `hints` proposal. Only hints of an accepted proposal
// with no open question are offered to the agent or accepted as citations.
package hints

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"halcyon/internal/canonical"
	"halcyon/internal/store"
)

// Hint is one piece of letter material. Its id, the form letters cite, is "<file>#<key>".
type Hint struct {
	File         string   `json:"file"` // the hint file's id
	Key          string   `json:"key"`
	Proposal     string   `json:"proposal"`
	Fact         string   `json:"fact"`
	CanSay       string   `json:"canSay"`
	MustNotSay   []string `json:"mustNotSay"`   // literal terms no letter may contain: checked mechanically
	MustNotImply []string `json:"mustNotImply"` // meaning constraints: review reminders, confirmed one by one
	FitsWhen     []string `json:"fitsWhen"`
	Confidence   string   `json:"confidence"` // confirmed | inferred
	Evidence     []string `json:"evidence"`
	WhyNotOnCV   string   `json:"whyNotOnCv"`
	Status       string   `json:"status"`    // the proposal's: pending | needs-answer | accepted | rejected
	Questions    []string `json:"questions"` // the proposal's open questions
}

// ID is the hint's citation id, "<file>#<key>".
func (h *Hint) ID() string { return h.File + "#" + h.Key }

// Cite is the citation a letter uses for this hint.
func (h *Hint) Cite() string { return "hint:" + h.ID() }

// Unusable says why a hint cannot be offered or cited yet, or "" when it can.
func (h *Hint) Unusable() string {
	switch {
	case h.Status == "rejected":
		return "rejected"
	case h.Status == "needs-answer":
		return "needs an answer: " + orNone(h.Questions)
	case len(h.Questions) > 0:
		return "open question: " + orNone(h.Questions)
	case h.Status != "accepted":
		return "still " + h.Status + " review"
	}
	return ""
}

func orNone(qs []string) string {
	if len(qs) == 0 {
		return "(no question recorded)"
	}
	return strings.Join(qs, " / ")
}

// File is a hint file as proposed: project-cover-letter's inbox JSON.
type File struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Inbox struct {
		Received  string   `json:"received"`
		From      string   `json:"from"`
		Status    string   `json:"status"`
		Questions []string `json:"questions"`
		Answered  []string `json:"answered,omitempty"`
	} `json:"inbox"`
	WhyNotOnCV string `json:"whyNotOnCv"`
	Hints      []struct {
		Key          string   `json:"key"`
		Fact         string   `json:"fact"`
		CanSay       string   `json:"canSay"`
		MustNotSay   []string `json:"mustNotSay"`
		MustNotImply []string `json:"mustNotImply,omitempty"`
		FitsWhen     []string `json:"fitsWhen"`
		Confidence   string   `json:"confidence"`
		Evidence     []string `json:"evidence"`
	} `json:"hints"`
}

// Problem is one thing wrong with a hint file; a warning does not block the proposal.
type Problem struct {
	Path     string `json:"path"`
	Message  string `json:"message"`
	Severity string `json:"severity"` // error | warning
}

var descriptiveStart = regexp.MustCompile(`^(that|any|the|a|an|details?|dates?|anything|claims?|saying|names?|which|how|when|whether)\b`)

// LooksDescriptive reports whether a mustNotSay entry reads as a meaning constraint rather than a
// literal term ("any client name", "that they led the team"): those belong in mustNotImply.
func LooksDescriptive(entry string) bool {
	e := strings.TrimSpace(entry)
	return descriptiveStart.MatchString(e) || len(strings.Fields(e)) > 6
}

// outcomeRe spots a measurable outcome (a percentage, a multiplier, a count with a unit): a fact that
// belongs in the databank, not only in a hint.
var outcomeRe = regexp.MustCompile(`(?i)\b\d+([.,]\d+)?\s*(%|x\b|×|percent|por ciento|users|usuarios|clients|clientes|ms\b|hours|horas|days|días)`)

// Validate checks a hint file's shape and limits.
func Validate(f *File) []Problem {
	var ps []Problem
	errf := func(path, format string, args ...any) {
		ps = append(ps, Problem{path, fmt.Sprintf(format, args...), "error"})
	}
	if strings.TrimSpace(f.ID) == "" || strings.ContainsAny(f.ID, "#: ") {
		errf("id", "a hint file needs an id without spaces, '#' or ':'")
	}
	if strings.TrimSpace(f.Label) == "" {
		errf("label", "a hint file needs a label")
	}
	if strings.TrimSpace(f.WhyNotOnCV) == "" {
		errf("whyNotOnCv", "say why this is not on the CV")
	}
	if !slices.Contains([]string{"pending", "needs-answer", "accepted", "rejected"}, f.Inbox.Status) {
		errf("inbox.status", "status is pending, needs-answer, accepted or rejected")
	}
	if f.Inbox.Status == "needs-answer" && len(f.Inbox.Questions) == 0 {
		errf("inbox.status", "status needs-answer but no open questions")
	}
	if len(f.Hints) == 0 {
		errf("hints", "a hint file needs at least one hint")
	}
	keys := map[string]bool{}
	for i, h := range f.Hints {
		at := fmt.Sprintf("hints.%d", i)
		if strings.TrimSpace(h.Key) == "" || strings.ContainsAny(h.Key, "#: ") {
			errf(at+".key", "a hint needs a key without spaces, '#' or ':'")
		} else if keys[h.Key] {
			errf(at+".key", "duplicate key %s", h.Key)
		}
		keys[h.Key] = true
		if strings.TrimSpace(h.Fact) == "" {
			errf(at+".fact", "a hint needs a plain fact")
		}
		if strings.TrimSpace(h.CanSay) == "" {
			errf(at+".canSay", "a hint needs a safe phrasing (canSay)")
		}
		if h.Confidence != "confirmed" && h.Confidence != "inferred" {
			errf(at+".confidence", "confidence is confirmed or inferred")
		}
		for j, e := range h.MustNotSay {
			if strings.TrimSpace(e) == "" {
				errf(fmt.Sprintf("%s.mustNotSay.%d", at, j), "empty term")
			} else if LooksDescriptive(e) {
				errf(fmt.Sprintf("%s.mustNotSay.%d", at, j), "%q reads as a meaning constraint; move it to mustNotImply", e)
			}
		}
		if m := outcomeRe.FindString(h.Fact + " " + h.CanSay); m != "" {
			ps = append(ps, Problem{at + ".fact", fmt.Sprintf("%q reads as a measurable outcome: propose it to the databank and keep only the phrasing here", m), "warning"})
		}
	}
	return ps
}

func blocking(ps []Problem) []Problem {
	var out []Problem
	for _, p := range ps {
		if p.Severity == "error" {
			out = append(out, p)
		}
	}
	return out
}

// ErrInvalid is a hint file that does not validate.
var ErrInvalid = errors.New("invalid hint file")

func list(v []string) string {
	l := make([]any, len(v))
	for i, s := range v {
		l[i] = s
	}
	return canonical.String(l)
}

// Propose puts a hint file in the review queue as a `hints` proposal (status pending, whatever the
// file says): hints become usable only once the owner accepts the proposal. It returns the warnings.
func Propose(tx *store.Tx, raw []byte, path string) (string, []Problem, error) {
	var f File
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return "", nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if f.Inbox.Status == "" {
		f.Inbox.Status = "pending"
	}
	ps := Validate(&f)
	if b := blocking(ps); len(b) > 0 {
		var lines []string
		for _, p := range b {
			lines = append(lines, p.Path+": "+p.Message)
		}
		return "", ps, fmt.Errorf("%w:\n  %s", ErrInvalid, strings.Join(lines, "\n  "))
	}
	var taken string
	if err := tx.QueryRow(`SELECT proposal_id FROM hints WHERE key LIKE ? LIMIT 1`, f.ID+"#%").Scan(&taken); err == nil {
		return "", ps, fmt.Errorf("hint file %s is already in the queue (proposal %s)", f.ID, taken)
	} else if !errors.Is(err, sql.ErrNoRows) {
		return "", ps, err
	}
	doc, _, err := tx.Ingest(store.NewDocument{Kind: store.KindProposal, Bytes: raw, Path: path, Lang: "en", Label: f.Label, Mime: "application/json"})
	if err != nil {
		return "", ps, err
	}
	id := tx.Now().Format("2006-01-02") + "-" + f.ID
	status := "pending"
	if len(f.Inbox.Questions) > 0 {
		status = "needs-answer"
	}
	received := f.Inbox.Received
	if received == "" {
		received = tx.Now().Format("2006-01-02")
	}
	if _, err := tx.Exec(`INSERT INTO proposals (id, kind, status, document_id, label, received, origin, notes, questions_json, answered_json)
		VALUES (?, 'hints', ?, ?, ?, ?, ?, ?, ?, ?)`, id, status, doc.ID, f.Label, received, f.Inbox.From, f.WhyNotOnCV,
		list(f.Inbox.Questions), list(f.Inbox.Answered)); err != nil {
		return "", ps, err
	}
	for _, h := range f.Hints {
		if _, err := tx.Exec(`INSERT INTO hints (key, proposal_id, fact, can_say, must_not_say_json, must_not_imply_json, fits_when_json, confidence, evidence_json, why_not_on_cv)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, f.ID+"#"+h.Key, id, h.Fact, h.CanSay, list(h.MustNotSay), list(h.MustNotImply),
			list(h.FitsWhen), h.Confidence, list(h.Evidence), f.WhyNotOnCV); err != nil {
			return "", ps, err
		}
	}
	tx.Touch("proposal:" + id)
	tx.Detail("hint file %s proposed (%d hint(s))", f.ID, len(f.Hints))
	return id, ps, nil
}

const hintQuery = `SELECT h.key, h.proposal_id, h.fact, h.can_say, h.must_not_say_json, h.must_not_imply_json, h.fits_when_json,
	h.confidence, h.evidence_json, h.why_not_on_cv, p.status, p.questions_json
	FROM hints h JOIN proposals p ON p.id = h.proposal_id`

func decodeList(s string, dst *[]string) {
	_ = json.Unmarshal([]byte(s), dst)
	if *dst == nil {
		*dst = []string{}
	}
}

func scan(r interface{ Scan(...any) error }) (*Hint, error) {
	h := &Hint{}
	var id, mns, mni, fits, ev, qs string
	if err := r.Scan(&id, &h.Proposal, &h.Fact, &h.CanSay, &mns, &mni, &fits, &h.Confidence, &ev, &h.WhyNotOnCV, &h.Status, &qs); err != nil {
		return nil, err
	}
	h.File, h.Key, _ = strings.Cut(id, "#")
	decodeList(mns, &h.MustNotSay)
	decodeList(mni, &h.MustNotImply)
	decodeList(fits, &h.FitsWhen)
	decodeList(ev, &h.Evidence)
	decodeList(qs, &h.Questions)
	return h, nil
}

// All lists every hint, usable or not.
func All(q store.Queryer) ([]*Hint, error) {
	rows, err := q.Query(hintQuery + ` ORDER BY h.key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Hint
	for rows.Next() {
		h, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// Usable lists the hints the agent may offer and letters may cite.
func Usable(q store.Queryer) ([]*Hint, error) {
	all, err := All(q)
	if err != nil {
		return nil, err
	}
	out := []*Hint{}
	for _, h := range all {
		if h.Unusable() == "" {
			out = append(out, h)
		}
	}
	return out, nil
}

var refRe = regexp.MustCompile(`^hint:([^#\s]+)#([^#\s]+)$`)

// ParseRef reads a "hint:<file>#<key>" citation; ok is false for anything else.
func ParseRef(cite string) (file, key string, ok bool) {
	m := refRe.FindStringSubmatch(cite)
	if m == nil {
		return "", "", false
	}
	return m[1], m[2], true
}

// ErrUnknown is a citation naming no hint.
var ErrUnknown = errors.New("no such hint")

// Find resolves a "hint:<file>#<key>" citation, usable or not.
func Find(q store.Queryer, cite string) (*Hint, error) {
	file, key, ok := ParseRef(cite)
	if !ok {
		return nil, fmt.Errorf("%q is not a hint:<file>#<key> citation", cite)
	}
	h, err := scan(q.QueryRow(hintQuery+` WHERE h.key = ?`, file+"#"+key))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: %s", ErrUnknown, cite)
	}
	return h, err
}
