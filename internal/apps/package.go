package apps

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"halcyon/internal/databank"
	"regexp"
	"slices"
	"strings"

	"halcyon/internal/canonical"
	"halcyon/internal/store"
	"halcyon/internal/views"
)

// OwnerSetting is the store setting naming the person halcyon works for (`halcyon config owner.name`).
const OwnerSetting = "owner.name"

// Owner is how research pages refer to the owner: their name from the settings, or "owner" when none
// is set.
func Owner(q store.Queryer) string { return store.SettingOr(q, OwnerSetting, "owner") }

// ResearchNotice heads every research page: research shapes emphasis, it is never a fact about the
// owner.
func ResearchNotice(owner string) string {
	if owner == "owner" {
		owner = "the owner"
	}
	return "Research shapes emphasis only. Nothing here is a fact about " + owner + "."
}

// Research is an application's research page.
type Research struct {
	Slug      string `json:"slug"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	UpdatedAt string `json:"updatedAt"`
}

var (
	headingRe = regexp.MustCompile(`^#{1,6}\s+(.*)$`)
	itemRe    = regexp.MustCompile(`^\s*[-*]\s+(.*)$`)
)

// SaidByOwner lists what the research page records as the owner's own words: the items marked
// "(<owner>)".
func SaidByOwner(body, owner string) []string {
	var out []string
	mark := "(" + owner + ")"
	for _, line := range strings.Split(body, "\n") {
		if m := itemRe.FindStringSubmatch(line); m != nil && strings.HasPrefix(m[1], mark) {
			out = append(out, strings.TrimSpace(strings.TrimPrefix(m[1], mark)))
		}
	}
	return out
}

// unmarkedStatements finds items under a heading that names the owner ("Ada's context", "From Ada")
// that are not marked "(<owner>)": anything the owner said must be marked as theirs.
func unmarkedStatements(body, owner string) []string {
	var bad []string
	about := false
	mark := "(" + owner + ")"
	for _, line := range strings.Split(body, "\n") {
		if m := headingRe.FindStringSubmatch(line); m != nil {
			about = strings.Contains(strings.ToLower(m[1]), strings.ToLower(owner))
			continue
		}
		if m := itemRe.FindStringSubmatch(line); about && m != nil && !strings.HasPrefix(m[1], mark) {
			bad = append(bad, m[1])
		}
	}
	return bad
}

// SetResearch writes an application's research page. It adds the notice when missing, and refuses
// items in a section about the owner that are not marked "(<owner>)".
func SetResearch(tx *store.Tx, appID, title, body string) (*Research, error) {
	a, err := Get(tx, appID)
	if err != nil {
		return nil, err
	}
	owner := Owner(tx)
	if bad := unmarkedStatements(body, owner); len(bad) > 0 {
		return nil, fmt.Errorf("mark what %s said with \"(%s)\": %q", owner, owner, bad[0])
	}
	if !strings.Contains(strings.ToLower(body), "nothing here is a fact about") {
		body = ResearchNotice(owner) + "\n\n" + strings.TrimLeft(body, "\n")
	}
	if title == "" {
		title = "Research: " + a.Company
		if a.Role != "" {
			title += ", " + a.Role
		}
	}
	r := &Research{Slug: "research/" + appID, Title: title, Body: body, UpdatedAt: store.Timestamp(tx.Now())}
	if _, err := tx.Exec(`INSERT INTO pages (slug, kind, application_id, title, body_md, updated_at) VALUES (?, 'research', ?, ?, ?, ?)
		ON CONFLICT (slug) DO UPDATE SET title = excluded.title, body_md = excluded.body_md, updated_at = excluded.updated_at`,
		r.Slug, appID, r.Title, r.Body, r.UpdatedAt); err != nil {
		return nil, err
	}
	tx.Touch("page:" + r.Slug)
	return r, nil
}

