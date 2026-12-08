package reconcile

import (
	"fmt"
	"sort"
	"strings"

	"halcyon/internal/canonical"
	"halcyon/internal/lang"
)

// QuestionKind says why a question is asked.
type QuestionKind string

const (
	KindConflict    QuestionKind = "conflict"    // sources assert different values
	KindFlagged     QuestionKind = "flagged"     // one value, but a source flagged it for a human look
	KindTranslation QuestionKind = "translation" // a text field is missing one of the configured languages
	KindDraft       QuestionKind = "draft"       // the only value came from a source marked draft
)

var kindOrder = map[QuestionKind]int{KindConflict: 0, KindFlagged: 1, KindTranslation: 2, KindDraft: 3}

// Candidate is one source's value in a question.
type Candidate struct {
	SourceID string `json:"sourceId"`
	Value    any    `json:"value"`
}

// Question is a field that needs the owner's answer.
type Question struct {
	Path        string       `json:"path"`
	Kind        QuestionKind `json:"kind"`
	Reason      string       `json:"reason"`
	Candidates  []Candidate  `json:"candidates"`
	Fingerprint string       `json:"fingerprint"`
	// Previous is the stale answer, when the question reopened because its candidates changed.
	Previous *Decision `json:"previous,omitempty"`
	// Original is, for a translation, the language of the text shown as its candidate (the first
	// configured language that has the field); the language asked for is the path's suffix.
	Original string `json:"original,omitempty"`
}

func candidatesOf(list []Claim) []Candidate {
	out := make([]Candidate, len(list))
	for i, c := range list {
		out[i] = Candidate{SourceID: c.SourceID, Value: c.Value}
	}
	return out
}

func fingerprintOf(list []Claim) string {
	cands := make([]canonical.Candidate, len(list))
	for i, c := range list {
		cands[i] = canonical.Candidate{SourceID: c.SourceID, Value: c.Value}
	}
	return canonical.Fingerprint(cands)
}

// FingerprintFor is the fingerprint a decision at path must carry to still count: over its claims,
// or "manual" for a field no source supplies (the editor writes values for such fields).
func (cs *Claims) FingerprintFor(path string) string {
	list, ok := cs.ByPath[path]
	if !ok {
		return "manual"
	}
	return fingerprintOf(list)
}

func disagree(list []Claim) bool {
	for _, c := range list[1:] {
		if !canonical.Equal(c.Value, list[0].Value) {
			return true
		}
	}
	return false
}

// QuestionOptions selects which kinds of questions to raise.
type QuestionOptions struct {
	IncludeTranslations bool
	IncludeDrafts       bool
	DraftSources        map[string]bool
	// ResolvedValues lets a translation question quote the text that actually won, and be re-asked
	// when that text changes.
	ResolvedValues map[string]any
	// Languages are the store's languages, main first: a translation is asked for each one a text
	// lacks, from the main language when it has it.
	Languages []string
}

// Questions lists every open question: conflicts, flags, drafts and (optionally) translations whose
// recorded answer no longer matches their fingerprint.
func Questions(cs *Claims, decisions Decisions, o QuestionOptions) []Question {
	var qs []Question
	for _, path := range cs.Order {
		list := cs.ByPath[path]
		fp := fingerprintOf(list)
		answered := decisions[path]
		if answered != nil && answered.Fingerprint == fp {
			continue
		}
		var flagged *Claim
		for i := range list {
			if list[i].Flag != "" {
				flagged = &list[i]
				break
			}
		}
		q := Question{Path: path, Candidates: candidatesOf(list), Fingerprint: fp, Previous: answered}
		switch {
		case disagree(list):
			q.Kind = KindConflict
			if flagged != nil {
				q.Reason = flagged.Flag
			} else {
				q.Reason = fmt.Sprintf("%d sources disagree about this field.", len(list))
			}
		case flagged != nil:
			q.Kind, q.Reason = KindFlagged, flagged.Flag
		case o.IncludeDrafts && allDraft(list, o.DraftSources):
			q.Kind, q.Reason = KindDraft, "This value was drafted here, not taken from any source document."
		default:
			continue
		}
		qs = append(qs, q)
	}

	if o.IncludeTranslations && len(o.Languages) > 0 {
		// Each text field once, at the first of its language paths: the original is the main language
		// when present, otherwise the first configured language that is.
		seen := map[string]bool{}
		for _, path := range cs.Order {
			dot := strings.LastIndex(path, ".")
			if dot < 0 || !lang.Known(path[dot+1:]) {
				continue
			}
			field := path[:dot]
			if seen[field] {
				continue
			}
			seen[field] = true
			src := ""
			for _, l := range o.Languages {
				if cs.Has(field + "." + l) {
					src = l
					break
				}
			}
			if src == "" {
				continue // only languages the store does not use: the build reports those
			}
			list := cs.ByPath[field+"."+src]
			// Quote the text that actually won and fingerprint against it: pick a different original
			// and the translation comes back for review.
			original, ok := o.ResolvedValues[field+"."+src]
			if !ok || original == nil {
				original = list[0].Value
			}
			from := list[0]
			for _, c := range list {
				if canonical.Equal(c.Value, original) {
					from = c
					break
				}
			}
			fp := canonical.TranslationFingerprint(src, original)
			for _, want := range o.Languages {
				twin := field + "." + want
				if cs.Has(twin) {
					continue
				}
				prev := decisions[twin]
				if prev != nil && prev.Fingerprint == fp {
					continue
				}
				qs = append(qs, Question{
					Path: twin, Kind: KindTranslation,
					Reason: "Needs the " + lang.Name(want) + " text: every configured language is required, with no fallback. The " +
						lang.Name(src) + " original (" + src + ") is shown below.",
					Candidates:  []Candidate{{SourceID: from.SourceID, Value: original}},
					Fingerprint: fp, Previous: prev, Original: src,
				})
			}
		}
	}

	sort.SliceStable(qs, func(i, j int) bool {
		if kindOrder[qs[i].Kind] != kindOrder[qs[j].Kind] {
			return kindOrder[qs[i].Kind] < kindOrder[qs[j].Kind]
		}
		return canonical.LessUTF16(qs[i].Path, qs[j].Path)
	})
	return qs
}

func allDraft(list []Claim, drafts map[string]bool) bool {
	for _, c := range list {
		if !drafts[c.SourceID] {
			return false
		}
	}
	return true
}
