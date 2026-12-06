package projection

import (
	"fmt"
	"reflect"
	"strings"

	"halcyon/internal/apps"
	"halcyon/internal/canonical"
	"halcyon/internal/search"
)

// The dashboard projection's JSON Schema (spec companion-site, "One contract between halcyon and the
// companion"). It is the contract the companion reads: `companion/schema/dashboard.schema.json` is this
// output (a test keeps it current), the companion's TypeScript types are generated from that file, and
// the Worker checks every push against it.
//
// The rules follow encoding/json, so the schema says what DashboardFromStore actually writes:
//   - a struct is a `$defs` entry named after its type, with additionalProperties false;
//   - a field is required unless it has omitempty;
//   - a pointer without omitempty may be null; one with omitempty is absent instead;
//   - a slice is an array, never null: the projection always makes them (a test checks real output);
//   - a map is an object of its values.

// DashboardSchemaID is the schema's $id, under the same prefix as the other published schemas.
const DashboardSchemaID = "urn:halcyon:Dashboard.schema.json"

// schemaNames names the structs that come from other packages; two of them are called Source.
var schemaNames = map[reflect.Type]string{
	reflect.TypeFor[apps.Source]():    "EventSource",
	reflect.TypeFor[apps.Evidence]():  "Evidence",
	reflect.TypeFor[apps.Agreement](): "Agreement",
	reflect.TypeFor[search.Source]():  "CandidateSource",
}

// schemaDescriptions become doc comments in the companion's types.
var schemaDescriptions = map[string]string{
	"Dashboard":       "Everything the dashboard page shows: the local server answers it at /api/dashboard, the companion serves the last push.",
	"DashApplication": "One application with its package, events and mails.",
	"DashCandidate":   "One posting found by a search, waiting for the owner's decision or already decided.",
	"DashEvent":       "One event of an application, newest first.",
	"DashEmail":       "A mail that became an event.",
	"DashLetter":      "A cover letter in one language.",
	"DashCV":          "A tailored CV in one language, and which records it shows.",
	"DashSection":     "One section of a tailored CV and the keys of its records.",
	"DashSweep":       "Mail matches waiting for the owner, and when each inbox was last swept.",
	"DashMatch":       "A mail the sweep matched, waiting for confirmation.",
	"FileRef":         "A file the page may open, by name inside its application; the companion holds it by content hash.",
	"EventSource":     "Where an event came from.",
	"Evidence":        "A submission's confirmation: its text and/or a file in the package.",
	"Agreement":       "One set of terms on a form, as the owner saw it.",
	"CandidateSource": "One place a posting was seen.",
}

type dashSchemaGen struct {
	defs *canonical.OMap
	pkg  string
}

// DashboardSchema returns the draft 2020-12 JSON Schema of Dashboard.
func DashboardSchema() *canonical.OMap {
	g := &dashSchemaGen{defs: &canonical.OMap{}, pkg: reflect.TypeFor[Dashboard]().PkgPath()}
	body := g.object(reflect.TypeFor[Dashboard]())
	out := (&canonical.OMap{}).Set("$schema", "https://json-schema.org/draft/2020-12/schema").Set("$id", DashboardSchemaID).
		Set("title", "Dashboard").Set("description", schemaDescriptions["Dashboard"])
	for _, k := range body.Keys() {
		v, _ := body.Get(k)
		out.Set(k, v)
	}
	return out.Set("$defs", g.defs)
}

func (g *dashSchemaGen) name(t reflect.Type) string {
	if n, ok := schemaNames[t]; ok {
		return n
	}
	if t.PkgPath() != g.pkg {
		panic(fmt.Sprintf("projection: name %v in schemaNames before the dashboard uses it", t))
	}
	return t.Name()
}

func (g *dashSchemaGen) typ(t reflect.Type) *canonical.OMap {
	o := func(kv ...any) *canonical.OMap {
		m := &canonical.OMap{}
		for i := 0; i+1 < len(kv); i += 2 {
			m.Set(kv[i].(string), kv[i+1])
		}
		return m
	}
	switch t.Kind() {
	case reflect.String:
		return o("type", "string")
	case reflect.Bool:
		return o("type", "boolean")
	case reflect.Int, reflect.Int32, reflect.Int64:
		return o("type", "integer")
	case reflect.Slice:
		return o("type", "array", "items", g.typ(t.Elem()))
	case reflect.Map:
		if t.Key().Kind() != reflect.String {
			panic(fmt.Sprintf("projection: map key %v", t.Key()))
		}
		return o("type", "object", "additionalProperties", g.typ(t.Elem()))
	case reflect.Struct:
		n := g.name(t)
		if _, done := g.defs.Get(n); !done {
			g.defs.Set(n, nil) // keep the order of first use
			body := g.object(t)
			def := o("title", n)
			if d := schemaDescriptions[n]; d != "" {
				def.Set("description", d)
			}
			for _, k := range body.Keys() {
				v, _ := body.Get(k)
				def.Set(k, v)
			}
			g.defs.Set(n, def)
		}
		return o("$ref", "#/$defs/"+n)
	}
	panic(fmt.Sprintf("projection: no schema for %v", t))
}

func (g *dashSchemaGen) object(t reflect.Type) *canonical.OMap {
	props := &canonical.OMap{}
	required := []any{}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := f.Tag.Get("json")
		if tag == "-" || !f.IsExported() {
			continue
		}
		name, opts, _ := strings.Cut(tag, ",")
		omit := strings.Contains(opts, "omitempty")
		ft := f.Type
		var s any
		if ft.Kind() == reflect.Pointer {
			s = g.typ(ft.Elem())
			if !omit {
				s = (&canonical.OMap{}).Set("anyOf", []any{s, (&canonical.OMap{}).Set("type", "null")})
			}
		} else {
			s = g.typ(ft)
		}
		props.Set(name, s)
		if !omit {
			required = append(required, name)
		}
	}
	return (&canonical.OMap{}).Set("type", "object").Set("properties", props).Set("required", required).Set("additionalProperties", false)
}
