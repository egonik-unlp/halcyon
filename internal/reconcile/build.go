package reconcile

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"halcyon/internal/canonical"
	"halcyon/internal/domain"
)

// Options tune a build. Languages are the store's `languages` setting, main first: text is required in
// each of them, and with none the build reports that the setting is missing. Translation questions are
// asked unless NoTranslations (text has no fallback, so a gap blocks the build); draft-only values only
// with IncludeDrafts.
type Options struct {
	Languages      []string
	NoTranslations bool
	IncludeDrafts  bool
}

// LanguagesNotSet is the one issue a build reports while the store has no `languages` setting, instead
// of one per text field.
var LanguagesNotSet = domain.Issue{Path: "languages", Message: "languages not set: choose the languages your CVs are written in with `halcyon config languages en` (main language first)"}

// Built is one run of the whole reconciliation pipeline (pipeline.ts::runPipeline). The CLI report,
// the interactive reconcile, the exports and the UI all go through it, so what is asked, what is
// previewed and what is written cannot come apart.
type Built struct {
	GeneratedAt string
	Sources     []Source
	Claims      *Claims
	Decisions   Decisions
	Questions   []Question
	Resolution  *Resolution
	// Languages are the store's languages, main first (empty while not set).
	Languages []string
	// Derived are every count the records support, chosen or not: what a metrics section can include.
	Derived []Derived
	// Raw is the assembled databank before validation: always present.
	Raw Raw
	// Data is the validated databank, or nil when Raw does not satisfy the schema.
	Data     *domain.CV
	Issues   []domain.Issue
	Warnings []Warning
}

// Timestamp formats t as JavaScript's toISOString does.
func Timestamp(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

// Build runs claims → resolution → assembly → validation → questions → checks.
func Build(sources []Source, perSource [][]Claim, decisions Decisions, now time.Time, o Options) *Built {
	generatedAt := Timestamp(now)
	cs := CollectClaims(perSource, decisions, now)
	res := Resolve(cs, decisions, sources)
	raw := Assemble(cs, res, generatedAt)
	b := &Built{GeneratedAt: generatedAt, Sources: sources, Claims: cs, Decisions: decisions, Resolution: res, Raw: raw, Languages: o.Languages,
		Derived: DerivedValues(cs, decisions, now)}
	b.Data, b.Issues = domain.Decode[domain.CV](map[string]any(raw), nilIfEmpty(o.Languages))
	if len(o.Languages) == 0 {
		b.Data, b.Issues = nil, append([]domain.Issue{LanguagesNotSet}, b.Issues...)
	}

	drafts := map[string]bool{}
	for _, s := range sources {
		if s.Draft {
			drafts[s.ID] = true
		}
	}
	b.Questions = Questions(cs, decisions, QuestionOptions{
		IncludeTranslations: !o.NoTranslations,
		IncludeDrafts:       o.IncludeDrafts,
		DraftSources:        drafts,
		ResolvedValues:      res.Values,
		Languages:           o.Languages,
	})
	b.Warnings = append(b.Warnings, res.Warnings...)
	b.Warnings = append(b.Warnings, RunChecks(raw, cs, sources, generatedAt[:10], o.Languages)...)
	b.Warnings = append(b.Warnings, draftWarnings(drafts, res)...)
	return b
}

func nilIfEmpty(l []string) []string {
	if len(l) == 0 {
		return nil
	}
	return l
}

// OK reports whether the databank validated.
func (b *Built) OK() bool { return b.Data != nil }

// Errors are the error-severity warnings.
func (b *Built) Errors() []Warning {
	var out []Warning
	for _, w := range b.Warnings {
		if w.Severity == "error" {
			out = append(out, w)
		}
	}
	return out
}

// draftWarnings surfaces anything that came from a source marked draft: every configured language is
// mandatory, so drafted text is content the site will render.
func draftWarnings(drafts map[string]bool, res *Resolution) []Warning {
	var paths []string
	for _, p := range res.Order {
		if drafts[res.Provenance[p]] {
			paths = append(paths, p)
		}
	}
	if len(paths) == 0 {
		return nil
	}
	shown := paths
	more := ""
	if len(paths) > 8 {
		shown, more = paths[:8], ", …"
	}
	return []Warning{{Severity: "warn", Code: "drafted-value", Path: "(various)", Message: fmt.Sprintf(
		"%d field(s) use drafted text rather than a source document, and will be published as-is: %s%s. Review them with `halcyon reconcile --drafts`.",
		len(paths), strings.Join(shown, ", "), more)}}
}

var severityRank = map[string]int{"error": 0, "warn": 1, "info": 2}

// SortedWarnings orders warnings by severity, then path.
func SortedWarnings(ws []Warning) []Warning {
	out := append([]Warning{}, ws...)
	sort.SliceStable(out, func(i, j int) bool {
		if severityRank[out[i].Severity] != severityRank[out[j].Severity] {
			return severityRank[out[i].Severity] < severityRank[out[j].Severity]
		}
		return canonical.LessUTF16(out[i].Path, out[j].Path)
	})
	return out
}

// Report is the reconciliation report (pipeline.ts::buildReport). It quotes private values, so it is
// a working output.
func Report(b *Built) string {
	sorted := SortedWarnings(b.Warnings)
	lines := []string{"# CV reconciliation report", "", "Generated " + b.GeneratedAt + ".", "", "Sources merged:", ""}
	for _, s := range b.Sources {
		lines = append(lines, fmt.Sprintf("- `%s` — %s (from `%s`)", s.ID, s.Label, s.Document))
	}
	lines = append(lines, "")
	if len(sorted) == 0 {
		lines = append(lines, "No outstanding problems.", "")
		return strings.Join(lines, "\n")
	}
	headings := map[string]string{"error": "## Errors — these need a decision", "warn": "## Warnings — probably worth a look", "info": "## Notes"}
	for _, sev := range []string{"error", "warn", "info"} {
		var group []Warning
		for _, w := range sorted {
			if w.Severity == sev {
				group = append(group, w)
			}
		}
		if len(group) == 0 {
			continue
		}
		lines = append(lines, headings[sev], "")
		for _, w := range group {
			lines = append(lines, fmt.Sprintf("- **`%s`** _(%s)_  \n  %s", w.Path, w.Code, w.Message))
		}
		lines = append(lines, "")
	}
	lines = append(lines, "---", "", "Resolve conflicts with `halcyon reconcile`, then re-run `halcyon export`.", "")
	return strings.Join(lines, "\n")
}
