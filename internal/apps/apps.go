// Package apps is the application package (spec job-applications): one record per posting, the
// posting as an immutable document, typed events, and the stage derived from them (design D19). It is
// a port of project-cover-letter's applications.ts onto the store.
package apps

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"

	"halcyon/internal/canonical"
	"halcyon/internal/store"
)

// Input says how the application started: from a posting's text, a posting's URL, or a company alone.
type Input struct {
	Kind string `json:"kind"` // posting-text | posting-url | company
	URL  string `json:"url,omitempty"`
	File string `json:"file,omitempty"` // the posting's name inside the package (posting.md)
}

// Unreviewed is a fact used under an explicit allowance before its proposal was accepted.
type Unreviewed struct {
	Proposal string `json:"proposal"`
	Note     string `json:"note,omitempty"`
}

// Application is one application record. Its stage is derived from its events, never stored.
type Application struct {
	ID               string       `json:"id"`
	Company          string       `json:"company"`
	Role             string       `json:"role,omitempty"`
	Status           string       `json:"status"` // draft | done
	Channel          string       `json:"channel,omitempty"`
	PostingDocument  string       `json:"postingDocument,omitempty"`
	CreatedAt        string       `json:"createdAt"`
	Input            Input        `json:"input"`
	Languages        []string     `json:"languages"`
	Formats          []string     `json:"formats"`
	ClientAllowances []string     `json:"clientAllowances"`
	Unreviewed       []Unreviewed `json:"unreviewed"`
	Contacts         []Contact    `json:"contacts"` // people in this process (recruiters, …): senders the sweep follows
	Events           []Event      `json:"events"`
	Stage            *Stage       `json:"stage"`

	data map[string]any // data_json as stored, so members this version does not know survive a save
}

// ErrNotFound is an unknown application id.
var ErrNotFound = errors.New("no such application")

var (
	marksRe   = regexp.MustCompile(`\p{Mn}+`)
	nonAlnum  = regexp.MustCompile(`[^a-z0-9]+`)
	isoDateRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
)

// Slugify is a company's slug: accents dropped, lower case, dashes, at most 48 characters.
func Slugify(text string) string {
	s := marksRe.ReplaceAllString(norm.NFKD.String(text), "")
	s = strings.Trim(nonAlnum.ReplaceAllString(strings.ToLower(s), "-"), "-")
	if len(s) > 48 {
		s = s[:48]
	}
	if s == "" {
		return "company"
	}
	return s
}

