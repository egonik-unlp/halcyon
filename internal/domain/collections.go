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
// ("role.en") always counts as required, since Bilingual needs both halves.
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
// paths (bilingual fields as "name.en"/"name.es"). key and confidence are set by the build.
func Seed(collection string) map[string]any {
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
				seed[m.name+".en"] = ""
				seed[m.name+".es"] = ""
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
