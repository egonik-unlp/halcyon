package gmail

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"mime"
	"net/mail"
	"sort"
	"strconv"
	"strings"
	"time"

	"halcyon/internal/canonical"
	"halcyon/internal/store"
)

// FetchResult is what a fetch of one inbox did.
type FetchResult struct {
	Inbox       string   `json:"inbox"`
	Address     string   `json:"address,omitempty"`
	Mode        string   `json:"mode,omitempty"` // history | search
	Seen        int      `json:"seen"`           // message ids the queries returned
	New         int      `json:"new"`            // stored now, waiting for the agent's reading
	Known       int      `json:"known"`          // already stored before
	HistoryID   string   `json:"historyId,omitempty"`
	LastSwept   string   `json:"lastSwept,omitempty"`
	NeedsSignIn string   `json:"needsSignIn,omitempty"`
	Fallback    string   `json:"fallback,omitempty"`   // why history gave way to a date search
	Backfilled  []string `json:"backfilled,omitempty"` // senders new to the filters, searched back to their application
}

type inboxState struct {
	address, historyID, lastSwept string
}

func loadInbox(q store.Queryer, inbox string) (inboxState, error) {
	var st inboxState
	err := q.QueryRow(`SELECT address, history_id, last_swept_at FROM gmail_inboxes WHERE key = ?`, inbox).
		Scan(&st.address, &st.historyID, &st.lastSwept)
	if errors.Is(err, sql.ErrNoRows) {
		return st, nil
	}
	return st, err
}

// SearchQueries are the Gmail queries a date search runs: one per filter of the job-search set, each
// with `after:` the given day instead of the registry's `since`.
func SearchQueries(reg *Registry, after string) []string {
	since := "after:" + reg.Since
	var qs []string
	for _, f := range BuildFilters(reg) {
		var parts []string
		if f.From != "" {
			parts = append(parts, "from:("+f.From+")")
		}
		if f.Subject != "" {
			parts = append(parts, "subject:("+f.Subject+")")
		}
		if w := strings.TrimSpace(strings.TrimSuffix(f.HasTheWord, since)); w != "" && w != strings.TrimSpace(since) {
			parts = append(parts, w)
		}
		if after != "" {
			parts = append(parts, "after:"+after)
		}
		qs = append(qs, strings.Join(parts, " "))
	}
	return qs
}

// Backfill is a search back for one sender that joined the filters since an inbox's last sweep.
type Backfill struct {
	Who   string `json:"who"`
	Query string `json:"query"`
}

// BackfillQueries are the searches back for the senders added to the registry around or after an
// inbox's last sweep: a company registered by a submission, an application's contact. Gmail labels only the
// mail that arrives after a filter exists, and history follows the labels, so without these an
// acknowledgement sent before `gmail sync`, or a recruiter's earlier mail, would never be read. Each
// search starts the day before the sender's application began (a company: the day before it was
// registered), never before the registry's `since`. A message already stored is not stored again, so
// a search that runs twice costs nothing but the listing.
func BackfillQueries(reg *Registry, lastSwept string) []Backfill {
	if lastSwept == "" {
		return nil // the first sweep searches from since with the whole set already
	}
	// Added on or after the day before the last sweep: the sweep day is UTC, a submission's date is
	// local, and searching one day too many only lists messages already stored.
	day := lastSwept[:min(10, len(lastSwept))]
	if t, err := time.Parse("2006-01-02", day); err == nil {
		day = t.AddDate(0, 0, -1).Format("2006-01-02")
	}
	from := func(d string) string {
		t, err := time.Parse("2006-01-02", d[:min(10, len(d))])
		if err != nil {
			return reg.Since
		}
		a := t.AddDate(0, 0, -1).Format("2006/01/02")
		if reg.Since != "" && a < reg.Since {
			return reg.Since
		}
		return a
	}
	var out []Backfill
	seen := map[string]bool{}
	add := func(who, q, start string) {
		if q == "" || seen[q] {
			return
		}
		seen[q] = true
		if start != "" {
			q += " after:" + start
		}
		out = append(out, Backfill{Who: who, Query: q})
	}
	for _, e := range reg.Companies {
		if e.AddedAt != "" && e.AddedAt[:min(10, len(e.AddedAt))] >= day {
			q := e.GmailQuery()
			if q != "" && e.Query != "" {
				q = "(" + q + ")"
			}
			add(e.Name, q, from(e.AddedAt))
		}
	}
	for _, c := range reg.Contacts {
		if c.AddedAt != "" && c.AddedAt[:min(10, len(c.AddedAt))] >= day {
			who := c.Name
			if who == "" {
				who = c.Email
			}
			add(who+" ("+c.AppID+")", c.GmailQuery(), from(c.Since))
		}
	}
	return out
}

