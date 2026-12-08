// Package domain holds halcyon's domain types: the single source of the schema (design D4). The
// JSON Schemas of the exports, the form descriptors of the UI and the companion's TypeScript types are
// all generated from these structs.
package domain

import (
	"reflect"
	"strings"
)

// Collections are the databank's keyed collections, in export order (project-cv's COLLECTIONS).
var Collections = []string{
	"views", "groups", "sections", "styles", "summary", "positions", "contributions", "appointments",
	"education", "theses", "fellowships", "stays", "courses", "certifications", "publications",
	"conferences", "awards", "supervision", "projects", "skills", "contact", "links",
}

// Singletons are the non-array sections, addressed as `<name>/main` by sources.
var Singletons = []string{"profile", "metrics"}

var known = func() map[string]bool {
	m := map[string]bool{}
	for _, c := range Collections {
		m[c] = true
	}
	for _, c := range Singletons {
		m[c] = true
	}
	return m
}()

// KnownCollection reports whether name is a collection or singleton of the databank.
func KnownCollection(name string) bool { return known[name] }

// IsSingleton reports whether name is a singleton section.
func IsSingleton(name string) bool { return name == "profile" || name == "metrics" }

// Warning is a consistency problem that is reported but does not by itself block the build.
type Warning struct {
	Severity string `json:"severity"` // error | warn | info
	Code     string `json:"code"`
	Path     string `json:"path"`
	Message  string `json:"message"`
}

// members maps each collection and singleton to the JSON member names of its record type.
var members = func() map[string]map[string]bool {
	out := map[string]map[string]bool{}
	t := reflect.TypeFor[CV]()
	for _, f := range fieldsOf(t) {
		et := f.typ
		if et.Kind() == reflect.Slice {
			et = et.Elem()
		}
		if et.Kind() != reflect.Struct || !KnownCollection(f.name) {
			continue
		}
		set := map[string]bool{}
		for _, m := range fieldsOf(et) {
			set[m.name] = true
		}
		out[f.name] = set
	}
	return out
}()

// HasMember reports whether records of a collection (or a singleton) have a member of that name, as
// project-cv's `"key" in COLLECTIONS[name].shape` does.
func HasMember(collection, member string) bool { return members[collection][member] }

// RequiredMember reports whether a member is required (absent is invalid). A language sub-path
// ("role.en") always counts as required, since text needs every configured language.
func RequiredMember(collection, field string) bool {
	if strings.Contains(field, ".") {
		return true
	}
	t := reflect.TypeFor[CV]()
	for _, f := range fieldsOf(t) {
		if f.name != collection {
			continue
		}
		et := f.typ
		if et.Kind() == reflect.Slice {
			et = et.Elem()
		}
		for _, m := range fieldsOf(et) {
			if m.name == field {
				return !m.optional
			}
		}
	}
	return false
}

// Seed is the starting value of every required field of a new record of a collection, as field
// paths (text fields as "name.<lang>", one per configured language). key and confidence are set by
// the build.
func Seed(collection string, langs []string) map[string]any {
	seed := map[string]any{}
	t := reflect.TypeFor[CV]()
	for _, f := range fieldsOf(t) {
		if f.name != collection {
			continue
		}
		et := f.typ
		if et.Kind() == reflect.Slice {
			et = et.Elem()
		}
		for _, m := range fieldsOf(et) {
			if m.optional || m.name == "key" || m.name == "confidence" {
				continue
			}
			switch {
			case m.typ == reflect.TypeFor[Bilingual]():
				for _, l := range langs {
					seed[m.name+"."+l] = ""
				}
			case m.typ == reflect.TypeFor[Period]():
				seed[m.name] = map[string]any{"start": "", "end": nil, "ongoing": false}
			case m.typ.Kind() == reflect.Float64:
				seed[m.name] = float64(0)
			case m.typ.Kind() == reflect.Bool:
				seed[m.name] = false
			case m.typ.Kind() == reflect.Slice:
				seed[m.name] = []any{}
			case m.typ.Kind() == reflect.Struct:
				seed[m.name] = map[string]any{}
			case m.tags["enum"] != "":
				seed[m.name] = strings.Split(m.tags["enum"], "|")[0]
			case hasTag(m.tags, "langs"):
				seed[m.name] = "both"
				if len(langs) > 0 {
					seed[m.name] = langs[0]
				}
			case m.typ == reflect.TypeFor[Visibility]():
				seed[m.name] = "public"
			case m.typ == reflect.TypeFor[Confidence]():
				seed[m.name] = "single-source"
			default:
				seed[m.name] = ""
			}
		}
	}
	return seed
}

func hasTag(tags map[string]string, k string) bool { _, ok := tags[k]; return ok }

// legacyMetrics are the counts a legacy academic CV declares, with whether each is a whole number. They
// stay typed members of the Metrics schema, so generated code keeps their fields.
var legacyMetrics = []struct {
	Name    string
	Integer bool
}{
	{"journalPublications", true}, {"congressPresentations", true}, {"grantsAsParticipant", true},
	{"grantsAsLead", true}, {"teachingYears", false}, {"researchYears", false},
}

// DefaultMetrics are the counts a metrics section without `include` shows, in this order, when a source
// declares them: what that block always printed.
var DefaultMetrics = []string{"journalPublications", "congressPresentations", "teachingYears", "researchYears"}

// structural collections describe views; their records are not counted.
var structural = map[string]bool{"views": true, "groups": true, "sections": true, "styles": true, "summary": true, "contact": true, "links": true}

// CountedCollections are the collections whose records a `<collection>Count` counts, in export order.
func CountedCollections() []string {
	var out []string
	for _, c := range Collections {
		if !structural[c] {
			out = append(out, c)
		}
	}
	return out
}

// PeriodCollections are the collections whose records have a period, which `<collection>Years`
// measures: years from the earliest start until now.
func PeriodCollections() []string {
	var out []string
	for _, c := range CountedCollections() {
		if HasMember(c, "period") {
			out = append(out, c)
		}
	}
	return out
}

// MetricNames are the counts a metrics section can name: the six legacy ones, then `<collection>Count`
// for every counted collection and `<collection>Years` for every collection with a period.
func MetricNames() []string {
	var out []string
	for _, m := range legacyMetrics {
		out = append(out, m.Name)
	}
	for _, c := range CountedCollections() {
		out = append(out, c+"Count")
	}
	for _, c := range PeriodCollections() {
		out = append(out, c+"Years")
	}
	return out
}

// IsMetricName reports whether name is one of MetricNames.
func IsMetricName(name string) bool {
	for _, n := range MetricNames() {
		if n == name {
			return true
		}
	}
	return false
}
