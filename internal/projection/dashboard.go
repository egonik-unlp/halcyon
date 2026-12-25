package projection

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"halcyon/internal/databank"
	"path"
	"sort"
	"strings"
	"time"

	"halcyon/internal/apps"
	"halcyon/internal/search"
	"halcyon/internal/store"
	"halcyon/internal/sweep"
)

// The dashboard projection (spec web-ui; D13): the one state shape the local Dashboard tab and the
// companion show, ported from project-cover-letter's projection.ts. Its fields are an allowlist: a
// member not declared here cannot reach the companion. Left out on purpose: research, letter
// citations, form answers, check results, proposals, hints, client allowances and configuration
// (the local UI reads those from the store directly).

// FileRef is a file the page may open: by name inside the application, served by content hash on the
// companion.
type FileRef struct {
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
	Type   string `json:"type"`
	// Document is the store document, for the local server only.
	Document string `json:"-"`
}

// DashEvent is an application event as the dashboard shows it.
type DashEvent struct {
	ID         string           `json:"id"`
	Type       string           `json:"type"`
	Date       string           `json:"date"`
	DateKnown  bool             `json:"dateKnown"`
	Source     apps.Source      `json:"source"`
	Note       string           `json:"note,omitempty"`
	Documents  []string         `json:"documents,omitempty"`
	Evidence   *apps.Evidence   `json:"evidence,omitempty"`
	Agreements []apps.Agreement `json:"agreements,omitempty"`
}

// DashLetter is one letter: its text and its rendered PDF, if any.
type DashLetter struct {
	Markdown string  `json:"markdown"`
	PDF      *string `json:"pdf"`
}

// DashSection is a section of a tailored CV with the record keys it shows.
type DashSection struct {
	Section string   `json:"section"`
	Keys    []string `json:"keys"`
}

// DashCV is one tailored CV.
type DashCV struct {
	PDF      *string       `json:"pdf"`
	Pages    int           `json:"pages"`
	Sections []DashSection `json:"sections"`
}

// DashEmail is a mail matched to an application.
type DashEmail struct {
	EventID   string  `json:"eventId"`
	Type      string  `json:"type"`
	Inbox     string  `json:"inbox"`
	Date      string  `json:"date"`
	DateKnown bool    `json:"dateKnown"`
	Subject   *string `json:"subject"`
	From      *string `json:"from"`
	Snippet   *string `json:"snippet"`
}

// DashContact is a person in an application (apps.Contact): a recruiter, an interviewer. The
// companion shows them as it shows the mail they send, behind its sign-in.
type DashContact struct {
	Name    *string `json:"name"`
	Email   *string `json:"email"`
	Role    *string `json:"role"`
	Note    *string `json:"note"`
	AddedAt string  `json:"addedAt"`
}

// DashApplication is one application as the dashboard shows it.
type DashApplication struct {
	ID             string                `json:"id"`
	Company        string                `json:"company"`
	Role           *string               `json:"role"`
	URL            *string               `json:"url"`
	CreatedAt      string                `json:"createdAt"`
	AppliedOn      string                `json:"appliedOn"`
	Channel        *string               `json:"channel"`
	Stage          string                `json:"stage"` // the derived stage, or "draft"
	StageDate      *string               `json:"stageDate"`
	StageDateKnown bool                  `json:"stageDateKnown"`
	LastEventDate  *string               `json:"lastEventDate"`
	Approved       bool                  `json:"approved"` // the owner reviewed the package (D19)
	Events         []DashEvent           `json:"events"`   // newest first
	Letters        map[string]DashLetter `json:"letters"`
	CV             map[string]DashCV     `json:"cv"`
	Posting        *string               `json:"posting"`
	Emails         []DashEmail           `json:"emails"`
	Contacts       []DashContact         `json:"contacts"`
	Files          map[string]FileRef    `json:"files"`
}

