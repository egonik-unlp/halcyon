package reconcile

import (
	"sort"
	"strings"

	"halcyon/internal/canonical"
	"halcyon/internal/domain"
)

// Raw is the assembled databank before validation: generic JSON values, as project-cv's assemble
// returns them. It is always produced, even when it does not satisfy the schema.
type Raw = map[string]any

// record is the fields of one record and the claims behind each, in insertion order.
type record struct {
	fields []string
	claims map[string][]Claim
}

func (r *record) set(field string, list []Claim) {
	if _, ok := r.claims[field]; !ok {
		r.fields = append(r.fields, field)
	}
	r.claims[field] = list
}

// Assemble groups the resolved values back into the nested databank (merge.ts::assemble).
func Assemble(cs *Claims, res *Resolution, generatedAt string) Raw {
	var order []string
	byRecord := map[string]*record{}
	get := func(id string) *record {
		r, ok := byRecord[id]
		if !ok {
			r = &record{claims: map[string][]Claim{}}
			byRecord[id] = r
			order = append(order, id)
		}
		return r
	}
	for _, path := range cs.Order {
		list := cs.ByPath[path]
		c := list[0]
		if res.Hidden[c.Collection+"/"+c.Key] {
			continue
		}
		get(c.Collection+"/"+c.Key).set(c.Field, list)
	}
	// Fields that exist only because they were typed in by hand.
	for _, path := range res.Order {
		if cs.Has(path) {
			continue
		}
		collection, key, field := SplitPath(path)
		if collection == "" || key == "" || field == "" {
			continue
		}
		r := get(collection + "/" + key)
		if _, ok := r.claims[field]; !ok {
			r.set(field, nil)
		}
	}

	out := Raw{"schemaVersion": "1.0.0", "generatedAt": generatedAt}
	for _, name := range domain.Singletons {
		if r := byRecord[name+"/main"]; r != nil {
			out[name] = buildRecord(name, "main", r, res, false)
		} else {
			out[name] = map[string]any{}
		}
	}
	for _, name := range domain.Collections {
		wantsKey := domain.HasMember(name, "key")
		wantsConfidence := domain.HasMember(name, "confidence")
		items := []map[string]any{}
		for _, id := range order {
			slash := strings.Index(id, "/")
			if id[:slash] != name {
				continue
			}
			key := id[slash+1:]
			built := buildRecord(name, key, byRecord[id], res, wantsConfidence)
			if wantsKey {
				built["key"] = key
			}
			items = append(items, built)
		}
		sortCollection(name, items)
		list := make([]any, len(items))
		for i, it := range items {
			list[i] = it
		}
		out[name] = list
	}
	return out
}

func buildRecord(collection, key string, r *record, res *Resolution, withConfidence bool) map[string]any {
	built := map[string]any{}
	for _, field := range r.fields {
		v, ok := res.Values[collection+"/"+key+"/"+field]
		if !ok {
			continue
		}
		outer, lang, nested := strings.Cut(field, ".")
		if !nested {
			built[field] = v
			continue
		}
		// "title.es" rebuilds into { title: { es: … } }
		group, ok := built[outer].(map[string]any)
		if !ok {
			group = map[string]any{}
			built[outer] = group
		}
		group[lang] = v
	}
	// (project-cv re-orders language keys here; Go maps carry no order, and the export orders
	// members by schema.)
	if withConfidence {
		lists := make([][]Claim, 0, len(r.fields))
		for _, f := range r.fields {
			lists = append(lists, r.claims[f])
		}
		built["confidence"] = recordConfidence(lists)
	}
	return built
}

// recordConfidence: `disputed` if any field is still contested, `confirmed` if at least two
// independent sources agreed on everything, `single-source` otherwise. Derived claims do not count.
func recordConfidence(fields [][]Claim) string {
	maxSources := 0
	for _, list := range fields {
		var real []Claim
		for _, c := range list {
			if c.SourceID != DerivedSource {
				real = append(real, c)
			}
		}
		var first any = canonical.Undefined
		if len(real) > 0 {
			first = real[0].Value
		}
		ids := map[string]bool{}
		for _, c := range real {
			if !canonical.Equal(c.Value, first) {
				return "disputed"
			}
			ids[c.SourceID] = true
		}
		maxSources = max(maxSources, len(ids))
	}
	if maxSources >= 2 {
		return "confirmed"
	}
	return "single-source"
}

var chronological = map[string]bool{
	"positions": true, "contributions": true, "appointments": true, "education": true,
	"fellowships": true, "stays": true, "courses": true, "publications": true, "conferences": true,
	"awards": true, "supervision": true,
}

// sortCollection orders records newest first where that applies, and by `order` where every record
// carries one (sections, groups, summary paragraphs).
func sortCollection(name string, items []map[string]any) {
	allOrdered := true
	for _, it := range items {
		if _, ok := it["order"].(float64); !ok {
			allOrdered = false
			break
		}
	}
	if allOrdered {
		sort.SliceStable(items, func(i, j int) bool { return items[i]["order"].(float64) < items[j]["order"].(float64) })
		return
	}
	if !chronological[name] {
		return
	}
	stamp := func(it map[string]any) string {
		if p, ok := it["period"].(map[string]any); ok {
			if start, ok := p["start"].(string); ok && start != "" {
				if ongoing, _ := p["ongoing"].(bool); ongoing {
					return "9999" + start
				}
				return start
			}
		}
		if d, ok := it["date"].(string); ok {
			return d
		}
		if y, ok := it["year"].(float64); ok {
			return canonical.Number(y)
		}
		return ""
	}
	sort.SliceStable(items, func(i, j int) bool { return canonical.LessUTF16(stamp(items[j]), stamp(items[i])) })
}
