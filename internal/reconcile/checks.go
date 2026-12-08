package reconcile

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"halcyon/internal/canonical"
	"halcyon/internal/domain"
	"halcyon/internal/lang"
	"halcyon/internal/views"
	"halcyon/internal/words"
)

// Consistency checks over the assembled databank (checks.ts). They never block the build by
// themselves; they catch what no schema can: future dates, overlapping posts, a sworn count that no
// longer matches the list, a private client named in a published field.

var spacesRe = regexp.MustCompile(`\s+`)

// textsOf collects every string inside a value (text objects, arrays of them). Object members are read
// in the configured languages' order, then the rest in key order.
func textsOf(v any, langs []string) []string {
	switch x := v.(type) {
	case string:
		return []string{x}
	case []any:
		var out []string
		for _, e := range x {
			out = append(out, textsOf(e, langs)...)
		}
		return out
	case map[string]any:
		var out []string
		for _, k := range langFirstKeys(x, langs) {
			out = append(out, textsOf(x[k], langs)...)
		}
		return out
	}
	return nil
}

func langFirstKeys(m map[string]any, langs []string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	rank := func(k string) int {
		if i := slices.Index(langs, k); i >= 0 {
			return i
		}
		return len(langs)
	}
	sort.Slice(keys, func(i, j int) bool {
		if rank(keys[i]) != rank(keys[j]) {
			return rank(keys[i]) < rank(keys[j])
		}
		return canonical.LessUTF16(keys[i], keys[j])
	})
	return keys
}

// pad compares partial ISO dates safely: "2024" → "2024-01-01".
func pad(date string) string {
	parts := strings.Split(date, "-")
	get := func(i string, n int) string {
		if n < len(parts) {
			return parts[n]
		}
		return i
	}
	return parts[0] + "-" + get("01", 1) + "-" + get("01", 2)
}

func jsString(v any) string {
	switch x := v.(type) {
	case nil:
		return "undefined"
	case string:
		return x
	case float64:
		return canonical.Number(x)
	case bool:
		if x {
			return "true"
		}
		return "false"
	}
	return fmt.Sprint(v)
}

func objOf(v any) map[string]any { m, _ := v.(map[string]any); return m }
func listOf(v any) []any         { l, _ := v.([]any); return l }

