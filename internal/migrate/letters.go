package migrate

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"halcyon/internal/canonical"
	"halcyon/internal/store"
)

type hintFile struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Inbox struct {
		Received  string   `json:"received"`
		From      string   `json:"from"`
		Status    string   `json:"status"`
		Questions []string `json:"questions"`
		Answered  []string `json:"answered"`
	} `json:"inbox"`
	WhyNotOnCv string `json:"whyNotOnCv"`
	Hints      []struct {
		Key          string   `json:"key"`
		Fact         string   `json:"fact"`
		CanSay       string   `json:"canSay"`
		MustNotSay   []string `json:"mustNotSay"`
		MustNotImply []string `json:"mustNotImply"`
		FitsWhen     []string `json:"fitsWhen"`
		Confidence   string   `json:"confidence"`
		Evidence     []string `json:"evidence"`
	} `json:"hints"`
}

// importHints brings project-cover-letter's hint files (its inbox/) into the review queue as `hints`
// proposals, one hint row each, keyed as letters cite them: `<file id>#<hint key>`.
func (im *importer) importHints() error {
	dir := im.cl("inbox")
	names, err := jsonFiles(dir)
	if err != nil {
		return err
	}
	im.r.Skipped = append(im.r.Skipped, "project-cover-letter/data/inbox-before-migration (superseded copies of inbox/)")
	for _, name := range names {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		var h hintFile
		if err := json.Unmarshal(b, &h); err != nil || h.ID == "" || len(h.Hints) == 0 {
			im.r.count("hint-file").Read++
			im.r.Notes = append(im.r.Notes, fmt.Sprintf("project-cover-letter/inbox/%s is not a hint file; not imported", name))
			continue
		}
		stem := strings.TrimSuffix(name, ".json")
		storeHash := func() (string, error) {
			return im.rowsHash(`SELECT p.status, p.answered_json, h.key, h.fact, h.can_say, h.must_not_say_json, h.must_not_imply_json, h.fits_when_json, h.confidence, h.evidence_json
				FROM proposals p LEFT JOIN hints h ON h.proposal_id = p.id WHERE p.id = ? ORDER BY h.key`, stem)
		}
		state, err := im.itemState("hint-file", stem, hashBytes(b), storeHash, func(update bool) error {
			doc, _, err := im.ingestFile(filepath.Join(dir, name), store.KindProposal, "en", store.AuthorOther, h.Label)
			if err != nil {
				return err
			}
			if _, err := im.tx.Exec(`INSERT INTO proposals (id, kind, status, document_id, label, received, origin, notes, questions_json, answered_json)
				VALUES (?, 'hints', ?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT (id) DO UPDATE SET status = excluded.status, document_id = excluded.document_id, label = excluded.label,
				  received = excluded.received, origin = excluded.origin, notes = excluded.notes,
				  questions_json = excluded.questions_json, answered_json = excluded.answered_json`,
				stem, h.Inbox.Status, doc.ID, h.Label, h.Inbox.Received, h.Inbox.From, h.WhyNotOnCv,
				strList(h.Inbox.Questions), strList(h.Inbox.Answered)); err != nil {
				return err
			}
			if _, err := im.tx.Exec(`DELETE FROM hints WHERE proposal_id = ?`, stem); err != nil {
				return err
			}
			for _, x := range h.Hints {
				if _, err := im.tx.Exec(`INSERT INTO hints (key, proposal_id, fact, can_say, must_not_say_json, must_not_imply_json, fits_when_json, confidence, evidence_json, why_not_on_cv)
					VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
					h.ID+"#"+x.Key, stem, x.Fact, x.CanSay, strList(x.MustNotSay), strList(x.MustNotImply), strList(x.FitsWhen),
					x.Confidence, strList(x.Evidence), h.WhyNotOnCv); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
		im.children("hint", len(h.Hints), state)
	}
	return nil
}

// aiAssisted are the 2026 documents the voice guide says were mostly written with Claude Code: they
// are kept, but never as evidence of the owner's voice. Correct any with `halcyon doc authorship`.
// An entry may be a glob over file names.
var aiAssisted = []string{
	"project-cover-letter/*_professional_profile_researched.md",
	"project-cover-letter/data/audit/evidence.md",
	"project-cover-letter/data/audit/triage.md",
	"project-cv/README.md",
	"project-cv/PRODUCT.md",
	"project-cv/bio.md",
}

// expandLegacy expands the glob entries of a list of legacy paths; an entry that matches nothing is
// kept as is, so the import notes it as missing.
func (im *importer) expandLegacy(entries []string) []string {
	var out []string
	for _, rel := range entries {
		if !strings.Contains(rel, "*") {
			out = append(out, rel)
			continue
		}
		matches, _ := filepath.Glob(im.resolveLegacy(rel))
		if len(matches) == 0 {
			out = append(out, rel)
		}
		for _, m := range matches {
			out = append(out, filepath.ToSlash(filepath.Join(filepath.Dir(rel), filepath.Base(m))))
		}
	}
	return out
}

// importVoice stores the writing samples as `self`, the 2026 Claude-assisted material as
// `ai-assisted`, and turns voice/GUIDE.md into the voice page and its rules.
func (im *importer) importVoice() error {
	samples := im.cl("voice", "samples")
	entries, err := os.ReadDir(samples)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		path := filepath.Join(samples, e.Name())
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		storeHash := func() (string, error) {
			return im.rowsHash(`SELECT authorship FROM documents WHERE id = ?`, store.DocumentID(hashBytes(b)))
		}
		if err := im.item("voice-sample", e.Name(), hashBytes(b), storeHash, func(bool) error {
			_, _, err := im.ingestFile(path, store.KindSample, guessLang(string(b)), store.AuthorSelf, strings.TrimSuffix(e.Name(), filepath.Ext(e.Name())))
			return err
		}); err != nil {
			return err
		}
	}
	for _, rel := range im.expandLegacy(aiAssisted) {
		path := im.resolveLegacy(rel)
		b, err := os.ReadFile(path)
		if err != nil {
			im.r.Notes = append(im.r.Notes, "ai-assisted material not found: "+rel)
			continue
		}
		storeHash := func() (string, error) {
			return im.rowsHash(`SELECT authorship FROM documents WHERE id = ?`, store.DocumentID(hashBytes(b)))
		}
		if err := im.item("ai-assisted", rel, hashBytes(b), storeHash, func(bool) error {
			_, _, err := im.ingestFile(path, store.KindNote, guessLang(string(b)), store.AuthorAIAssisted, filepath.Base(rel))
			return err
		}); err != nil {
			return err
		}
	}

	guidePath := im.cl("voice", "GUIDE.md")
	guide, err := os.ReadFile(guidePath)
	if err != nil {
		return err
	}
	storeHash := func() (string, error) {
		return im.rowsHash(`SELECT text, section FROM voice_rules WHERE origin = 'voice/GUIDE.md' ORDER BY id`)
	}
	return im.item("voice-guide", "voice/GUIDE.md", hashBytes(guide), storeHash, func(update bool) error {
		if _, _, err := im.ingestFile(guidePath, store.KindNote, "en", store.AuthorSelf, "Voice guide (legacy)"); err != nil {
			return err
		}
		if _, err := im.tx.Exec(`DELETE FROM voice_rules WHERE origin = 'voice/GUIDE.md'`); err != nil {
			return err
		}
		for _, r := range GuideRules(string(guide)) {
			if _, err := im.tx.Exec(`INSERT INTO voice_rules (text, section, lang, created_at, origin) VALUES (?, ?, ?, ?, 'voice/GUIDE.md')`,
				r.Text, r.Section, r.Lang, store.Timestamp(im.tx.Now())); err != nil {
				return err
			}
		}
		_, err := im.tx.Exec(`INSERT INTO pages (slug, kind, title, body_md, updated_at) VALUES ('voice', 'voice', 'Voice', ?, ?)
			ON CONFLICT (slug) DO UPDATE SET body_md = excluded.body_md, updated_at = excluded.updated_at`,
			string(guide), store.Timestamp(im.tx.Now()))
		return err
	})
}

func (im *importer) resolveLegacy(rel string) string {
	if r, ok := strings.CutPrefix(rel, "project-cv/"); ok {
		return im.cv(filepath.FromSlash(r))
	}
	r, _ := strings.CutPrefix(rel, "project-cover-letter/")
	return im.cl(filepath.FromSlash(r))
}

// Rule is one rule of the voice page.
type Rule struct {
	Text    string
	Section string
	Lang    string
}

var heading = regexp.MustCompile(`^(#{2,4})\s+(.*)$`)

// GuideRules reads the rules out of voice/GUIDE.md: every top-level bullet or numbered item under the
// guide's sections (continuation lines folded in), with the section path it sits under. The
// "Where this comes from" section describes the evidence, not rules, and is skipped.
func GuideRules(md string) []Rule {
	var out []Rule
	var h2, h3 string
	var cur *Rule
	flush := func() {
		if cur != nil {
			cur.Text = strings.TrimSpace(cur.Text)
			out = append(out, *cur)
			cur = nil
		}
	}
	item := regexp.MustCompile(`^(?:[-*]|\d+\.)\s+(.*)$`)
	for _, line := range strings.Split(md, "\n") {
		if m := heading.FindStringSubmatch(line); m != nil {
			flush()
			if len(m[1]) == 2 {
				h2, h3 = m[2], ""
			} else {
				h3 = m[2]
			}
			continue
		}
		if h2 == "" || strings.HasPrefix(h2, "Where this comes from") {
			continue
		}
		if m := item.FindStringSubmatch(line); m != nil {
			flush()
			section := h2
			if h3 != "" {
				section += " › " + h3
			}
			lang := ""
			switch h3 {
			case "English":
				lang = "en"
			case "Español":
				lang = "es"
			}
			cur = &Rule{Text: m[1], Section: section, Lang: lang}
			continue
		}
		if cur != nil && strings.HasPrefix(line, "  ") && strings.TrimSpace(line) != "" {
			cur.Text += "\n" + strings.TrimSpace(line)
			continue
		}
		if strings.TrimSpace(line) == "" || !strings.HasPrefix(line, " ") {
			flush()
		}
	}
	flush()
	return out
}

// importProfile keeps targets.md and search.md as profile pages and reads answers.md into standing
// answers (each bullet, with the date the owner gave it and the section it answers).
func (im *importer) importProfile() error {
	for _, name := range []string{"targets.md", "search.md", "answers.md"} {
		path := im.cl("profile", name)
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		slug := "profile/" + strings.TrimSuffix(name, ".md")
		storeHash := func() (string, error) {
			if name == "answers.md" {
				return im.rowsHash(`SELECT key, question, answer, agreed_at, context FROM standing_answers ORDER BY key`)
			}
			return im.rowsHash(`SELECT body_md FROM pages WHERE slug = ?`, slug)
		}
		state, err := im.itemState("profile", name, hashBytes(b), storeHash, func(bool) error {
			if _, _, err := im.ingestFile(path, store.KindNote, "en", store.AuthorOther, name); err != nil {
				return err
			}
			if _, err := im.tx.Exec(`INSERT INTO pages (slug, kind, title, body_md, updated_at) VALUES (?, 'profile', ?, ?, ?)
				ON CONFLICT (slug) DO UPDATE SET body_md = excluded.body_md, updated_at = excluded.updated_at`,
				slug, firstHeading(string(b)), string(b), store.Timestamp(im.tx.Now())); err != nil {
				return err
			}
			if name != "answers.md" {
				return nil
			}
			if _, err := im.tx.Exec(`DELETE FROM standing_answers`); err != nil {
				return err
			}
			for _, a := range StandingAnswers(string(b)) {
				if _, err := im.tx.Exec(`INSERT INTO standing_answers (key, question, answer, lang, agreed_at, context, section, ord) VALUES (?, ?, ?, '', ?, ?, ?, ?)`,
					a.Key, a.Question, a.Answer, a.AgreedAt, a.Context, a.Section, a.Ord); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
		if name == "answers.md" {
			im.children("standing-answer", len(StandingAnswers(string(b))), state)
		}
	}
	return nil
}

func firstHeading(md string) string {
	for _, line := range strings.Split(md, "\n") {
		if strings.HasPrefix(line, "# ") {
			return strings.TrimSpace(line[2:])
		}
	}
	return ""
}

// StandingAnswer is one answer from profile/answers.md.
type StandingAnswer struct {
	Key, Question, Answer, AgreedAt, Context, Section string
	Ord                                               int
}

var (
	boldLabel   = regexp.MustCompile(`^\*\*(.+?)\*\*:?\s*(.*)$`)
	datedBy     = regexp.MustCompile(`\(([A-Z][a-z]+), (\d{4}-\d{2}-\d{2})\)`)
	confirmedOn = regexp.MustCompile(`(?s)[Ll]ast\s+confirmed\s+by\s+.*?\s+on\s+(\d{4}-\d{2}-\d{2})`)
	nonSlug     = regexp.MustCompile(`[^a-z0-9]+`)
)

// StandingAnswers parses answers.md: each top-level bullet is an answer; a bold lead ("**Phone:**") is
// its question; "(Ada, 2026-12-02)" dates it, else the file's "last confirmed" date does; the
// section heading is its context.
func StandingAnswers(md string) []StandingAnswer {
	fileDate := ""
	if m := confirmedOn.FindStringSubmatch(md); m != nil {
		fileDate = m[1]
	}
	var out []StandingAnswer
	section := ""
	seen := map[string]int{}
	var cur *StandingAnswer
	flush := func() {
		if cur == nil {
			return
		}
		cur.Answer = strings.TrimSpace(cur.Answer)
		if m := datedBy.FindStringSubmatch(cur.Answer); m != nil {
			cur.AgreedAt = m[2]
			cur.Context = section + " — " + m[1] + ", " + m[2]
		} else {
			cur.AgreedAt = fileDate
			cur.Context = section + " — confirmed with the profile on " + fileDate
		}
		base := cur.Key
		seen[base]++
		if seen[base] > 1 {
			cur.Key = fmt.Sprintf("%s-%d", base, seen[base])
		}
		cur.Ord = len(out)
		out = append(out, *cur)
		cur = nil
	}
	for _, line := range strings.Split(md, "\n") {
		if strings.HasPrefix(line, "## ") {
			flush()
			section = strings.TrimSpace(line[3:])
			continue
		}
		if section == "" {
			continue
		}
		if strings.HasPrefix(line, "- ") {
			flush()
			body := strings.TrimSpace(line[2:])
			q := section
			if m := boldLabel.FindStringSubmatch(body); m != nil {
				q = strings.TrimSuffix(strings.TrimSpace(m[1]), ":")
			}
			key := strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(q), "-"), "-")
			cur = &StandingAnswer{Key: key, Question: q, Answer: body, Section: section}
			continue
		}
		if cur != nil && strings.HasPrefix(line, "  ") {
			cur.Answer += " " + strings.TrimSpace(line)
			continue
		}
		flush()
	}
	flush()
	return out
}

// guessLang tells Spanish from English text by common function words.
func guessLang(text string) string {
	es, en := 0, 0
	for _, w := range strings.Fields(strings.ToLower(text)) {
		switch strings.Trim(w, ".,;:()¿?¡!\"'") {
		case "el", "la", "los", "las", "de", "que", "y", "en", "un", "una", "por", "con", "para", "es", "del":
			es++
		case "the", "and", "of", "to", "in", "a", "is", "for", "with", "that", "on", "as", "it":
			en++
		}
	}
	if es > en {
		return "es"
	}
	return "en"
}

var _ = canonical.String
