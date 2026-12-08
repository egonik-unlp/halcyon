// Package projection is the one checkpoint between the store and anything public (design D13). The
// exporters (export, render, push) receive their data only from here: they may not import the store,
// and a test walks the import graph to keep it so.
//
// Two audiences (D14): Public (exports, PDFs, the companion) and Working (the local UI, MCP, dump,
// provenance, reports), which sees everything because the agent needs to know what is private to
// respect it. Working output is never written to a public export location.
package projection

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"halcyon/internal/databank"
	"halcyon/internal/domain"
	"halcyon/internal/reconcile"
	"halcyon/internal/store"
	"halcyon/internal/views"
)

// Audience says who an output is for.
type Audience string

const (
	Public  Audience = "public"
	Working Audience = "working"
)

// View is one view's public export.
type View struct {
	Key    string
	Export *domain.ViewExport
}

// PublicSet is everything public a build produces: the databank (stripped of private data) and one
// export per view, in running order.
type PublicSet struct {
	GeneratedAt string
	Databank    *domain.PublicDatabank
	Views       []View
	DefaultView string   // key of the default view ("" when there are no views)
	Languages   []string // the store's languages, main first
}

// Default is the default view's export, or nil.
func (p *PublicSet) Default() *domain.ViewExport {
	for _, v := range p.Views {
		if v.Key == p.DefaultView {
			return v.Export
		}
	}
	return nil
}

// WorkingSet is what a build produces for the owner's eyes only.
type WorkingSet struct {
	Provenance map[string]string // path → source id or "manual"
	Report     string
	Data       *domain.CV // the full databank, private records and all
}

// BuildError is a build that must not produce public output.
type BuildError struct {
	Reason string
	Issues []string
}

func (e *BuildError) Error() string {
	if len(e.Issues) == 0 {
		return e.Reason
	}
	return e.Reason + ":\n  " + strings.Join(e.Issues, "\n  ")
}

// FromStore reconciles the store's current state and projects it for the public. It is the only
// code path that reads the store for public outputs.
func FromStore(q store.Queryer, now time.Time) (*PublicSet, *WorkingSet, *reconcile.Built, error) {
	l, err := databank.Load(q)
	if err != nil {
		return nil, nil, nil, err
	}
	b := reconcile.Build(l.Sources, l.PerSource, l.Decisions, now, l.Options(reconcile.Options{}))
	pub, err := PublicFrom(b)
	return pub, WorkingFrom(b), b, err
}

// WorkingFrom is the working output of a build.
func WorkingFrom(b *reconcile.Built) *WorkingSet {
	return &WorkingSet{Provenance: b.Resolution.Provenance, Report: reconcile.Report(b), Data: b.Data}
}

// PublicFrom projects a build for the public. It fails when the databank does not validate (a
// missing translation, say) or when a private client is named in a published field.
func PublicFrom(b *reconcile.Built) (*PublicSet, error) {
	if !b.OK() {
		var issues []string
		gaps := 0
		for _, i := range b.Issues {
			issues = append(issues, i.Path+": "+i.Message)
			if dot := strings.LastIndex(i.Path, "."); dot >= 0 && slices.Contains(b.Languages, i.Path[dot+1:]) {
				gaps++
			}
		}
		reason := "the reconciled data does not satisfy the schema"
		if len(b.Languages) == 0 {
			reason = "the store has no languages yet: set them with `halcyon config languages <codes>`, main language first"
		}
		if gaps > 0 {
			reason += fmt.Sprintf(" (%d missing translation(s): every configured language is required; fill them with `halcyon reconcile`)", gaps)
		}
		return nil, &BuildError{Reason: reason, Issues: issues}
	}
	var leaks []string
	for _, w := range b.Warnings {
		if w.Code == "client-named" {
			leaks = append(leaks, w.Path+": "+w.Message)
		}
	}
	if len(leaks) > 0 {
		return nil, &BuildError{Reason: "a private client is named in a published field", Issues: leaks}
	}

	full := domain.ToGeneric(b.Data).(map[string]any)
	pub := StripPrivate(full)
	db, issues := domain.Decode[domain.PublicDatabank](pub, b.Languages)
	if len(issues) > 0 {
		return nil, &BuildError{Reason: "the public databank does not satisfy its schema", Issues: issueLines(issues)}
	}
	out := &PublicSet{GeneratedAt: b.GeneratedAt, Databank: db, Languages: b.Languages}
	for _, v := range views.Of(full) {
		key, _ := v["key"].(string)
		projected := views.Project(pub, key, false)
		ve, issues := domain.Decode[domain.ViewExport](projected, b.Languages)
		if len(issues) > 0 {
			return nil, &BuildError{Reason: fmt.Sprintf("view %q does not satisfy ViewExport", key), Issues: issueLines(issues)}
		}
		out.Views = append(out.Views, View{Key: key, Export: ve})
	}
	if d := views.Default(full); d != nil {
		out.DefaultView, _ = d["key"].(string)
	}
	return out, nil
}

