package search

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"golang.org/x/text/unicode/norm"

	"halcyon/internal/store"
)

// TargetsSlug is the page holding the owner's job targets; its ```fit-gate block is what the gate reads.
const TargetsSlug = "profile/targets"

// Term is something the gate looks for, by name and by the words that reveal it.
type Term struct {
	Name     string   `json:"name"`
	Keywords []string `json:"keywords"`
}

// Targets are the machine-readable part of the owner's targets (the page's ```fit-gate block). They
// change only with their agreement.
type Targets struct {
	Remote bool `json:"remote"` // remote work is fine anywhere
	// Areas where hybrid or on-site work is fine, each with the words a location uses for it.
	Areas []Term `json:"areas"`
	// Words that mean moving (relocation, "reubicación"): always a flag.
	Relocation     []string `json:"relocation"`
	AvoidedSectors []Term   `json:"avoidedSectors"`
	// Stacks that must not be the centre of the role: flagged in the title or when the posting names
	// them at least CentreMentions times.
	ExcludedStacks []Term `json:"excludedStacks"`
	CentreMentions int    `json:"centreMentions"`
	// Title words below the seniority range (junior, trainee, intern).
	TooJunior []string `json:"tooJunior"`
}

// ErrNoTargets is a targets page without a fit-gate block.
var ErrNoTargets = errors.New("the targets page has no ```fit-gate block yet; propose one to the owner")

var blockRe = regexp.MustCompile("(?s)```fit-gate\\s*\\n(.*?)\\n```")

// LoadTargets reads the fit-gate block of the targets page.
func LoadTargets(q store.Queryer) (*Targets, error) {
	var body string
	err := q.QueryRow(`SELECT body_md FROM pages WHERE slug = ?`, TargetsSlug).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNoTargets
	} else if err != nil {
		return nil, err
	}
	return ParseTargets(body)
}

// ParseTargets reads the fit-gate block of a targets page's Markdown.
func ParseTargets(body string) (*Targets, error) {
	m := blockRe.FindStringSubmatch(body)
	if m == nil {
		return nil, ErrNoTargets
	}
	var t Targets
	dec := json.NewDecoder(strings.NewReader(m[1]))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&t); err != nil {
		return nil, fmt.Errorf("the fit-gate block: %w", err)
	}
	if t.CentreMentions <= 0 {
		t.CentreMentions = 3
	}
	return &t, nil
}

// SetTargets writes the fit-gate block into the targets page, replacing the old one or appending it
// under the page's "Fit gate" section. Call it only after the owner agreed to the change.
func SetTargets(tx *store.Tx, t Targets) error {
	var body string
	err := tx.QueryRow(`SELECT body_md FROM pages WHERE slug = ?`, TargetsSlug).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		body = "# Job targets\n\n## Fit gate\n"
	} else if err != nil {
		return err
	}
	b, err := json.MarshalIndent(t, "", "  ")
	if err != nil {
		return err
	}
	block := "```fit-gate\n" + string(b) + "\n```"
	if blockRe.MatchString(body) {
		body = blockRe.ReplaceAllLiteralString(body, block)
	} else {
		body = strings.TrimRight(body, "\n") + "\n\n" + block + "\n"
	}
	if _, err := tx.Exec(`INSERT INTO pages (slug, kind, title, body_md, updated_at) VALUES (?, 'profile', 'Job targets', ?, ?)
		ON CONFLICT (slug) DO UPDATE SET body_md = excluded.body_md, updated_at = excluded.updated_at`,
		TargetsSlug, body, store.Timestamp(tx.Now())); err != nil {
		return err
	}
	tx.Touch("page:" + TargetsSlug)
	tx.Detail("fit-gate targets updated")
	return nil
}

// FitInput is what the gate reads of a posting.
type FitInput struct {
	Company  string `json:"company"`
	Role     string `json:"role"`
	Location string `json:"location"`
	WorkMode string `json:"workMode"` // remote | hybrid | onsite | unknown
	Text     string `json:"text"`
}

// Flag is one reason a posting waits for the owner's decision.
type Flag struct {
	Code string `json:"code"` // sector | stack | location | relocation | seniority
	Note string `json:"note"` // a few words: "sector: crypto", "Rails", "hybrid in Rosario", "too junior"
}

func fold(s string) string {
	return strings.ToLower(marksRe.ReplaceAllString(norm.NFKD.String(s), ""))
}

// mentions counts whole-word occurrences of any keyword (accents and case ignored).
func mentions(text string, keywords []string) int {
	t := fold(text)
	n := 0
	for _, k := range keywords {
		k = fold(strings.TrimSpace(k))
		if k == "" {
			continue
		}
		re := regexp.MustCompile(`(^|[^\p{L}\p{N}])` + regexp.QuoteMeta(k) + `($|[^\p{L}\p{N}])`)
		n += len(re.FindAllStringIndex(t, -1))
	}
	return n
}

// FitGate checks a posting against the targets and reports every flag. A posting without flags goes
// ahead without asking. The gate is a floor: the agent adds any flag the text shows that the words
// here miss, and its fit note names them all.
func FitGate(t *Targets, p FitInput) []Flag {
	flags := []Flag{}
	all := p.Company + "\n" + p.Role + "\n" + p.Text
	for _, s := range t.AvoidedSectors {
		if mentions(all, s.Keywords) > 0 {
			flags = append(flags, Flag{"sector", "sector: " + s.Name})
		}
	}
	centre := t.CentreMentions
	if centre <= 0 {
		centre = 3
	}
	for _, s := range t.ExcludedStacks {
		if mentions(p.Role, s.Keywords) > 0 || mentions(p.Text, s.Keywords) >= centre {
			flags = append(flags, Flag{"stack", s.Name})
		}
	}
	if mentions(p.Role+"\n"+p.Text, t.Relocation) > 0 {
		flags = append(flags, Flag{"relocation", "relocation"})
	}
	switch p.WorkMode {
	case "hybrid", "onsite":
		inArea := false
		for _, a := range t.Areas {
			if mentions(p.Location, a.Keywords) > 0 {
				inArea = true
			}
		}
		if !inArea {
			where := strings.TrimSpace(p.Location)
			if where == "" {
				where = "an unstated place"
			}
			mode := map[string]string{"hybrid": "hybrid", "onsite": "on-site"}[p.WorkMode]
			flags = append(flags, Flag{"location", mode + " in " + where})
		}
	case "remote":
		if !t.Remote {
			flags = append(flags, Flag{"location", "remote"})
		}
	}
	if mentions(p.Role, t.TooJunior) > 0 {
		flags = append(flags, Flag{"seniority", "too junior"})
	}
	return flags
}

// FitNote is the fit line a candidate keeps: "no flags", or the flags' notes.
func FitNote(flags []Flag) string {
	if len(flags) == 0 {
		return "no flags"
	}
	notes := make([]string, len(flags))
	for i, f := range flags {
		notes[i] = f.Note
	}
	return strings.Join(notes, "; ")
}

// MergeFit joins the agent's fit note with the gate's flags: the gate's flags are never dropped, and
// the agent's own judgement stays.
func MergeFit(note string, flags []Flag) string {
	note = strings.TrimSpace(note)
	if note == "" || strings.EqualFold(note, "no flags") {
		return FitNote(flags)
	}
	lower := strings.ToLower(note)
	for _, f := range flags {
		if !strings.Contains(lower, strings.ToLower(f.Note)) {
			note += "; " + f.Note
		}
	}
	return note
}
