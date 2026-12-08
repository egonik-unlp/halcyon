package databank

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"halcyon/internal/domain"
	"halcyon/internal/reconcile"
	"halcyon/internal/store"
)

// Every edit, from the CLI, the web UI or the agent, is stored as a decision: documents and claims
// are never modified, so reverting an edit brings the source value back (serve.ts's endpoints).

// ErrRequired is returned when omitting a field the schema requires.
var ErrRequired = errors.New("the schema requires this field")

// Answer records the answer to a question: a source id, Custom with a value, or Omit. The
// fingerprint is the question's.
func Answer(tx *store.Tx, d reconcile.Decision, origin string) error {
	if d.Path == "" || d.Source == "" || d.Fingerprint == "" {
		return errors.New("path, source and fingerprint are required")
	}
	if d.Source == reconcile.Custom && !d.HasValue {
		return errors.New("a hand-written answer needs a value")
	}
	if d.Source != reconcile.Custom {
		d.Value, d.HasValue = nil, false
	}
	d.DecidedAt = ""
	return PutDecision(tx, d, origin)
}

// Revert removes the decision at path, so the field shows its source value again (and its question,
// if any, is back in the queue). It reports whether there was a decision to remove.
func Revert(tx *store.Tx, path string) (bool, error) { return DeleteDecision(tx, path) }

// claimsNow reconciles the current state, for the fingerprint an edit must carry.
func claimsNow(tx *store.Tx) (*reconcile.Claims, error) {
	l, err := Load(tx)
	if err != nil {
		return nil, err
	}
	return reconcile.CollectClaims(l.PerSource, l.Decisions, tx.Now()), nil
}

// SetField writes a value for one field by hand (a Custom decision fingerprinted against the
// field's current claims, or "manual" when no source claims it).
func SetField(tx *store.Tx, path string, value any, origin string) error {
	return SetFields(tx, map[string]any{path: value}, origin)
}

// SetFields writes several hand values at once, in path order.
func SetFields(tx *store.Tx, fields map[string]any, origin string) error {
	if len(fields) == 0 {
		return errors.New("no fields to set")
	}
	cs, err := claimsNow(tx)
	if err != nil {
		return err
	}
	paths := make([]string, 0, len(fields))
	for p := range fields {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		if err := checkFieldPath(p); err != nil {
			return err
		}
		if err := PutDecision(tx, reconcile.Decision{Path: p, Source: reconcile.Custom, Value: fields[p], HasValue: true, Fingerprint: cs.FingerprintFor(p)}, origin); err != nil {
			return err
		}
	}
	return nil
}

// OmitField drops an optional field ("this section has no limit" is not "its limit is 0").
func OmitField(tx *store.Tx, path, origin string) error {
	if err := checkFieldPath(path); err != nil {
		return err
	}
	collection, _, field := reconcile.SplitPath(path)
	if domain.RequiredMember(collection, field) {
		return fmt.Errorf("%s: %w", path, ErrRequired)
	}
	cs, err := claimsNow(tx)
	if err != nil {
		return err
	}
	return PutDecision(tx, reconcile.Decision{Path: path, Source: reconcile.Omit, Fingerprint: cs.FingerprintFor(path)}, origin)
}

func checkFieldPath(path string) error {
	c, k, f := reconcile.SplitPath(path)
	if c == "" || k == "" || f == "" {
		return fmt.Errorf("%q is not a field path (collection/key/field)", path)
	}
	if !domain.KnownCollection(c) {
		return fmt.Errorf("%q: unknown collection %q", path, c)
	}
	return nil
}

var recordKeyRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// AddRecord adds a record by hand: its required fields seeded with empty values, overlaid with the
// given ones. A struck-out record of the same key is restored rather than duplicated.
func AddRecord(tx *store.Tx, collection, key string, fields map[string]any, origin string) error {
	key = strings.TrimSpace(key)
	if !domain.KnownCollection(collection) || domain.IsSingleton(collection) {
		return fmt.Errorf("unknown collection %q", collection)
	}
	if !recordKeyRe.MatchString(key) {
		return errors.New("key must be lower-case letters, digits and dashes")
	}
	cs, err := claimsNow(tx)
	if err != nil {
		return err
	}
	prefix := collection + "/" + key + "/"
	for _, p := range cs.Order {
		if strings.HasPrefix(p, prefix) {
			return fmt.Errorf("%s/%s already exists", collection, key)
		}
	}
	if _, err := DeleteDecision(tx, collection+"/"+key); err != nil {
		return err
	}
	seed := domain.Seed(collection, Languages(tx))
	for f, v := range fields {
		seed[f] = v
	}
	names := make([]string, 0, len(seed))
	for f := range seed {
		names = append(names, f)
	}
	sort.Strings(names)
	for _, f := range names {
		if err := PutDecision(tx, reconcile.Decision{Path: prefix + f, Source: reconcile.Custom, Value: seed[f], HasValue: true, Fingerprint: "manual"}, origin); err != nil {
			return err
		}
	}
	return nil
}

// DeleteRecord strikes out a whole record, sources included, dropping its own field edits first.
// With restore it brings a struck-out record back.
func DeleteRecord(tx *store.Tx, collection, key string, restore bool, origin string) error {
	if collection == "" || key == "" {
		return errors.New("collection and key are required")
	}
	id := collection + "/" + key
	if restore {
		_, err := DeleteDecision(tx, id)
		return err
	}
	ds, err := LoadDecisions(tx)
	if err != nil {
		return err
	}
	for path := range ds {
		if strings.HasPrefix(path, id+"/") {
			if _, err := DeleteDecision(tx, path); err != nil {
				return err
			}
		}
	}
	return PutDecision(tx, reconcile.Decision{Path: id, Source: reconcile.Omit, Fingerprint: "record"}, origin)
}
