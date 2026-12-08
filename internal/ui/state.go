package ui

import (
	"halcyon/internal/lang"
	"sort"
	"time"

	"halcyon/internal/databank"
	"halcyon/internal/domain"
	"halcyon/internal/projection"
	"halcyon/internal/reconcile"
	"halcyon/internal/render"
	"halcyon/internal/store"
	"halcyon/internal/views"
)

// cvState is everything the Reconcile, Edit, Design and Preview tabs need, recomputed from the store
// on every request: the shape project-cv's serve.ts `snapshot()` returned, so the ported front end
// reads it unchanged. The UI is a working output (D14): it sees private records, which never leave
// this machine; the preview shows the public projection.
type cvState struct {
	Revision     int64                            `json:"revision"`
	GeneratedAt  string                           `json:"generatedAt"`
	Sources      []sourceInfo                     `json:"sources"`
	Questions    []reconcile.Question             `json:"questions"`
	Required     map[string]bool                  `json:"required"`
	Decisions    map[string]decisionInfo          `json:"decisions"`
	CV           any                              `json:"cv"`
	Full         any                              `json:"full"`
	Views        []views.Data                     `json:"views"`
	Projections  map[string]views.Data            `json:"projections"`
	Valid        bool                             `json:"valid"`
	Issues       []domain.Issue                   `json:"issues"`
	Warnings     []domain.Warning                 `json:"warnings"`
	Provenance   map[string]string                `json:"provenance"`
	DraftSources []string                         `json:"draftSources"`
	Spec         map[string]domain.CollectionSpec `json:"spec"`
	Styles       []any                            `json:"styles"`
	DefaultStyle any                              `json:"defaultStyle"`
	Typefaces    map[string]typefaceInfo          `json:"typefaces"`
	Engines      []string                         `json:"engines"`
	Hidden       []string                         `json:"hidden"`
	Notes        map[string]string                `json:"notes"`
	// Languages are the store's languages, main first (empty while not set): the Edit tab shows one
	// input per language and the content-language switches one segment each.
	Languages []string `json:"languages"`
	// LanguageNames are their English names, for accessible labels ("Role, German").
	LanguageNames map[string]string `json:"languageNames"`
	// Words are, per configured language, what the paper preview prints: short month names, the
	// renderer's fixed words, and the label of every count a metrics section can show.
	Words map[string]paperWords `json:"words"`
	// Metrics are every count a metrics section can include, in catalog order, and Derived the value
	// the records give each one (absent when they give none): what the Design picker offers.
	Metrics []string            `json:"metrics"`
	Derived []reconcile.Derived `json:"derived"`
}

type sourceInfo struct {
	ID       string  `json:"id"`
	Label    string  `json:"label"`
	Document string  `json:"document"`
	Lang     string  `json:"lang"`
	Priority float64 `json:"priority"`
	Draft    bool    `json:"draft"`
}

// decisionInfo is a decision as decisions.json held it: value present exactly when one was given
// (an empty string or null is a value).
type decisionInfo struct {
	Path        string `json:"path"`
	Source      string `json:"source"`
	Value       *any   `json:"value,omitempty"`
	Fingerprint string `json:"fingerprint"`
	DecidedAt   string `json:"decidedAt"`
	Note        string `json:"note,omitempty"`
}

type paperWords struct {
	Months  [12]string        `json:"months"`
	Words   map[string]string `json:"words"`
	Metrics map[string]string `json:"metrics"`
}

type typefaceInfo struct {
	Label string `json:"label"`
	CSS   string `json:"css"`
}

// build runs the reconciliation with drafts and translations, as the UI shows them.
func build(q store.Queryer, now time.Time) (*reconcile.Built, error) {
	l, err := databank.Load(q)
	if err != nil {
		return nil, err
	}
	return reconcile.Build(l.Sources, l.PerSource, l.Decisions, now, l.Options(reconcile.Options{IncludeDrafts: true})), nil
}

