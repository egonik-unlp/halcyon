// Package migrate brings project-cv and project-cover-letter into the store (legacy-migration).
//
// The legacy repositories are only read: nothing here opens a file for writing outside the store.
// Every imported item is marked with a hash of its legacy form and of its store form, so a re-import
// adds what is new, updates what changed only in legacy, and lists — instead of overwriting — what
// changed in halcyon since the last import.
package migrate

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"halcyon/internal/lang"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"halcyon/internal/canonical"
	"halcyon/internal/legacy"
	"halcyon/internal/store"
)

// Count is how many items of one kind were read and stored.
type Count struct {
	Read      int `json:"read"`
	Stored    int `json:"stored"`    // newly stored or updated from legacy this run
	Unchanged int `json:"unchanged"` // already imported, same in legacy
	Kept      int `json:"kept"`      // changed in both: halcyon's version kept (see Collisions)
}

// Report is the result of an import.
type Report struct {
	Counts map[string]*Count `json:"counts"`
	// StaleDecisions are legacy decisions whose fingerprint no longer matches their candidates in
	// project-cv either: imported as stale, their question open as it is there.
	StaleDecisions []string `json:"staleDecisions"`
	// Unclassified are proposal mentions with no relation keyword before them, for the owner to settle.
	Unclassified []Mention `json:"unclassifiedMentions"`
	// Collisions are items changed both in legacy and in halcyon since the last import.
	Collisions []string `json:"collisions"`
	Skipped    []string `json:"skipped"`
	Notes      []string `json:"notes"`
}

// Mention is one reference from a proposal's notes to another proposal.
type Mention struct {
	Proposal string `json:"proposal"`
	Other    string `json:"other"`
	Kind     string `json:"kind"`
	Sentence string `json:"sentence"`
}

func (r *Report) count(kind string) *Count {
	if r.Counts == nil {
		r.Counts = map[string]*Count{}
	}
	c := r.Counts[kind]
	if c == nil {
		c = &Count{}
		r.Counts[kind] = c
	}
	return c
}

