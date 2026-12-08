// Package proposals is the one review queue (spec fact-proposals): facts the agent proposes, hint files
// and migrated inbox files. Nothing becomes a fact about the owner without passing through it; accepting
// a facts proposal turns it into a source whose claims go through reconciliation like any other.
package proposals

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"halcyon/internal/lang"
	"slices"
	"strings"
	"time"

	"halcyon/internal/apps"
	"halcyon/internal/canonical"
	"halcyon/internal/databank"
	"halcyon/internal/reconcile"
	"halcyon/internal/store"
)

// Relation is a typed link to another proposal.
type Relation struct {
	Kind     string `json:"kind"` // supersedes_all | supersedes_shared | depends_on | related
	Other    string `json:"other"`
	Sentence string `json:"sentence,omitempty"`
}

// Proposal is one item of the queue.
type Proposal struct {
	ID             string     `json:"id"`
	Kind           string     `json:"kind"`   // facts | hints
	Status         string     `json:"status"` // pending | needs-answer | accepted | rejected
	Document       string     `json:"document"`
	Label          string     `json:"label"`
	Received       string     `json:"received"`
	Origin         string     `json:"origin"`
	Notes          string     `json:"notes,omitempty"`
	Questions      []string   `json:"questions"`
	SchemaGaps     []string   `json:"schemaGaps"`
	Answered       []string   `json:"answered"`
	Excluded       []string   `json:"excluded"`
	AcceptedSource string     `json:"acceptedSource,omitempty"`
	DecidedAt      string     `json:"decidedAt,omitempty"`
	Reason         string     `json:"reason,omitempty"`
	Relations      []Relation `json:"relations"`
	ReplacedBy     []string   `json:"replacedBy,omitempty"` // proposals that supersede all of this one
}

// Waiting reports whether the proposal still waits for the owner.
func (p *Proposal) Waiting() bool { return p.Status == "pending" || p.Status == "needs-answer" }

const columns = `id, kind, status, document_id, label, received, origin, notes, questions_json, schema_gaps_json,
	answered_json, excluded_json, accepted_source, decided_at, reason`

func strs(s string) []string {
	var out []string
	_ = json.Unmarshal([]byte(s), &out)
	if out == nil {
		out = []string{}
	}
	return out
}

func list(v []string) string {
	l := make([]any, len(v))
	for i, s := range v {
		l[i] = s
	}
	return canonical.String(l)
}

func scan(r interface{ Scan(...any) error }) (*Proposal, error) {
	p := &Proposal{}
	var q, g, a, e string
	if err := r.Scan(&p.ID, &p.Kind, &p.Status, &p.Document, &p.Label, &p.Received, &p.Origin, &p.Notes, &q, &g, &a, &e,
		&p.AcceptedSource, &p.DecidedAt, &p.Reason); err != nil {
		return nil, err
	}
	p.Questions, p.SchemaGaps, p.Answered, p.Excluded = strs(q), strs(g), strs(a), strs(e)
	p.Relations = []Relation{}
	return p, nil
}