func toStrings(v any) []string {
	var out []string
	for _, x := range asList(v) {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return orEmptyStrings(out)
}

func asList(v any) []any { l, _ := v.([]any); return l }

func orEmptyStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func decodeInto(v any, dst any) {
	b, _ := json.Marshal(v)
	_ = json.Unmarshal(b, dst)
}

const appColumns = `id, company, role, status, channel, posting_document_id, created_at, data_json`

func scanApp(r interface{ Scan(...any) error }) (*Application, error) {
	a := &Application{}
	var data string
	if err := r.Scan(&a.ID, &a.Company, &a.Role, &a.Status, &a.Channel, &a.PostingDocument, &a.CreatedAt, &data); err != nil {
		return nil, err
	}
	a.data = map[string]any{}
	if data != "" {
		if err := json.Unmarshal([]byte(data), &a.data); err != nil {
			return nil, fmt.Errorf("application %s: data_json: %w", a.ID, err)
		}
	}
	decodeInto(a.data["input"], &a.Input)
	a.Languages = toStrings(a.data["languages"])
	a.Formats = toStrings(a.data["formats"])
	a.ClientAllowances = toStrings(a.data["clientAllowances"])
	decodeInto(a.data["unreviewed"], &a.Unreviewed)
	if a.Unreviewed == nil {
		a.Unreviewed = []Unreviewed{}
	}
	a.Contacts = contactsOf(a.data)
	return a, nil
}

// Get reads one application with its events and stage.
func Get(q store.Queryer, id string) (*Application, error) {
	a, err := scanApp(q.QueryRow(`SELECT `+appColumns+` FROM applications WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, id)
	} else if err != nil {
		return nil, err
	}
	if a.Events, err = events(q, id); err != nil {
		return nil, err
	}
	a.Stage = StageOf(a.Events)
	return a, nil
}

// List reads every application, oldest first, with events and stage.
func List(q store.Queryer) ([]*Application, error) {
	rows, err := q.Query(`SELECT ` + appColumns + ` FROM applications ORDER BY created_at, id`)
	if err != nil {
		return nil, err
	}
	var out []*Application
	for rows.Next() {
		a, err := scanApp(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, a)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	all, err := allEvents(q)
	if err != nil {
		return nil, err
	}
	for _, a := range out {
		a.Events = orEmptyEvents(all[a.ID])
		a.Stage = StageOf(a.Events)
	}
	return out, nil
}

// save writes the record's columns and its data_json, keeping members it does not model.
func save(tx *store.Tx, a *Application) error {
	if a.data == nil {
		a.data = map[string]any{}
	}
	a.data["input"] = a.Input
	a.data["languages"] = orEmptyStrings(a.Languages)
	a.data["formats"] = orEmptyStrings(a.Formats)
	a.data["clientAllowances"] = orEmptyStrings(a.ClientAllowances)
	if a.Unreviewed == nil {
		a.Unreviewed = []Unreviewed{}
	}
	a.data["unreviewed"] = a.Unreviewed
	// contacts is stored only when there are some, so records without contacts keep their bytes.
	if len(a.Contacts) > 0 {
		a.data["contacts"] = a.Contacts
	} else {
		delete(a.data, "contacts")
	}
	generic, err := canonical.Decode(mustJSON(a.data))
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO applications (`+appColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET company = excluded.company, role = excluded.role, status = excluded.status,
		  channel = excluded.channel, posting_document_id = excluded.posting_document_id, data_json = excluded.data_json`,
		a.ID, a.Company, a.Role, a.Status, a.Channel, a.PostingDocument, a.CreatedAt, canonical.String(generic)); err != nil {
		return err
	}
	tx.Touch("application:" + a.ID)
	return nil
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

// NewApplication is what creating an application takes.
type NewApplication struct {
	Company string
	Role    string
	Kind    string // posting-text | posting-url | company; inferred when empty
	URL     string
	Posting []byte // the posting's text, stored as a document and as posting.md in the package
}

// Earlier is a previous application to the same company, as creation lists it.
type Earlier struct {
	ID      string `json:"id"`
	Role    string `json:"role,omitempty"`
	Created string `json:"createdAt"`
	Stage   string `json:"stage"` // "rejected (2026-12-01)", "no events"
}

// Create makes an application and lists the earlier ones to the same company with their stage
// (spec: second application to a company). The id is <date>-<company slug>, numbered when taken.
func Create(tx *store.Tx, in NewApplication) (*Application, []Earlier, error) {
	company := strings.TrimSpace(in.Company)
	if company == "" {
		return nil, nil, errors.New("an application needs a company")
	}
	kind := in.Kind
	if kind == "" {
		switch {
		case len(in.Posting) > 0:
			kind = "posting-text"
		case in.URL != "":
			kind = "posting-url"
		default:
			kind = "company"
		}
	}
	if !slices.Contains([]string{"posting-text", "posting-url", "company"}, kind) {
		return nil, nil, fmt.Errorf("input kind is posting-text, posting-url or company, got %q", kind)
	}
	now := tx.Now()
	base := now.In(time.Local).Format("2006-01-02") + "-" + Slugify(company)
	id := base
	for n := 2; ; n++ {
		var one int
		err := tx.QueryRow(`SELECT 1 FROM applications WHERE id = ?`, id).Scan(&one)
		if errors.Is(err, sql.ErrNoRows) {
			break
		} else if err != nil {
			return nil, nil, err
		}
		id = fmt.Sprintf("%s-%d", base, n)
	}
	all, err := List(tx)
	if err != nil {
		return nil, nil, err
	}
	earlier := []Earlier{}
	for _, a := range all {
		if Slugify(a.Company) == Slugify(company) {
			earlier = append(earlier, Earlier{ID: a.ID, Role: a.Role, Created: a.CreatedAt, Stage: StageLabel(a.Stage)})
		}
	}
	a := &Application{ID: id, Company: company, Role: strings.TrimSpace(in.Role), Status: "draft",
		CreatedAt: store.Timestamp(now), Input: Input{Kind: kind, URL: in.URL}, Contacts: []Contact{}}
	if len(in.Posting) > 0 {
		text := in.Posting
		if text[len(text)-1] != '\n' {
			text = append(text, '\n')
		}
		doc, _, err := tx.Ingest(store.NewDocument{Kind: store.KindPosting, Bytes: text, Path: id + "/posting.md",
			Mime: "text/markdown", Label: company + " posting"})
		if err != nil {
			return nil, nil, err
		}
		a.PostingDocument, a.Input.File = doc.ID, "posting.md"
	}
	if err := save(tx, a); err != nil {
		return nil, nil, err
	}
	if a.PostingDocument != "" {
		if err := attach(tx, id, "posting.md", a.PostingDocument); err != nil {
			return nil, nil, err
		}
	}
	tx.Detail("created %s (%s)", id, company)
	a.Events = []Event{}
	return a, earlier, nil
}

// attach names a document inside an application's package.
func attach(tx *store.Tx, app, name, doc string) error {
	_, err := tx.Exec(`INSERT INTO application_files (application_id, name, document_id) VALUES (?, ?, ?)
		ON CONFLICT (application_id, name) DO UPDATE SET document_id = excluded.document_id`, app, name, doc)
	return err
}

// Update is a change to an application's own fields; nil members stay as they are.
type Update struct {
	Role             *string
	Status           *string
	Channel          *string
	Languages        []string
	Formats          []string
	ClientAllowances *[]string
	Unreviewed       *[]Unreviewed // proposals allowed for this application before review (fact-proposals)
}

// Edit applies an update. An allowance belongs to this application only (privacy-projection).
func Edit(tx *store.Tx, id string, u Update) (*Application, error) {
	a, err := Get(tx, id)
	if err != nil {
		return nil, err
	}
	if u.Role != nil {
		a.Role = strings.TrimSpace(*u.Role)
	}
	if u.Status != nil {
		if *u.Status != "draft" && *u.Status != "done" {
			return nil, fmt.Errorf("status is draft or done, got %q", *u.Status)
		}
		if *u.Status == "done" && a.Status != "done" {
			if why, err := ReadyBlocker(tx, id); err != nil {
				return nil, err
			} else if why != "" {
				return nil, fmt.Errorf("%s cannot be marked done: %s", id, why)
			}
		}
		a.Status = *u.Status
	}
	if u.Channel != nil {
		a.Channel = strings.TrimSpace(*u.Channel)
	}
	for _, l := range u.Languages {
		if err := checkLang(tx, l); err != nil {
			return nil, err
		}
	}
	if u.Languages != nil {
		a.Languages = u.Languages
	}
	for _, f := range u.Formats {
		if f != "markdown" && f != "pdf" {
			return nil, fmt.Errorf("format is markdown or pdf, got %q", f)
		}
	}
	if u.Formats != nil {
		a.Formats = u.Formats
	}
	if u.ClientAllowances != nil {
		a.ClientAllowances = *u.ClientAllowances
	}
	if u.Unreviewed != nil {
		a.Unreviewed = *u.Unreviewed
	}
	return a, save(tx, a)
}

func validDate(d string) bool {
	if !isoDateRe.MatchString(d) {
		return false
	}
	_, err := time.Parse("2006-01-02", d)
	return err == nil
}
