// Package views projects the databank through a view (project-cv's project.ts) and checks the view
// structure (the view part of checks.ts). It works on generic JSON values, as the legacy code does,
// so that the projection is decided by exactly the same rules; the result is then decoded into
// domain.ViewExport, which validates it and gives it the schema's member order.
package views

import (
	"math"
	"slices"
	"sort"
)

// Data is a databank as generic JSON (an object of collections).
type Data = map[string]any

// masthead collections are carried by every projection whatever the view says.
var masthead = []string{"profile", "contact", "links"}

// always appear in a projection, empty if the view shows none, so consumers get a stable shape.
var always = []string{
	"summary", "positions", "contributions", "appointments", "education", "theses", "fellowships",
	"stays", "courses", "certifications", "publications", "conferences", "awards", "supervision",
	"projects", "skills",
}

func list(v any) []any          { l, _ := v.([]any); return l }
func obj(v any) Data            { m, _ := v.(map[string]any); return m }
func str(v any) string          { s, _ := v.(string); return s }
func num(v any) (float64, bool) { f, ok := v.(float64); return f, ok }

func strs(v any) []string {
	var out []string
	for _, e := range list(v) {
		if s, ok := e.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// SelectRecords applies a section's include / exclude / limit to one collection. Naming records
// explicitly also fixes their order.
func SelectRecords(records []any, section Data) []any {
	out := records
	if include := strs(section["include"]); len(include) > 0 {
		var picked []any
		for _, key := range include {
			for _, r := range out {
				if obj(r)["key"] == key {
					picked = append(picked, r)
					break
				}
			}
		}
		out = picked
	}
	if exclude := strs(section["exclude"]); len(exclude) > 0 {
		var kept []any
		for _, r := range out {
			if !slices.Contains(exclude, str(obj(r)["key"])) || obj(r)["key"] == nil {
				kept = append(kept, r)
			}
		}
		out = kept
	}
	if limit, ok := num(section["limit"]); ok && float64(len(out)) > limit {
		if limit < 0 {
			limit = 0
		}
		out = out[:int(limit)]
	}
	return out
}

// orderPublications orders the publication list as the view's style asks. as-arranged (the default)
// keeps the order the sections produced; a record with no year yet counts as the newest.
func orderPublications(records []any, order string) []any {
	if order == "" || order == "as-arranged" {
		return records
	}
	year := func(r any) float64 {
		if y, ok := num(obj(r)["year"]); ok {
			return y
		}
		return math.Inf(1)
	}
	sorted := slices.Clone(records)
	sort.SliceStable(sorted, func(i, j int) bool { return year(sorted[i]) < year(sorted[j]) })
	if order == "oldest-first" {
		return sorted
	}
	slices.Reverse(sorted)
	return sorted
}

// Of returns the views in running order.
func Of(data Data) []Data {
	var out []Data
	for _, v := range list(data["views"]) {
		out = append(out, obj(v))
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, _ := num(out[i]["order"])
		b, _ := num(out[j]["order"])
		return a < b
	})
	return out
}

// Default is the view marked isDefault, or the first in running order.
func Default(data Data) Data {
	for _, v := range list(data["views"]) {
		if b, _ := obj(v)["isDefault"].(bool); b {
			return obj(v)
		}
	}
	if vs := Of(data); len(vs) > 0 {
		return vs[0]
	}
	return nil
}

// StyleFor is the style record of a view, if it has one.
func StyleFor(data Data, viewKey string) Data {
	for _, s := range list(data["styles"]) {
		if obj(s)["view"] == viewKey {
			return obj(s)
		}
	}
	return nil
}

// Project builds the CV one view describes: the view's structure plus only the records it shows.
// keepEmpty keeps sections whose collections came back empty (the editor wants them; exports do not).
// It returns nil when no view has that key.
func Project(data Data, viewKey string, keepEmpty bool) Data {
	var view Data
	for _, v := range list(data["views"]) {
		if obj(v)["key"] == viewKey {
			view = obj(v)
			break
		}
	}
	if view == nil {
		return nil
	}
	var sections []Data
	for _, s := range list(data["sections"]) {
		if obj(s)["view"] == viewKey && obj(s)["visibility"] == "public" {
			sections = append(sections, obj(s))
		}
	}
	sort.SliceStable(sections, func(i, j int) bool {
		a, _ := num(sections[i]["order"])
		b, _ := num(sections[j]["order"])
		return a < b
	})
	style := StyleFor(data, viewKey)

	out := Data{
		"schemaVersion": data["schemaVersion"],
		"generatedAt":   data["generatedAt"],
		"view":          view,
		"profile":       data["profile"],
		"links":         data["links"],
	}
	if style != nil {
		out["style"] = style
	}
	contact := list(data["contact"])
	if hide := strs(view["hideContact"]); len(hide) > 0 {
		var kept []any
		for _, c := range contact {
			if !slices.Contains(hide, str(obj(c)["key"])) {
				kept = append(kept, c)
			}
		}
		contact = kept
	}
	out["contact"] = orEmpty(contact)
	var groups []any
	for _, g := range list(data["groups"]) {
		if obj(g)["view"] == viewKey {
			groups = append(groups, g)
		}
	}
	sort.SliceStable(groups, func(i, j int) bool {
		a, _ := num(obj(groups[i])["order"])
		b, _ := num(obj(groups[j])["order"])
		return a < b
	})
	out["groups"] = orEmpty(groups)
	for _, name := range always {
		out[name] = []any{}
	}

	var kept []any
	collected := map[string][]any{}
	var collectedOrder []string
	for _, section := range sections {
		total := 0
		for _, name := range strs(section["contains"]) {
			if slices.Contains(masthead, name) {
				continue
			}
			source, present := data[name]
			records, isList := source.([]any)
			if !isList {
				// A singleton such as `metrics` is carried whole, unless every metrics section of the
				// view names its counts: then only those.
				if present {
					if name == "metrics" {
						source = metricsFor(obj(source), sections)
					}
					out[name] = source
					total++
				}
				continue
			}
			picked := SelectRecords(records, section)
			total += len(picked)
			// Two sections drawing on one collection contribute to the same array.
			existing, had := collected[name]
			if !had {
				collectedOrder = append(collectedOrder, name)
			}
			seen := map[any]bool{}
			for _, r := range existing {
				seen[obj(r)["key"]] = true
			}
			merged := slices.Clone(existing)
			for _, r := range picked {
				if !seen[obj(r)["key"]] {
					merged = append(merged, r)
				}
			}
			collected[name] = merged
		}
		if total > 0 || keepEmpty {
			kept = append(kept, section)
		}
	}
	for _, name := range collectedOrder {
		out[name] = orEmpty(collected[name])
	}
	// A contribution is printed under its position, so one whose position this view does not show
	// has nowhere to go.
	if contributions, ok := out["contributions"].([]any); ok {
		shown := map[any]bool{}
		for _, p := range list(out["positions"]) {
			shown[obj(p)["key"]] = true
		}
		var keptC []any
		for _, c := range contributions {
			if shown[obj(c)["position"]] {
				keptC = append(keptC, c)
			}
		}
		out["contributions"] = orEmpty(keptC)
	}
	if pubs, ok := out["publications"].([]any); ok {
		out["publications"] = orEmpty(orderPublications(pubs, str(style["publicationOrder"])))
	}
	out["sections"] = orEmpty(kept)
	return out
}

func orEmpty(l []any) []any {
	if l == nil {
		return []any{}
	}
	return l
}

// metricsFor is the part of the metrics a view's sections show: the counts their `include` lists name,
// or all of them when a metrics section has no list (it shows the default counts, design M3).
func metricsFor(m Data, sections []Data) Data {
	named := map[string]bool{}
	for _, s := range sections {
		if !slices.Contains(strs(s["contains"]), "metrics") {
			continue
		}
		include := strs(s["include"])
		if len(include) == 0 {
			return m
		}
		for _, n := range include {
			named[n] = true
		}
	}
	out := Data{}
	for k, v := range m {
		if named[k] {
			out[k] = v
		}
	}
	return out
}
