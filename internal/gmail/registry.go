// Package gmail reads the owner's personal inboxes through the Gmail API (D20) and keeps the "Job Search"
// labels and filters in step with the registry of companies they applied to (email-sweep).
//
// This file is the registry and the filter set, ported from project-cover-letter/src/gmail.ts: the
// same names, queries and filter criteria, so the filter file it builds is byte-identical to the one
// legacy last wrote, and the per-inbox import hashes stay valid.
package gmail

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"

	"halcyon/internal/store"
)

// Labels are the three "Job Search" labels the filters apply.
var Labels = struct{ Applications, Rejections, Action string }{
	"Job Search/Applications", "Job Search/Rejections", "Job Search/Action needed",
}

// LabelNames in a stable order.
func LabelNames() []string { return []string{Labels.Applications, Labels.Rejections, Labels.Action} }

// PlatformDomains are applicant-tracking systems and job boards: mail from them is about an
// application, whatever the company.
var PlatformDomains = []string{
	"greenhouse-mail.io", "greenhouse.io", "lever.co", "eightfold.ai", "myworkday.com", "myworkdayjobs.com",
	"teamtailor.com", "teamtailor-mail.com", "oraclecloud.com", "taleo.net", "successfactors.com",
	"successfactors.eu", "bamboohr.com", "breezy.hr", "hiringroom.com", "getonbrd.com", "zonajobs.com.ar",
	"bumeran.com.ar", "smartrecruiters.com", "workable.com", "workablemail.com", "ashbyhq.com", "icims.com",
	"jobvite.com", "recruitee.com", "personio.de", "personio.com", "pinpointhq.com", "rippling.com",
	"dover.com", "comeet.co", "comeet.com", "applytojob.com", "jazzhr.com", "avature.net", "manatal.com",
	"homerun.co", "join.com", "factorialhr.com", "computrabajo.com", "indeedapply@indeed.com",
}

var receiptSubjects = []string{
	"thank you for applying", "thanks for applying", "your application", "thank you for your application",
	"application received", "received your application", "tu postulación", "recibimos tu postulación",
	"ya recibieron tu postulación", "se ha enviado tu solicitud", "gracias por postularte",
}

const (
	jobContext = `("your application" OR "tu postulación" OR "su postulación" OR candidacy OR candidatura OR "the role" OR "the position" OR "el puesto" OR "la posición" OR "la vacante" OR "proceso de selección" OR "recruiting process" OR "hiring process" OR "oportunidad laboral")`
	noise      = "-from:reddit.com -from:redditmail.com -from:jobalerts-noreply@linkedin.com -from:jobs-noreply@linkedin.com -from:googlealerts-noreply@google.com -from:scholaralerts-noreply@google.com -from:quora.com -from:medium.com"
)

func notReceipt() string {
	var parts []string
	for _, s := range receiptSubjects {
		if s != "your application" {
			parts = append(parts, `-subject:"`+s+`"`)
		}
	}
	return strings.Join(append(parts, `-subject:"completa tu aplicación"`), " ")
}

// A company whose plain sender match would catch unrelated mail (a common word, a brand that also sends
// receipts) gets a narrower query or a skip reason in the owner's own registry (SetCompany, `gmail set`),
// never in this file: halcyon ships no companies.

// The registry's `since` is the `gmail.since` setting. Unset, it is the day of the store's first
// application, the first mail halcyon has anything to match; a store with no application has no limit.
// Every filter carries `after:<since>` when there is one.

// Entry is one company of the registry.
type Entry struct {
	Name      string `json:"name"`
	Query     string `json:"query,omitempty"`
	Skip      string `json:"skip,omitempty"`
	Review    bool   `json:"review,omitempty"` // added automatically; nobody looked at its plain sender match yet
	AddedFrom string `json:"addedFrom,omitempty"`
	AddedAt   string `json:"addedAt,omitempty"`
}

// Contact is a person on an application (apps.Contact) as the filters see them: a sender of their
// own, whose mail is about that application whatever its address says.
type Contact struct {
	Name    string `json:"name,omitempty"`
	Email   string `json:"email,omitempty"`
	AppID   string `json:"appId"`
	Company string `json:"company"`
	AddedAt string `json:"addedAt,omitempty"`
	Since   string `json:"since,omitempty"` // YYYY-MM-DD: the application's first day, where a search back for them starts
}

// Sender is the Gmail criterion for a contact: their address, or their quoted name without one.
func (c Contact) Sender() string {
	if c.Email != "" {
		return c.Email
	}
	if n := strings.ReplaceAll(strings.TrimSpace(c.Name), `"`, ""); n != "" {
		return `"` + n + `"`
	}
	return ""
}