// Kinds lists the report's kinds in a stable order.
func (r *Report) Kinds() []string {
	out := make([]string, 0, len(r.Counts))
	for k := range r.Counts {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Balanced reports whether every kind stored or kept everything it read.
func (r *Report) Balanced() bool {
	for _, c := range r.Counts {
		if c.Read != c.Stored+c.Unchanged+c.Kept {
			return false
		}
	}
	return true
}

// Options tune an import.
type Options struct {
	Paths legacy.Paths
	// Now pins the clock used to verify time-dependent fingerprints (derived year counts).
	Now time.Time
}

// importer carries one import's state.
type importer struct {
	tx  *store.Tx
	p   legacy.Paths
	now time.Time
	r   *Report
	// sourceIDs maps a project-cv sources/ file name to its source id.
	sourceIDs map[string]string
	// snapshots caches project-cover-letter's databank snapshots by id (nil: missing or unreadable).
	snapshots map[string]map[string]any
}

// Import reads both legacy repositories into the store in one transaction.
func Import(s *store.Store, o Options) (*Report, error) {
	if !o.Paths.Present() {
		return nil, fmt.Errorf("legacy repositories not found (project-cv at %q, project-cover-letter at %q): pass --project-cv and --cover-letter, or set HALCYON_PROJECT_CV and HALCYON_COVER_LETTER", o.Paths.ProjectCV, o.Paths.CoverLetter)
	}
	if o.Now.IsZero() {
		o.Now = time.Now()
	}
	r := &Report{}
	err := s.Write(contextBackground(), store.ActorMigration, "migrate.import", func(tx *store.Tx) error {
		im := &importer{tx: tx, p: o.Paths, now: o.Now, r: r, sourceIDs: map[string]string{}}
		// The legacy repositories are written in English and Spanish, English the source of truth
		// (design L9). First, so that the letters and answers imported below are in store languages.
		if v, _, err := store.Setting(tx, lang.SettingKey); err != nil {
			return err
		} else if v != "en,es" {
			if err := store.SetSetting(tx, lang.SettingKey, "en,es"); err != nil {
				return err
			}
		}
		steps := []func() error{
			im.importSources, im.importDecisions, im.importProposals,
			im.importHints, im.importVoice, im.importProfile,
			im.importApplications, im.importCandidates, im.importGmail, im.importSweep,
		}
		for _, step := range steps {
			if err := step(); err != nil {
				return err
			}
		}
		tx.Detail("%s", r.Summary())
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(r.StaleDecisions)
	sort.Strings(r.Collisions)
	return r, nil
}

// Summary is a one-line count per kind.
func (r *Report) Summary() string {
	var parts []string
	for _, k := range r.Kinds() {
		c := r.Counts[k]
		parts = append(parts, fmt.Sprintf("%s %d/%d", k, c.Stored+c.Unchanged+c.Kept, c.Read))
	}
	return strings.Join(parts, " · ")
}

// --- re-import marks ---------------------------------------------------------------------------

type markState int

const (
	markNew       markState = iota // never imported
	markSame                       // legacy unchanged since the last import
	markUpdate                     // legacy changed, halcyon did not: take legacy's version
	markCollision                  // both changed: keep halcyon's, list it
)

// check compares an item's legacy hash and current store hash against its import mark.
func (im *importer) check(kind, item, legacyHash string, storeHash func() (string, error)) (markState, error) {
	var lh, sh string
	err := im.tx.QueryRow(`SELECT legacy_hash, store_hash FROM import_marks WHERE kind = ? AND item = ?`, kind, item).Scan(&lh, &sh)
	if errors.Is(err, sql.ErrNoRows) {
		return markNew, nil
	}
	if err != nil {
		return 0, err
	}
	if lh == legacyHash {
		return markSame, nil
	}
	current, err := storeHash()
	if err != nil {
		return 0, err
	}
	if current == sh {
		return markUpdate, nil
	}
	return markCollision, nil
}

// mark records what an item looked like in legacy and in the store after importing it.
func (im *importer) mark(kind, item, legacyHash string, storeHash func() (string, error)) error {
	sh, err := storeHash()
	if err != nil {
		return err
	}
	_, err = im.tx.Exec(`INSERT INTO import_marks (kind, item, legacy_hash, store_hash, imported_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (kind, item) DO UPDATE SET legacy_hash = excluded.legacy_hash, store_hash = excluded.store_hash, imported_at = excluded.imported_at`,
		kind, item, legacyHash, sh, store.Timestamp(im.tx.Now()))
	return err
}

// item runs one item through the mark protocol: import (or update) it with apply unless it is
// unchanged in legacy or changed in both places.
func (im *importer) item(kind, item, legacyHash string, storeHash func() (string, error), apply func(update bool) error) error {
	_, err := im.itemState(kind, item, legacyHash, storeHash, apply)
	return err
}

// itemState is item, also saying what happened, so child items (events, hints) can be counted with
// their parent.
func (im *importer) itemState(kind, item, legacyHash string, storeHash func() (string, error), apply func(update bool) error) (markState, error) {
	c := im.r.count(kind)
	c.Read++
	state, err := im.check(kind, item, legacyHash, storeHash)
	if err != nil {
		return 0, err
	}
	switch state {
	case markSame:
		c.Unchanged++
		return state, nil
	case markCollision:
		c.Kept++
		im.r.Collisions = append(im.r.Collisions, kind+" "+item)
		return state, nil
	}
	if err := apply(state == markUpdate); err != nil {
		return 0, fmt.Errorf("%s %s: %w", kind, item, err)
	}
	c.Stored++
	im.tx.Touch(kind + ":" + item)
	return state, im.mark(kind, item, legacyHash, storeHash)
}

// children counts n child items of a parent that ended in state.
func (im *importer) children(kind string, n int, state markState) {
	c := im.r.count(kind)
	c.Read += n
	switch state {
	case markSame:
		c.Unchanged += n
	case markCollision:
		c.Kept += n
	default:
		c.Stored += n
	}
}

// rowsHash hashes the canonical form of every row a query returns.
func (im *importer) rowsHash(query string, args ...any) (string, error) {
	rows, err := im.tx.Query(query, args...)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	h := sha256.New()
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			return "", err
		}
		row := make([]any, len(cols))
		for i, v := range vals {
			switch x := v.(type) {
			case []byte:
				row[i] = string(x)
			case int64:
				row[i] = float64(x)
			default:
				row[i] = x
			}
		}
		io.WriteString(h, canonical.String(row))
		h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil)), rows.Err()
}

func hashBytes(b []byte) string { return canonical.SHA256Hex(b) }

// --- reading legacy files -----------------------------------------------------------------------

func (im *importer) cv(parts ...string) string {
	return filepath.Join(append([]string{im.p.ProjectCV}, parts...)...)
}

func (im *importer) cl(parts ...string) string {
	return filepath.Join(append([]string{im.p.CoverLetter}, parts...)...)
}

// legacyRel names a legacy file the way the store records where a document came from.
func (im *importer) legacyRel(path string) string {
	if r, err := filepath.Rel(im.p.ProjectCV, path); err == nil && !strings.HasPrefix(r, "..") {
		return "project-cv/" + filepath.ToSlash(r)
	}
	if r, err := filepath.Rel(im.p.CoverLetter, path); err == nil && !strings.HasPrefix(r, "..") {
		return "project-cover-letter/" + filepath.ToSlash(r)
	}
	return path
}

// ingestFile stores a legacy file as a document.
func (im *importer) ingestFile(path, kind, lang string, a store.Authorship, label string) (store.Document, []byte, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return store.Document{}, nil, err
	}
	doc, _, err := im.tx.Ingest(store.NewDocument{Kind: kind, Bytes: b, Path: im.legacyRel(path), Lang: lang, Authorship: a, Label: label})
	return doc, b, err
}

func jsonFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".json") {
			out = append(out, e.Name())
		}
	}
	canonical.SortKeys(out)
	return out, nil
}

// --- checksums of the legacy repositories ------------------------------------------------------

// Checksums maps every file of both legacy repositories (outside .git and node_modules) to its
// SHA-256, so a test can prove the import changed none of them.
func Checksums(p legacy.Paths) (map[string]string, error) {
	out := map[string]string{}
	for _, root := range []string{p.ProjectCV, p.CoverLetter} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && (d.Name() == ".git" || d.Name() == "node_modules") {
				return filepath.SkipDir
			}
			if !d.Type().IsRegular() {
				return nil
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			out[path] = hashBytes(b)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// DiffChecksums lists files added, removed or changed between two checksum maps.
func DiffChecksums(before, after map[string]string) []string {
	var out []string
	for p, h := range before {
		if a, ok := after[p]; !ok {
			out = append(out, "removed "+p)
		} else if a != h {
			out = append(out, "changed "+p)
		}
	}
	for p := range after {
		if _, ok := before[p]; !ok {
			out = append(out, "added "+p)
		}
	}
	sort.Strings(out)
	return out
}
