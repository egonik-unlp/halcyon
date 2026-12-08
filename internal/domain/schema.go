package domain

import (
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"halcyon/internal/canonical"
)

// named are the types that become `$defs` entries (and so named types in generated code). Names and
// descriptions are project-cv's, so consumers that generate code from the schema keep their types.
var named = map[reflect.Type][2]string{
	reflect.TypeFor[PartialDate]():         {"PartialDate", `Year, year-month or full date: "2016", "2016-07", "2016-07-01".`},
	reflect.TypeFor[Bilingual]():           {"Bilingual", "Text in both site languages; both are always present."},
	reflect.TypeFor[Period]():              {"Period", "A span of time. `end: null` with `ongoing: true` means \"present\"."},
	reflect.TypeFor[Visibility]():          {"Visibility", "Whether something reaches the public export."},
	reflect.TypeFor[Confidence]():          {"Confidence", "How far the source documents agree about a record."},
	reflect.TypeFor[Profile]():             {"Profile", "Who the CV is about."},
	reflect.TypeFor[View]():                {"View", "One arrangement of the databank."},
	reflect.TypeFor[SectionGroup]():        {"SectionGroup", "A band of one view."},
	reflect.TypeFor[Section]():             {"Section", "A titled block of one view, and the records it draws."},
	reflect.TypeFor[HexColor]():            {"HexColor", `A colour as a six-digit hex triplet, e.g. "#b03052".`},
	reflect.TypeFor[Style]():               {"Style", "How one view is typeset."},
	reflect.TypeFor[SummaryBlock]():        {"SummaryBlock", "One paragraph of the personal statement."},
	reflect.TypeFor[ContactPoint]():        {"ContactPoint", "One way of reaching the person."},
	reflect.TypeFor[Link]():                {"Link", "An external profile."},
	reflect.TypeFor[Position]():            {"Position", "A job or engagement."},
	reflect.TypeFor[Contribution]():        {"Contribution", "A piece of work done within a position."},
	reflect.TypeFor[PublicContribution]():  {"PublicContribution", "A contribution as a public export carries it."},
	reflect.TypeFor[AcademicAppointment](): {"AcademicAppointment", "A formal university appointment."},
	reflect.TypeFor[Education]():           {"Education", "A degree or course of study."},
	reflect.TypeFor[Thesis]():              {"Thesis", "An undergraduate or doctoral thesis."},
	reflect.TypeFor[Fellowship]():          {"Fellowship", "A funded research position."},
	reflect.TypeFor[Stay]():                {"Stay", "A research stay away from the home institution."},
	reflect.TypeFor[Course]():              {"Course", "A course taken."},
	reflect.TypeFor[Certification]():       {"Certification", "An external certification."},
	reflect.TypeFor[Publication]():         {"Publication", "A published or submitted work."},
	reflect.TypeFor[ConferenceItem]():      {"ConferenceItem", "A congress, workshop or symposium."},
	reflect.TypeFor[Award]():               {"Award", "A distinction."},
	reflect.TypeFor[Supervision]():         {"Supervision", "A student directed or co-directed."},
	reflect.TypeFor[Project]():             {"Project", "A software project, as the personal site describes it."},
	reflect.TypeFor[SkillGroup]():          {"SkillGroup", "A named group of technologies."},
	reflect.TypeFor[Metrics]():             {"Metrics", "Aggregate counts."},
}

var (
	partialDateRe = regexp.MustCompile(`^\d{4}(-\d{2}(-\d{2})?)?$`)
	hexColorRe    = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
)

const maxSafe = 9007199254740991

// stringTypes are the named string types and their own constraints.
var stringTypes = map[reflect.Type]map[string]any{
	reflect.TypeFor[PartialDate](): {"type": "string", "pattern": `^\d{4}(-\d{2}(-\d{2})?)?$`},
	reflect.TypeFor[HexColor]():    {"type": "string", "pattern": `^#[0-9a-fA-F]{6}$`},
	reflect.TypeFor[Visibility]():  {"type": "string", "enum": []any{"public", "private"}},
	reflect.TypeFor[Confidence]():  {"type": "string", "enum": []any{"confirmed", "single-source", "disputed"}},
}