// GmailQuery is the Gmail query for mail from a contact.
func (c Contact) GmailQuery() string {
	if s := c.Sender(); s != "" {
		return "from:" + s
	}
	return ""
}

// Registry is the company registry with the registry-wide settings.
type Registry struct {
	Companies []Entry           `json:"companies"`
	Contacts  []Contact         `json:"contacts"` // the applications' contacts, by application then name
	Since     string            `json:"since"`
	Imported  map[string]string `json:"imported"` // inbox → hash of the filter set last synced or imported
}

var (
	parens     = regexp.MustCompile(`\(.*?\)`)
	legalForm  = regexp.MustCompile(`(?i)\b(S\.?A\.?|S\.?R\.?L\.?|Inc\.?|LLC|Ltd\.?)\s*$`)
	regionWord = regexp.MustCompile(`(?i)\b(LatAm|LATAM|Argentina|Engineering|Studios)\s*$`)
	trailing   = regexp.MustCompile(`[|,]+$`)
	spaces     = regexp.MustCompile(`\s+`)
	plainFrom  = regexp.MustCompile(`^from:("[^"]+")$`)
)

// CleanName strips what would make a sender match too narrow: "Jobgether (partner company)" →
// "Jobgether"; "SOLUTIX S.A." → "SOLUTIX"; "Rehire (via EngRadar)" → "Rehire".
func CleanName(company string) string {
	s := parens.ReplaceAllString(company, " ")
	s = legalForm.ReplaceAllString(s, " ")
	s = regionWord.ReplaceAllString(s, " ")
	s = trailing.ReplaceAllString(s, "")
	return strings.TrimSpace(spaces.ReplaceAllString(s, " "))
}

func nameKey(name string) string { return strings.ToLower(CleanName(name)) }

// Query is the Gmail query for one company, or "" when it is skipped.
func (e Entry) GmailQuery() string {
	if e.Skip != "" {
		return ""
	}
	if e.Query != "" {
		return e.Query
	}
	return `from:"` + strings.ReplaceAll(CleanName(e.Name), `"`, "") + `"`
}

// LoadRegistry reads the registry, companies in the order legacy kept them (JavaScript localeCompare).
func LoadRegistry(q store.Queryer) (*Registry, error) {
	r := &Registry{Companies: []Entry{}, Imported: map[string]string{}}
	rows, err := q.Query(`SELECT company, query, skip, review, added_from, added_at FROM companies_registry`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var e Entry
		var review int
		if err := rows.Scan(&e.Name, &e.Query, &e.Skip, &review, &e.AddedFrom, &e.AddedAt); err != nil {
			rows.Close()
			return nil, err
		}
		e.Review = review != 0
		r.Companies = append(r.Companies, e)
	}
	rows.Close()
	sort.SliceStable(r.Companies, func(i, j int) bool { return localeLess(r.Companies[i].Name, r.Companies[j].Name) })
	var since string
	if err := q.QueryRow(`SELECT value FROM settings WHERE key = 'gmail.since'`).Scan(&since); err == nil && since != "" {
		r.Since = since
	} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	} else {
		var first sql.NullString
		if err := q.QueryRow(`SELECT min(created_at) FROM applications`).Scan(&first); err != nil {
			return nil, err
		}
		if len(first.String) >= 10 {
			r.Since = strings.ReplaceAll(first.String[:10], "-", "/")
		}
	}
	if r.Contacts, err = loadContacts(q); err != nil {
		return nil, err
	}
	rows, err = q.Query(`SELECT key, filters_hash FROM gmail_inboxes WHERE filters_hash != ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k, h string
		if err := rows.Scan(&k, &h); err != nil {
			return nil, err
		}
		r.Imported[k] = h
	}
	return r, rows.Err()
}

// loadContacts reads the contacts the applications keep in their data_json (apps.Contact).
func loadContacts(q store.Queryer) ([]Contact, error) {
	rows, err := q.Query(`SELECT a.id, a.company, substr(a.created_at, 1, 10),
		  coalesce(json_extract(c.value, '$.name'), ''), coalesce(json_extract(c.value, '$.email'), ''),
		  coalesce(json_extract(c.value, '$.addedAt'), '')
		FROM applications a, json_each(a.data_json, '$.contacts') c
		WHERE json_valid(a.data_json) ORDER BY a.created_at, a.id, c.key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Contact{}
	for rows.Next() {
		var c Contact
		if err := rows.Scan(&c.AppID, &c.Company, &c.Since, &c.Name, &c.Email, &c.AddedAt); err != nil {
			return nil, err
		}
		if c.Sender() != "" {
			out = append(out, c)
		}
	}
	return out, rows.Err()
}

