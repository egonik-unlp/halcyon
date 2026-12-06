package apps

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"halcyon/internal/canonical"
	"halcyon/internal/gmail"
	"halcyon/internal/store"
)

// EventTypes are the typed events of an application. `approved` is the owner's review of the package
// (D19): it gates submission and never moves the stage.
var EventTypes = []string{"submitted", "submit-blocked", "acknowledged", "assessment", "interview", "offer",
	"rejected", "no-reply", "withdrawn", "approved"}

// SourceKinds say where an event came from. `apply` and `dashboard` are legacy kinds kept for the
// migrated events; new events made by the agent are `agent`.
var SourceKinds = []string{"manual", "agent", "email", "migrated", "apply", "dashboard"}

// Source is where an event came from; an email source names its message.
type Source struct {
	Kind      string `json:"kind"`
	MessageID string `json:"messageId,omitempty"`
	Inbox     string `json:"inbox,omitempty"`
}

// Evidence is a submission's confirmation: its text and/or a file in the package.
type Evidence struct {
	Text string `json:"text,omitempty"`
	File string `json:"file,omitempty"`
}

// Agreement is one set of terms on a form, as the owner saw it in the review.
type Agreement struct {
	Label     string   `json:"label"`
	Text      string   `json:"text"`
	Summary   string   `json:"summary"`
	Link      string   `json:"link,omitempty"`
	Required  bool     `json:"required"`
	Accepted  bool     `json:"accepted"`
	Flags     []string `json:"flags,omitempty"`
	DecidedBy string   `json:"decidedBy"` // standing-answer | owner ("eduardo" in migrated events)
}

// Approval is what an `approved` event covers: each artifact at the store revision the owner saw.
type Approval struct {
	Artifacts map[string]int64 `json:"artifacts"`
}

// Event is one dated thing that happened to an application.
type Event struct {
	ID         string      `json:"id"`
	Type       string      `json:"type"`
	Date       string      `json:"date"` // YYYY-MM-DD; with dateKnown false, the day it was recorded
	DateKnown  bool        `json:"dateKnown"`
	Source     Source      `json:"source"`
	Note       string      `json:"note,omitempty"`
	Documents  []string    `json:"documents,omitempty"`
	Evidence   *Evidence   `json:"evidence,omitempty"`
	Agreements []Agreement `json:"agreements,omitempty"`
	Approval   *Approval   `json:"approval,omitempty"`
	RecordedAt string      `json:"recordedAt,omitempty"`
}

func orEmptyEvents(e []Event) []Event {
	if e == nil {
		return []Event{}
	}
	return e
}

func scanEvent(r interface{ Scan(...any) error }) (string, Event, error) {
	var app, src, data string
	var known int
	var e Event
	if err := r.Scan(&app, &e.ID, &e.Type, &e.Date, &known, &src, &data); err != nil {
		return "", e, err
	}
	e.DateKnown = known == 1
	if err := json.Unmarshal([]byte(src), &e.Source); err != nil {
		return "", e, fmt.Errorf("event %s/%s: source: %w", app, e.ID, err)
	}
	if err := json.Unmarshal([]byte(data), &e); err != nil {
		return "", e, fmt.Errorf("event %s/%s: %w", app, e.ID, err)
	}
	return app, e, nil
}

const eventColumns = `application_id, id, type, date, date_known, source_json, data_json`

func eventNumber(id string) int {
	n, _ := strconv.Atoi(strings.TrimPrefix(id, "e"))
	return n
}

// sortRecorded orders events as they were recorded (e1, e2, … e10).
func sortRecorded(es []Event) {
	sort.SliceStable(es, func(i, j int) bool { return eventNumber(es[i].ID) < eventNumber(es[j].ID) })
}

func events(q store.Queryer, app string) ([]Event, error) {
	rows, err := q.Query(`SELECT `+eventColumns+` FROM events WHERE application_id = ?`, app)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Event{}
	for rows.Next() {
		_, e, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	sortRecorded(out)
	return out, rows.Err()
}

func allEvents(q store.Queryer) (map[string][]Event, error) {
	rows, err := q.Query(`SELECT ` + eventColumns + ` FROM events`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]Event{}
	for rows.Next() {
		app, e, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		out[app] = append(out[app], e)
	}
	for _, es := range out {
		sortRecorded(es)
	}
	return out, rows.Err()
}

// Chronological orders events by date, then in the order they were recorded.
func Chronological(es []Event) []Event {
	out := slices.Clone(es)
	sortRecorded(out)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Date < out[j].Date })
	return out
}

// pipeline is the stage order; `submit-blocked` and `acknowledged` are weak and never move a stage back.
var pipeline = map[string]int{"submit-blocked": 0, "submitted": 1, "acknowledged": 2, "assessment": 3, "interview": 4, "offer": 5}
var weak = map[string]bool{"submit-blocked": true, "acknowledged": true}

// ClosedStages end an application.
var ClosedStages = []string{"rejected", "no-reply", "withdrawn"}

// Stage is an application's current stage and the event that set it.
type Stage struct {
	Stage string `json:"stage"`
	Event Event  `json:"event"`
}

