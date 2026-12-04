// Package reconcile is the claims → questions → decisions engine (claim-reconciliation), a port of
// project-cv's src/merge.ts with the same semantics (design D11, D12): what the owner is asked about and
// what gets exported come from the same functions, so they can never disagree.
package reconcile

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"halcyon/internal/canonical"
)

// Choice markers a decision can carry instead of a source id.
const (
	Custom = "__custom__" // the value was typed by hand
	Omit   = "__omit__"   // drop the field (or, at collection/key, the whole record)
)

// Source is one reconciliation source: a document's records, with the metadata that decides how its
// claims weigh against others'.
type Source struct {
	ID         string   `json:"id"`
	Label      string   `json:"label"`
	Document   string   `json:"document"`
	Lang       string   `json:"lang"`
	Priority   float64  `json:"priority"`
	Exhaustive []string `json:"exhaustive,omitempty"`
	Draft      bool     `json:"draft,omitempty"`
	Notes      string   `json:"notes,omitempty"`
	Records    []Record `json:"records"`
}

// Record is one entity as a source describes it. Fields keeps the source's own key order, because the
// order claims are collected in decides the order records and fields assemble in.
type Record struct {
	Collection string            `json:"collection"`
	Key        string            `json:"key"`
	Fields     Fields            `json:"fields"`
	Flags      map[string]string `json:"flags,omitempty"`
	Note       string            `json:"note,omitempty"`
}

// Field is one field of a record, with its raw JSON (kept for its key order).
type Field struct {
	Name  string
	Raw   json.RawMessage
	Value any
}

// Fields is an ordered JSON object.
type Fields []Field

// UnmarshalJSON keeps the object's members in JavaScript's Object.entries order: array-index keys
// first in ascending numeric order, then the rest in insertion order.
func (f *Fields) UnmarshalJSON(b []byte) error {
	keys, raws, err := orderedMembers(b)
	if err != nil {
		return err
	}
	out := make(Fields, 0, len(keys))
	for i, k := range keys {
		v, err := canonical.Decode(raws[i])
		if err != nil {
			return err
		}
		out = append(out, Field{Name: k, Raw: raws[i], Value: v})
	}
	*f = out
	return nil
}

// MarshalJSON writes the fields back in their order.
func (f Fields) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, fl := range f {
		if i > 0 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(fl.Name)
		b.Write(k)
		b.WriteByte(':')
		if fl.Raw != nil {
			b.Write(fl.Raw)
		} else {
			b.WriteString(canonical.String(fl.Value))
		}
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// orderedMembers splits a JSON object into its keys and raw values, in Object.entries order. A key
// repeated in the text keeps its first position and its last value, as JSON.parse does.
func orderedMembers(b []byte) ([]string, []json.RawMessage, error) {
	d := json.NewDecoder(bytes.NewReader(b))
	tok, err := d.Token()
	if err != nil {
		return nil, nil, err
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return nil, nil, fmt.Errorf("expected a JSON object")
	}
	var keys []string
	vals := map[string]json.RawMessage{}
	for d.More() {
		kt, err := d.Token()
		if err != nil {
			return nil, nil, err
		}
		k := kt.(string)
		var raw json.RawMessage
		if err := d.Decode(&raw); err != nil {
			return nil, nil, err
		}
		if _, seen := vals[k]; !seen {
			keys = append(keys, k)
		}
		vals[k] = raw
	}
	var index, named []string
	for _, k := range keys {
		if isArrayIndex(k) {
			index = append(index, k)
		} else {
			named = append(named, k)
		}
	}
	sort.SliceStable(index, func(i, j int) bool {
		a, _ := strconv.ParseUint(index[i], 10, 64)
		c, _ := strconv.ParseUint(index[j], 10, 64)
		return a < c
	})
	keys = append(index, named...)
	raws := make([]json.RawMessage, len(keys))
	for i, k := range keys {
		raws[i] = vals[k]
	}
	return keys, raws, nil
}

func isArrayIndex(k string) bool {
	if k == "" || (len(k) > 1 && k[0] == '0') {
		return false
	}
	n, err := strconv.ParseUint(k, 10, 64)
	return err == nil && n < 1<<32-1
}

// LanguageOrder returns the language keys of a bilingual JSON object in their source order.
func LanguageOrder(raw json.RawMessage) []string {
	keys, _, err := orderedMembers(raw)
	if err != nil {
		return nil
	}
	return keys
}

// ParseSource reads one source file.
func ParseSource(b []byte) (Source, error) {
	var s Source
	if err := json.Unmarshal(b, &s); err != nil {
		return s, err
	}
	if s.ID == "" {
		return s, fmt.Errorf("source is missing an \"id\"")
	}
	return s, nil
}

// SourceFile is a source as read from disk.
type SourceFile struct {
	Name   string
	Bytes  []byte
	Source Source
}

// LoadSourcesDir reads every *.json in dir in project-cv's order (file names sorted as JavaScript
// sorts strings) and rejects duplicate ids, as loadSources does.
func LoadSourcesDir(dir string) ([]SourceFile, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".json") {
			names = append(names, e.Name())
		}
	}
	canonical.SortKeys(names)
	seen := map[string]bool{}
	var out []SourceFile
	for _, n := range names {
		b, err := os.ReadFile(filepath.Join(dir, n))
		if err != nil {
			return nil, err
		}
		s, err := ParseSource(b)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", n, err)
		}
		if seen[s.ID] {
			return nil, fmt.Errorf("duplicate source id %q", s.ID)
		}
		seen[s.ID] = true
		out = append(out, SourceFile{Name: n, Bytes: b, Source: s})
	}
	return out, nil
}

