package reconcile

import (
	"fmt"
	"sort"
	"strings"

	"halcyon/internal/canonical"
	"halcyon/internal/domain"
)

// Warning is a consistency problem that is reported but does not block the build.
type Warning = domain.Warning

// Resolution is the winning value of every path.
type Resolution struct {
	// Order lists resolved paths in the order they resolved (claims first, then hand-typed fields).
	Order      []string
	Values     map[string]any
	Provenance map[string]string // path → source id, or "manual"
	Hidden     map[string]bool   // "collection/key" of records struck out wholesale
	Warnings   []Warning
}

func (r *Resolution) set(path string, v any, from string) {
	if _, ok := r.Values[path]; !ok {
		r.Order = append(r.Order, path)
	}
	r.Values[path] = v
	r.Provenance[path] = from
}

// Resolve picks a value for every path: a decision whose fingerprint still matches wins; otherwise the
// highest-priority source does, with an error if the sources disagree.
func Resolve(cs *Claims, decisions Decisions, sources []Source) *Resolution {
	priority := map[string]float64{DerivedSource: 0}
	for _, s := range sources {
		priority[s.ID] = s.Priority
	}
	r := &Resolution{Values: map[string]any{}, Provenance: map[string]string{}, Hidden: map[string]bool{}}

	// A decision addressed at a whole record ("positions/goodbives") deletes it, sources and all.
	for path, d := range decisions {
		if d.Source == Omit && strings.Count(path, "/") == 1 {
			r.Hidden[path] = true
		}
	}

	for _, path := range cs.Order {
		list := cs.ByPath[path]
		if r.Hidden[list[0].Collection+"/"+list[0].Key] {
			continue
		}
		fp := fingerprintOf(list)
		d := decisions[path]
		if d != nil && d.Fingerprint == fp {
			if d.Source == Omit {
				continue
			}
			if d.Source == Custom {
				r.set(path, d.Value, "manual")
				continue
			}
			picked := false
			for _, c := range list {
				if c.SourceID == d.Source {
					r.set(path, c.Value, c.SourceID)
					picked = true
					break
				}
			}
			if picked {
				continue
			}
			r.Warnings = append(r.Warnings, Warning{Severity: "warn", Code: "decision-source-gone", Path: path, Message: fmt.Sprintf("Recorded answer points at source %q, which no longer claims this field.", d.Source)})
		} else if d != nil {
			r.Warnings = append(r.Warnings, Warning{Severity: "warn", Code: "decision-stale", Path: path, Message: "The sources changed since this was answered; re-run `halcyon reconcile`."})
		}

		best := list[0]
		sorted := append([]Claim{}, list...)
		sort.SliceStable(sorted, func(i, j int) bool { return priority[sorted[i].SourceID] > priority[sorted[j].SourceID] })
		best = sorted[0]
		if disagree(list) {
			parts := make([]string, len(list))
			for i, c := range list {
				parts[i] = c.SourceID + "=" + short(c.Value)
			}
			r.Warnings = append(r.Warnings, Warning{Severity: "error", Code: "unresolved-conflict", Path: path, Message: fmt.Sprintf("Unresolved: %s. Falling back to %q.", strings.Join(parts, " vs "), best.SourceID)})
		}
		r.set(path, best.Value, best.SourceID)
	}

	// Hand-written answers for fields no source supplies at all (translations, editor additions).
	for _, d := range decisions.Ordered() {
		if cs.Has(d.Path) || d.Source != Custom || !d.HasValue {
			continue
		}
		c, k, _ := SplitPath(d.Path)
		if r.Hidden[c+"/"+k] {
			continue
		}
		r.set(d.Path, d.Value, "manual")
	}
	return r
}

func short(v any) string {
	s := canonical.String(v)
	if r := []rune(s); len(r) > 60 {
		return string(r[:57]) + "…"
	}
	return s
}
