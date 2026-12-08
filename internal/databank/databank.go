// Package databank reads and writes the reconciliation state (sources, claims, decisions) in the store.
// It is the only bridge between the store and the pure engine in internal/reconcile, which keeps
// reconcile (and so export, render and push) free of any store import (design D13).
package databank

import (
	"database/sql"
	"errors"
	"fmt"

	"halcyon/internal/canonical"
	"halcyon/internal/lang"
	"halcyon/internal/reconcile"
	"halcyon/internal/store"
)

// Loaded is everything reconciliation reads from the store.
type Loaded struct {
	Sources   []reconcile.Source  // metadata only (Records is empty): claims come from the claims table
	PerSource [][]reconcile.Claim // claims of each source's current document, in source and claim order
	Decisions reconcile.Decisions
	Languages []string // the `languages` setting, main first; empty while not set
}

// Options are the build options this store's state calls for (its languages), plus o's own.
func (l *Loaded) Options(o reconcile.Options) reconcile.Options {
	o.Languages = l.Languages
	return o
}

// Languages reads the store's `languages` setting, main first: nil while it is not set (or holds a
// code the catalog no longer has, which `config` never writes).
func Languages(q store.Queryer) []string {
	v, ok, err := store.Setting(q, lang.SettingKey)
	if err != nil || !ok {
		return nil
	}
	langs, err := lang.Parse(v)
	if err != nil {
		return nil
	}
	return langs
}

