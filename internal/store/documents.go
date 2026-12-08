package store

import (
	"database/sql"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"halcyon/internal/canonical"
)

// Authorship of a document (voice-guide: only `self` writing feeds the voice page).
type Authorship string

const (
	AuthorSelf       Authorship = "self"
	AuthorAIAssisted Authorship = "ai-assisted"
	AuthorOther      Authorship = "other"
)

// Valid reports whether a is a known authorship.
func (a Authorship) Valid() bool {
	return a == AuthorSelf || a == AuthorAIAssisted || a == AuthorOther
}

// Document kinds used across halcyon. The column is free text so new kinds need no migration.
const (
	KindSource    = "source"    // a reconciliation source (records → claims)
	KindProposal  = "proposal"  // a proposed source or hint file in the review queue
	KindPosting   = "posting"   // a job posting
	KindEmail     = "email"     // a fetched mail
	KindSample    = "sample"    // a writing sample (voice)
	KindInterview = "interview" // an onboarding interview transcript: numbered question headings, the owner's answers verbatim
	KindArtifact  = "artifact"  // a rendered letter / CV / answers file
	KindFile      = "file"      // any other file belonging to an application
	KindNote      = "note"      // free text (profile files, research, …)
)

// Document is a stored raw document.
type Document struct {
	ID         string     `json:"id"`
	Kind       string     `json:"kind"`
	SHA256     string     `json:"sha256"`
	Path       string     `json:"path,omitempty"`
	Lang       string     `json:"lang,omitempty"`
	Authorship Authorship `json:"authorship"`
	Label      string     `json:"label,omitempty"`
	Mime       string     `json:"mime"`
	Size       int64      `json:"size"`
	IngestedAt string     `json:"ingestedAt"`
}

// NewDocument describes bytes to ingest.
type NewDocument struct {
	Kind       string
	Bytes      []byte
	Mime       string // detected from Path and content when empty
	Path       string // where it came from, for auditability
	Lang       string
	Authorship Authorship
	Label      string
}

// DocumentID is the id a document with this content gets: content-addressed, so ingest is idempotent
// and the same bytes imported twice (or into two stores) get the same id.
func DocumentID(sha string) string { return "d-" + sha[:16] }