// Fetch reads one inbox from its last sweep on (email-sweep "Incremental, each message once"): by
// history from the stored historyId through the "Job Search" labels, or, when there is no history
// id, a label is missing or the history expired, by a date search with the job-search criteria. Each
// new message is stored once as a document (kind email, authorship other) and listed for the agent.
// A token that no longer works is reported as needing sign-in and recorded on the inbox.
func Fetch(ctx context.Context, s *store.Store, actor store.Actor, api *API, inbox string, now time.Time) (*FetchResult, error) {
	res := &FetchResult{Inbox: inbox}
	st, err := loadInbox(s.R(), inbox)
	if err != nil {
		return nil, err
	}
	signIn := func(e *SignInError) (*FetchResult, error) {
		res.NeedsSignIn = e.Reason
		return res, s.Write(ctx, actor, "gmail fetch", func(tx *store.Tx) error {
			_, err := tx.Exec(`INSERT INTO gmail_inboxes (key, auth_error) VALUES (?, ?)
				ON CONFLICT (key) DO UPDATE SET auth_error = excluded.auth_error`, inbox, e.Reason)
			tx.Touch("inbox:" + inbox)
			return err
		})
	}
	var se *SignInError
	profile, err := api.Profile(ctx)
	if errors.As(err, &se) {
		return signIn(se)
	}
	if err != nil {
		return nil, err
	}
	if Blocked(profile.EmailAddress, BlockedDomains(s.R())) {
		return nil, fmt.Errorf("%s is an account halcyon never reads", profile.EmailAddress)
	}
	if st.address != "" && !strings.EqualFold(st.address, profile.EmailAddress) {
		return nil, fmt.Errorf("inbox %s is %s, but its token is for %s", inbox, st.address, profile.EmailAddress)
	}
	res.Address = profile.EmailAddress

	ids, err := fetchIDs(ctx, s.R(), api, st, res, now)
	if errors.As(err, &se) {
		return signIn(se)
	}
	if err != nil {
		return nil, err
	}
	res.Seen = len(ids)

	type fetched struct {
		msg *Message
		raw []byte
	}
	var news []fetched
	for _, id := range ids {
		var n int
		if err := s.R().QueryRow(`SELECT count(*) FROM gmail_messages WHERE inbox = ? AND message_id = ?`, inbox, id).Scan(&n); err != nil {
			return nil, err
		}
		if n > 0 {
			res.Known++
			continue
		}
		m, err := api.Message(ctx, id)
		if errors.As(err, &se) {
			return signIn(se)
		}
		var ae *Error
		if errors.As(err, &ae) && ae.Status == 404 {
			continue // deleted between the listing and the read
		}
		if err != nil {
			return nil, err
		}
		raw, err := m.Bytes()
		if err != nil {
			return nil, fmt.Errorf("message %s: %w", id, err)
		}
		news = append(news, fetched{m, raw})
	}
	today := now.UTC().Format("2006-01-02")
	err = s.Write(ctx, actor, "gmail fetch", func(tx *store.Tx) error {
		for _, f := range news {
			h := Headers(f.raw)
			date := h.Date
			if date == "" {
				date = internalDate(f.msg.InternalDate)
			}
			label := h.Subject
			if label == "" {
				label = "(no subject)"
			}
			doc, _, err := tx.Ingest(store.NewDocument{Kind: store.KindEmail, Bytes: f.raw, Mime: "message/rfc822",
				Path: "gmail:" + inbox + "/" + f.msg.ID, Authorship: store.AuthorOther, Label: label})
			if err != nil {
				return err
			}
			data := map[string]any{"threadId": f.msg.ThreadID, "labelIds": f.msg.LabelIDs}
			if h.Address != "" {
				data["fromAddress"] = h.Address
			}
			if _, err := tx.Exec(`INSERT INTO gmail_messages (inbox, message_id, date, sender, subject, snippet, document_id, disposition, data_json)
				VALUES (?, ?, ?, ?, ?, ?, ?, 'new', ?) ON CONFLICT (inbox, message_id) DO NOTHING`,
				inbox, f.msg.ID, date, h.From, h.Subject, f.msg.Snippet, doc.ID, canonical.String(canonicalize(data))); err != nil {
				return err
			}
			tx.Touch("message:" + inbox + ":" + f.msg.ID)
			res.New++
		}
		res.HistoryID, res.LastSwept = profile.HistoryID, today
		_, err := tx.Exec(`INSERT INTO gmail_inboxes (key, address, history_id, last_swept_at, auth_error) VALUES (?, ?, ?, ?, '')
			ON CONFLICT (key) DO UPDATE SET address = excluded.address, history_id = excluded.history_id,
			  last_swept_at = excluded.last_swept_at, auth_error = ''`, inbox, profile.EmailAddress, profile.HistoryID, today)
		tx.Touch("inbox:" + inbox)
		tx.Detail("%s: %d new, %d known (%s)", inbox, res.New, res.Known, res.Mode)
		return err
	})
	return res, err
}