// Load reads the active sources, their claims and every decision.
func Load(q store.Queryer) (*Loaded, error) {
	rows, err := q.Query(`SELECT id, document_id, label, origin_document, lang, priority, draft, exhaustive_json, notes FROM sources ORDER BY ord, id`)
	if err != nil {
		return nil, err
	}
	type src struct {
		s   reconcile.Source
		doc string
	}
	var srcs []src
	for rows.Next() {
		var x src
		var draft int
		var exh string
		if err := rows.Scan(&x.s.ID, &x.doc, &x.s.Label, &x.s.Document, &x.s.Lang, &x.s.Priority, &draft, &exh, &x.s.Notes); err != nil {
			rows.Close()
			return nil, err
		}
		x.s.Draft = draft != 0
		if v, err := canonical.Decode([]byte(exh)); err == nil {
			for _, e := range asList(v) {
				if s, ok := e.(string); ok {
					x.s.Exhaustive = append(x.s.Exhaustive, s)
				}
			}
		}
		srcs = append(srcs, x)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	l := &Loaded{}
	for _, x := range srcs {
		crow, err := q.Query(`SELECT collection, key, field, value_json, flag, note FROM claims WHERE document_id = ? ORDER BY ord`, x.doc)
		if err != nil {
			return nil, err
		}
		var list []reconcile.Claim
		for crow.Next() {
			var c reconcile.Claim
			var vj string
			if err := crow.Scan(&c.Collection, &c.Key, &c.Field, &vj, &c.Flag, &c.Note); err != nil {
				crow.Close()
				return nil, err
			}
			v, err := canonical.Decode([]byte(vj))
			if err != nil {
				crow.Close()
				return nil, fmt.Errorf("claim %s/%s/%s: %w", c.Collection, c.Key, c.Field, err)
			}
			c.Value, c.SourceID = v, x.s.ID
			c.Path = c.Collection + "/" + c.Key + "/" + c.Field
			list = append(list, c)
		}
		crow.Close()
		l.Sources = append(l.Sources, x.s)
		l.PerSource = append(l.PerSource, list)
	}

	ds, err := LoadDecisions(q)
	if err != nil {
		return nil, err
	}
	l.Decisions = ds
	l.Languages = Languages(q)
	return l, nil
}

func asList(v any) []any { l, _ := v.([]any); return l }

// LoadDecisions reads every decision.
func LoadDecisions(q store.Queryer) (reconcile.Decisions, error) {
	rows, err := q.Query(`SELECT path, choice, value_json, fingerprint, note, decided_at, ord FROM decisions`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := reconcile.Decisions{}
	for rows.Next() {
		d := &reconcile.Decision{}
		var vj sql.NullString
		if err := rows.Scan(&d.Path, &d.Source, &vj, &d.Fingerprint, &d.Note, &d.DecidedAt, &d.Ord); err != nil {
			return nil, err
		}
		if vj.Valid {
			v, err := canonical.Decode([]byte(vj.String))
			if err != nil {
				return nil, err
			}
			d.Value, d.HasValue = v, true
		}
		out[d.Path] = d
	}
	return out, rows.Err()
}

// PutDecision records (or replaces) a decision, keeping the replaced one in decision_history. A new
// path gets the next creation order; a replaced one keeps its place.
func PutDecision(tx *store.Tx, d reconcile.Decision, origin string) error {
	var old struct {
		choice, fp, note, at string
		value                sql.NullString
		ord                  int
	}
	err := tx.QueryRow(`SELECT choice, value_json, fingerprint, note, decided_at, ord FROM decisions WHERE path = ?`, d.Path).
		Scan(&old.choice, &old.value, &old.fp, &old.note, &old.at, &old.ord)
	exists := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	ord := old.ord
	if exists {
		if _, err := tx.Exec(`INSERT INTO decision_history (path, choice, value_json, fingerprint, note, decided_at, replaced_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			d.Path, old.choice, old.value, old.fp, old.note, old.at, store.Timestamp(tx.Now())); err != nil {
			return err
		}
	} else {
		if err := tx.QueryRow(`SELECT coalesce(max(ord) + 1, 0) FROM decisions`).Scan(&ord); err != nil {
			return err
		}
	}
	var value any
	if d.HasValue {
		value = canonical.String(d.Value)
	}
	if d.DecidedAt == "" {
		d.DecidedAt = store.Timestamp(tx.Now())
	}
	if _, err := tx.Exec(`INSERT INTO decisions (path, choice, value_json, fingerprint, note, decided_at, stale, origin, ord)
		VALUES (?, ?, ?, ?, ?, ?, 0, ?, ?)
		ON CONFLICT (path) DO UPDATE SET choice = excluded.choice, value_json = excluded.value_json,
		  fingerprint = excluded.fingerprint, note = excluded.note, decided_at = excluded.decided_at,
		  stale = 0, origin = excluded.origin`,
		d.Path, d.Source, value, d.Fingerprint, d.Note, d.DecidedAt, origin, ord); err != nil {
		return err
	}
	tx.Touch(d.Path)
	return nil
}

// DeleteDecision removes a decision (revert), keeping it in history.
func DeleteDecision(tx *store.Tx, path string) (bool, error) {
	res, err := tx.Exec(`INSERT INTO decision_history (path, choice, value_json, fingerprint, note, decided_at, replaced_at)
		SELECT path, choice, value_json, fingerprint, note, decided_at, ? FROM decisions WHERE path = ?`, store.Timestamp(tx.Now()), path)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false, nil
	}
	if _, err := tx.Exec(`DELETE FROM decisions WHERE path = ?`, path); err != nil {
		return false, err
	}
	tx.Touch(path)
	return true, nil
}

// PutSource stores a source file: its bytes as an immutable document, its records as claims (once per
// document), and the source id pointing at that document's current version. A new source gets ord,
// or the next free place when ord < 0; an existing one keeps its place.
func PutSource(tx *store.Tx, s reconcile.Source, raw []byte, path string, ord int) (store.Document, error) {
	doc, _, err := tx.Ingest(store.NewDocument{Kind: store.KindSource, Bytes: raw, Path: path, Lang: s.Lang, Authorship: store.AuthorOther, Label: s.Label})
	if err != nil {
		return doc, err
	}
	var n int
	if err := tx.QueryRow(`SELECT count(*) FROM claims WHERE document_id = ?`, doc.ID).Scan(&n); err != nil {
		return doc, err
	}
	if n == 0 {
		claims, err := reconcile.ExtractClaims(s)
		if err != nil {
			return doc, err
		}
		for i, c := range claims {
			if _, err := tx.Exec(`INSERT INTO claims (document_id, ord, collection, key, field, value_json, flag, note) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
				doc.ID, i, c.Collection, c.Key, c.Field, canonical.String(c.Value), c.Flag, c.Note); err != nil {
				return doc, err
			}
		}
	}
	if ord < 0 {
		if err := tx.QueryRow(`SELECT coalesce(max(ord) + 1, 0) FROM sources`).Scan(&ord); err != nil {
			return doc, err
		}
	}
	exh := make([]any, len(s.Exhaustive))
	for j, e := range s.Exhaustive {
		exh[j] = e
	}
	draft := 0
	if s.Draft {
		draft = 1
	}
	_, err = tx.Exec(`INSERT INTO sources (id, document_id, label, origin_document, lang, priority, draft, exhaustive_json, notes, ord)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET document_id = excluded.document_id, label = excluded.label,
		  origin_document = excluded.origin_document, lang = excluded.lang, priority = excluded.priority,
		  draft = excluded.draft, exhaustive_json = excluded.exhaustive_json, notes = excluded.notes`,
		s.ID, doc.ID, s.Label, s.Document, s.Lang, s.Priority, draft, canonical.String(exh), s.Notes, ord)
	return doc, err
}