// Ingest stores a document once per distinct content (career-store: ingesting the same bytes again
// reports the existing document instead of creating a second one).
func (tx *Tx) Ingest(d NewDocument) (doc Document, created bool, err error) {
	if d.Kind == "" {
		return doc, false, errors.New("ingest: a document needs a kind")
	}
	if d.Authorship == "" {
		d.Authorship = AuthorOther
	}
	if !d.Authorship.Valid() {
		return doc, false, fmt.Errorf("ingest: unknown authorship %q", d.Authorship)
	}
	sha := canonical.SHA256Hex(d.Bytes)
	if existing, err := tx.documentBySHA(sha); err == nil {
		return existing, false, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return doc, false, err
	}
	mt := d.Mime
	if mt == "" {
		mt = DetectMime(d.Path, d.Bytes)
	}
	if _, err := tx.Exec(`INSERT OR IGNORE INTO blobs (sha256, mime, size, bytes) VALUES (?, ?, ?, ?)`,
		sha, mt, len(d.Bytes), d.Bytes); err != nil {
		return doc, false, err
	}
	doc = Document{
		ID: DocumentID(sha), Kind: d.Kind, SHA256: sha, Path: d.Path, Lang: d.Lang,
		Authorship: d.Authorship, Label: d.Label, Mime: mt, Size: int64(len(d.Bytes)),
		IngestedAt: Timestamp(tx.Now()),
	}
	if _, err := tx.Exec(`INSERT INTO documents (id, kind, sha256, path, lang, authorship, label, ingested_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, doc.ID, doc.Kind, doc.SHA256, doc.Path, doc.Lang,
		string(doc.Authorship), doc.Label, doc.IngestedAt); err != nil {
		return doc, false, err
	}
	if IsText(mt) {
		if _, err := tx.Exec(`INSERT INTO fts (ref, kind, body) VALUES (?, 'document', ?)`, doc.ID, string(d.Bytes)); err != nil {
			return doc, false, err
		}
	}
	tx.Touch("document:" + doc.ID)
	return doc, true, nil
}

// SetAuthorship corrects a document's authorship; its content never changes.
func (tx *Tx) SetAuthorship(id string, a Authorship) error {
	if !a.Valid() {
		return fmt.Errorf("unknown authorship %q (self, ai-assisted, other)", a)
	}
	res, err := tx.Exec(`UPDATE documents SET authorship = ? WHERE id = ?`, string(a), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("no document %q", id)
	}
	tx.Touch("document:" + id)
	tx.Detail("authorship → %s", a)
	return nil
}

const documentColumns = `d.id, d.kind, d.sha256, d.path, d.lang, d.authorship, d.label, b.mime, b.size, d.ingested_at`

type rowScanner interface{ Scan(dest ...any) error }

func scanDocument(r rowScanner) (Document, error) {
	var d Document
	var a string
	err := r.Scan(&d.ID, &d.Kind, &d.SHA256, &d.Path, &d.Lang, &a, &d.Label, &d.Mime, &d.Size, &d.IngestedAt)
	d.Authorship = Authorship(a)
	return d, err
}

func (tx *Tx) documentBySHA(sha string) (Document, error) {
	return scanDocument(tx.QueryRow(`SELECT `+documentColumns+` FROM documents d JOIN blobs b ON b.sha256 = d.sha256 WHERE d.sha256 = ?`, sha))
}

// Queryer is what both *sql.DB and *Tx offer for reads.
type Queryer interface {
	QueryRow(query string, args ...any) *sql.Row
	Query(query string, args ...any) (*sql.Rows, error)
}

// R is a read-only view over the store's database.
func (s *Store) R() Queryer { return dbQueryer{s.DB} }

type dbQueryer struct{ db *sql.DB }

func (q dbQueryer) QueryRow(query string, args ...any) *sql.Row { return q.db.QueryRow(query, args...) }
func (q dbQueryer) Query(query string, args ...any) (*sql.Rows, error) {
	return q.db.Query(query, args...)
}

// GetDocument reads one document's metadata.
func GetDocument(q Queryer, id string) (Document, error) {
	d, err := scanDocument(q.QueryRow(`SELECT `+documentColumns+` FROM documents d JOIN blobs b ON b.sha256 = d.sha256 WHERE d.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return d, fmt.Errorf("no document %q", id)
	}
	return d, err
}

// DocumentBytes reads a document's content.
func DocumentBytes(q Queryer, id string) ([]byte, error) {
	var b []byte
	err := q.QueryRow(`SELECT b.bytes FROM documents d JOIN blobs b ON b.sha256 = d.sha256 WHERE d.id = ?`, id).Scan(&b)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("no document %q", id)
	}
	return b, err
}

// ListDocuments lists documents, optionally of one kind, oldest first.
func ListDocuments(q Queryer, kind string) ([]Document, error) {
	query := `SELECT ` + documentColumns + ` FROM documents d JOIN blobs b ON b.sha256 = d.sha256`
	var args []any
	if kind != "" {
		query += ` WHERE d.kind = ?`
		args = append(args, kind)
	}
	rows, err := q.Query(query+` ORDER BY d.ingested_at, d.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Document
	for rows.Next() {
		d, err := scanDocument(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// DetectMime guesses a MIME type from a file name, falling back to sniffing the content.
func DetectMime(path string, b []byte) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".md", ".markdown":
		return "text/markdown; charset=utf-8"
	case ".tex", ".cls":
		return "text/x-tex; charset=utf-8"
	case ".json":
		return "application/json"
	case ".jsonl":
		return "application/jsonl"
	case ".eml":
		return "message/rfc822"
	case ".txt", ".log":
		return "text/plain; charset=utf-8"
	case ".xml":
		return "application/xml"
	}
	if ext := filepath.Ext(path); ext != "" {
		if t := mime.TypeByExtension(ext); t != "" {
			return t
		}
	}
	t := http.DetectContentType(b)
	if strings.HasPrefix(t, "text/plain") && !utf8.Valid(b) {
		return "application/octet-stream"
	}
	return t
}

// IsText reports whether a MIME type is text worth indexing.
func IsText(mt string) bool {
	return strings.HasPrefix(mt, "text/") || mt == "application/json" || mt == "application/jsonl" ||
		mt == "message/rfc822" || mt == "application/xml"
}