// localeLess approximates String.prototype.localeCompare as legacy sorted the registry: letters
// compare without case or accents first, then case (lower before upper), then accents.
func localeLess(a, b string) bool {
	fa, fb := fold(a), fold(b)
	if fa != fb {
		return fa < fb
	}
	la, lb := strings.ToLower(a), strings.ToLower(b)
	if la != lb {
		return la < lb
	}
	return a > b
}

var stripMarks = transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)

func fold(s string) string {
	out, _, err := transform.String(stripMarks, strings.ToLower(s))
	if err != nil {
		return strings.ToLower(s)
	}
	// localeCompare ignores punctuation before letters; spaces sort before letters, as in ASCII.
	return out
}

func newEntry(company, appID, date string, review bool) Entry {
	name := CleanName(company)
	if name == "" {
		name = strings.TrimSpace(company)
	}
	return Entry{Name: name, AddedFrom: appID, AddedAt: date, Review: review}
}

func find(tx store.Queryer, company string) (*Entry, error) {
	k := nameKey(company)
	if k == "" {
		return nil, fmt.Errorf("company name is empty")
	}
	reg, err := LoadRegistry(tx)
	if err != nil {
		return nil, err
	}
	for _, e := range reg.Companies {
		if nameKey(e.Name) == k {
			return &e, nil
		}
	}
	return nil, nil
}

func put(tx *store.Tx, e Entry) error {
	review := 0
	if e.Review {
		review = 1
	}
	_, err := tx.Exec(`INSERT INTO companies_registry (company, added_from, added_at, query, skip, review) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (company) DO UPDATE SET added_from = excluded.added_from, added_at = excluded.added_at,
		  query = excluded.query, skip = excluded.skip, review = excluded.review`,
		e.Name, e.AddedFrom, e.AddedAt, e.Query, e.Skip, review)
	tx.Touch("company:" + e.Name)
	return err
}

// Register adds a company to the registry unless it is there already (a `submitted` event calls it).
func Register(tx *store.Tx, company, appID, date string) (Entry, bool, error) {
	existing, err := find(tx, company)
	if err != nil {
		return Entry{}, false, err
	}
	if existing != nil {
		return *existing, false, nil
	}
	e := newEntry(company, appID, date, true)
	return e, true, put(tx, e)
}

// Change is a hand edit of one company's query: set a query, set a skip reason, or clear both.
type Change struct {
	Query *string
	Skip  *string
	Clear bool
}

// SetCompany applies a hand edit and marks the company reviewed; an unknown company is added.
func SetCompany(tx *store.Tx, company string, c Change) (Entry, error) {
	existing, err := find(tx, company)
	if err != nil {
		return Entry{}, err
	}
	var e Entry
	if existing != nil {
		e = *existing
	} else {
		e = newEntry(company, "", store.Timestamp(tx.Now())[:10], true)
	}
	if c.Clear {
		e.Query, e.Skip = "", ""
	}
	if c.Query != nil {
		e.Query, e.Skip = *c.Query, ""
	}
	if c.Skip != nil {
		e.Skip, e.Query = *c.Skip, ""
	}
	e.Review = false
	return e, put(tx, e)
}

// Filter is one Gmail filter: criteria and the label it applies.
type Filter struct {
	From       string `json:"from,omitempty"`
	Subject    string `json:"subject,omitempty"`
	HasTheWord string `json:"hasTheWord,omitempty"`
	Label      string `json:"label"`
	Important  bool   `json:"important,omitempty"`
}

// maxCriteria keeps each filter's criteria short enough for Gmail.
const maxCriteria = 900

