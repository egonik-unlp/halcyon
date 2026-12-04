// Package voice is the owner's voice page (voice-guide): rules they own, observations compiled from their
// own writing, and feedback he gave explicitly. Every drafting run reads it before drafting and
// again before review.
package voice

import (
	"encoding/json"
	"errors"
	"fmt"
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

// Observation is a compiled note on his writing, with the samples it comes from.
type Observation struct {
	ID    int64    `json:"id"`
	Text  string   `json:"text"`
	Lang  string   `json:"lang,omitempty"`
	Cites []string `json:"cites"`
	Draft bool     `json:"draft"`
}

// Feedback is one explicit comment of his on a draft.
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
	rows, err = q.Query(`SELECT id, text, lang, cites_json, draft FROM voice_observations WHERE ? OR draft = 0 ORDER BY id`, drafts)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var o Observation
		var cites string
		if err := rows.Scan(&o.ID, &o.Text, &o.Lang, &cites, &o.Draft); err != nil {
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
// his comment. The agent calls it only after he said yes to recording it.
func AddFeedback(tx *store.Tx, f Feedback) (*Feedback, error) {
	f.Draft, f.Comment = strings.TrimSpace(f.Draft), strings.TrimSpace(f.Comment)
	if f.Draft == "" || f.Comment == "" {
		return nil, fmt.Errorf("feedback needs the draft text and the owner's comment")
	}
	if f.Lang != "" && f.Lang != "en" && f.Lang != "es" {
		return nil, fmt.Errorf("lang %q: want en or es", f.Lang)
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