// DashCandidate is a posting a search found.
type DashCandidate struct {
	ID           string          `json:"id"`
	State        string          `json:"state"`
	Sources      []search.Source `json:"sources"`
	Company      string          `json:"company"`
	Role         string          `json:"role"`
	Location     string          `json:"location"`
	WorkMode     string          `json:"workMode"`
	PostingText  string          `json:"postingText"`
	FitNote      string          `json:"fitNote"`
	Reason       *string         `json:"reason"`
	AppID        *string         `json:"appId"`
	FirstSeen    string          `json:"firstSeen"`
	Summary      *string         `json:"summary"`
	Seniority    *string         `json:"seniority"`
	Salary       *string         `json:"salary"`
	Stack        []string        `json:"stack"`
	Requirements []string        `json:"requirements"`
	Matches      []string        `json:"matches"`
	Concerns     []string        `json:"concerns"`
	Suggestion   *string         `json:"suggestion"`
	ReadOn       *string         `json:"readOn"`
}

// DashMatchProposal is the agent's reading of a pending mail.
type DashMatchProposal struct {
	AppID          *string                `json:"appId"`
	Candidates     []string               `json:"candidates"`
	Type           string                 `json:"type"`
	Confidence     string                 `json:"confidence"`
	NewApplication *DashMatchNewApplicant `json:"newApplication"`
}

// DashMatchNewApplicant is a proposed application for mail about one with no record.
type DashMatchNewApplicant struct {
	Company string  `json:"company"`
	Role    *string `json:"role"`
}

// DashMatch is a mail waiting for the owner's confirmation.
type DashMatch struct {
	Key      string             `json:"key"`
	Inbox    string             `json:"inbox"`
	Date     *string            `json:"date"`
	From     *string            `json:"from"`
	Subject  *string            `json:"subject"`
	Snippet  *string            `json:"snippet"`
	Proposal *DashMatchProposal `json:"proposal"`
}

// DashSweep is the pending matches and each inbox's last sweep.
type DashSweep struct {
	Pending   []DashMatch       `json:"pending"`
	LastSwept map[string]string `json:"lastSwept"`
}

// Dashboard is the whole state.
type Dashboard struct {
	GeneratedAt string `json:"generatedAt"`
	// Revision is the store revision the dashboard was built from: the local page's live one, or the
	// one a push sent, so the companion can say which state of the store it shows.
	Revision int64 `json:"revision"`
	Editable bool  `json:"editable"`
	// Languages are the store's languages, main first: the page's language switch offers these.
	Languages    []string          `json:"languages"`
	Stages       map[string]int    `json:"stages"`
	EventTypes   []string          `json:"eventTypes"`
	Applications []DashApplication `json:"applications"`
	Candidates   []DashCandidate   `json:"candidates"`
	Sweep        DashSweep         `json:"sweep"`
}

// StageKeys are the stages an application can be in: every event type that moves it, and draft.
func StageKeys() []string {
	var out []string
	for _, t := range apps.EventTypes {
		if t != "approved" {
			out = append(out, t)
		}
	}
	return append(out, "draft")
}