func canonicalize(m map[string]any) any {
	v, err := canonical.Decode(canonical.Marshal(m))
	if err != nil {
		return m
	}
	return v
}

func fetchIDs(ctx context.Context, q store.Queryer, api *API, st inboxState, res *FetchResult, now time.Time) ([]string, error) {
	reg, err := LoadRegistry(q)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var ids []string
	add := func(xs []string) {
		for _, x := range xs {
			if !seen[x] {
				seen[x] = true
				ids = append(ids, x)
			}
		}
	}
	if st.historyID != "" {
		labels, err := api.Labels(ctx)
		if err != nil {
			return nil, err
		}
		byName := map[string]string{}
		for _, l := range labels {
			byName[l.Name] = l.ID
		}
		missing := ""
		for _, n := range LabelNames() {
			if byName[n] == "" {
				missing = n
			}
		}
		if missing == "" {
			res.Mode = "history"
			for _, n := range LabelNames() {
				xs, err := api.History(ctx, st.historyID, byName[n])
				if errors.Is(err, ErrHistoryExpired) {
					res.Fallback = "the stored history id expired"
					ids, seen = nil, map[string]bool{}
					break
				}
				if err != nil {
					return nil, err
				}
				add(xs)
			}
			if res.Fallback == "" {
				if err := backfill(ctx, api, reg, st, res, add); err != nil {
					return nil, err
				}
				return ids, nil
			}
		} else {
			res.Fallback = "label " + missing + " is missing (run `halcyon gmail sync`)"
		}
	}
	res.Mode = "search"
	after := reg.Since
	if st.lastSwept != "" {
		after = strings.ReplaceAll(st.lastSwept[:min(10, len(st.lastSwept))], "-", "/")
	}
	for _, query := range SearchQueries(reg, after) {
		xs, err := api.SearchMessages(ctx, query)
		if err != nil {
			return nil, err
		}
		add(xs)
	}
	if err := backfill(ctx, api, reg, st, res, add); err != nil {
		return nil, err
	}
	return ids, nil
}