func relations(q store.Queryer) (map[string][]Relation, error) {
	rows, err := q.Query(`SELECT proposal_id, kind, other_id, sentence FROM proposal_relations ORDER BY proposal_id, kind, other_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]Relation{}
	for rows.Next() {
		var id string
		var r Relation
		if err := rows.Scan(&id, &r.Kind, &r.Other, &r.Sentence); err != nil {
			return nil, err
		}
		out[id] = append(out[id], r)
	}
	return out, rows.Err()
}

// List reads the queue: "waiting" (pending and needs-answer), "decided" (accepted and rejected) or ""
// for all; waiting first, newest first.
func List(q store.Queryer, which string) ([]*Proposal, error) {
	rows, err := q.Query(`SELECT ` + columns + ` FROM proposals ORDER BY CASE WHEN status IN ('pending', 'needs-answer') THEN 0 ELSE 1 END, received DESC, id`)
	if err != nil {
		return nil, err
	}
	var all []*Proposal
	for rows.Next() {
		p, err := scan(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		all = append(all, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rels, err := relations(q)
	if err != nil {
		return nil, err
	}
	byID := map[string]*Proposal{}
	for _, p := range all {
		byID[p.ID] = p
		if r := rels[p.ID]; r != nil {
			p.Relations = r
		}
	}
	for _, p := range all {
		for _, r := range p.Relations {
			if o := byID[r.Other]; o != nil && r.Kind == "supersedes_all" && p.Status != "rejected" {
				o.ReplacedBy = append(o.ReplacedBy, p.ID)
			}
		}
	}
	out := []*Proposal{}
	for _, p := range all {
		if which == "" || (which == "waiting") == p.Waiting() {
			out = append(out, p)
		}
	}
	return out, nil
}

// ErrNotFound is an unknown proposal.
var ErrNotFound = errors.New("no such proposal")

// FileID is a proposal's id without its date: the id the legacy inbox file carried, which migrated
// applications use in their allowances.
func FileID(id string) string {
	if len(id) > 11 && id[4] == '-' && id[7] == '-' && id[10] == '-' {
		return id[11:]
	}
	return id
}

// Get reads one proposal with its relations, by its id or, when that is unambiguous, its file id.
func Get(q store.Queryer, ref string) (*Proposal, error) {
	all, err := List(q, "")
	if err != nil {
		return nil, err
	}
	return Resolve(all, ref)
}

// Resolve finds a proposal in a list read by List, by its id or its unambiguous file id.
func Resolve(all []*Proposal, ref string) (*Proposal, error) {
	var byFile []*Proposal
	for _, p := range all {
		if p.ID == ref {
			return p, nil
		}
		if FileID(p.ID) == ref {
			byFile = append(byFile, p)
		}
	}
	switch len(byFile) {
	case 1:
		return byFile[0], nil
	case 0:
		return nil, fmt.Errorf("%w: %s", ErrNotFound, ref)
	}
	return nil, fmt.Errorf("%s names %d proposals; use the full id", ref, len(byFile))
}

// Inbox is the bookkeeping block of a proposal file (project-cv's inbox contract).
type Inbox struct {
	Received   string   `json:"received"`
	From       string   `json:"from"`
	Status     string   `json:"status"`
	Questions  []string `json:"questions"`
	SchemaGaps []string `json:"schemaGaps"`
	Answered   []string `json:"answered,omitempty"`
}

// Relations are the typed relations a new proposal declares.
type Relations struct {
	Supersedes       []string `json:"supersedes,omitempty"`       // replaces all of these
	SupersedesShared []string `json:"supersedesShared,omitempty"` // replaces only the records both carry
	DependsOn        []string `json:"dependsOn,omitempty"`        // accept these first
}

type proposalFile struct {
	Inbox     *Inbox     `json:"inbox"`
	Relations *Relations `json:"relations"`
}

// Propose puts a facts proposal in the queue: a source document (id, label, document, lang, priority,
// records…) with an optional inbox block and typed relations. It enters pending, or needs-answer when it
// carries questions, and never reaches the databank until accepted. With an application, the proposal
// is linked to it.
func Propose(tx *store.Tx, raw []byte, origin, appID string) (*Proposal, error) {
	var generic map[string]any
	if err := json.Unmarshal(raw, &generic); err != nil {
		return nil, fmt.Errorf("a proposal is a JSON object: %w", err)
	}
	var meta proposalFile
	_ = json.Unmarshal(raw, &meta)
	delete(generic, "inbox")
	delete(generic, "relations")
	srcBytes, err := json.Marshal(generic)
	if err != nil {
		return nil, err
	}
	src, err := reconcile.ParseSource(srcBytes)
	if err != nil {
		return nil, err
	}
	if src.Label == "" || src.Document == "" || !lang.Known(src.Lang) || len(src.Records) == 0 {
		return nil, errors.New("a proposal needs a label, the document it comes from, a supported lang (the document's language), and at least one record")
	}
	if _, err := reconcile.ExtractClaims(src); err != nil {
		return nil, fmt.Errorf("the proposal's records: %w", err)
	}
	in := Inbox{}
	if meta.Inbox != nil {
		in = *meta.Inbox
	}
	now := tx.Now()
	if in.Received == "" {
		in.Received = now.In(time.Local).Format("2006-01-02")
	}
	if origin == "" {
		origin = "halcyon"
	}
	if appID != "" {
		if _, err := apps.Get(tx, appID); err != nil {
			return nil, err
		}
		origin += ": application " + appID
	}
	in.From = origin
	status := "pending"
	if len(in.Questions) > 0 {
		status = "needs-answer"
	}
	id := in.Received + "-" + strings.Trim(strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' {
			return r
		}
		if r >= 'A' && r <= 'Z' {
			return r + 32
		}
		return '-'
	}, src.ID), "-")
	base := id
	for n := 2; ; n++ {
		var one int
		err := tx.QueryRow(`SELECT 1 FROM proposals WHERE id = ?`, id).Scan(&one)
		if errors.Is(err, sql.ErrNoRows) {
			break
		} else if err != nil {
			return nil, err
		}
		id = fmt.Sprintf("%s-%d", base, n)
	}
	doc, _, err := tx.Ingest(store.NewDocument{Kind: store.KindProposal, Bytes: raw, Path: "proposals/" + id + ".json", Lang: src.Lang,
		Label: src.Label, Mime: "application/json"})
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`INSERT INTO proposals (id, kind, status, document_id, label, received, origin, notes, questions_json, schema_gaps_json, answered_json)
		VALUES (?, 'facts', ?, ?, ?, ?, ?, ?, ?, ?, ?)`, id, status, doc.ID, src.Label, in.Received, in.From, src.Notes,
		list(in.Questions), list(in.SchemaGaps), list(in.Answered)); err != nil {
		return nil, err
	}
	if r := meta.Relations; r != nil {
		for kind, others := range map[string][]string{"supersedes_all": r.Supersedes, "supersedes_shared": r.SupersedesShared, "depends_on": r.DependsOn} {
			for _, o := range others {
				if _, err := Get(tx, o); err != nil {
					return nil, fmt.Errorf("relation %s: %w", kind, err)
				}
				if _, err := tx.Exec(`INSERT OR IGNORE INTO proposal_relations (proposal_id, kind, other_id) VALUES (?, ?, ?)`, id, kind, o); err != nil {
					return nil, err
				}
			}
		}
	}
	if appID != "" {
		link := map[string]any{"id": src.ID, "status": status}
		if _, err := tx.Exec(`INSERT OR REPLACE INTO application_proposals (application_id, proposal_id, data_json) VALUES (?, ?, ?)`,
			appID, id, canonical.String(link)); err != nil {
			return nil, err
		}
	}
	tx.Touch("proposal:" + id)
	tx.Detail("proposed %s (%d record(s))", id, len(src.Records))
	return Get(tx, id)
}

// Answer records the owner's answer to one open question; with none left, a needs-answer proposal goes
// back to pending.
func Answer(tx *store.Tx, id, question, answer string) (*Proposal, error) {
	p, err := Get(tx, id)
	if err != nil {
		return nil, err
	}
	i := slices.Index(p.Questions, question)
	if i < 0 {
		return nil, fmt.Errorf("%s has no open question %q", p.ID, question)
	}
	if strings.TrimSpace(answer) == "" {
		return nil, errors.New("an answer cannot be empty")
	}
	p.Questions = slices.Delete(slices.Clone(p.Questions), i, i+1)
	p.Answered = append(p.Answered, question+" → "+strings.TrimSpace(answer))
	if len(p.Questions) == 0 && p.Status == "needs-answer" {
		p.Status = "pending"
	}
	if _, err := tx.Exec(`UPDATE proposals SET questions_json = ?, answered_json = ?, status = ? WHERE id = ?`,
		list(p.Questions), list(p.Answered), p.Status, p.ID); err != nil {
		return nil, err
	}
	tx.Touch("proposal:" + p.ID)
	return p, nil
}

// SettleGap settles one schema gap the way the legacy inbox did: the schema stays as it is and the
// information stays in the record's note. The owner's comment, if any, is kept with it.
func SettleGap(tx *store.Tx, id, gap, comment string) (*Proposal, error) {
	p, err := Get(tx, id)
	if err != nil {
		return nil, err
	}
	if !p.Waiting() {
		return nil, fmt.Errorf("%s is already %s", p.ID, p.Status)
	}
	i := slices.Index(p.SchemaGaps, gap)
	if i < 0 {
		return nil, fmt.Errorf("%s has no open schema gap %q", p.ID, gap)
	}
	p.SchemaGaps = slices.Delete(slices.Clone(p.SchemaGaps), i, i+1)
	line := "schema gap kept in the note, schema unchanged (" + gap + ")"
	if c := strings.TrimSpace(comment); c != "" {
		line += " → " + c
	}
	p.Answered = append(p.Answered, line)
	if _, err := tx.Exec(`UPDATE proposals SET schema_gaps_json = ?, answered_json = ? WHERE id = ?`,
		list(p.SchemaGaps), list(p.Answered), p.ID); err != nil {
		return nil, err
	}
	tx.Touch("proposal:" + p.ID)
	return p, nil
}

// AcceptBlocker says why a proposal cannot be accepted, or "" when it can.
func AcceptBlocker(q store.Queryer, p *Proposal) (string, error) {
	switch {
	case !p.Waiting():
		return "already " + p.Status, nil
	case len(p.Questions) > 0:
		return fmt.Sprintf("%d open question(s)", len(p.Questions)), nil
	case len(p.SchemaGaps) > 0:
		return fmt.Sprintf("%d schema gap(s)", len(p.SchemaGaps)), nil
	}
	for _, r := range p.Relations {
		if r.Kind != "depends_on" {
			continue
		}
		o, err := Get(q, r.Other)
		if errors.Is(err, ErrNotFound) {
			return fmt.Sprintf("it depends on %s, which is not in the queue", r.Other), nil
		} else if err != nil {
			return "", err
		}
		if o.Status != "accepted" {
			return fmt.Sprintf("accept %s first (it is %s)", o.ID, o.Status), nil
		}
	}
	return "", nil
}

// reconcileCodes are build errors that are questions for reconciliation, not a broken build: a new
// source is expected to disagree with older ones sometimes (project-cv's RECONCILE_CODES).
var reconcileCodes = map[string]bool{"unresolved-conflict": true, "decision-stale": true, "decision-source-gone": true,
	"metric-mismatch": true, "coverage-gap": true, "drafted-value": true}

func errorKeys(b *reconcile.Built) map[string]bool {
	out := map[string]bool{}
	for _, w := range b.Warnings {
		if w.Severity == "error" {
			out[w.Code+" "+w.Path] = true
		}
	}
	return out
}

// issueKeys are the schema issues a build already had, as "path: message". An accept is refused only for
// issues it adds: a databank that does not validate yet (a first proposal over an empty store, say) can
// still grow one source at a time.
func issueKeys(b *reconcile.Built) map[string]bool {
	out := map[string]bool{}
	for _, i := range b.Issues {
		out[i.Path+": "+i.Message] = true
	}
	return out
}

func build(q store.Queryer, now time.Time) (*reconcile.Built, error) {
	l, err := databank.Load(q)
	if err != nil {
		return nil, err
	}
	return reconcile.Build(l.Sources, l.PerSource, l.Decisions, now, l.Options(reconcile.Options{})), nil
}

// AcceptResult is what accepting did.
type AcceptResult struct {
	Proposal     *Proposal `json:"proposal"`
	Source       string    `json:"source,omitempty"`
	NewQuestions int       `json:"newQuestions"` // conflicts the new source raised, for `halcyon reconcile`
}

// BuildRefused is an accept the build would not take; nothing was changed.
type BuildRefused struct{ Details []string }

func (e *BuildRefused) Error() string {
	return "the build does not pass with this source; nothing was changed:\n  " + strings.Join(e.Details, "\n  ")
}

// Accept accepts a proposal. A hints proposal just becomes usable. A facts proposal becomes a source
// (without the records left out) and is kept only if it adds no schema issue and no error the build
// did not already have; its conflicts become reconciliation questions. Run it inside a write, which a refused
// accept rolls back.
func Accept(tx *store.Tx, id string, exclude []string) (*AcceptResult, error) {
	p, err := Get(tx, id)
	if err != nil {
		return nil, err
	}
	if why, err := AcceptBlocker(tx, p); err != nil {
		return nil, err
	} else if why != "" {
		return nil, fmt.Errorf("cannot accept %s: %s", p.ID, why)
	}
	now := tx.Now()
	res := &AcceptResult{}
	if p.Kind == "facts" {
		raw, err := store.DocumentBytes(tx, p.Document)
		if err != nil {
			return nil, err
		}
		var generic map[string]any
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		if err := dec.Decode(&generic); err != nil {
			return nil, err
		}
		delete(generic, "inbox")
		delete(generic, "relations")
		recs, _ := generic["records"].([]any)
		var keys []string
		for _, r := range recs {
			m, _ := r.(map[string]any)
			keys = append(keys, fmt.Sprint(m["collection"], "/", m["key"]))
		}
		for _, k := range exclude {
			if !slices.Contains(keys, k) {
				return nil, fmt.Errorf("%s is not a record of this proposal", k)
			}
		}
		if len(exclude) > 0 && len(exclude) >= len(keys) {
			return nil, errors.New("every record is left out; reject the proposal instead")
		}
		if len(exclude) > 0 {
			kept := []any{}
			for i, r := range recs {
				if !slices.Contains(exclude, keys[i]) {
					kept = append(kept, r)
				}
			}
			generic["records"] = kept
		}
		srcRaw, err := canonical.MarshalIndent(generic)
		if err != nil {
			return nil, err
		}
		src, err := reconcile.ParseSource(srcRaw)
		if err != nil {
			return nil, err
		}
		var taken int
		if err := tx.QueryRow(`SELECT count(*) FROM sources WHERE id = ?`, src.ID).Scan(&taken); err != nil {
			return nil, err
		}
		if taken > 0 {
			return nil, fmt.Errorf("a source %q already exists; give the proposal its own id", src.ID)
		}
		before, err := build(tx, now)
		if err != nil {
			return nil, err
		}
		if _, err := databank.PutSource(tx, src, srcRaw, "proposals/"+p.ID+".json", -1); err != nil {
			return nil, err
		}
		after, err := build(tx, now)
		if err != nil {
			return nil, err
		}
		was := errorKeys(before)
		had := issueKeys(before)
		var details []string
		for _, i := range after.Issues {
			if !had[i.Path+": "+i.Message] {
				details = append(details, i.Path+": "+i.Message)
			}
		}
		for _, w := range after.Warnings {
			if w.Severity == "error" && !was[w.Code+" "+w.Path] && !reconcileCodes[w.Code] {
				details = append(details, w.Path+": "+w.Message)
			}
		}
		if len(details) > 0 {
			return nil, &BuildRefused{Details: details}
		}
		res.Source = src.ID
		open := map[string]bool{}
		for _, q := range before.Questions {
			open[string(q.Kind)+" "+q.Path] = true
		}
		for _, q := range after.Questions {
			if !open[string(q.Kind)+" "+q.Path] {
				res.NewQuestions++
			}
		}
	}
	if _, err := tx.Exec(`UPDATE proposals SET status = 'accepted', accepted_source = ?, decided_at = ?, excluded_json = ? WHERE id = ?`,
		res.Source, store.Timestamp(now), list(exclude), p.ID); err != nil {
		return nil, err
	}
	tx.Touch("proposal:" + p.ID)
	tx.Detail("accepted %s", p.ID)
	if res.Proposal, err = Get(tx, p.ID); err != nil {
		return nil, err
	}
	return res, nil
}

// Reject sets a proposal aside; the decision and its reason are kept.
func Reject(tx *store.Tx, id, reason string) (*Proposal, error) {
	p, err := Get(tx, id)
	if err != nil {
		return nil, err
	}
	if !p.Waiting() {
		return nil, fmt.Errorf("%s is already %s", p.ID, p.Status)
	}
	if _, err := tx.Exec(`UPDATE proposals SET status = 'rejected', decided_at = ?, reason = ? WHERE id = ?`,
		store.Timestamp(tx.Now()), strings.TrimSpace(reason), p.ID); err != nil {
		return nil, err
	}
	tx.Touch("proposal:" + p.ID)
	tx.Detail("rejected %s", p.ID)
	return Get(tx, p.ID)
}

// RejectReplaced rejects, in one action, every waiting proposal that another one supersedes entirely.
func RejectReplaced(tx *store.Tx, id string) ([]*Proposal, error) {
	p, err := Get(tx, id)
	if err != nil {
		return nil, err
	}
	if len(p.ReplacedBy) == 0 {
		return nil, fmt.Errorf("no proposal replaces %s entirely", p.ID)
	}
	r, err := Reject(tx, p.ID, "replaced by "+strings.Join(p.ReplacedBy, ", "))
	if err != nil {
		return nil, err
	}
	return []*Proposal{r}, nil
}

// Allow records on one application that the owner allowed a pending proposal to be cited there before
// review. The allowance is the application's alone; any other application still needs its own.
func Allow(tx *store.Tx, appID, ref, note string) (*apps.Application, error) {
	p, err := Get(tx, ref)
	if err != nil {
		return nil, err
	}
	switch p.Status {
	case "accepted":
		return nil, fmt.Errorf("%s is already accepted; it needs no allowance", p.ID)
	case "rejected":
		return nil, fmt.Errorf("%s was rejected; it cannot be cited", p.ID)
	case "needs-answer":
		return nil, fmt.Errorf("%s has open questions; answer them first", p.ID)
	}
	a, err := apps.Get(tx, appID)
	if err != nil {
		return nil, err
	}
	list := slices.Clone(a.Unreviewed)
	for _, u := range list {
		if u.Proposal == p.ID || u.Proposal == FileID(p.ID) && Resolves(tx, u.Proposal, p.ID) {
			return a, nil
		}
	}
	list = append(list, apps.Unreviewed{Proposal: p.ID, Note: strings.TrimSpace(note)})
	return apps.Edit(tx, appID, apps.Update{Unreviewed: &list})
}

// Resolves reports whether a reference (an id or a file id) names the proposal id.
func Resolves(q store.Queryer, ref, id string) bool {
	p, err := Get(q, ref)
	return err == nil && p.ID == id
}

// Allowed reports whether an application may cite a proposal that is not accepted.
func Allowed(q store.Queryer, a *apps.Application, id string) bool {
	for _, u := range a.Unreviewed {
		if Resolves(q, u.Proposal, id) {
			return true
		}
	}
	return false
}