// Decision is a recorded answer for one path.
type Decision struct {
	Path        string `json:"path"`
	Source      string `json:"source"`
	Value       any    `json:"value,omitempty"`
	HasValue    bool   `json:"-"`
	Fingerprint string `json:"fingerprint"`
	Note        string `json:"note,omitempty"`
	DecidedAt   string `json:"decidedAt"`
	// Ord is the decision's creation order (the key order of project-cv's decisions.json).
	Ord int `json:"-"`
}

// Decisions is the set of decisions by path, remembering their creation order.
type Decisions map[string]*Decision

// Ordered lists the decisions in creation order.
func (d Decisions) Ordered() []*Decision {
	out := make([]*Decision, 0, len(d))
	for _, x := range d {
		out = append(out, x)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Ord != out[j].Ord {
			return out[i].Ord < out[j].Ord
		}
		return out[i].Path < out[j].Path
	})
	return out
}

// ParseDecisionsFile reads project-cv's decisions.json ({version, decisions: {path: …}}), keeping
// the file's key order as each decision's Ord.
func ParseDecisionsFile(b []byte) (Decisions, error) {
	var top struct {
		Decisions json.RawMessage `json:"decisions"`
	}
	if err := json.Unmarshal(b, &top); err != nil {
		return nil, err
	}
	out := Decisions{}
	if len(top.Decisions) == 0 {
		return out, nil
	}
	keys, raws, err := orderedMembers(top.Decisions)
	if err != nil {
		return nil, err
	}
	for i, k := range keys {
		var d struct {
			Path        string          `json:"path"`
			Source      string          `json:"source"`
			Value       json.RawMessage `json:"value"`
			Fingerprint string          `json:"fingerprint"`
			Note        string          `json:"note"`
			DecidedAt   string          `json:"decidedAt"`
		}
		if err := json.Unmarshal(raws[i], &d); err != nil {
			return nil, fmt.Errorf("decision %q: %w", k, err)
		}
		dec := &Decision{Path: k, Source: d.Source, Fingerprint: d.Fingerprint, Note: d.Note, DecidedAt: d.DecidedAt, Ord: i}
		if d.Value != nil {
			v, err := canonical.Decode(d.Value)
			if err != nil {
				return nil, err
			}
			dec.Value, dec.HasValue = v, true
		}
		out[k] = dec
	}
	return out, nil
}
