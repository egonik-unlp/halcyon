package views

import (
	"fmt"
	"slices"
	"strings"

	"halcyon/internal/domain"
)

// orderedSet keeps insertion order, like a JavaScript Map/Set.
type orderedSet[V any] struct {
	keys []string
	m    map[string]V
}

func (s *orderedSet[V]) get(k string) (V, bool) { v, ok := s.m[k]; return v, ok }
func (s *orderedSet[V]) put(k string, v V) {
	if s.m == nil {
		s.m = map[string]V{}
	}
	if _, ok := s.m[k]; !ok {
		s.keys = append(s.keys, k)
	}
	s.m[k] = v
}

// Checks reports the view-structure problems of an assembled databank: the default view, groups and
// styles attached to missing views, sections naming missing groups, collections or records, a
// collection claimed twice in one view, and records no view shows (cross-reference checks).
func Checks(cv Data) []domain.Warning {
	var w []domain.Warning
	add := func(sev, code, path, msg string) {
		w = append(w, domain.Warning{Severity: sev, Code: code, Path: path, Message: msg})
	}

	var views, sections, groups, styles []Data
	for _, v := range list(cv["views"]) {
		views = append(views, obj(v))
	}
	for _, v := range list(cv["sections"]) {
		sections = append(sections, obj(v))
	}
	for _, v := range list(cv["groups"]) {
		groups = append(groups, obj(v))
	}
	for _, v := range list(cv["styles"]) {
		styles = append(styles, obj(v))
	}
	viewKeys := map[string]bool{}
	defaults := 0
	for _, v := range views {
		viewKeys[str(v["key"])] = true
		if b, _ := v["isDefault"].(bool); b {
			defaults++
		}
	}
	if len(views) > 0 && defaults != 1 {
		msg := fmt.Sprintf("%d views are marked `isDefault`; exactly one should be.", defaults)
		if defaults == 0 {
			msg = "No view is marked `isDefault`, so `out/cv.json` has nothing to build from."
		}
		add("error", "default-view", "views", msg)
	}
	for _, g := range groups {
		if !viewKeys[str(g["view"])] {
			add("error", "unknown-view", "groups/"+js(g["key"]), fmt.Sprintf("Belongs to view \"%s\", which no view defines.", js(g["view"])))
		}
	}

	// A view reads exactly one style record, so a second one would silently do nothing, and one
	// attached to no view would never be read at all.
	var styled orderedSet[[]string]
	for _, s := range styles {
		view := str(s["view"])
		if !viewKeys[view] {
			add("error", "unknown-view", "styles/"+js(s["key"]), fmt.Sprintf("Styles view \"%s\", which no view defines.", js(s["view"])))
			continue
		}
		keys, _ := styled.get(view)
		styled.put(view, append(keys, js(s["key"])))
	}
	for _, view := range styled.keys {
		keys := styled.m[view]
		if len(keys) > 1 {
			add("warn", "duplicate-style", "views/"+view, fmt.Sprintf("%d style records target this view (%s); only \"%s\" is used. Delete the others.", len(keys), strings.Join(keys, ", "), keys[0]))
		}
	}
	for _, v := range views {
		if _, ok := styled.get(str(v["key"])); ok {
			continue
		}
		add("info", "unstyled-view", "views/"+js(v["key"]), "No style record, so the LaTeX export uses the default styling. The Design tab creates one.")
	}

	// Collections a section may point at: the keyed collections plus `metrics`, which is a singleton
	// but still renders as a block. The structural records describe views; they are not content.
	var renderable []string
	for _, name := range domain.Collections {
		if _, ok := cv[name].([]any); ok {
			renderable = append(renderable, name)
		}
	}
	renderable = append(renderable, "metrics")
	renderable = slices.DeleteFunc(renderable, func(n string) bool {
		return n == "sections" || n == "groups" || n == "views" || n == "styles"
	})

	shownBy := map[string]bool{}
	for _, view := range views {
		key := str(view["key"])
		var mine []Data
		for _, s := range sections {
			if s["view"] == key {
				mine = append(mine, s)
			}
		}
		if len(mine) == 0 {
			add("warn", "empty-view", "views/"+key, "This view has no sections, so it projects to an empty CV.")
		}
		groupKeys := map[string]bool{}
		for _, g := range groups {
			if g["view"] == key {
				groupKeys[str(g["key"])] = true
			}
		}
		// Claiming a collection twice is only a problem inside one view.
		var claimed orderedSet[[]string]
		for _, section := range mine {
			at := "sections/" + js(section["key"])
			if g, ok := section["group"].(string); ok && g != "" && !groupKeys[g] {
				add("error", "unknown-group", at, fmt.Sprintf("Sits in group \"%s\", which view \"%s\" does not define.", g, key))
			}
			contains := strs(section["contains"])
			for _, name := range contains {
				if !slices.Contains(renderable, name) {
					add("error", "unknown-collection", at, fmt.Sprintf("Contains \"%s\", which is not a collection in this export.", name))
					continue
				}
				owners, _ := claimed.get(name)
				claimed.put(name, append(owners, js(section["key"])))
				shownBy[name] = true
			}
			// include / exclude naming records that are not there is a silent no-op. One list
			// serves every collection the section draws on, so a key only has to exist in one.
			present := map[string]bool{}
			for _, name := range contains {
				for _, r := range list(cv[name]) {
					present[str(obj(r)["key"])] = true
				}
				if name == "metrics" {
					// A metrics section names counts, not records.
					for _, n := range domain.MetricNames() {
						present[n] = true
					}
					for k := range obj(cv["metrics"]) {
						present[k] = true
					}
				}
			}
			quoted := make([]string, len(contains))
			for i, n := range contains {
				quoted[i] = `"` + n + `"`
			}
			for _, which := range []string{"include", "exclude"} {
				for _, wanted := range strs(section[which]) {
					if !present[wanted] {
						add("warn", "unknown-record", at, fmt.Sprintf("`%s` names \"%s\", which is not a record in %s.", which, wanted, strings.Join(quoted, " or ")))
					}
				}
			}
		}
		for _, name := range claimed.keys {
			owners := claimed.m[name]
			if len(owners) > 1 {
				add("warn", "collection-claimed-twice", "views/"+key, fmt.Sprintf("\"%s\" is claimed by %d sections of this view (%s), so it renders more than once.", name, len(owners), strings.Join(owners, ", ")))
			}
		}
	}

	// A collection no view shows exports but is never read by anyone.
	for _, name := range renderable {
		if slices.Contains(masthead, name) || shownBy[name] {
			continue
		}
		count := 1
		if l, ok := cv[name].([]any); ok {
			count = len(l)
		} else if m, ok := cv[name].(map[string]any); ok && len(m) == 0 {
			count = 0 // no counts at all: nothing to show
		}
		if count == 0 {
			continue
		}
		add("warn", "unsectioned-collection", name, fmt.Sprintf("%d record(s) in \"%s\" appear in no view, so nothing renders them.", count, name))
	}
	return w
}

// js renders a value the way a JavaScript template literal would (strings as-is, absent as
// "undefined").
func js(v any) string {
	switch x := v.(type) {
	case nil:
		return "undefined"
	case string:
		return x
	}
	return fmt.Sprint(v)
}
