// Package voice is the owner's voice page (voice-guide): rules they own, observations compiled from their
// own writing, and feedback they gave explicitly. Every drafting run reads it before drafting and
// again before review.
package voice

import (
	"encoding/json"
	"errors"
	"fmt"
	"halcyon/internal/lang"
	"strings"

	"halcyon/internal/pages"
	"halcyon/internal/store"
)

// Rule is one of the owner's rules.
type Rule struct {
	ID      int64  `json:"id"`
	Text    string `json:"text"`
	Section string `json:"section,omitempty"`
	Lang    string `json:"lang,omitempty"`
	Origin  string `json:"origin,omitempty"`
}

// Observation is a compiled note on their writing, with the samples it comes from.
type Observation struct {
	ID    int64    `json:"id"`
	Text  string   `json:"text"`
	Lang  string   `json:"lang,omitempty"`
	Cites []string `json:"cites"`
	Draft bool     `json:"draft"`
	RunID int64    `json:"runId,omitempty"` // the batch run that drafted it
}

// Feedback is one explicit comment of theirs on a draft.
type Feedback struct {
	ID          int64  `json:"id"`
	Application string `json:"application,omitempty"`
	Draft       string `json:"draft"`
	Edited      string `json:"edited,omitempty"`
	Comment     string `json:"comment"`
	Lang        string `json:"lang,omitempty"`
	CreatedAt   string `json:"createdAt"`
}

// Page is the voice page as a drafting run reads it. Guide is the prose the rules came from.
type Page struct {
	Guide        string        `json:"guide"`
	Rules        []Rule        `json:"rules"`
	Observations []Observation `json:"observations"`
	Feedback     []Feedback    `json:"feedback"`
}

// Read returns the current voice page; observations still in draft are left out unless drafts is set.
func Read(q store.Queryer, drafts bool) (*Page, error) {
	p := &Page{Rules: []Rule{}, Observations: []Observation{}, Feedback: []Feedback{}}
	if g, err := pages.Get(q, "voice"); err == nil {
		p.Guide = g.Body
	} else if !errors.Is(err, pages.ErrNotFound) {
		return nil, err
	}
	rows, err := q.Query(`SELECT id, text, section, lang, origin FROM voice_rules ORDER BY id`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var r Rule
		if err := rows.Scan(&r.ID, &r.Text, &r.Section, &r.Lang, &r.Origin); err != nil {
			rows.Close()
			return nil, err
		}
		p.Rules = append(p.Rules, r)
	}
	rows.Close()
	rows, err = q.Query(`SELECT id, text, lang, cites_json, draft, COALESCE(run_id, 0) FROM voice_observations WHERE ? OR draft = 0 ORDER BY id`, drafts)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var o Observation
		var cites string
		if err := rows.Scan(&o.ID, &o.Text, &o.Lang, &cites, &o.Draft, &o.RunID); err != nil {
			rows.Close()
			return nil, err
		}
		if err := json.Unmarshal([]byte(cites), &o.Cites); err != nil {
			rows.Close()
			return nil, err
		}
		p.Observations = append(p.Observations, o)
	}
	rows.Close()
	rows, err = q.Query(`SELECT id, application_id, draft_text, edited_text, comment, lang, created_at FROM voice_feedback ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var f Feedback
		if err := rows.Scan(&f.ID, &f.Application, &f.Draft, &f.Edited, &f.Comment, &f.Lang, &f.CreatedAt); err != nil {
			return nil, err
		}
		p.Feedback = append(p.Feedback, f)
	}
	return p, rows.Err()
}

// AddFeedback records one explicit comment of the owner's on a draft: the draft text, their edit if any,
// their comment. The agent calls it only after they said yes to recording it.
func AddFeedback(tx *store.Tx, f Feedback) (*Feedback, error) {
	f.Draft, f.Comment = strings.TrimSpace(f.Draft), strings.TrimSpace(f.Comment)
	if f.Draft == "" || f.Comment == "" {
		return nil, fmt.Errorf("feedback needs the draft text and the owner's comment")
	}
	if f.Lang != "" && !lang.Known(f.Lang) {
		return nil, fmt.Errorf("lang %q: want one of %s", f.Lang, strings.Join(lang.Codes(), ", "))
	}
	if f.Application != "" {
		var n int
		if err := tx.QueryRow(`SELECT count(*) FROM applications WHERE id = ?`, f.Application).Scan(&n); err != nil {
			return nil, err
		}
		if n == 0 {
			return nil, fmt.Errorf("no such application: %s", f.Application)
		}
	}
	f.CreatedAt = store.Timestamp(tx.Now())
	res, err := tx.Exec(`INSERT INTO voice_feedback (application_id, draft_text, edited_text, comment, lang, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		f.Application, f.Draft, strings.TrimSpace(f.Edited), f.Comment, f.Lang, f.CreatedAt)
	if err != nil {
		return nil, err
	}
	f.ID, _ = res.LastInsertId()
	f.Edited = strings.TrimSpace(f.Edited)
	tx.Touch(fmt.Sprintf("voice_feedback:%d", f.ID))
	return &f, nil
}

