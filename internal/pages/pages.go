// Package pages reads and writes the wiki pages of the store: the voice page, the research page of
// each application, and the profile pages (targets, search) that the commands read at every run.
package pages

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"halcyon/internal/store"
)

// Page is one page.
type Page struct {
	Slug        string `json:"slug"`
	Kind        string `json:"kind"`
	Application string `json:"application,omitempty"`
	Title       string `json:"title"`
	Body        string `json:"body,omitempty"`
	UpdatedAt   string `json:"updatedAt"`
}

// ErrNotFound is returned for a slug with no page.
var ErrNotFound = errors.New("no such page")

// List returns the pages, without their bodies, optionally of one kind.
func List(q store.Queryer, kind string) ([]Page, error) {
	rows, err := q.Query(`SELECT slug, kind, application_id, title, updated_at FROM pages
		WHERE ? = '' OR kind = ? ORDER BY kind, slug`, kind, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Page{}
	for rows.Next() {
		var p Page
		if err := rows.Scan(&p.Slug, &p.Kind, &p.Application, &p.Title, &p.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Get returns one page with its body.
func Get(q store.Queryer, slug string) (*Page, error) {
	p := &Page{Slug: slug}
	err := q.QueryRow(`SELECT kind, application_id, title, body_md, updated_at FROM pages WHERE slug = ?`, slug).
		Scan(&p.Kind, &p.Application, &p.Title, &p.Body, &p.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, slug)
	}
	return p, err
}

// Editable are the pages that may be replaced whole: the profile pages the commands read. The voice
// page's rules change only through the owner's own edits in the UI, and research pages through
// `app research`.
var Editable = []string{"profile/search", "profile/targets"}

// SetProfile replaces a profile page's body, after the owner agreed to the diff.
func SetProfile(tx *store.Tx, slug, body string) (*Page, error) {
	ok := false
	for _, s := range Editable {
		ok = ok || s == slug
	}
	if !ok {
		return nil, fmt.Errorf("%s cannot be replaced here (only %s)", slug, strings.Join(Editable, ", "))
	}
	if strings.TrimSpace(body) == "" {
		return nil, fmt.Errorf("%s: empty page", slug)
	}
	title := slug
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "# ") {
			title = strings.TrimSpace(line[2:])
			break
		}
	}
	if _, err := tx.Exec(`INSERT INTO pages (slug, kind, title, body_md, updated_at) VALUES (?, 'profile', ?, ?, ?)
		ON CONFLICT (slug) DO UPDATE SET title = excluded.title, body_md = excluded.body_md, updated_at = excluded.updated_at`,
		slug, title, body, store.Timestamp(tx.Now())); err != nil {
		return nil, err
	}
	tx.Touch("page:" + slug)
	return Get(tx, slug)
}