func backfill(ctx context.Context, api *API, reg *Registry, st inboxState, res *FetchResult, add func([]string)) error {
	for _, b := range BackfillQueries(reg, st.lastSwept) {
		xs, err := api.SearchMessages(ctx, b.Query)
		if err != nil {
			return err
		}
		add(xs)
		res.Backfilled = append(res.Backfilled, b.Who)
	}
	return nil
}

// Header is what the sweep lists of a mail.
type Header struct {
	From, Subject, Date string
	Address             string // the sender's address, lower case
}

var wordDecoder = &mime.WordDecoder{}

// Headers reads From, Subject and the date (YYYY-MM-DD) of an RFC 822 message.
func Headers(raw []byte) Header {
	m, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return Header{}
	}
	dec := func(s string) string {
		if d, err := wordDecoder.DecodeHeader(s); err == nil {
			return d
		}
		return s
	}
	h := Header{Subject: dec(m.Header.Get("Subject"))}
	if a, err := mail.ParseAddress(m.Header.Get("From")); err == nil {
		h.From, h.Address = a.Name, strings.ToLower(a.Address)
		if h.From == "" {
			h.From = a.Address
		}
	} else {
		h.From = dec(m.Header.Get("From"))
	}
	if t, err := m.Header.Date(); err == nil {
		h.Date = t.Format("2006-01-02")
	}
	return h
}

func internalDate(ms string) string {
	n, err := strconv.ParseInt(ms, 10, 64)
	if err != nil {
		return ""
	}
	return time.UnixMilli(n).UTC().Format("2006-01-02")
}

// InboxStatus is one inbox as status and `gmail status` show it.
type InboxStatus struct {
	Inbox        string `json:"inbox"`
	Address      string `json:"address,omitempty"`
	Authorized   bool   `json:"authorized"`
	AuthorizedAt string `json:"authorizedAt,omitempty"`
	LastSwept    string `json:"lastSwept,omitempty"`
	HistoryID    string `json:"historyId,omitempty"`
	NeedsSignIn  string `json:"needsSignIn,omitempty"`
	FiltersHash  string `json:"filtersHash,omitempty"`
	FiltersOK    bool   `json:"filtersUpToDate"`
}

// Inboxes lists the inboxes the store knows, with whether each has a token (from the secrets file,
// which only says yes or no here) and whether its filters match the current registry.
func Inboxes(q store.Queryer, tokens map[string]bool) ([]InboxStatus, error) {
	reg, err := LoadRegistry(q)
	if err != nil {
		return nil, err
	}
	current := FiltersHash(FiltersXML(BuildFilters(reg)))
	rows, err := q.Query(`SELECT key, address, history_id, last_swept_at, filters_hash, authorized_at, auth_error FROM gmail_inboxes ORDER BY key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []InboxStatus{}
	known := map[string]bool{}
	for rows.Next() {
		var s InboxStatus
		if err := rows.Scan(&s.Inbox, &s.Address, &s.HistoryID, &s.LastSwept, &s.FiltersHash, &s.AuthorizedAt, &s.NeedsSignIn); err != nil {
			return nil, err
		}
		s.Authorized = tokens[s.Inbox]
		s.FiltersOK = s.FiltersHash == current
		known[s.Inbox] = true
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var extra []string
	for k := range tokens {
		if !known[k] {
			extra = append(extra, k)
		}
	}
	sort.Strings(extra)
	for _, k := range extra {
		out = append(out, InboxStatus{Inbox: k, Authorized: true})
	}
	return out, nil
}

// RecordAuthorized notes on the inbox that it was authorized (the token itself goes to secrets).
func RecordAuthorized(tx *store.Tx, inbox, address, at string) error {
	_, err := tx.Exec(`INSERT INTO gmail_inboxes (key, address, authorized_at, auth_error) VALUES (?, ?, ?, '')
		ON CONFLICT (key) DO UPDATE SET address = excluded.address, authorized_at = excluded.authorized_at, auth_error = ''`,
		inbox, address, at)
	tx.Touch("inbox:" + inbox)
	return err
}