// RunChecks runs every consistency check over the assembled databank. today is YYYY-MM-DD; langs are
// the store's languages, main first.
func RunChecks(cv Raw, cs *Claims, sources []Source, today string, langs []string) []Warning {
	var w []Warning
	add := func(sev, code, path, msg string) {
		w = append(w, Warning{Severity: sev, Code: code, Path: path, Message: msg})
	}

	/* ---- dates ---- */
	for _, collection := range domain.Collections {
		for _, it := range listOf(cv[collection]) {
			item := objOf(it)
			key := "?"
			if k, ok := item["key"]; ok && k != nil {
				key = jsString(k)
			}
			at := collection + "/" + key
			period := objOf(item["period"])
			for _, fv := range []struct {
				field string
				value any
			}{{"period.start", period["start"]}, {"period.end", period["end"]}, {"date", item["date"]}} {
				if s, ok := fv.value.(string); ok && pad(s) > pad(today) {
					add("error", "future-date", at+"/"+fv.field, fmt.Sprintf("%s is %s, which is in the future (today is %s).", fv.field, s, today))
				}
			}
			start, _ := period["start"].(string)
			end, _ := period["end"].(string)
			if ongoing, _ := period["ongoing"].(bool); ongoing && end != "" {
				add("warn", "ongoing-with-end", at, fmt.Sprintf("Marked ongoing but also has an end date (%s).", end))
			}
			if start != "" && end != "" && pad(end) < pad(start) {
				add("error", "inverted-period", at, fmt.Sprintf("Ends (%s) before it starts (%s).", end, start))
			}
		}
	}

	/* ---- contributions ---- */
	positionKeys := map[any]bool{}
	for _, p := range listOf(cv["positions"]) {
		positionKeys[objOf(p)["key"]] = true
	}
	for _, ci := range listOf(cv["contributions"]) {
		c := objOf(ci)
		key := "?"
		if k, ok := c["key"]; ok && k != nil {
			key = jsString(k)
		}
		at := "contributions/" + key
		if !positionKeys[c["position"]] {
			add("error", "unknown-position", at+"/position", fmt.Sprintf(`Belongs to position "%s", which no positions record has.`, jsString(c["position"])))
		}
		// A generic-only record may be told only through its title and bullet, in non-specific
		// terms: neither may name the client, nor quote a specific detail of the summary, outcomes
		// or evidence (five words in a row that include a number, a proper noun or an acronym).
		var disclosure *string
		if d, ok := c["disclosure"].(string); ok {
			disclosure = &d
		}
		cv, _ := c["clientVisibility"].(string)
		if domain.EffectiveDisclosure(disclosure, domain.Visibility(cv)) == "generic-only" {
			clientStr, _ := c["client"].(string)
			var clientNames []string
			for _, n := range strings.Split(clientStr, ";") {
				if n = strings.TrimSpace(n); n != "" {
					clientNames = append(clientNames, n)
				}
			}
			privateText := strings.Join(textsOf([]any{orUndef(c, "summary"), orUndef(c, "outcomes"), orUndef(c, "evidence")}, langs), " \n ")
			specific := words.SpecificTokens(privateText)
			sensitive := map[string]bool{}
			for _, s := range words.Shingles(privateText, 5) {
				for _, word := range strings.Split(s, " ") {
					if specific[word] {
						sensitive[s] = true
						break
					}
				}
			}
			for _, field := range []string{"title", "bullet"} {
				text := objOf(c[field])
				for _, lang := range langs {
					value, _ := text[lang].(string)
					if value == "" {
						continue
					}
					for _, n := range clientNames {
						if strings.Contains(words.Normalize(value), words.Normalize(n)) {
							add("error", "generic-only-leak", at+"/"+field+"."+lang, fmt.Sprintf(`Names "%s", but this contribution is generic-only.`, n))
							break
						}
					}
					for _, s := range words.Shingles(value, 5) {
						if sensitive[s] {
							add("error", "generic-only-leak", at+"/"+field+"."+lang, fmt.Sprintf(`Quotes the record's private detail ("%s"), but this contribution is generic-only.`, s))
							break
						}
					}
				}
			}
		}
		// The public exports keep the key, title and bullet of a private-client record, so those
		// are the fields that must never name it.
		clientStr, _ := c["client"].(string)
		client := strings.TrimSpace(clientStr)
		if c["clientVisibility"] != "private" || client == "" {
			continue
		}
		var names []string
		for _, n := range strings.Split(client, ";") {
			if n = strings.ToLower(strings.TrimSpace(n)); n != "" {
				names = append(names, n)
			}
		}
		lkey := strings.ToLower(jsKey(c["key"]))
		for _, n := range names {
			if strings.Contains(lkey, spacesRe.ReplaceAllString(n, "-")) {
				add("error", "client-named", at+"/key", fmt.Sprintf(`The key names the client "%s"; keys are published, so pick one that does not.`, n))
				break
			}
		}
		for _, field := range []string{"title", "bullet"} {
			text := objOf(c[field])
			for _, lang := range langs {
				value, _ := text[lang].(string)
				value = strings.ToLower(value)
				for _, n := range names {
					if strings.Contains(value, n) {
						add("error", "client-named", at+"/"+field+"."+lang, fmt.Sprintf(`Names the client "%s", which is private and must not reach a CV.`, n))
						break
					}
				}
			}
		}
	}

	/* ---- overlapping academic appointments ---- */
	appointments := listOf(cv["appointments"])
	routine := map[string]bool{"ordinario": true, "ad-honorem": true}
	for i := range appointments {
		for j := i + 1; j < len(appointments); j++ {
			a, b := objOf(appointments[i]), objOf(appointments[j])
			// An `ordinario` post stays yours through leave, so interim posts alongside it are
			// normal, as are unpaid collaborations. Only interim-on-interim is worth questioning.
			if ca, _ := a["character"].(string); routine[ca] {
				continue
			}
			if cb, _ := b["character"].(string); routine[cb] {
				continue
			}
			pa, pb := objOf(a["period"]), objOf(b["period"])
			sa, _ := pa["start"].(string)
			sb, _ := pb["start"].(string)
			if sa == "" || sb == "" {
				continue
			}
			endOf := func(p map[string]any) string {
				e, _ := p["end"].(string)
				if ongoing, _ := p["ongoing"].(bool); ongoing || e == "" {
					return "9999-12-31"
				}
				return pad(e)
			}
			if !(pad(sa) < endOf(pb) && pad(sb) < endOf(pa)) {
				continue
			}
			shown := func(p map[string]any) string {
				if e, ok := p["end"].(string); ok {
					return e
				}
				return "present"
			}
			add("info", "overlapping-appointments", "appointments/"+jsString(a["key"])+" + appointments/"+jsString(b["key"]),
				fmt.Sprintf("Concurrent appointments: %s (%s→%s) and %s (%s→%s). Legitimate if the posts were genuinely held at once; otherwise one period is wrong.",
					jsString(a["key"]), sa, shown(pa), jsString(b["key"]), sb, shown(pb)))
		}
	}

	/* ---- coverage gaps between sources that claim to be exhaustive ---- */
	var sourceOrder []string
	keysBySource := map[string]map[string]bool{}
	var allKeys []string
	allSeen := map[string]bool{}
	keyOrder := map[string][]string{}
	for _, path := range cs.Order {
		for _, c := range cs.ByPath[path] {
			set, ok := keysBySource[c.SourceID]
			if !ok {
				set = map[string]bool{}
				keysBySource[c.SourceID] = set
				sourceOrder = append(sourceOrder, c.SourceID)
			}
			k := c.Collection + "/" + c.Key
			if !set[k] {
				set[k] = true
				keyOrder[c.SourceID] = append(keyOrder[c.SourceID], k)
			}
		}
	}
	for _, id := range sourceOrder {
		for _, k := range keyOrder[id] {
			if !allSeen[k] {
				allSeen[k] = true
				allKeys = append(allKeys, k)
			}
		}
	}
	for _, s := range sources {
		for _, collection := range s.Exhaustive {
			mine := keysBySource[s.ID]
			for _, k := range allKeys {
				if strings.HasPrefix(k, collection+"/") && !mine[k] {
					add("warn", "coverage-gap", k, fmt.Sprintf(`"%s" claims to list all of "%s" but does not contain this record.`, s.ID, collection))
				}
			}
		}
	}

	/* ---- declared counts vs the actual lists ---- */
	metrics := objOf(cv["metrics"])
	journal := 0
	for _, p := range listOf(cv["publications"]) {
		if objOf(p)["status"] != "submitted" {
			journal++
		}
	}
	for _, m := range []struct {
		field string
		count int
	}{{"journalPublications", journal}, {"congressPresentations", len(listOf(cv["conferences"]))}} {
		if v, ok := metrics[m.field].(float64); ok && v != float64(m.count) {
			add("warn", "metric-mismatch", "metrics/"+m.field, fmt.Sprintf("Exported value is %s but this repository lists %d record(s).", canonical.Number(v), m.count))
		}
	}

	/* ---- view structure ---- */
	w = append(w, views.Checks(cv)...)

	/* ---- untranslated text ---- */
	// Text carries every configured language with no fallback, so a field missing one is something the
	// site cannot render: an error, not a note. A language the store does not use is left out of every
	// output, which is worth knowing. Without languages set, the build reports that once instead.
	var walk func(node any, path string)
	walk = func(node any, path string) {
		switch x := node.(type) {
		case []any:
			for i, item := range x {
				if k, ok := objOf(item)["key"].(string); ok {
					walk(item, path+"/"+k)
				} else {
					walk(item, fmt.Sprintf("%s/%d", path, i))
				}
			}
		case map[string]any:
			if IsBilingual(x) {
				at := strings.TrimPrefix(path, "/")
				var have, missing []string
				for _, l := range langs {
					if _, ok := x[l]; ok {
						have = append(have, l)
					} else {
						missing = append(missing, l)
					}
				}
				if len(missing) > 0 {
					shown := "Nothing in a configured language is present"
					if len(have) > 0 {
						shown = "Only " + quoted(have) + " is present"
					}
					add("error", "untranslated", at, fmt.Sprintf("%s. The site needs every configured language — fill in %s with `halcyon reconcile`.", shown, quoted(missing)))
				}
				for _, k := range langFirstKeys(x, langs) {
					if !slices.Contains(langs, k) {
						add("warn", "unconfigured-language", at+"."+k, fmt.Sprintf(`%s text is here, but %s is not one of this store's languages (%s): no output carries it.`,
							lang.Name(k), strconv.Quote(k), strings.Join(langs, ", ")))
					}
				}
				return
			}
			for _, k := range langFirstKeys(x, langs) {
				walk(x[k], path+"/"+k)
			}
		}
	}
	if len(langs) == 0 {
		return w
	}
	walk(map[string]any(cv), "")
	return w
}

func quoted(xs []string) string {
	q := make([]string, len(xs))
	for i, x := range xs {
		q[i] = strconv.Quote(x)
	}
	return strings.Join(q, ", ")
}

func orUndef(m map[string]any, k string) any {
	if v, ok := m[k]; ok {
		return v
	}
	return nil
}

func jsKey(v any) string {
	if v == nil {
		return ""
	}
	return jsString(v)
}