// StageOf is the latest event that moves the stage. A weak event only sets it when there is no stage
// yet or the stage is earlier in the pipeline, so a late acknowledgement never undoes an interview or a
// rejection. An approval is not a stage.
func StageOf(es []Event) *Stage {
	var cur *Stage
	for _, e := range Chronological(es) {
		if e.Type == "approved" {
			continue
		}
		if weak[e.Type] {
			rank := -1
			if cur != nil {
				r, ok := pipeline[cur.Stage]
				if !ok {
					continue // closed or offer-like stages are never undone by a weak event
				}
				rank = r
			}
			if rank >= pipeline[e.Type] {
				continue
			}
		}
		cur = &Stage{Stage: e.Type, Event: e}
	}
	return cur
}

// StageLabel is "interview (2026-12-10)", "rejected (date unknown)", or "no events".
func StageLabel(s *Stage) string {
	if s == nil {
		return "no events"
	}
	if !s.Event.DateKnown {
		return s.Stage + " (date unknown)"
	}
	return s.Stage + " (" + s.Event.Date + ")"
}

// AppliedOn is the day it went out: the first `submitted` event, else the earliest event, else creation.
func AppliedOn(a *Application) string {
	es := Chronological(a.Events)
	for _, e := range es {
		if e.Type == "submitted" {
			return e.Date
		}
	}
	for _, e := range es {
		if e.Type != "approved" {
			return e.Date
		}
	}
	if len(a.CreatedAt) >= 10 {
		return a.CreatedAt[:10]
	}
	return a.CreatedAt
}

// NewEvent is an event to record.
type NewEvent struct {
	Type        string
	Date        string // YYYY-MM-DD; empty is today (or, with DateUnknown, the day it is recorded)
	DateUnknown bool
	Source      Source // empty is manual
	Note        string
	Documents   []string
	Evidence    string // confirmation text
	// A file to keep as evidence (evidence/<event id>-<name> in the package).
	EvidenceName  string
	EvidenceBytes []byte
	Agreements    []Agreement
	Channel       string
}

// AddEvent records an event. Only the record and its evidence change: letters, CVs and their
// citations are left alone.
func AddEvent(tx *store.Tx, appID string, in NewEvent) (Event, error) {
	a, err := Get(tx, appID)
	if err != nil {
		return Event{}, err
	}
	if in.Type == "approved" {
		return Event{}, errors.New("record an approval with apps.Approve: it names what was reviewed")
	}
	return addEvent(tx, a, in, nil)
}

func addEvent(tx *store.Tx, a *Application, in NewEvent, approval *Approval) (Event, error) {
	if !slices.Contains(EventTypes, in.Type) {
		return Event{}, fmt.Errorf("event type must be one of %s, got %q", strings.Join(EventTypes, ", "), in.Type)
	}
	if in.Date != "" && in.DateUnknown {
		return Event{}, errors.New("give either a date or date unknown, not both")
	}
	date := in.Date
	if date == "" {
		date = tx.Now().In(time.Local).Format("2006-01-02")
	}
	if !validDate(date) {
		return Event{}, fmt.Errorf("date must be YYYY-MM-DD, got %q", in.Date)
	}
	src := in.Source
	if src.Kind == "" {
		src.Kind = "manual"
	}
	if !slices.Contains(SourceKinds, src.Kind) {
		return Event{}, fmt.Errorf("source must be one of %s, got %q", strings.Join(SourceKinds, ", "), src.Kind)
	}
	if src.Kind == "email" && (src.MessageID == "" || src.Inbox == "") {
		return Event{}, errors.New("an email source needs a message id and an inbox")
	}
	n := 0
	for _, e := range a.Events {
		n = max(n, eventNumber(e.ID))
	}
	e := Event{ID: fmt.Sprintf("e%d", n+1), Type: in.Type, Date: date, DateKnown: !in.DateUnknown, Source: src,
		Note: strings.TrimSpace(in.Note), Documents: in.Documents, Agreements: in.Agreements, Approval: approval,
		RecordedAt: store.Timestamp(tx.Now())}
	for _, ag := range in.Agreements {
		if ag.Label == "" || ag.Text == "" || ag.Summary == "" || (ag.DecidedBy != "standing-answer" && ag.DecidedBy != "owner" && ag.DecidedBy != "eduardo") {
			return Event{}, errors.New("an agreement needs a label, the form's text, a plain summary and who decided it (standing-answer or eduardo)")
		}
	}
	if in.Evidence != "" || len(in.EvidenceBytes) > 0 {
		e.Evidence = &Evidence{Text: in.Evidence}
	}
	if len(in.EvidenceBytes) > 0 {
		name := "evidence/" + e.ID + "-" + filepath.Base(in.EvidenceName)
		doc, _, err := tx.Ingest(store.NewDocument{Kind: store.KindFile, Bytes: in.EvidenceBytes, Path: a.ID + "/" + name,
			Label: a.Company + " " + in.Type + " evidence"})
		if err != nil {
			return Event{}, err
		}
		if err := attach(tx, a.ID, name, doc.ID); err != nil {
			return Event{}, err
		}
		e.Evidence.File = name
	}
	if err := insertEvent(tx, a.ID, e); err != nil {
		return Event{}, err
	}
	if in.Channel != "" {
		a.Channel = in.Channel
		if err := save(tx, a); err != nil {
			return Event{}, err
		}
	}
	// Each submission adds its company to the Gmail registry the "Job Search" filters are built from.
	if e.Type == "submitted" {
		date := e.Date
		if date == "" {
			date = store.Timestamp(tx.Now())[:10]
		}
		if _, _, err := gmail.Register(tx, a.Company, a.ID, date); err != nil {
			return Event{}, err
		}
	}
	tx.Touch("application:" + a.ID)
	tx.Detail("%s %s %s", a.ID, e.ID, e.Type)
	return e, nil
}