// field is one JSON member of a struct.
type field struct {
	name     string
	index    int
	optional bool // omitempty pointer: may be absent
	nullable bool // pointer without omitempty: required, but null allowed
	tags     map[string]string
	typ      reflect.Type // element type with the pointer removed
}

func fieldsOf(t reflect.Type) []field {
	var out []field
	for i := 0; i < t.NumField(); i++ {
		sf := t.Field(i)
		tag := sf.Tag.Get("json")
		if tag == "-" || !sf.IsExported() {
			continue
		}
		name, opts, _ := strings.Cut(tag, ",")
		f := field{name: name, index: i, tags: map[string]string{}, typ: sf.Type}
		if sf.Type.Kind() == reflect.Pointer {
			f.typ = sf.Type.Elem()
			if strings.Contains(opts, "omitempty") {
				f.optional = true
			} else {
				f.nullable = true
			}
		}
		for _, kv := range strings.Split(sf.Tag.Get("cv"), ",") {
			if kv == "" {
				continue
			}
			k, v, _ := strings.Cut(kv, "=")
			f.tags[k] = v
		}
		out = append(out, f)
	}
	return out
}

// --- JSON Schema ---------------------------------------------------------------------------------

// OMap is an insertion-ordered JSON object (canonical.OMap).
type OMap = canonical.OMap

func om(kv ...any) *OMap {
	o := &OMap{}
	for i := 0; i+1 < len(kv); i += 2 {
		o.Set(kv[i].(string), kv[i+1])
	}
	return o
}

type schemaGen struct {
	defs  *OMap    // name → body, in the order first met (depth-first, as zod registers them)
	langs []string // the store's languages: one required member per language in every text
}

func (g *schemaGen) typeSchema(t reflect.Type, tags map[string]string) *OMap {
	if n, ok := named[t]; ok {
		if _, done := g.defs.Get(n[0]); !done {
			g.defs.Set(n[0], nil) // reserve the position (and guard against recursion)
			var body *OMap
			switch t {
			case reflect.TypeFor[PartialDate](), reflect.TypeFor[HexColor]():
				body = om("type", "string", "pattern", stringTypes[t]["pattern"])
			case reflect.TypeFor[Visibility](), reflect.TypeFor[Confidence]():
				body = om("type", "string", "enum", stringTypes[t]["enum"])
			case reflect.TypeFor[Bilingual]():
				body = g.textSchema()
			case reflect.TypeFor[Metrics]():
				body = g.metricsSchema()
			default:
				body = g.objectSchema(t)
			}
			desc := n[1]
			if t == reflect.TypeFor[Bilingual]() {
				desc = textDescription(len(g.langs))
			}
			body.Set("title", n[0]).Set("description", desc)
			g.defs.Set(n[0], body)
		}
		return om("$ref", "#/$defs/"+n[0])
	}
	switch t.Kind() {
	case reflect.String:
		s := om("type", "string")
		if _, ok := tags["langs"]; ok {
			tags = withEnum(tags, langEnum(g.langs))
		}
		if e, ok := tags["enum"]; ok {
			var vals []any
			for _, v := range strings.Split(e, "|") {
				vals = append(vals, v)
			}
			s.Set("enum", vals)
		}
		if c, ok := tags["const"]; ok {
			s.Set("const", c)
		}
		if m, ok := tags["minlen"]; ok {
			n, _ := strconv.Atoi(m)
			s.Set("minLength", n)
		}
		if _, ok := tags["url"]; ok {
			s.Set("format", "uri")
		}
		return s
	case reflect.Bool:
		return om("type", "boolean")
	case reflect.Float64:
		if _, ok := tags["int"]; ok {
			return om("type", "integer", "minimum", -maxSafe, "maximum", maxSafe)
		}
		if _, ok := tags["posint"]; ok {
			return om("type", "integer", "exclusiveMinimum", 0, "maximum", maxSafe)
		}
		s := om("type", "number")
		if v, ok := tags["min"]; ok {
			f, _ := strconv.ParseFloat(v, 64)
			s.Set("minimum", f)
		}
		if v, ok := tags["max"]; ok {
			f, _ := strconv.ParseFloat(v, 64)
			s.Set("maximum", f)
		}
		return s
	case reflect.Slice:
		s := &OMap{}
		if m, ok := tags["minitems"]; ok {
			n, _ := strconv.Atoi(m)
			s.Set("minItems", n)
		}
		return s.Set("type", "array").Set("items", g.typeSchema(t.Elem(), nil))
	case reflect.Struct:
		return g.objectSchema(t)
	}
	panic(fmt.Sprintf("domain: no schema for %v", t))
}

