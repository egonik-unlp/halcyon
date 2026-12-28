// Package sweep turns fetched mail into application events (email-sweep "Matches are proposed and
// confirmed"): the agent reads each new message and proposes which application it belongs to and
// what happened; nothing changes an application until the owner confirms the match. Unconfirmed matches
// stay pending, for the web UI or a later run.
package sweep

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"halcyon/internal/apps"
	"halcyon/internal/canonical"
	"halcyon/internal/store"
)

// Dispositions of a fetched message: new (waiting for the agent's reading), pending (a match
// proposed, waiting for the owner), matched (confirmed: an event exists), unrelated.
const (
	New       = "new"
	Pending   = "pending"
	Matched   = "matched"
	Unrelated = "unrelated"
)

// Confidences of a proposed match: high (company and role match one application), medium (the
// company matches, the role is unclear), low (several applications fit: listed as candidates).
var Confidences = []string{"high", "medium", "low"}

// NewApplication is a proposal for mail about an application with no record.
type NewApplication struct {
	Company string `json:"company"`
	Role    string `json:"role,omitempty"`
}

// Proposal is the agent's reading of one message.
type Proposal struct {
	AppID          string          `json:"appId,omitempty"`
	Candidates     []string        `json:"candidates,omitempty"`
	Type           string          `json:"type"`
	Confidence     string          `json:"confidence"`
	NewApplication *NewApplication `json:"newApplication,omitempty"`
}

// Message is one fetched mail with its sweep state.
type Message struct {
	Key         string    `json:"key"` // <inbox>:<message id>
	Inbox       string    `json:"inbox"`
	MessageID   string    `json:"messageId"`
	Date        string    `json:"date,omitempty"`
	From        string    `json:"from,omitempty"`
	FromAddress string    `json:"fromAddress,omitempty"`
	Subject     string    `json:"subject,omitempty"`
	Snippet     string    `json:"snippet,omitempty"`
	Document    string    `json:"document,omitempty"` // the mail itself: `doc cat` it
	Disposition string    `json:"disposition"`
	Proposal    *Proposal `json:"proposal,omitempty"`
	AppID       string    `json:"appId,omitempty"`
	EventID     string    `json:"eventId,omitempty"`
	DecidedAt   string    `json:"decidedAt,omitempty"`
	// ContactOf names the applications whose contact sent the mail: a strong hint for the proposal,
	// never a match by itself.
	ContactOf []apps.ContactMatch `json:"contactOf,omitempty"`
}

// Key names a message.
func Key(inbox, id string) string { return inbox + ":" + id }

func splitKey(key string) (string, string, error) {
	i := strings.LastIndex(key, ":")
	if i <= 0 || i == len(key)-1 {
		return "", "", fmt.Errorf("message key %q: want <inbox>:<message id>", key)
	}
	return key[:i], key[i+1:], nil
}

const cols = `inbox, message_id, date, sender, subject, snippet, document_id, disposition, processed_at, data_json`

func scan(rows interface{ Scan(...any) error }) (*Message, error) {
	m := &Message{}
	var data string
	if err := rows.Scan(&m.Inbox, &m.MessageID, &m.Date, &m.From, &m.Subject, &m.Snippet, &m.Document, &m.Disposition, &m.DecidedAt, &data); err != nil {
		return nil, err
	}
	m.Key = Key(m.Inbox, m.MessageID)
	var d struct {
		Proposal    *Proposal `json:"proposal"`
		AppID       string    `json:"appId"`
		EventID     string    `json:"eventId"`
		FromAddress string    `json:"fromAddress"`
	}
	if err := json.Unmarshal([]byte(data), &d); err == nil {
		m.Proposal, m.AppID, m.EventID, m.FromAddress = d.Proposal, d.AppID, d.EventID, d.FromAddress
	}
	return m, nil
}

