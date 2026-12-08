package domain

import (
	"encoding/json"
	"strings"
	"sync"

	"halcyon/internal/canonical"
)

// Field descriptors for the editor, ported from project-cv's src/describe.ts. The web UI builds each
// control from these instead of hand-written forms: add a field to a struct in types.go and an input of
// the right kind appears. They are derived from the generated JSON Schema, as describe.ts derives them
// from zod's, so both read the same shapes the same way.

// FieldSpec is one editable member of a record.
type FieldSpec struct {
	Name     string   `json:"name"`
	Kind     string   `json:"kind"` // text longtext number boolean enum url date bilingual period chips json
	Optional bool     `json:"optional"`
	Nullable bool     `json:"nullable"`
	Options  []string `json:"options,omitempty"`
	Integer  bool     `json:"integer,omitempty"`
	Min      *float64 `json:"min,omitempty"`
	Max      *float64 `json:"max,omitempty"`
}

// CollectionSpec describes the records of one collection or singleton.
type CollectionSpec struct {
	Name       string      `json:"name"`
	Singleton  bool        `json:"singleton"`
	Fields     []FieldSpec `json:"fields"`
	TitleField string      `json:"titleField,omitempty"`
}

var (
	// systemFields are managed by the editor itself.
	systemFields = map[string]bool{"key": true, "confidence": true}
	// longFields render as a textarea.
	longFields = map[string]bool{"description": true, "summary": true, "text": true, "notes": true, "topic": true, "title": true, "contribution": true}
	// titleOrder: the first of these present becomes a record's heading in a list.
	titleOrder = []string{"organization", "title", "degree", "name", "event", "student", "label", "platform", "text", "value"}
	// describeOrder is project-cv's COLLECTIONS then SINGLETONS.
	describeOrder = []string{"views", "groups", "sections", "styles", "summary", "positions", "contributions",
		"appointments", "education", "theses", "fellowships", "stays", "courses", "certifications", "publications",
		"conferences", "awards", "supervision", "projects", "skills", "contact", "links", "profile", "metrics"}
)

var describeCache sync.Map // joined languages → []CollectionSpec

func describe(langs []string) []CollectionSpec {
	key := strings.Join(langs, ",")
	if v, ok := describeCache.Load(key); ok {
		return v.([]CollectionSpec)
	}
	out := describeFrom(langs)
	describeCache.Store(key, out)
	return out
}

func describeFrom(langs []string) []CollectionSpec {
	b, err := json.Marshal(JSONSchema(CV{}, "", "", "", langs))
	if err != nil {
		panic(err)
	}
	root, err := canonical.DecodeOrdered(b)
	if err != nil {
		panic(err)
	}
	r := root.(*canonical.OMap)
	defs := member(r, "$defs")
	props := member(r, "properties")
	var out []CollectionSpec
	for _, name := range describeOrder {
		node := member(props, name)
		singleton := IsSingleton(name)
		if !singleton {
			node = member(node, "items")
		}
		out = append(out, describeShape(deref(node, defs), defs, name, singleton))
	}
	return out
}

// Describe returns every collection and singleton, described for the editor, in project-cv's order,
// for a store with these languages (they decide a view's `language` options).
func Describe(langs []string) []CollectionSpec { return describe(langs) }

// DescribeMap is Describe keyed by name, the shape the UI's `spec` takes.
func DescribeMap(langs []string) map[string]CollectionSpec {
	out := map[string]CollectionSpec{}
	for _, c := range Describe(langs) {
		out[c.Name] = c
	}
	return out
}

func member(o any, k string) *canonical.OMap {
	if m, ok := o.(*canonical.OMap); ok {
		if v, ok := m.Get(k); ok {
			if mm, ok := v.(*canonical.OMap); ok {
				return mm
			}
		}
	}
	return &canonical.OMap{}
}

func str(o *canonical.OMap, k string) string {
	v, _ := o.Get(k)
	s, _ := v.(string)
	return s
}