func (g *schemaGen) objectSchema(t reflect.Type) *OMap {
	props := &OMap{}
	var required []any
	for _, f := range fieldsOf(t) {
		var s any = g.typeSchema(f.typ, f.tags)
		if f.nullable {
			s = om("anyOf", []any{s, om("type", "null")})
		}
		props.Set(f.name, s)
		if !f.optional {
			required = append(required, f.name)
		}
	}
	out := om("type", "object", "properties", props)
	if len(required) > 0 {
		out.Set("required", required)
	}
	return out.Set("additionalProperties", false)
}

// textSchema is Bilingual's body: one required, non-empty string per configured language, in the
// setting's order, and nothing else.
func (g *schemaGen) textSchema() *OMap {
	props := &OMap{}
	required := []any{}
	for _, l := range g.langs {
		props.Set(l, om("type", "string", "minLength", 1))
		required = append(required, l)
	}
	out := om("type", "object", "properties", props)
	if len(required) > 0 {
		out.Set("required", required)
	}
	return out.Set("additionalProperties", false)
}

// metricsSchema is Metrics' body: the legacy counts as optional typed members, and any other count as
// a number (design M1).
func (g *schemaGen) metricsSchema() *OMap {
	props := &OMap{}
	for _, m := range legacyMetrics {
		tags := map[string]string{}
		if m.Integer {
			tags["int"] = ""
		}
		props.Set(m.Name, g.typeSchema(reflect.TypeFor[float64](), tags))
	}
	return om("type", "object", "properties", props, "additionalProperties", om("type", "number"))
}

// textDescription is Bilingual's description for a number of languages.
func textDescription(n int) string {
	switch n {
	case 1:
		return "Text in the site language; it is always present."
	case 2:
		return "Text in both site languages; both are always present."
	}
	return "Text in every site language; all are always present."
}

// JSONSchema returns the draft 2020-12 JSON Schema of a root type (one of CV, PublicDatabank,
// ViewExport), with every named type under $defs, member for member in zod's order. Text members are
// the store's languages (langs, main first).
func JSONSchema(root any, id, title, description string, langs []string) *OMap {
	g := &schemaGen{defs: &OMap{}, langs: langs}
	body := g.objectSchema(reflect.TypeOf(root))
	out := om("$id", id, "title", title, "description", description, "$schema", "https://json-schema.org/draft/2020-12/schema")
	for _, k := range body.Keys() {
		v, _ := body.Get(k)
		out.Set(k, v)
	}
	return out.Set("$defs", g.defs)
}

// --- validation ----------------------------------------------------------------------------------

// Issue is one way a value fails its schema, with a dotted path like zod's ("summary.0.text.es").
type Issue struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

// Validate checks a generic JSON value (as canonical.Decode returns) against the schema of root, with
// text required in every one of langs (the store's languages, main first). With no languages, text
// is not checked for any: the build reports the missing setting once instead.
func Validate(v any, root any, langs []string) []Issue {
	var issues []Issue
	validate(&issues, langs, nil, v, reflect.TypeOf(root), nil)
	return issues
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// langEnum is the `language` enum of a view: the configured languages, then `both`, which means all of
// them (design L6).
func langEnum(langs []string) string {
	return strings.Join(append(append([]string{}, langs...), "both"), "|")
}

func withEnum(tags map[string]string, enum string) map[string]string {
	out := map[string]string{"enum": enum}
	for k, v := range tags {
		if k != "langs" {
			out[k] = v
		}
	}
	return out
}

func join(path []string) string {
	if len(path) == 0 {
		return "(root)"
	}
	return strings.Join(path, ".")
}

func typeName(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case string:
		return "string"
	case float64:
		return "number"
	case bool:
		return "boolean"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	}
	return fmt.Sprintf("%T", v)
}

