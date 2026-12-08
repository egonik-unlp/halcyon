package reconcile

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"halcyon/internal/canonical"
	"halcyon/internal/domain"
	"halcyon/internal/lang"
)

// Claim is one source asserting one value at one path.
type Claim struct {
	Path       string
	Collection string
	Key        string
	Field      string
	SourceID   string
	Value      any
	Flag       string
	Note       string
}

// Claims holds every claim by path, remembering the order paths were first seen in.
type Claims struct {
	Order  []string
	ByPath map[string][]Claim
}

func newClaims() *Claims { return &Claims{ByPath: map[string][]Claim{}} }

func (cs *Claims) push(c Claim) {
	if _, ok := cs.ByPath[c.Path]; !ok {
		cs.Order = append(cs.Order, c.Path)
	}
	cs.ByPath[c.Path] = append(cs.ByPath[c.Path], c)
}

// Has reports whether any source claims path.
func (cs *Claims) Has(path string) bool { _, ok := cs.ByPath[path]; return ok }

// IsBilingual reports whether v is text: an object whose keys are all language codes of the catalog
// (internal/lang), each mapping to a string. Whether a language is configured is the build's business,
// not the claim's: a source may well supply a language the store does not use.
func IsBilingual(v any) bool {
	m, ok := v.(map[string]any)
	if !ok || len(m) == 0 {
		return false
	}
	for k, x := range m {
		if !lang.Known(k) {
			return false
		}
		if _, ok := x.(string); !ok {
			return false
		}
	}
	return true
}

// ExtractClaims flattens one source's records into per-field claims: a bilingual value becomes one
// claim per language (in the source's own key order), so a Spanish-only and an English-only source
// complement each other instead of colliding.
func ExtractClaims(s Source) ([]Claim, error) {
	var out []Claim
	for _, r := range s.Records {
		if !domain.KnownCollection(r.Collection) {
			return nil, fmt.Errorf("source %q: unknown collection %q (record %q)", s.ID, r.Collection, r.Key)
		}
		for _, f := range r.Fields {
			type part struct {
				name  string
				value any
			}
			var parts []part
			if IsBilingual(f.Value) {
				m := f.Value.(map[string]any)
				for _, lang := range LanguageOrder(f.Raw) {
					parts = append(parts, part{f.Name + "." + lang, m[lang]})
				}
			} else {
				parts = []part{{f.Name, f.Value}}
			}
			for _, p := range parts {
				flag := r.Flags[f.Name]
				if flag == "" {
					flag = r.Flags[p.name]
				}
				out = append(out, Claim{
					Path:       r.Collection + "/" + r.Key + "/" + p.name,
					Collection: r.Collection, Key: r.Key, Field: p.name,
					SourceID: s.ID, Value: p.value, Flag: flag, Note: r.Note,
				})
			}
		}
	}
	return out, nil
}

// Collect gathers the claims of every source, in source order, then appends the synthetic `derived`
// claims. now is the clock the year counts are measured against.
func Collect(sources []Source, decisions Decisions, now time.Time) (*Claims, error) {
	per := make([][]Claim, len(sources))
	for i, s := range sources {
		cl, err := ExtractClaims(s)
		if err != nil {
			return nil, err
		}
		per[i] = cl
	}
	return CollectClaims(per, decisions, now), nil
}

// CollectClaims is Collect over claims already extracted (as the store keeps them), one list per
// source in source order.
func CollectClaims(perSource [][]Claim, decisions Decisions, now time.Time) *Claims {
	cs := newClaims()
	for _, list := range perSource {
		for _, c := range list {
			cs.push(c)
		}
	}
	for _, c := range derivedClaims(cs, decisions, now) {
		cs.push(c)
	}
	return cs
}

// DerivedSource is the id of the synthetic source that counts what the records themselves support.
const DerivedSource = "derived"

// Derived is one count the records support, whether or not anything shows it.
type Derived struct {
	Name  string  `json:"name"`
	Value float64 `json:"value"`
}

// derivedClaims are the counts of the catalog (DerivedValues) that something asks for, as claims at
// metrics/main/<name>: a count a source declares (so drift between the declared and the computed number
// surfaces as a question instead of silently shipping), a count a metrics section's `include` names, a
// count the owner already decided on (that decision is fingerprinted against this claim), and a default
// count (domain.DefaultMetrics) whose records exist, which is what a metrics section without `include`
// always printed. A count nobody asks for stays out of the databank (design M2, M3).
func derivedClaims(cs *Claims, decisions Decisions, now time.Time) []Claim {
	effective := effectiveIn(cs, decisions)
	wanted := map[string]bool{}
	for name, collection := range map[string]string{"journalPublications": "publications", "congressPresentations": "conferences",
		"teachingYears": "appointments", "researchYears": "fellowships"} {
		if len(keysIn(cs, collection)) > 0 {
			wanted[name] = true
		}
	}
	for path := range decisions {
		if name, ok := strings.CutPrefix(path, "metrics/main/"); ok {
			wanted[name] = true
		}
	}
	for _, path := range cs.Order {
		for _, c := range cs.ByPath[path] {
			if c.Collection == "metrics" && c.SourceID != DerivedSource {
				wanted[c.Field] = true
			}
		}
	}
	for _, key := range keysIn(cs, "sections") {
		contains, _ := effective("sections/" + key + "/contains")
		if !slices.Contains(stringsOf(contains), "metrics") {
			continue
		}
		include, _ := effective("sections/" + key + "/include")
		for _, n := range stringsOf(include) {
			wanted[n] = true
		}
	}
	var out []Claim
	for _, d := range derivedValues(cs, effective, now) {
		if !wanted[d.Name] {
			continue
		}
		out = append(out, Claim{
			Path: "metrics/main/" + d.Name, Collection: "metrics", Key: "main", Field: d.Name,
			SourceID: DerivedSource, Value: d.Value, Note: "Computed from the records in this repository.",
		})
	}
	return out
}