// deref follows a $ref into $defs; members next to the $ref win, as in describe.ts.
func deref(node, defs *canonical.OMap) *canonical.OMap {
	seen := map[string]bool{}
	for {
		ref := str(node, "$ref")
		name, ok := strings.CutPrefix(ref, "#/$defs/")
		if !ok || seen[name] {
			return node
		}
		seen[name] = true
		target, ok := defs.Get(name)
		if !ok {
			return node
		}
		merged := &canonical.OMap{}
		t := target.(*canonical.OMap)
		for _, k := range t.Keys() {
			v, _ := t.Get(k)
			merged.Set(k, v)
		}
		for _, k := range node.Keys() {
			if k == "$ref" {
				continue
			}
			v, _ := node.Get(k)
			merged.Set(k, v)
		}
		node = merged
	}
}

func unwrapNullable(node, defs *canonical.OMap) (*canonical.OMap, bool) {
	resolved := deref(node, defs)
	v, ok := resolved.Get("anyOf")
	if !ok {
		v, ok = resolved.Get("oneOf")
	}
	branches, _ := v.([]any)
	if !ok || branches == nil {
		return resolved, false
	}
	var real []*canonical.OMap
	for _, b := range branches {
		bm, _ := b.(*canonical.OMap)
		if bm == nil {
			continue
		}
		bm = deref(bm, defs)
		if str(bm, "type") != "null" {
			real = append(real, bm)
		}
	}
	if len(real) == 0 {
		return resolved, len(real) < len(branches)
	}
	return real[0], len(real) < len(branches)
}

func kindOf(node *canonical.OMap, name string) string {
	if _, ok := node.Get("enum"); ok {
		return "enum"
	}
	switch str(node, "type") {
	case "string":
		if str(node, "format") == "uri" {
			return "url"
		}
		if strings.Contains(str(node, "pattern"), `\d{4}`) {
			return "date"
		}
		if longFields[name] {
			return "longtext"
		}
		return "text"
	case "number", "integer":
		return "number"
	case "boolean":
		return "boolean"
	case "array":
		if str(member(node, "items"), "type") == "string" {
			return "chips"
		}
		return "json"
	case "object":
		if str(node, "title") == "Bilingual" {
			return "bilingual"
		}
		keys := member(node, "properties").Keys()
		has := func(k string) bool {
			for _, x := range keys {
				if x == k {
					return true
				}
			}
			return false
		}
		if has("start") && has("ongoing") {
			return "period"
		}
	}
	return "json"
}

func describeShape(shape, defs *canonical.OMap, name string, singleton bool) CollectionSpec {
	required := map[string]bool{}
	if v, ok := shape.Get("required"); ok {
		for _, r := range v.([]any) {
			required[r.(string)] = true
		}
	}
	props := member(shape, "properties")
	c := CollectionSpec{Name: name, Singleton: singleton, Fields: []FieldSpec{}}
	for _, field := range props.Keys() {
		if systemFields[field] {
			continue
		}
		raw, _ := props.Get(field)
		node, nullable := unwrapNullable(raw.(*canonical.OMap), defs)
		f := FieldSpec{Name: field, Kind: kindOf(node, field), Optional: !required[field], Nullable: nullable,
			Integer: str(node, "type") == "integer"}
		if v, ok := node.Get("enum"); ok {
			for _, o := range v.([]any) {
				if s, ok := o.(string); ok {
					f.Options = append(f.Options, s)
				}
			}
		}
		f.Min, f.Max = number(node, "minimum"), number(node, "maximum")
		c.Fields = append(c.Fields, f)
	}
	for _, t := range titleOrder {
		for _, f := range c.Fields {
			if f.Name == t {
				c.TitleField = t
				break
			}
		}
		if c.TitleField != "" {
			break
		}
	}
	return c
}

func number(o *canonical.OMap, k string) *float64 {
	v, ok := o.Get(k)
	if !ok {
		return nil
	}
	switch n := v.(type) {
	case json.Number:
		f, err := n.Float64()
		if err != nil {
			return nil
		}
		return &f
	case float64:
		return &n
	}
	return nil
}