func validate(issues *[]Issue, langs []string, path []string, v any, t reflect.Type, tags map[string]string) {
	add := func(msg string, args ...any) {
		*issues = append(*issues, Issue{join(path), fmt.Sprintf(msg, args...)})
	}
	expect := func(want string) { add("Invalid input: expected %s, received %s", want, typeName(v)) }

	switch t {
	case reflect.TypeFor[Bilingual]():
		m, ok := v.(map[string]any)
		if !ok {
			expect("object")
			return
		}
		for _, l := range langs {
			p := append(append([]string{}, path...), l)
			x, present := m[l]
			if !present {
				*issues = append(*issues, Issue{join(p), "Invalid input: expected string, received undefined"})
				continue
			}
			validate(issues, langs, p, x, reflect.TypeFor[string](), map[string]string{"minlen": "1"})
		}
		if langs == nil {
			// Languages not set: the build reports that once instead of once per text.
			for k, x := range m {
				if _, isStr := x.(string); !isStr {
					*issues = append(*issues, Issue{join(append(append([]string{}, path...), k)), "Invalid input: expected string, received " + typeName(x)})
				}
			}
		}
		return
	case reflect.TypeFor[Metrics]():
		m, ok := v.(map[string]any)
		if !ok {
			expect("object")
			return
		}
		integer := map[string]bool{}
		for _, lm := range legacyMetrics {
			integer[lm.Name] = lm.Integer
		}
		for _, k := range sortedKeys(m) {
			tags := map[string]string{}
			if integer[k] {
				tags["int"] = ""
			}
			validate(issues, langs, append(append([]string{}, path...), k), m[k], reflect.TypeFor[float64](), tags)
		}
		return
	case reflect.TypeFor[PartialDate]():
		s, ok := v.(string)
		if !ok {
			expect("string")
		} else if !partialDateRe.MatchString(s) {
			add("expected YYYY, YYYY-MM or YYYY-MM-DD")
		}
		return
	case reflect.TypeFor[HexColor]():
		s, ok := v.(string)
		if !ok {
			expect("string")
		} else if !hexColorRe.MatchString(s) {
			add("expected a hex colour such as #b03052")
		}
		return
	case reflect.TypeFor[Visibility](), reflect.TypeFor[Confidence]():
		s, ok := v.(string)
		allowed := stringTypes[t]["enum"].([]any)
		if !ok {
			expect("string")
			return
		}
		for _, a := range allowed {
			if a == s {
				return
			}
		}
		add("Invalid option: expected one of %s", enumList(allowed))
		return
	}

	switch t.Kind() {
	case reflect.String:
		s, ok := v.(string)
		if !ok {
			expect("string")
			return
		}
		if _, ok := tags["langs"]; ok {
			tags = withEnum(tags, langEnum(langs))
		}
		if e, ok := tags["enum"]; ok {
			opts := strings.Split(e, "|")
			found := false
			for _, o := range opts {
				if o == s {
					found = true
				}
			}
			if !found {
				add("Invalid option: expected one of %s", strings.Join(quoteAll(opts), "|"))
			}
		}
		if c, ok := tags["const"]; ok && s != c {
			add("Invalid input: expected %q", c)
		}
		if m, ok := tags["minlen"]; ok {
			n, _ := strconv.Atoi(m)
			if len([]rune(s)) < n {
				add("Too small: expected string to have >=%d characters", n)
			}
		}
		if _, ok := tags["url"]; ok {
			if u, err := url.Parse(s); err != nil || u.Scheme == "" || u.Host == "" {
				add("Invalid URL")
			}
		}
	case reflect.Bool:
		if _, ok := v.(bool); !ok {
			expect("boolean")
		}
	case reflect.Float64:
		f, ok := v.(float64)
		if !ok {
			expect("number")
			return
		}
		_, isInt := tags["int"]
		_, isPos := tags["posint"]
		if (isInt || isPos) && f != math.Trunc(f) {
			add("Invalid input: expected int, received number")
		}
		if isPos && f <= 0 {
			add("Too small: expected number to be >0")
		}
		if m, ok := tags["min"]; ok {
			lo, _ := strconv.ParseFloat(m, 64)
			if f < lo {
				add("Too small: expected number to be >=%s", m)
			}
		}
		if m, ok := tags["max"]; ok {
			hi, _ := strconv.ParseFloat(m, 64)
			if f > hi {
				add("Too big: expected number to be <=%s", m)
			}
		}
	case reflect.Slice:
		list, ok := v.([]any)
		if !ok {
			expect("array")
			return
		}
		if m, ok := tags["minitems"]; ok {
			n, _ := strconv.Atoi(m)
			if len(list) < n {
				add("Too small: expected array to have >=%d items", n)
			}
		}
		for i, e := range list {
			validate(issues, langs, append(append([]string{}, path...), strconv.Itoa(i)), e, t.Elem(), nil)
		}
	case reflect.Struct:
		m, ok := v.(map[string]any)
		if !ok {
			expect("object")
			return
		}
		for _, f := range fieldsOf(t) {
			p := append(append([]string{}, path...), f.name)
			fv, present := m[f.name]
			switch {
			case !present && f.optional:
				continue
			case !present:
				*issues = append(*issues, Issue{join(p), "Invalid input: expected " + kindName(f.typ, f.tags) + ", received undefined"})
				continue
			case fv == nil && f.nullable:
				continue
			}
			validate(issues, langs, p, fv, f.typ, f.tags)
		}
	}
}