func readCVState(q store.Queryer, rev int64, now time.Time) (*cvState, error) {
	b, err := build(q, now)
	if err != nil {
		return nil, err
	}
	st := &cvState{
		Revision:    rev,
		GeneratedAt: b.GeneratedAt,
		Questions:   b.Questions,
		Required:    map[string]bool{},
		Decisions:   map[string]decisionInfo{},
		Projections: map[string]views.Data{},
		Valid:       b.OK(),
		Issues:      b.Issues,
		Warnings:    b.Warnings,
		Provenance:  b.Resolution.Provenance,
		Spec:        domain.DescribeMap(b.Languages),
		Typefaces:   map[string]typefaceInfo{},
		Engines:     render.Available(),
		Notes:       map[string]string{},
	}
	st.Languages, st.LanguageNames, st.Words = []string{}, map[string]string{}, map[string]paperWords{}
	st.Metrics, st.Derived = domain.MetricNames(), b.Derived
	if st.Derived == nil {
		st.Derived = []reconcile.Derived{}
	}
	for _, code := range b.Languages {
		st.Languages = append(st.Languages, code)
		st.LanguageNames[code] = lang.Name(code)
		l := lang.Must(code)
		w := paperWords{Months: l.Months, Words: l.Words, Metrics: map[string]string{}}
		for _, m := range st.Metrics {
			if label, ok := l.MetricLabel(m); ok {
				w.Metrics[m] = label
			}
		}
		st.Words[code] = w
	}
	if st.Questions == nil {
		st.Questions = []reconcile.Question{}
	}
	if st.Issues == nil {
		st.Issues = []domain.Issue{}
	}
	if st.Warnings == nil {
		st.Warnings = []domain.Warning{}
	}
	if st.Engines == nil {
		st.Engines = []string{}
	}
	st.DraftSources = []string{}
	for _, s := range b.Sources {
		st.Sources = append(st.Sources, sourceInfo{ID: s.ID, Label: s.Label, Document: s.Document, Lang: s.Lang, Priority: s.Priority, Draft: s.Draft})
		if s.Draft {
			st.DraftSources = append(st.DraftSources, s.ID)
		}
	}
	for _, q := range b.Questions {
		c, _, f := reconcile.SplitPath(q.Path)
		st.Required[q.Path] = domain.RequiredMember(c, f)
	}
	for _, d := range b.Decisions.Ordered() {
		info := decisionInfo{Path: d.Path, Source: d.Source, Fingerprint: d.Fingerprint, DecidedAt: d.DecidedAt, Note: d.Note}
		if d.HasValue {
			v := d.Value
			info.Value = &v
		}
		st.Decisions[d.Path] = info
	}
	for path, list := range b.Claims.ByPath {
		for _, c := range list {
			if c.Note != "" {
				st.Notes[path] = c.Note
				break
			}
		}
	}
	for k := range b.Resolution.Hidden {
		st.Hidden = append(st.Hidden, k)
	}
	sort.Strings(st.Hidden)
	if st.Hidden == nil {
		st.Hidden = []string{}
	}
	for k, t := range render.Typefaces {
		st.Typefaces[k] = typefaceInfo{Label: t.Label, CSS: t.CSS}
	}
	st.DefaultStyle = domain.ToGeneric(render.DefaultStyle)

	// The preview shows the public export, exactly as a website would receive it; the editor needs
	// everything, private records included.
	var full map[string]any
	if b.OK() {
		full, _ = domain.ToGeneric(b.Data).(map[string]any)
	} else {
		full = b.Raw
	}
	st.Full = full
	st.Styles = []any{}
	if b.OK() {
		public := projection.StripPrivate(full)
		st.CV = public
		st.Views = views.Of(full)
		for _, v := range st.Views {
			key, _ := v["key"].(string)
			if p := views.Project(public, key, false); p != nil {
				st.Projections[key] = p
			}
		}
		if ss, ok := full["styles"].([]any); ok {
			st.Styles = ss
		}
	} else {
		st.CV = b.Raw
	}
	if st.Views == nil {
		st.Views = []views.Data{}
	}
	return st, nil
}