func opt(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func orStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// fileTypes are the files the page may open (projection.ts FILE_TYPES).
var fileTypes = map[string]string{
	".pdf": "application/pdf", ".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg",
	".webp": "image/webp", ".txt": "text/plain; charset=utf-8",
}

func fileRef(q store.Queryer, doc, name string) (*FileRef, error) {
	typ := fileTypes[strings.ToLower(path.Ext(name))]
	if typ == "" || doc == "" {
		return nil, nil
	}
	ref := &FileRef{Type: typ, Document: doc}
	err := q.QueryRow(`SELECT d.sha256, b.size FROM documents d JOIN blobs b ON b.sha256 = d.sha256 WHERE d.id = ?`, doc).Scan(&ref.SHA256, &ref.Size)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return ref, err
}

// DashboardFromStore builds the dashboard state. editable says whether the page may show edit controls
// (the local server); the companion's copy is read-only.
func DashboardFromStore(q store.Queryer, now time.Time, editable bool) (*Dashboard, error) {
	d := &Dashboard{GeneratedAt: now.UTC().Format("2006-01-02T15:04:05.000Z"), Editable: editable, Stages: map[string]int{},
		Languages:  orStrings(databank.Languages(q)),
		EventTypes: apps.EventTypes, Applications: []DashApplication{}, Candidates: []DashCandidate{},
		Sweep: DashSweep{Pending: []DashMatch{}, LastSwept: map[string]string{}}}
	for _, k := range StageKeys() {
		d.Stages[k] = 0
	}
	list, err := apps.List(q)
	if err != nil {
		return nil, err
	}
	for _, a := range list {
		da, err := dashApplication(q, a)
		if err != nil {
			return nil, fmt.Errorf("application %s: %w", a.ID, err)
		}
		d.Stages[da.Stage]++
		d.Applications = append(d.Applications, *da)
	}
	cands, err := search.List(q, "")
	if err != nil {
		return nil, err
	}
	for _, c := range cands {
		d.Candidates = append(d.Candidates, DashCandidate{ID: c.ID, State: c.State, Sources: c.Sources, Company: c.Company,
			Role: c.Role, Location: c.Location, WorkMode: c.WorkMode, PostingText: c.PostingText, FitNote: c.FitNote,
			Reason: opt(c.Reason), AppID: opt(c.AppID), FirstSeen: c.FirstSeen, Summary: opt(c.Summary),
			Seniority: opt(c.Seniority), Salary: opt(c.Salary), Stack: orStrings(c.Stack), Requirements: orStrings(c.Requirements),
			Matches: orStrings(c.Matches), Concerns: orStrings(c.Concerns), Suggestion: opt(c.Suggestion), ReadOn: opt(c.ReadOn)})
	}
	pending, err := sweep.List(q, sweep.Pending)
	if err != nil {
		return nil, err
	}
	sort.Slice(pending, func(i, j int) bool { return pending[i].Key < pending[j].Key })
	for _, m := range pending {
		dm := DashMatch{Key: m.Key, Inbox: m.Inbox, Date: opt(m.Date), From: opt(m.From), Subject: opt(m.Subject), Snippet: opt(m.Snippet)}
		if p := m.Proposal; p != nil {
			dp := &DashMatchProposal{AppID: opt(p.AppID), Candidates: orStrings(p.Candidates), Type: p.Type, Confidence: p.Confidence}
			if n := p.NewApplication; n != nil {
				dp.NewApplication = &DashMatchNewApplicant{Company: n.Company, Role: opt(n.Role)}
			}
			dm.Proposal = dp
		}
		d.Sweep.Pending = append(d.Sweep.Pending, dm)
	}
	st, err := sweep.ReadState(q)
	if err != nil {
		return nil, err
	}
	for _, in := range st.Inboxes {
		if in.LastSwept != "" {
			d.Sweep.LastSwept[in.Inbox] = in.LastSwept
		}
	}
	return d, nil
}

type selection struct {
	Sections []struct {
		Section string `json:"section"`
		Items   []struct {
			Key string `json:"key"`
		} `json:"items"`
	} `json:"sections"`
}

func dashApplication(q store.Queryer, a *apps.Application) (*DashApplication, error) {
	da := &DashApplication{ID: a.ID, Company: a.Company, Role: opt(a.Role), URL: opt(a.Input.URL), CreatedAt: a.CreatedAt,
		AppliedOn: apps.AppliedOn(a), Channel: opt(a.Channel), Stage: "draft", StageDateKnown: true, Events: []DashEvent{},
		Letters: map[string]DashLetter{}, CV: map[string]DashCV{}, Emails: []DashEmail{}, Contacts: []DashContact{}, Files: map[string]FileRef{}}
	for _, c := range a.Contacts {
		da.Contacts = append(da.Contacts, DashContact{Name: opt(c.Name), Email: opt(c.Email), Role: opt(c.Role), Note: opt(c.Note), AddedAt: c.AddedAt})
	}
	files, err := apps.Files(q, a.ID)
	if err != nil {
		return nil, err
	}
	byName := map[string]string{}
	byDoc := map[string]string{}
	for _, f := range files {
		byName[f.Name] = f.Document
		byDoc[f.Document] = f.Name
	}
	// add lists a file the page may open; it answers the name, or nil when there is nothing to open.
	add := func(name, doc string) (*string, error) {
		ref, err := fileRef(q, doc, name)
		if err != nil || ref == nil {
			return nil, err
		}
		da.Files[name] = *ref
		return &name, nil
	}
	pdfName := func(doc, fallback string) string {
		if n, ok := byDoc[doc]; ok {
			return n
		}
		return fallback
	}

	arts, err := apps.Artifacts(q, a.ID)
	if err != nil {
		return nil, err
	}
	for _, art := range arts {
		switch art.Kind {
		case "letter":
			pdf, err := add(pdfName(art.PDFDocument, "letter."+art.Lang+".pdf"), art.PDFDocument)
			if err != nil {
				return nil, err
			}
			da.Letters[art.Lang] = DashLetter{Markdown: art.Body, PDF: pdf}
		case "cv":
			pdf, err := add(pdfName(art.PDFDocument, "cv."+art.Lang+".pdf"), art.PDFDocument)
			if err != nil {
				return nil, err
			}
			cv := DashCV{PDF: pdf, Pages: art.Pages, Sections: []DashSection{}}
			var sel selection
			_ = json.Unmarshal([]byte(art.Selection), &sel)
			for _, s := range sel.Sections {
				ds := DashSection{Section: s.Section, Keys: []string{}}
				for _, it := range s.Items {
					if it.Key != "" {
						ds.Keys = append(ds.Keys, it.Key)
					}
				}
				cv.Sections = append(cv.Sections, ds)
			}
			da.CV[art.Lang] = cv
		}
	}

	ordered := apps.Chronological(a.Events)
	if s := a.Stage; s != nil {
		da.Stage, da.StageDate, da.StageDateKnown = s.Stage, &s.Event.Date, s.Event.DateKnown
	}
	if n := len(ordered); n > 0 {
		da.LastEventDate = &ordered[n-1].Date
	}
	for i := len(ordered) - 1; i >= 0; i-- {
		e := ordered[i]
		if e.Type == "approved" {
			da.Approved = true
		}
		de := DashEvent{ID: e.ID, Type: e.Type, Date: e.Date, DateKnown: e.DateKnown, Note: e.Note, Documents: e.Documents,
			Agreements: e.Agreements, Source: apps.Source{Kind: e.Source.Kind, Inbox: e.Source.Inbox, MessageID: e.Source.MessageID}}
		if e.Evidence != nil {
			de.Evidence = &apps.Evidence{Text: e.Evidence.Text, File: e.Evidence.File}
			if e.Evidence.File != "" {
				if _, err := add(e.Evidence.File, byName[e.Evidence.File]); err != nil {
					return nil, err
				}
			}
		}
		da.Events = append(da.Events, de)
		if e.Source.Kind == "email" && e.Source.Inbox != "" {
			em := DashEmail{EventID: e.ID, Type: e.Type, Inbox: e.Source.Inbox, Date: e.Date, DateKnown: e.DateKnown, Snippet: opt(e.Note)}
			if e.Source.MessageID != "" {
				if m, err := sweep.Get(q, sweep.Key(e.Source.Inbox, e.Source.MessageID)); err == nil {
					em.Subject, em.From = opt(m.Subject), opt(m.From)
					if m.Snippet != "" {
						em.Snippet = &m.Snippet
					}
				}
			}
			da.Emails = append(da.Emails, em)
		}
	}

	posting := a.PostingDocument
	if posting == "" {
		posting = byName[orDefault(a.Input.File, "posting.md")]
	}
	if posting != "" {
		if b, err := store.DocumentBytes(q, posting); err == nil {
			s := string(b)
			da.Posting = &s
		}
	}
	return da, nil
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}