// GetResearch reads an application's research page, or nil when it has none.
func GetResearch(q store.Queryer, appID string) (*Research, error) {
	r := &Research{}
	err := q.QueryRow(`SELECT slug, title, body_md, updated_at FROM pages WHERE kind = 'research' AND application_id = ?`, appID).
		Scan(&r.Slug, &r.Title, &r.Body, &r.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return r, err
}

// Claim is one sentence of a letter: a fact with citations, or declared framing.
type Claim struct {
	Text    string   `json:"text"`
	Cite    []string `json:"cite"`
	Framing bool     `json:"framing,omitempty"`
}

// Artifact is one letter, tailored CV or answers file of an application, tied to the store revision
// it was produced at.
type Artifact struct {
	ID          string  `json:"id"`
	Application string  `json:"application"`
	Kind        string  `json:"kind"` // letter | cv | answers
	Lang        string  `json:"lang"`
	Body        string  `json:"body,omitempty"`
	Selection   string  `json:"selection,omitempty"`
	Revision    int64   `json:"revision"`
	PDFDocument string  `json:"pdfDocument,omitempty"`
	TexDocument string  `json:"texDocument,omitempty"`
	Pages       int     `json:"pages"`
	Check       string  `json:"check,omitempty"`
	CreatedAt   string  `json:"createdAt"`
	Claims      []Claim `json:"claims,omitempty"`
}

const artifactColumns = `id, application_id, kind, lang, body, selection_json, revision, pdf_document, tex_document, pages, check_json, created_at`

func scanArtifact(r interface{ Scan(...any) error }) (Artifact, error) {
	var a Artifact
	err := r.Scan(&a.ID, &a.Application, &a.Kind, &a.Lang, &a.Body, &a.Selection, &a.Revision, &a.PDFDocument, &a.TexDocument, &a.Pages, &a.Check, &a.CreatedAt)
	if a.Selection == "{}" {
		a.Selection = ""
	}
	if a.Check == "{}" {
		a.Check = ""
	}
	return a, err
}

// Artifacts lists an application's artifacts with their claims.
func Artifacts(q store.Queryer, appID string) ([]Artifact, error) {
	rows, err := q.Query(`SELECT `+artifactColumns+` FROM artifacts WHERE application_id = ? ORDER BY id`, appID)
	if err != nil {
		return nil, err
	}
	var out []Artifact
	for rows.Next() {
		a, err := scanArtifact(rows)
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
	for i := range out {
		if out[i].Claims, err = claims(q, out[i].ID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// GetArtifact reads one artifact with its claims.
func GetArtifact(q store.Queryer, id string) (*Artifact, error) {
	a, err := scanArtifact(q.QueryRow(`SELECT `+artifactColumns+` FROM artifacts WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("no artifact %s", id)
	} else if err != nil {
		return nil, err
	}
	if a.Claims, err = claims(q, id); err != nil {
		return nil, err
	}
	return &a, nil
}

func claims(q store.Queryer, artifact string) ([]Claim, error) {
	rows, err := q.Query(`SELECT sentence, framing, targets_json FROM citations WHERE artifact_id = ? ORDER BY ord`, artifact)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Claim
	for rows.Next() {
		var c Claim
		var framing int
		var targets string
		if err := rows.Scan(&c.Text, &framing, &targets); err != nil {
			return nil, err
		}
		c.Framing = framing == 1
		decodeInto(mustDecode(targets), &c.Cite)
		if c.Cite == nil {
			c.Cite = []string{}
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func mustDecode(s string) any {
	v, _ := canonical.Decode([]byte(s))
	return v
}

// checkLang accepts one of the store's languages: an artifact is written in a language its CVs are.
func checkLang(q store.Queryer, lang string) error {
	langs := databank.Languages(q)
	if !slices.Contains(langs, lang) {
		if len(langs) == 0 {
			return errors.New("the store has no languages yet: set them with `halcyon config languages <codes>`")
		}
		return fmt.Errorf("language is one of this store's languages (%s), got %q", strings.Join(langs, ", "), lang)
	}
	return nil
}

// putArtifact writes an artifact's content and stamps it with the revision the write produced. A
// changed artifact drops its rendered outputs and check, which belonged to the old content.
func putArtifact(tx *store.Tx, a Artifact) (*Artifact, error) {
	app, err := Get(tx, a.Application)
	if err != nil {
		return nil, err
	}
	sent := slices.ContainsFunc(app.Events, func(e Event) bool { return e.Type == "submitted" })
	var prev Artifact
	prevErr := tx.QueryRow(`SELECT body, selection_json, created_at FROM artifacts WHERE id = ?`, a.ID).Scan(&prev.Body, &prev.Selection, &prev.CreatedAt)
	if prevErr != nil && !errors.Is(prevErr, sql.ErrNoRows) {
		return nil, prevErr
	}
	sel := a.Selection
	if sel == "" {
		sel = "{}"
	}
	if prevErr == nil && prev.Body == a.Body && prev.Selection == sel {
		return GetArtifact(tx, a.ID) // unchanged: keep its revision, renders and approval
	}
	if sent && a.Kind != "answers" {
		return nil, fmt.Errorf("%s: %w", a.ID, ErrSent)
	}
	created := store.Timestamp(tx.Now())
	if prevErr == nil {
		created = prev.CreatedAt
	}
	if _, err := tx.Exec(`INSERT INTO artifacts (id, application_id, kind, lang, body, selection_json, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET body = excluded.body, selection_json = excluded.selection_json,
		  pdf_document = '', tex_document = '', pages = 0, check_json = '{}'`,
		a.ID, a.Application, a.Kind, a.Lang, a.Body, sel, created); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`DELETE FROM citation_baselines WHERE artifact_id = ?`, a.ID); err != nil {
		return nil, err
	}
	var rev int64
	if err := tx.QueryRow(`SELECT n FROM revision WHERE id = 1`).Scan(&rev); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`UPDATE artifacts SET revision = ? WHERE id = ?`, rev, a.ID); err != nil {
		return nil, err
	}
	tx.Touch("artifact:" + a.ID)
	return GetArtifact(tx, a.ID)
}

// PutLetter writes a letter in one language with its claims (every first-person sentence a claim with
// citations, or declared framing; internal/check verifies them).
func PutLetter(tx *store.Tx, appID, lang, body string, cs []Claim) (*Artifact, error) {
	if err := checkLang(tx, lang); err != nil {
		return nil, err
	}
	if strings.TrimSpace(body) == "" {
		return nil, errors.New("the letter is empty")
	}
	return putWithClaims(tx, Artifact{ID: appID + "/letter." + lang, Application: appID, Kind: "letter", Lang: lang, Body: body}, cs)
}

// putWithClaims writes a text artifact and its claims. New claims on the same text are still a new
// version: they get a new revision and lose the old check.
func putWithClaims(tx *store.Tx, art Artifact, cs []Claim) (*Artifact, error) {
	id := art.ID
	before, _ := GetArtifact(tx, id)
	a, err := putArtifact(tx, art)
	if err != nil {
		return nil, err
	}
	if before != nil && before.Revision == a.Revision && claimsEqual(before.Claims, cs) {
		return a, nil
	}
	if before != nil && before.Revision == a.Revision && art.Kind != "answers" {
		if app, err := Get(tx, art.Application); err != nil {
			return nil, err
		} else if slices.ContainsFunc(app.Events, func(e Event) bool { return e.Type == "submitted" }) {
			return nil, fmt.Errorf("%s: %w", id, ErrSent)
		}
	}
	if _, err := tx.Exec(`DELETE FROM citations WHERE artifact_id = ?`, id); err != nil {
		return nil, err
	}
	for i, c := range cs {
		framing := 0
		if c.Framing {
			framing = 1
		}
		cite := make([]any, len(c.Cite))
		for j, x := range c.Cite {
			cite[j] = x
		}
		if _, err := tx.Exec(`INSERT INTO citations (artifact_id, ord, sentence, framing, targets_json) VALUES (?, ?, ?, ?, ?)`,
			id, i, c.Text, framing, canonical.String(cite)); err != nil {
			return nil, err
		}
	}
	if before != nil && before.Revision == a.Revision {
		var rev int64
		if err := tx.QueryRow(`SELECT n FROM revision WHERE id = 1`).Scan(&rev); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(`UPDATE artifacts SET revision = ?, check_json = '{}' WHERE id = ?`, rev, id); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(`DELETE FROM citation_baselines WHERE artifact_id = ?`, id); err != nil {
			return nil, err
		}
	}
	return GetArtifact(tx, id)
}

func claimsEqual(a, b []Claim) bool {
	return slices.EqualFunc(a, b, func(x, y Claim) bool {
		return x.Text == y.Text && x.Framing == y.Framing && slices.Equal(x.Cite, y.Cite)
	})
}

// PutCV writes a tailored CV's selection in one language (design D17). The selection must parse;
// whether it fits the databank is the renderer's check.
func PutCV(tx *store.Tx, appID, lang string, selection []byte) (*Artifact, error) {
	if err := checkLang(tx, lang); err != nil {
		return nil, err
	}
	sel, err := views.ParseSelection(selection)
	if err != nil {
		return nil, fmt.Errorf("selection: %w", err)
	}
	if sel.Lang != lang {
		return nil, fmt.Errorf("the selection says lang %q, not %q", sel.Lang, lang)
	}
	norm, err := canonical.Normalize(selection)
	if err != nil {
		return nil, err
	}
	return putArtifact(tx, Artifact{ID: appID + "/cv." + lang, Application: appID, Kind: "cv", Lang: lang, Selection: norm})
}

// PutAnswers writes the form answers, as drafted for review or as sent, with their claims (the same
// cite-or-frame rule as a letter).
func PutAnswers(tx *store.Tx, appID, stage, lang, body string, cs []Claim) (*Artifact, error) {
	if stage != "draft" && stage != "sent" {
		return nil, fmt.Errorf("answers are draft or sent, got %q", stage)
	}
	if err := checkLang(tx, lang); err != nil {
		return nil, err
	}
	return putWithClaims(tx, Artifact{ID: appID + "/answers-" + stage, Application: appID, Kind: "answers", Lang: lang, Body: body}, cs)
}

// ErrSent refuses to replace what an application already sent.
var ErrSent = errors.New("this application was submitted; what was sent stays as sent")

// RecordRender keeps what typesetting an artifact produced: the .tex and the PDF as documents of
// the package, and the page count. It does not change the artifact's revision, and it refuses once the
// application was submitted.
func RecordRender(tx *store.Tx, artifactID string, tex, pdf []byte, pages int) error {
	a, err := GetArtifact(tx, artifactID)
	if err != nil {
		return err
	}
	app, err := Get(tx, a.Application)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(app.Events, func(e Event) bool { return e.Type == "submitted" }) {
		return fmt.Errorf("%s: %w", artifactID, ErrSent)
	}
	base := strings.TrimPrefix(artifactID, a.Application+"/")
	var texDoc, pdfDoc string
	for _, f := range []struct {
		name string
		b    []byte
		id   *string
	}{{base + ".tex", tex, &texDoc}, {base + ".pdf", pdf, &pdfDoc}} {
		if len(f.b) == 0 {
			continue
		}
		doc, _, err := tx.Ingest(store.NewDocument{Kind: store.KindArtifact, Bytes: f.b, Path: a.Application + "/" + f.name, Lang: a.Lang})
		if err != nil {
			return err
		}
		if err := attach(tx, a.Application, f.name, doc.ID); err != nil {
			return err
		}
		*f.id = doc.ID
	}
	if _, err := tx.Exec(`UPDATE artifacts SET tex_document = ?, pdf_document = ?, pages = ? WHERE id = ?`, texDoc, pdfDoc, pages, artifactID); err != nil {
		return err
	}
	tx.Touch("artifact:" + artifactID)
	return nil
}

// File is one named document of an application's package.
type File struct {
	Name     string `json:"name"`
	Document string `json:"document"`
}

// Files lists the package's documents by name.
func Files(q store.Queryer, appID string) ([]File, error) {
	rows, err := q.Query(`SELECT name, document_id FROM application_files WHERE application_id = ? ORDER BY name`, appID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []File{}
	for rows.Next() {
		var f File
		if err := rows.Scan(&f.Name, &f.Document); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// Package is everything sent for one posting and everything that happened after: what the owner sees
// when they open an application.
type Package struct {
	*Application
	Research    *Research  `json:"research"`
	Artifacts   []Artifact `json:"artifacts"`
	Files       []File     `json:"files"`
	Submissions []Event    `json:"submissions"` // what was sent, in which language, with which terms, when
}

// Open reads an application's whole package.
func Open(q store.Queryer, appID string) (*Package, error) {
	a, err := Get(q, appID)
	if err != nil {
		return nil, err
	}
	p := &Package{Application: a, Submissions: []Event{}}
	if p.Research, err = GetResearch(q, appID); err != nil {
		return nil, err
	}
	if p.Artifacts, err = Artifacts(q, appID); err != nil {
		return nil, err
	}
	if p.Artifacts == nil {
		p.Artifacts = []Artifact{}
	}
	if p.Files, err = Files(q, appID); err != nil {
		return nil, err
	}
	for _, e := range Chronological(a.Events) {
		if e.Type == "submitted" {
			p.Submissions = append(p.Submissions, e)
		}
	}
	return p, nil
}

// CheckVerdict is what internal/check stored on an artifact: whether it passed, at which revision.
type CheckVerdict struct {
	OK       bool  `json:"ok"`
	Revision int64 `json:"revision"`
}

// SaveCheck stores a check's result on the artifact it checked, if the artifact is still at the
// checked revision. It changes neither the artifact's revision nor its approval.
func SaveCheck(tx *store.Tx, artifactID string, revision int64, result any) error {
	res, err := tx.Exec(`UPDATE artifacts SET check_json = ? WHERE id = ? AND revision = ?`, string(mustJSON(result)), artifactID, revision)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%s changed since it was checked; check it again", artifactID)
	}
	tx.Touch("artifact:" + artifactID)
	return nil
}

// ReadyBlocker says why an application's package cannot be marked ready for review (or approved):
// a letter or tailored CV with no passing check for its current content. "" means it can.
func ReadyBlocker(q store.Queryer, appID string) (string, error) {
	arts, err := Artifacts(q, appID)
	if err != nil {
		return "", err
	}
	var red []string
	for _, a := range arts {
		if a.Kind != "letter" && a.Kind != "cv" {
			continue
		}
		var v CheckVerdict
		if a.Check == "" || json.Unmarshal([]byte(a.Check), &v) != nil || v.Revision != a.Revision {
			red = append(red, a.ID+" (not checked)")
		} else if !v.OK {
			red = append(red, a.ID+" (check fails)")
		}
	}
	if len(red) == 0 {
		return "", nil
	}
	return "run `halcyon check` until it passes: " + strings.Join(red, ", "), nil
}
