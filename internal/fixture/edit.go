package fixture

import (
	"strings"
	"testing"

	"halcyon/internal/canonical"
)

// Apply decodes a source, runs the edits on it and encodes it again.
func Apply(t testing.TB, raw []byte, edits ...Edit) []byte {
	t.Helper()
	v, err := canonical.Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	m := v.(map[string]any)
	for _, e := range edits {
		e(m)
	}
	return canonical.Marshal(m)
}

// SetField sets (or, with value canonical.Undefined, deletes) one field of a record, by
// "collection/key/field" with a dotted field for a language ("bullet.es").
func SetField(path string, value any) Edit {
	return func(src map[string]any) {
		parts := strings.SplitN(path, "/", 3)
		for _, r := range src["records"].([]any) {
			rec := r.(map[string]any)
			if rec["collection"] != parts[0] || rec["key"] != parts[1] {
				continue
			}
			fields := rec["fields"].(map[string]any)
			outer, lang, nested := strings.Cut(parts[2], ".")
			if nested {
				group, _ := fields[outer].(map[string]any)
				if group == nil {
					group = map[string]any{}
					fields[outer] = group
				}
				if value == canonical.Undefined {
					delete(group, lang)
				} else {
					group[lang] = value
				}
				return
			}
			if value == canonical.Undefined {
				delete(fields, parts[2])
			} else {
				fields[parts[2]] = value
			}
			return
		}
		panic("fixture: no record for " + path)
	}
}

// AddRecord appends a record to the source.
func AddRecord(collection, key string, fields map[string]any) Edit {
	return func(src map[string]any) {
		src["records"] = append(src["records"].([]any), map[string]any{"collection": collection, "key": key, "fields": fields})
	}
}