// The owner's own edits to the rules, from the UI's Edit › Voice (spec voice-guide: nothing but the
// owner's explicit action changes `rules`). Batch jobs never call these; they propose rules through
// voice_rule_proposals instead.

// OriginOwner marks a rule the owner wrote by hand (migrated rules keep the file they came from).
const OriginOwner = "owner"

func checkRule(text, code string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", errors.New("a rule needs its text")
	}
	if code != "" && !lang.Known(code) {
		return "", fmt.Errorf("lang %q: want one of %s, or empty (every language)", code, strings.Join(lang.Codes(), ", "))
	}
	return text, nil
}

// AddRule adds a rule written by the owner.
func AddRule(tx *store.Tx, text, section, lang string) (*Rule, error) {
	text, err := checkRule(text, lang)
	if err != nil {
		return nil, err
	}
	r := &Rule{Text: text, Section: strings.TrimSpace(section), Lang: lang, Origin: OriginOwner}
	res, err := tx.Exec(`INSERT INTO voice_rules (text, section, lang, created_at, origin) VALUES (?, ?, ?, ?, ?)`,
		r.Text, r.Section, r.Lang, store.Timestamp(tx.Now()), r.Origin)
	if err != nil {
		return nil, err
	}
	r.ID, _ = res.LastInsertId()
	tx.Touch(fmt.Sprintf("voice_rule:%d", r.ID))
	return r, nil
}

// SetRule rewrites a rule's text, section and language; it keeps where the rule came from.
func SetRule(tx *store.Tx, id int64, text, section, lang string) (*Rule, error) {
	text, err := checkRule(text, lang)
	if err != nil {
		return nil, err
	}
	res, err := tx.Exec(`UPDATE voice_rules SET text = ?, section = ?, lang = ? WHERE id = ?`, text, strings.TrimSpace(section), lang, id)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, fmt.Errorf("no rule %d", id)
	}
	tx.Touch(fmt.Sprintf("voice_rule:%d", id))
	r := &Rule{ID: id}
	err = tx.QueryRow(`SELECT text, section, lang, origin FROM voice_rules WHERE id = ?`, id).Scan(&r.Text, &r.Section, &r.Lang, &r.Origin)
	return r, err
}