func insertEvent(tx *store.Tx, app string, e Event) error {
	data := map[string]any{}
	decodeInto(e, &data)
	for _, k := range []string{"id", "type", "date", "dateKnown", "source"} {
		delete(data, k)
	}
	known := 0
	if e.DateKnown {
		known = 1
	}
	generic, err := canonical.Decode(mustJSON(data))
	if err != nil {
		return err
	}
	srcGeneric, err := canonical.Decode(mustJSON(e.Source))
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO events (`+eventColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (application_id, id) DO UPDATE SET data_json = excluded.data_json`,
		app, e.ID, e.Type, e.Date, known, canonical.String(srcGeneric), canonical.String(generic))
	return err
}

// SetEventNote replaces one event's note (empty removes it); nothing else about the event changes.
func SetEventNote(tx *store.Tx, appID, eventID, note string) (Event, error) {
	a, err := Get(tx, appID)
	if err != nil {
		return Event{}, err
	}
	i := slices.IndexFunc(a.Events, func(e Event) bool { return e.ID == eventID })
	if i < 0 {
		return Event{}, fmt.Errorf("application %s has no event %s", appID, eventID)
	}
	note = strings.TrimSpace(note)
	if len([]rune(note)) > 1000 {
		return Event{}, errors.New("keep the note under 1000 characters")
	}
	e := a.Events[i]
	e.Note = note
	if err := insertEvent(tx, appID, e); err != nil {
		return Event{}, err
	}
	tx.Touch("application:" + appID)
	return e, nil
}

// ApprovalMaxAge bounds "in the current session": an approval older than this no longer clears the
// submit step, even if nothing changed since.
const ApprovalMaxAge = 12 * time.Hour

// Approve records the owner's approval of an application's package: every letter, tailored CV and
// answers artifact, at the revision they reviewed. It is scoped to this one application.
func Approve(tx *store.Tx, appID, note string) (Event, error) {
	a, err := Get(tx, appID)
	if err != nil {
		return Event{}, err
	}
	arts, err := artifactRevisions(tx, appID)
	if err != nil {
		return Event{}, err
	}
	if len(arts) == 0 {
		return Event{}, fmt.Errorf("application %s has nothing to approve yet (no letter, CV or answers)", appID)
	}
	if why, err := ReadyBlocker(tx, appID); err != nil {
		return Event{}, err
	} else if why != "" {
		return Event{}, fmt.Errorf("%s cannot be approved yet: %s", appID, why)
	}
	return addEvent(tx, a, NewEvent{Type: "approved", Note: note}, &Approval{Artifacts: arts})
}

func artifactRevisions(q store.Queryer, appID string) (map[string]int64, error) {
	rows, err := q.Query(`SELECT id, revision FROM artifacts WHERE application_id = ?`, appID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var id string
		var rev int64
		if err := rows.Scan(&id, &rev); err != nil {
			return nil, err
		}
		out[id] = rev
	}
	return out, rows.Err()
}

// SubmitGate explains why an application may not be submitted yet, or returns "" when the owner's
// latest approval of it covers every artifact as it stands now and is recent enough. An approval of
// another application never counts.
func SubmitGate(q store.Queryer, appID string, now time.Time) (string, error) {
	a, err := Get(q, appID)
	if err != nil {
		return "", err
	}
	var last *Event
	for i := range a.Events {
		if a.Events[i].Type == "approved" && a.Events[i].Approval != nil {
			last = &a.Events[i]
		}
	}
	if last == nil {
		return fmt.Sprintf("%s's letter, CV and answers are not approved yet", appID), nil
	}
	if at, err := time.Parse(time.RFC3339, last.RecordedAt); err == nil && now.Sub(at) > ApprovalMaxAge {
		return fmt.Sprintf("the approval of %s is from %s; review it again in this session", appID, last.RecordedAt), nil
	}
	current, err := artifactRevisions(q, appID)
	if err != nil {
		return "", err
	}
	var changed []string
	for id, rev := range current {
		if seen, ok := last.Approval.Artifacts[id]; !ok || seen != rev {
			changed = append(changed, id)
		}
	}
	slices.Sort(changed)
	if len(changed) > 0 {
		return fmt.Sprintf("%s changed after the approval: %s", appID, strings.Join(changed, ", ")), nil
	}
	return "", nil
}