// List returns messages by disposition, newest first; with none given, the ones waiting (new and
// pending).
func List(q store.Queryer, dispositions ...string) ([]*Message, error) {
	if len(dispositions) == 0 {
		dispositions = []string{New, Pending}
	}
	args := make([]any, len(dispositions))
	marks := make([]string, len(dispositions))
	for i, d := range dispositions {
		args[i], marks[i] = d, "?"
	}
	rows, err := q.Query(`SELECT `+cols+` FROM gmail_messages WHERE disposition IN (`+strings.Join(marks, ", ")+`)
		ORDER BY date DESC, inbox, message_id`, args...)
	if err != nil {
		return nil, err
	}
	out := []*Message{}
	for rows.Next() {
		m, err := scan(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, m)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	ix, err := apps.Contacts(q)
	if err != nil {
		return nil, err
	}
	for _, m := range out {
		if err := matches(q, m); err != nil {
			return nil, err
		}
		m.ContactOf = ix.Match(m.FromAddress, m.From)
	}
	return out, nil
}

// Get returns one message.
func Get(q store.Queryer, key string) (*Message, error) {
	inbox, id, err := splitKey(key)
	if err != nil {
		return nil, err
	}
	m, err := scan(q.QueryRow(`SELECT `+cols+` FROM gmail_messages WHERE inbox = ? AND message_id = ?`, inbox, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("no message %s", key)
	}
	if err != nil {
		return nil, err
	}
	ix, err := apps.Contacts(q)
	if err != nil {
		return nil, err
	}
	m.ContactOf = ix.Match(m.FromAddress, m.From)
	return m, matches(q, m)
}

// matches fills in a migrated message's proposal from its sweep_matches rows when data_json has none.
func matches(q store.Queryer, m *Message) error {
	if m.Proposal != nil {
		return nil
	}
	rows, err := q.Query(`SELECT application_id, event_type, confidence, status, event_id FROM sweep_matches
		WHERE inbox = ? AND message_id = ? ORDER BY application_id`, m.Inbox, m.MessageID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var app, typ, conf, status, event string
		if err := rows.Scan(&app, &typ, &conf, &status, &event); err != nil {
			return err
		}
		if m.Proposal == nil {
			m.Proposal = &Proposal{AppID: app, Type: typ, Confidence: conf}
		}
		if status == "confirmed" {
			m.AppID, m.EventID = app, event
		}
	}
	return rows.Err()
}

// Reading is the agent's reading of one message: a proposal, or unrelated.
type Reading struct {
	Key       string    `json:"key"`
	Proposal  *Proposal `json:"proposal,omitempty"`
	Unrelated bool      `json:"unrelated,omitempty"`
}

// ProposeResult says what happened to each reading.
type ProposeResult struct {
	Pending   []string `json:"pending"`
	Unrelated []string `json:"unrelated"`
	Decided   []string `json:"decided"` // already matched or unrelated: left as they were
}

// Propose records the agent's readings (all or nothing). A message still new or pending gets its
// proposal (replacing an earlier one) or is set aside as unrelated; a decided message is left alone,
// so a sweep that overlaps the last one never produces a second event.
func Propose(tx *store.Tx, readings []Reading) (*ProposeResult, error) {
	var problems []string
	type item struct {
		r Reading
		m *Message
	}
	var items []item
	for _, r := range readings {
		m, err := Get(tx, r.Key)
		if err != nil {
			problems = append(problems, err.Error())
			continue
		}
		switch {
		case r.Proposal != nil && r.Unrelated:
			problems = append(problems, r.Key+": either a proposal or unrelated, not both")
		case r.Proposal == nil && !r.Unrelated:
			problems = append(problems, r.Key+": needs a proposal or unrelated: true")
		case r.Proposal != nil:
			problems = append(problems, checkProposal(tx, r.Key, r.Proposal)...)
		}
		items = append(items, item{r, m})
	}
	if len(problems) > 0 {
		return nil, fmt.Errorf("nothing was recorded:\n  %s", strings.Join(problems, "\n  "))
	}
	res := &ProposeResult{Pending: []string{}, Unrelated: []string{}, Decided: []string{}}
	now := store.Timestamp(tx.Now())
	for _, it := range items {
		m := it.m
		if m.Disposition == Matched || m.Disposition == Unrelated {
			res.Decided = append(res.Decided, m.Key)
			continue
		}
		if _, err := tx.Exec(`DELETE FROM sweep_matches WHERE inbox = ? AND message_id = ? AND status = 'proposed'`, m.Inbox, m.MessageID); err != nil {
			return nil, err
		}
		if it.r.Unrelated {
			if err := setState(tx, m, Unrelated, now, nil, "", ""); err != nil {
				return nil, err
			}
			res.Unrelated = append(res.Unrelated, m.Key)
			continue
		}
		p := it.r.Proposal
		targets := p.Candidates
		if p.AppID != "" {
			targets = []string{p.AppID}
		}
		if len(targets) == 0 {
			targets = []string{""} // a new application, named in the proposal
		}
		for _, app := range targets {
			if _, err := tx.Exec(`INSERT INTO sweep_matches (inbox, message_id, application_id, event_type, confidence, status) VALUES (?, ?, ?, ?, ?, 'proposed')`,
				m.Inbox, m.MessageID, app, p.Type, p.Confidence); err != nil {
				return nil, err
			}
		}
		if err := setState(tx, m, Pending, "", p, "", ""); err != nil {
			return nil, err
		}
		res.Pending = append(res.Pending, m.Key)
	}
	return res, nil
}

func checkProposal(q store.Queryer, key string, p *Proposal) []string {
	var out []string
	if !slices.Contains(apps.EventTypes, p.Type) || p.Type == "approved" {
		out = append(out, fmt.Sprintf("%s: event type %q", key, p.Type))
	}
	if !slices.Contains(Confidences, p.Confidence) {
		out = append(out, fmt.Sprintf("%s: confidence %q (high, medium or low)", key, p.Confidence))
	}
	n := 0
	if p.AppID != "" {
		n++
	}
	if len(p.Candidates) > 0 {
		n++
	}
	if p.NewApplication != nil {
		n++
		if strings.TrimSpace(p.NewApplication.Company) == "" {
			out = append(out, key+": a new application needs a company")
		}
	}
	if n != 1 {
		out = append(out, key+": give exactly one of appId, candidates or newApplication")
	}
	for _, id := range append([]string{p.AppID}, p.Candidates...) {
		if id == "" {
			continue
		}
		if _, err := apps.Get(q, id); err != nil {
			out = append(out, fmt.Sprintf("%s: no application %s", key, id))
		}
	}
	return out
}

func setState(tx *store.Tx, m *Message, disposition, decidedAt string, p *Proposal, app, event string) error {
	var data map[string]any
	var raw string
	if err := tx.QueryRow(`SELECT data_json FROM gmail_messages WHERE inbox = ? AND message_id = ?`, m.Inbox, m.MessageID).Scan(&raw); err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(raw), &data); err != nil || data == nil {
		data = map[string]any{}
	}
	if p != nil {
		var pm map[string]any
		b, _ := json.Marshal(p)
		_ = json.Unmarshal(b, &pm)
		data["proposal"] = pm
	}
	if app != "" {
		data["appId"], data["eventId"] = app, event
	}
	generic, err := canonical.Decode(canonical.Marshal(data))
	if err != nil {
		return err
	}
	_, err = tx.Exec(`UPDATE gmail_messages SET disposition = ?, processed_at = ?, data_json = ? WHERE inbox = ? AND message_id = ?`,
		disposition, decidedAt, canonical.String(generic), m.Inbox, m.MessageID)
	tx.Touch("message:" + m.Key)
	return err
}

// Correction is what the owner changes when they confirm: another application, another event type, or a
// new application from the proposal.
type Correction struct {
	AppID  string
	Type   string
	Create bool
}

// Confirmed is a confirmed match: the event it made.
type Confirmed struct {
	Key         string     `json:"key"`
	Application string     `json:"application"`
	Event       apps.Event `json:"event"`
	Created     bool       `json:"created,omitempty"`
}

// Confirm records the owner's confirmation of a match: the event goes on the application, with the
// mail as its source, and the message is matched. A new message (no proposal yet) needs the
// application and the type.
func Confirm(tx *store.Tx, key string, c Correction) (*Confirmed, error) {
	m, err := Get(tx, key)
	if err != nil {
		return nil, err
	}
	if m.Disposition != Pending && m.Disposition != New {
		return nil, fmt.Errorf("message %s is already %s", key, m.Disposition)
	}
	p := m.Proposal
	if p == nil {
		p = &Proposal{}
	}
	app, typ := c.AppID, c.Type
	if app == "" {
		app = p.AppID
	}
	if typ == "" {
		typ = p.Type
	}
	out := &Confirmed{Key: key}
	if app == "" && c.Create {
		if p.NewApplication == nil {
			return nil, fmt.Errorf("message %s does not propose a new application", key)
		}
		a, _, err := apps.Create(tx, apps.NewApplication{Company: p.NewApplication.Company, Role: p.NewApplication.Role, Kind: "company"})
		if err != nil {
			return nil, err
		}
		app, out.Created = a.ID, true
	}
	if app == "" {
		if len(p.Candidates) > 0 {
			return nil, fmt.Errorf("message %s fits several applications (%s): pick one", key, strings.Join(p.Candidates, ", "))
		}
		return nil, fmt.Errorf("message %s has no proposed application: pick one", key)
	}
	if typ == "" || typ == "approved" {
		return nil, fmt.Errorf("message %s needs an event type", key)
	}
	note := m.Snippet
	if note == "" {
		note = m.Subject
	}
	e, err := apps.AddEvent(tx, app, apps.NewEvent{Type: typ, Date: m.Date, DateUnknown: m.Date == "", Note: note,
		Source: apps.Source{Kind: "email", MessageID: m.MessageID, Inbox: m.Inbox}})
	if err != nil {
		return nil, err
	}
	now := store.Timestamp(tx.Now())
	if _, err := tx.Exec(`UPDATE sweep_matches SET status = 'rejected', decided_at = ? WHERE inbox = ? AND message_id = ? AND status = 'proposed'`,
		now, m.Inbox, m.MessageID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`INSERT INTO sweep_matches (inbox, message_id, application_id, event_type, confidence, status, event_id, decided_at)
		VALUES (?, ?, ?, ?, ?, 'confirmed', ?, ?)
		ON CONFLICT (inbox, message_id, application_id) DO UPDATE SET event_type = excluded.event_type, status = 'confirmed',
		  event_id = excluded.event_id, decided_at = excluded.decided_at`,
		m.Inbox, m.MessageID, app, typ, p.Confidence, e.ID, now); err != nil {
		return nil, err
	}
	if err := setState(tx, m, Matched, now, nil, app, e.ID); err != nil {
		return nil, err
	}
	out.Application, out.Event = app, e
	return out, nil
}

// MarkUnrelated sets a waiting message aside (the owner's call on a wrong match).
func MarkUnrelated(tx *store.Tx, key string) (*Message, error) {
	m, err := Get(tx, key)
	if err != nil {
		return nil, err
	}
	if m.Disposition != Pending && m.Disposition != New {
		return nil, fmt.Errorf("message %s is already %s", key, m.Disposition)
	}
	now := store.Timestamp(tx.Now())
	if _, err := tx.Exec(`UPDATE sweep_matches SET status = 'rejected', decided_at = ? WHERE inbox = ? AND message_id = ? AND status = 'proposed'`,
		now, m.Inbox, m.MessageID); err != nil {
		return nil, err
	}
	if err := setState(tx, m, Unrelated, now, nil, "", ""); err != nil {
		return nil, err
	}
	return Get(tx, key)
}

// State is the sweep at a glance: counts by disposition and the inboxes' last sweep.
type State struct {
	Counts  map[string]int `json:"counts"`
	Inboxes []InboxSweep   `json:"inboxes"`
}

// InboxSweep is one inbox's sweep state.
type InboxSweep struct {
	Inbox       string `json:"inbox"`
	Address     string `json:"address,omitempty"`
	LastSwept   string `json:"lastSwept,omitempty"`
	NeedsSignIn string `json:"needsSignIn,omitempty"`
}

// ReadState returns the sweep state.
func ReadState(q store.Queryer) (*State, error) {
	st := &State{Counts: map[string]int{New: 0, Pending: 0, Matched: 0, Unrelated: 0}, Inboxes: []InboxSweep{}}
	rows, err := q.Query(`SELECT disposition, count(*) FROM gmail_messages GROUP BY disposition`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var d string
		var n int
		if err := rows.Scan(&d, &n); err != nil {
			rows.Close()
			return nil, err
		}
		st.Counts[d] = n
	}
	rows.Close()
	rows, err = q.Query(`SELECT key, address, last_swept_at, auth_error FROM gmail_inboxes ORDER BY key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var i InboxSweep
		if err := rows.Scan(&i.Inbox, &i.Address, &i.LastSwept, &i.NeedsSignIn); err != nil {
			return nil, err
		}
		st.Inboxes = append(st.Inboxes, i)
	}
	return st, rows.Err()
}