func issueLines(issues []domain.Issue) []string {
	out := make([]string, len(issues))
	for i, is := range issues {
		out[i] = is.Path + ": " + is.Message
	}
	return out
}

// PrivateClientFields are, in their published order, the only fields a private-client contribution keeps in public: its
// free text may name the client anywhere, so only what was written to be safe survives.
var PrivateClientFields = []string{
	"key", "position", "title", "bullet", "clientVisibility", "disclosure", "role", "period",
	"methods", "technologies", "confidence",
}

// StripPrivate removes everything private from a (generic) databank: private contact points,
// private sections and any collection only they showed, and the client-naming fields of private-
// client contributions (pipeline.ts::stripPrivate).
func StripPrivate(data map[string]any) map[string]any {
	out := make(map[string]any, len(data))
	for k, v := range data {
		out[k] = v
	}
	var sections, publicSections []any
	sections, _ = data["sections"].([]any)
	stillShown := map[string]bool{}
	for _, s := range sections {
		sm, _ := s.(map[string]any)
		if sm["visibility"] == "public" {
			publicSections = append(publicSections, s)
			for _, c := range asStrings(sm["contains"]) {
				stillShown[c] = true
			}
		}
	}
	out["sections"] = orEmpty(publicSections)
	var contact []any
	for _, c := range asList(data["contact"]) {
		if cm, _ := c.(map[string]any); cm["visibility"] == "public" {
			contact = append(contact, c)
		}
	}
	out["contact"] = orEmpty(contact)
	for _, s := range sections {
		sm, _ := s.(map[string]any)
		if sm["visibility"] == "public" {
			continue
		}
		for _, name := range asStrings(sm["contains"]) {
			if _, isList := out[name].([]any); isList && !stillShown[name] {
				out[name] = []any{}
			}
		}
	}
	if list, ok := out["contributions"].([]any); ok {
		mapped := make([]any, len(list))
		for i, c := range list {
			cm, _ := c.(map[string]any)
			if cm["clientVisibility"] == "private" {
				picked := map[string]any{}
				for _, f := range PrivateClientFields {
					if v, ok := cm[f]; ok {
						picked[f] = v
					}
				}
				mapped[i] = picked
			} else {
				mapped[i] = c
			}
		}
		out["contributions"] = mapped
	}
	return out
}

func asList(v any) []any { l, _ := v.([]any); return l }
func asStrings(v any) []string {
	var out []string
	for _, e := range asList(v) {
		if s, ok := e.(string); ok {
			out = append(out, s)
		}
	}
	return out
}
func orEmpty(l []any) []any {
	if l == nil {
		return []any{}
	}
	return l
}

// ForRender applies a contribution's disclosure level for a renderer: `full` shows everything,
// `anonymized` shows outcomes but never the client, `generic-only` shows only its title and bullet
// (no client, counts, methods or technologies).
func ForRender(c domain.PublicContribution) domain.PublicContribution {
	switch domain.EffectiveDisclosure(c.Disclosure, c.ClientVisibility) {
	case "full":
		return c
	case "anonymized":
		c.Client = nil
		return c
	}
	return domain.PublicContribution{
		Key: c.Key, Position: c.Position, Title: c.Title, Bullet: c.Bullet,
		ClientVisibility: c.ClientVisibility, Role: c.Role, Period: c.Period,
		Methods: []string{}, Technologies: []string{}, Disclosure: c.Disclosure, Confidence: c.Confidence,
	}
}

// Allowances are the private clients the owner allowed to be named, per application. An allowance
// belongs to one application and never carries over to another.
type Allowances map[string][]string

// Allowed reports whether a client may be named in the given application's documents.
func (a Allowances) Allowed(application, client string) bool {
	client = strings.ToLower(strings.TrimSpace(client))
	return slices.ContainsFunc(a[application], func(c string) bool { return strings.ToLower(strings.TrimSpace(c)) == client })
}

// PrivateClients lists every private client name in a databank (a client field may hold several,
// separated by ";").
func PrivateClients(data *domain.CV) []string {
	var out []string
	for _, c := range data.Contributions {
		if c.ClientVisibility != "private" || c.Client == nil {
			continue
		}
		for _, n := range strings.Split(*c.Client, ";") {
			if n = strings.TrimSpace(n); n != "" && !slices.Contains(out, n) {
				out = append(out, n)
			}
		}
	}
	return out
}

// UnallowedClients returns the private clients a text names without an allowance for the given
// application.
func UnallowedClients(text string, data *domain.CV, a Allowances, application string) []string {
	lower := strings.ToLower(text)
	var out []string
	for _, n := range PrivateClients(data) {
		if strings.Contains(lower, strings.ToLower(n)) && !a.Allowed(application, n) {
			out = append(out, n)
		}
	}
	return out
}
