package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"halcyon/internal/canonical"
)

// RecordFingerprint identifies the content of one databank record, as a JSON object, for telling
// whether a cited record changed: derived confidence is left out (it moves when sources are added,
// not when the record does), and a contribution's disclosure counts at its effective value (the
// legacy snapshots wrote it out, the databank leaves the default implicit).
func RecordFingerprint(collection string, record map[string]any) string {
	r := make(map[string]any, len(record))
	for k, v := range record {
		if k != "confidence" {
			r[k] = v
		}
	}
	if collection == "contributions" {
		var d *string
		if s, ok := r["disclosure"].(string); ok {
			d = &s
		}
		vis, _ := r["clientVisibility"].(string)
		r["disclosure"] = EffectiveDisclosure(d, Visibility(vis))
	}
	sum := sha256.Sum256([]byte(canonical.String(r)))
	return hex.EncodeToString(sum[:8])
}

// FindRecord looks a citation up in a databank as JSON: `<collection>/<key>`, or a singleton's name
// (`profile`). It returns the record and its collection.
func FindRecord(data map[string]any, ref string) (map[string]any, string, bool) {
	coll, key, found := strings.Cut(ref, "/")
	if !found {
		m, ok := data[coll].(map[string]any)
		return m, coll, ok && m != nil
	}
	list, _ := data[coll].([]any)
	for _, r := range list {
		if m, ok := r.(map[string]any); ok && m["key"] == key {
			return m, coll, true
		}
	}
	return nil, coll, false
}