// DeleteRule removes a rule.
func DeleteRule(tx *store.Tx, id int64) error {
	res, err := tx.Exec(`DELETE FROM voice_rules WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("no rule %d", id)
	}
	tx.Touch(fmt.Sprintf("voice_rule:%d", id))
	return nil
}

// PendingDrafts counts what a compile left for review: draft observations and proposed rules.
func PendingDrafts(q store.Queryer) (observations, rules int, err error) {
	if err = q.QueryRow(`SELECT count(*) FROM voice_observations WHERE draft = 1`).Scan(&observations); err != nil {
		return
	}
	err = q.QueryRow(`SELECT count(*) FROM voice_rule_proposals WHERE status = 'pending'`).Scan(&rules)
	return
}

// RuleProposal is a rule a compile suggests from recurring feedback. It enters the rules only when
// the owner accepts it (spec voice-guide).
type RuleProposal struct {
	ID        int64    `json:"id"`
	Text      string   `json:"text"`
	Rationale string   `json:"rationale,omitempty"`
	Cites     []string `json:"cites"`
	Status    string   `json:"status"`
	CreatedAt string   `json:"createdAt"`
	RunID     int64    `json:"runId,omitempty"` // the batch run that proposed it
}

// Drafts lists what waits for review: draft observations and pending rule proposals.
func Drafts(q store.Queryer) (observations []Observation, rules []RuleProposal, err error) {
	p, err := Read(q, true)
	if err != nil {
		return nil, nil, err
	}
	observations = []Observation{}
	for _, o := range p.Observations {
		if o.Draft {
			observations = append(observations, o)
		}
	}
	rules = []RuleProposal{}
	rows, err := q.Query(`SELECT id, text, rationale, cites_json, status, created_at, COALESCE(run_id, 0) FROM voice_rule_proposals WHERE status = 'pending' ORDER BY id`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var r RuleProposal
		var cites string
		if err := rows.Scan(&r.ID, &r.Text, &r.Rationale, &cites, &r.Status, &r.CreatedAt, &r.RunID); err != nil {
			return nil, nil, err
		}
		_ = json.Unmarshal([]byte(cites), &r.Cites)
		if r.Cites == nil {
			r.Cites = []string{}
		}
		rules = append(rules, r)
	}
	return observations, rules, rows.Err()
}

// AcceptObservation makes a draft observation part of the voice page.
func AcceptObservation(tx *store.Tx, id int64) error {
	res, err := tx.Exec(`UPDATE voice_observations SET draft = 0 WHERE id = ? AND draft = 1`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("no draft observation %d", id)
	}
	tx.Touch(fmt.Sprintf("voice_observation:%d", id))
	return nil
}

// RejectObservation drops a draft observation; the log keeps that it was dropped.
func RejectObservation(tx *store.Tx, id int64) error {
	var text string
	if err := tx.QueryRow(`SELECT text FROM voice_observations WHERE id = ? AND draft = 1`, id).Scan(&text); err != nil {
		return fmt.Errorf("no draft observation %d", id)
	}
	if _, err := tx.Exec(`DELETE FROM voice_observations WHERE id = ?`, id); err != nil {
		return err
	}
	tx.Touch(fmt.Sprintf("voice_observation:%d", id))
	tx.Detail("dropped draft observation %d: %s", id, text)
	return nil
}

// OriginProposal marks a rule the owner accepted from a rule proposal.
const OriginProposal = "proposal"

// AcceptRuleProposal adds the proposed rule, in the owner's wording (text may rewrite the proposal's),
// and marks the proposal accepted.
func AcceptRuleProposal(tx *store.Tx, id int64, text, section, lang string) (*Rule, error) {
	var proposed, status string
	if err := tx.QueryRow(`SELECT text, status FROM voice_rule_proposals WHERE id = ?`, id).Scan(&proposed, &status); err != nil {
		return nil, fmt.Errorf("no rule proposal %d", id)
	}
	if status != "pending" {
		return nil, fmt.Errorf("rule proposal %d is already %s", id, status)
	}
	if strings.TrimSpace(text) == "" {
		text = proposed
	}
	r, err := AddRule(tx, text, section, lang)
	if err != nil {
		return nil, err
	}
	r.Origin = fmt.Sprintf("%s:%d", OriginProposal, id)
	if _, err := tx.Exec(`UPDATE voice_rules SET origin = ? WHERE id = ?`, r.Origin, r.ID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`UPDATE voice_rule_proposals SET status = 'accepted' WHERE id = ?`, id); err != nil {
		return nil, err
	}
	tx.Touch(fmt.Sprintf("voice_rule_proposal:%d", id))
	return r, nil
}

// RejectRuleProposal sets a rule proposal aside; it stays, rejected.
func RejectRuleProposal(tx *store.Tx, id int64) error {
	res, err := tx.Exec(`UPDATE voice_rule_proposals SET status = 'rejected' WHERE id = ? AND status = 'pending'`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("no pending rule proposal %d", id)
	}
	tx.Touch(fmt.Sprintf("voice_rule_proposal:%d", id))
	return nil
}