// DerivedValues are every count the catalog computes from the records, in catalog order: the four legacy
// counts with their exact semantics (publications that are not `submitted`, conferences, years since the
// first appointment and since the first fellowship), then `<collection>Count` for every counted
// collection with records and `<collection>Years` for every collection with a dated record.
func DerivedValues(cs *Claims, decisions Decisions, now time.Time) []Derived {
	return derivedValues(cs, effectiveIn(cs, decisions), now)
}

func derivedValues(cs *Claims, effective func(string) (any, bool), now time.Time) []Derived {
	published := 0
	for _, k := range keysIn(cs, "publications") {
		if v, ok := effective("publications/" + k + "/status"); !(ok && v == "submitted") {
			published++
		}
	}

	// Whole years (to one decimal) from the earliest period.start in a collection until now.
	yearsSince := func(collection string) (float64, bool) {
		earliest := ""
		for _, p := range cs.Order {
			for _, c := range cs.ByPath[p] {
				if c.Collection != collection || c.Field != "period" {
					continue
				}
				v, ok := effective(c.Path)
				if !ok {
					continue
				}
				m, _ := v.(map[string]any)
				start, _ := m["start"].(string)
				if start != "" && (earliest == "" || canonical.LessUTF16(start, earliest)) {
					earliest = start
				}
			}
		}
		if earliest == "" {
			return 0, false
		}
		from, ok := jsDate(earliest)
		if !ok {
			return math.NaN(), true
		}
		years := float64(now.UnixMilli()-from.UnixMilli()) / (365.2425 * 24 * 3600 * 1000)
		return jsRound(years*10) / 10, true
	}

	out := []Derived{
		{"journalPublications", float64(published)},
		{"congressPresentations", float64(len(keysIn(cs, "conferences")))},
	}
	if v, ok := yearsSince("appointments"); ok {
		out = append(out, Derived{"teachingYears", v})
	}
	if v, ok := yearsSince("fellowships"); ok {
		out = append(out, Derived{"researchYears", v})
	}
	for _, c := range domain.CountedCollections() {
		if n := len(keysIn(cs, c)); n > 0 {
			out = append(out, Derived{c + "Count", float64(n)})
		}
	}
	for _, c := range domain.PeriodCollections() {
		if v, ok := yearsSince(c); ok {
			out = append(out, Derived{c + "Years", v})
		}
	}
	return out
}

// effectiveIn is the value a field will end up with: counting raw claims would ignore decisions
// (marking a submitted paper published has to move the publication count with it).
func effectiveIn(cs *Claims, decisions Decisions) func(path string) (any, bool) {
	return func(path string) (any, bool) {
		d := decisions[path]
		list := cs.ByPath[path]
		if d != nil && d.Source == Custom {
			return d.Value, d.HasValue
		}
		if d != nil && d.Source == Omit {
			return nil, false
		}
		if d != nil && list != nil {
			for _, c := range list {
				if c.SourceID == d.Source {
					return c.Value, true
				}
			}
		}
		if len(list) > 0 {
			return list[0].Value, true
		}
		return nil, false
	}
}

// keysIn are the record keys a collection's claims name, in the order first seen.
func keysIn(cs *Claims, collection string) []string {
	seen := map[string]bool{}
	var keys []string
	for _, p := range cs.Order {
		for _, c := range cs.ByPath[p] {
			if c.Collection == collection && !seen[c.Key] {
				seen[c.Key] = true
				keys = append(keys, c.Key)
			}
		}
	}
	return keys
}

func stringsOf(v any) []string {
	var out []string
	for _, e := range listOf(v) {
		if s, ok := e.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// jsDate parses the way `new Date(<YYYY[-MM]>-01 sliced to 10>)` does in derivedClaims: a year becomes
// January 1st, a year-month its first day, both at UTC midnight.
func jsDate(start string) (time.Time, bool) {
	s := start
	if len(s) == 4 {
		s += "-01"
	}
	s += "-01"
	if len(s) > 10 {
		s = s[:10]
	}
	t, err := time.Parse("2006-01-02", s)
	return t, err == nil
}

// jsRound is Math.round: halves round towards +∞.
func jsRound(x float64) float64 { return math.Floor(x + 0.5) }

// SplitPath splits "positions/acme/role.en" into its collection, key and field.
func SplitPath(path string) (collection, key, field string) {
	first := strings.Index(path, "/")
	if first < 0 {
		return path, "", ""
	}
	rest := path[first+1:]
	second := strings.Index(rest, "/")
	if second < 0 {
		return path[:first], rest, ""
	}
	return path[:first], rest[:second], rest[second+1:]
}