func kindName(t reflect.Type, tags map[string]string) string {
	if _, ok := named[t]; ok && t.Kind() == reflect.Struct {
		return "object"
	}
	switch t.Kind() {
	case reflect.String:
		return "string"
	case reflect.Bool:
		return "boolean"
	case reflect.Float64:
		if _, ok := tags["int"]; ok {
			return "int"
		}
		return "number"
	case reflect.Slice:
		return "array"
	}
	return "object"
}

func enumList(vals []any) string {
	parts := make([]string, len(vals))
	for i, v := range vals {
		parts[i] = strconv.Quote(fmt.Sprint(v))
	}
	return strings.Join(parts, "|")
}

func quoteAll(xs []string) []string {
	out := make([]string, len(xs))
	for i, x := range xs {
		out[i] = strconv.Quote(x)
	}
	return out
}

// Decode validates a generic value against T and, when it is valid, decodes it into T (dropping any
// member the schema does not know, as zod's parse does: text in a language that is not configured
// included).
func Decode[T any](v any, langs []string) (*T, []Issue) {
	var zero T
	if issues := Validate(v, zero, langs); len(issues) > 0 {
		return nil, issues
	}
	out := new(T)
	if err := json.Unmarshal(canonical.Marshal(v), out); err != nil {
		return nil, []Issue{{"(root)", err.Error()}}
	}
	if langs != nil {
		pruneLangs(reflect.ValueOf(out).Elem(), langs)
	}
	return out, nil
}

// pruneLangs drops, in place, every text's members outside langs.
func pruneLangs(v reflect.Value, langs []string) {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			pruneLangs(v.Elem(), langs)
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				pruneLangs(v.Field(i), langs)
			}
		}
	case reflect.Slice:
		for i := 0; i < v.Len(); i++ {
			pruneLangs(v.Index(i), langs)
		}
	case reflect.Map:
		if v.Type() != reflect.TypeFor[Bilingual]() || v.IsNil() {
			return
		}
		b := v.Interface().(Bilingual)
		for k := range b {
			if !slices.Contains(langs, k) {
				delete(b, k)
			}
		}
	}
}

// ToGeneric turns a typed value back into the generic shapes canonical.Decode produces.
func ToGeneric(v any) any {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	out, err := canonical.Decode(b)
	if err != nil {
		panic(err)
	}
	return out
}