func chunk(parts []string) [][]string {
	var out [][]string
	var cur []string
	n := 0
	for _, p := range parts {
		// Lengths in UTF-16 code units, as JavaScript counts them.
		l := utf16Len(p)
		if len(cur) > 0 && n+l+4 > maxCriteria {
			out = append(out, cur)
			cur, n = nil, 0
		}
		cur = append(cur, p)
		n += l + 4
	}
	if len(cur) > 0 {
		out = append(out, cur)
	}
	return out
}

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// BuildFilters is the whole filter set: platforms, receipt subjects, rejections, action needed, then
// the companies (plain sender names in from:(…) groups, custom queries OR'ed in hasTheWord groups).
func BuildFilters(reg *Registry) []Filter {
	var fs []Filter
	for _, g := range chunk(PlatformDomains) {
		fs = append(fs, Filter{From: strings.Join(g, " OR "), Label: Labels.Applications})
	}
	quoted := make([]string, len(receiptSubjects))
	for i, s := range receiptSubjects {
		quoted[i] = `"` + s + `"`
	}
	fs = append(fs, Filter{Subject: strings.Join(quoted, " OR "), Label: Labels.Applications})
	fs = append(fs, Filter{
		HasTheWord: `("unfortunately" OR "lamentablemente" OR "not moving forward" OR "decided not to continue" OR "other candidates" OR "no continuar" OR "regret to inform") ` + jobContext + " " + noise,
		Label:      Labels.Rejections,
	})
	fs = append(fs, Filter{
		HasTheWord: `(interview OR entrevista OR assessment OR "prueba técnica" OR "desafío técnico" OR HackerRank OR Codility OR "take-home" OR "more questions" OR "preguntas más" OR "schedule a call" OR "coordinar una llamada") ` + jobContext + " " + noise + " " + notReceipt(),
		Label:      Labels.Action, Important: true,
	})
	var names, custom []string
	seen := map[string]bool{}
	for _, e := range reg.Companies {
		q := e.GmailQuery()
		if q == "" || seen[q] {
			continue
		}
		seen[q] = true
		if m := plainFrom.FindStringSubmatch(q); m != nil {
			names = append(names, m[1])
		} else {
			custom = append(custom, "("+q+")")
		}
	}
	for _, g := range chunk(names) {
		fs = append(fs, Filter{From: strings.Join(g, " OR "), Label: Labels.Applications})
	}
	for _, g := range chunk(custom) {
		fs = append(fs, Filter{HasTheWord: strings.Join(g, " OR "), Label: Labels.Applications})
	}
	// The applications' contacts write from their own addresses, which no company name matches. With
	// none, the set is what it was before contacts existed, and so is its hash.
	var people []string
	for _, c := range reg.Contacts {
		if s := c.Sender(); s != "" && !seen["from:"+s] {
			seen["from:"+s] = true
			people = append(people, s)
		}
	}
	for _, g := range chunk(people) {
		fs = append(fs, Filter{From: strings.Join(g, " OR "), Label: Labels.Applications})
	}
	if reg.Since == "" {
		return fs
	}
	since := "after:" + reg.Since
	for i := range fs {
		if fs[i].HasTheWord != "" {
			fs[i].HasTheWord += " " + since
		} else {
			fs[i].HasTheWord = since
		}
	}
	return fs
}

func attr(v string) string {
	r := strings.NewReplacer("&", "&amp;", "'", "&apos;", "<", "&lt;", ">", "&gt;")
	return "'" + r.Replace(v) + "'"
}

// FiltersXML is Gmail's filter import format (Settings → Filters → Import filters): the fallback when
// the settings scope is not granted.
func FiltersXML(fs []Filter) string {
	lines := []string{
		"<?xml version='1.0' encoding='UTF-8'?>",
		"<feed xmlns='http://www.w3.org/2005/Atom' xmlns:apps='http://schemas.google.com/apps/2006'>",
		"<title>Mail Filters</title>",
	}
	for _, f := range fs {
		lines = append(lines, "<entry><category term='filter'></category><title>Mail Filter</title><content></content>")
		if f.From != "" {
			lines = append(lines, "<apps:property name='from' value="+attr(f.From)+"/>")
		}
		if f.Subject != "" {
			lines = append(lines, "<apps:property name='subject' value="+attr(f.Subject)+"/>")
		}
		if f.HasTheWord != "" {
			lines = append(lines, "<apps:property name='hasTheWord' value="+attr(f.HasTheWord)+"/>")
		}
		lines = append(lines, "<apps:property name='label' value="+attr(f.Label)+"/>")
		if f.Important {
			lines = append(lines, "<apps:property name='shouldAlwaysMarkAsImportant' value='true'/>")
		}
		lines = append(lines, "<apps:property name='sizeOperator' value='s_sl'/><apps:property name='sizeUnit' value='s_smb'/></entry>")
	}
	lines = append(lines, "</feed>")
	return strings.Join(lines, "\n") + "\n"
}

// FiltersHash names a filter set: the first 12 hex digits of the sha256 of its XML.
func FiltersHash(xml string) string {
	sum := sha256.Sum256([]byte(xml))
	return hex.EncodeToString(sum[:])[:12]
}

// MarkSynced records that the current filter set is in an inbox (synced by the API or imported by hand).
func MarkSynced(tx *store.Tx, inbox, hash string) error {
	_, err := tx.Exec(`INSERT INTO gmail_inboxes (key, filters_hash) VALUES (?, ?)
		ON CONFLICT (key) DO UPDATE SET filters_hash = excluded.filters_hash`, inbox, hash)
	tx.Touch("inbox:" + inbox)
	return err
}
