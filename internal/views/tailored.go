package views

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"halcyon/internal/domain"
	"halcyon/internal/words"
)

// TailoredCollections are the collections a tailored CV may draw from (project-cover-letter's
// CV_COLLECTIONS); contributions appear only under their positions.
var TailoredCollections = []string{"summary", "positions", "projects", "skills", "education", "publications",
	"certifications", "fellowships", "conferences", "courses", "supervision"}

// Problem is one reason a selection cannot be rendered as it stands.
type Problem struct {
	Rule    string `json:"rule"`
	Message string `json:"message"`
}

// sectionTitles are a tailored CV's section headings by language; a language without its own falls back
// to English.
var sectionTitles = map[string]map[string]string{
	"summary":        {"en": "Profile", "es": "Perfil", "de": "Profil", "fr": "Profil", "pt": "Perfil", "it": "Profilo"},
	"experience":     {"en": "Experience", "es": "Experiencia", "de": "Berufserfahrung", "fr": "Expérience", "pt": "Experiência", "it": "Esperienza"},
	"projects":       {"en": "Selected projects", "es": "Proyectos seleccionados", "de": "Ausgewählte Projekte", "fr": "Projets choisis", "pt": "Projetos selecionados", "it": "Progetti selezionati"},
	"skills":         {"en": "Stack", "es": "Herramientas", "de": "Werkzeuge", "fr": "Outils", "pt": "Ferramentas", "it": "Strumenti"},
	"education":      {"en": "Education", "es": "Formación", "de": "Ausbildung", "fr": "Formation", "pt": "Formação", "it": "Formazione"},
	"publications":   {"en": "Selected publications", "es": "Publicaciones seleccionadas", "de": "Ausgewählte Publikationen", "fr": "Publications choisies", "pt": "Publicações selecionadas", "it": "Pubblicazioni selezionate"},
	"certifications": {"en": "Certifications", "es": "Certificaciones", "de": "Zertifikate", "fr": "Certifications", "pt": "Certificações", "it": "Certificazioni"},
	"research":       {"en": "Research stays", "es": "Estancias de investigación", "de": "Forschungsaufenthalte", "fr": "Séjours de recherche", "pt": "Estágios de pesquisa", "it": "Soggiorni di ricerca"},
	"talks":          {"en": "Talks", "es": "Charlas", "de": "Vorträge", "fr": "Conférences", "pt": "Palestras", "it": "Interventi"},
	"fellowships":    {"en": "Fellowships", "es": "Becas", "de": "Stipendien", "fr": "Bourses", "pt": "Bolsas", "it": "Borse"},
	"courses":        {"en": "Selected courses", "es": "Cursos seleccionados", "de": "Ausgewählte Kurse", "fr": "Cours choisis", "pt": "Cursos selecionados", "it": "Corsi selezionati"},
	"supervision":    {"en": "Supervision", "es": "Formación de recursos humanos", "de": "Betreuung", "fr": "Encadrement", "pt": "Orientação", "it": "Supervisione"},
}

// supervisionRoles and supervisionKinds word a grouped supervision line, English by default.
var supervisionRoles = map[string]map[string]string{"director": {"en": "Director", "es": "Director"}, "co-director": {"en": "Co-director", "es": "Codirector"}}
var supervisionKinds = map[string]map[string]string{
	"undergraduate-thesis": {"en": "an undergraduate thesis", "es": "tesina de grado"},
	"student-fellowship":   {"en": "a student research fellowship", "es": "beca de investigación para estudiantes"},
}
var supervisionJoins = map[string][2]string{"en": {" and ", " of "}, "es": {" y ", " de "}}

// inLang is a word in a language, or its English when the table has none for it.
func inLang(t map[string]string, lang string) string {
	if s, ok := t[lang]; ok {
		return s
	}
	return t["en"]
}

// ParseSelection reads a selection strictly: unknown members are an error, as in project-cover-letter.
func ParseSelection(raw []byte) (*domain.Selection, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var s domain.Selection
	if err := dec.Decode(&s); err != nil {
		return nil, err
	}
	return &s, nil
}

func find(data Data, key string) Data {
	collection, k, ok := strings.Cut(key, "/")
	if !ok {
		return nil
	}
	if IsSingletonName(collection) {
		return obj(data[collection])
	}
	for _, r := range list(data[collection]) {
		if obj(r)["key"] == k {
			return obj(r)
		}
	}
	return nil
}

// IsSingletonName reports whether a collection name is a singleton.
func IsSingletonName(name string) bool { return domain.IsSingleton(name) }

func clone(m Data) Data {
	out := make(Data, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func textsOf(v any) []string {
	switch x := v.(type) {
	case string:
		return []string{x}
	case []any:
		var out []string
		for _, e := range x {
			out = append(out, textsOf(e)...)
		}
		return out
	case map[string]any:
		var out []string
		for _, e := range x {
			out = append(out, textsOf(e)...)
		}
		return out
	}
	return nil
}

// SelectionProblems checks a selection against a databank: every key exists, comes from an allowed
// collection and fits where it is used, and an adjusted summary names nothing its cited records lack.
func SelectionProblems(sel *domain.Selection, data Data, langs []string) []Problem {
	var ps []Problem
	add := func(rule, format string, args ...any) { ps = append(ps, Problem{rule, fmt.Sprintf(format, args...)}) }
	if !slices.Contains(langs, sel.Lang) {
		add("selection-invalid", "lang must be one of this store's languages (%s), got %q", strings.Join(langs, ", "), sel.Lang)
	}
	if len(sel.Sections) == 0 {
		add("selection-invalid", "a selection needs at least one section")
	}
	known := func(key string, contribution bool) Data {
		collection, _, _ := strings.Cut(key, "/")
		if !slices.Contains(TailoredCollections, collection) && !(collection == "contributions" && contribution) {
			add("collection-not-allowed", "%s: %s isn't shown on a CV", key, collection)
			return nil
		}
		r := find(data, key)
		if r == nil {
			add("key-unknown", "%s is not in the databank", key)
		}
		return r
	}
	if s := sel.Summary; s != nil {
		switch {
		case s.Record != "" && s.Text != "":
			add("selection-invalid", "summary is either a record or a text with citations, not both")
		case s.Record != "":
			if !strings.HasPrefix(s.Record, "summary/") {
				add("key-unknown", "summary must cite a summary/<key> record, got %s", s.Record)
			} else {
				known(s.Record, false)
			}
		case s.Text != "":
			if len(s.Cite) == 0 {
				add("selection-invalid", "an adjusted summary must cite the records it is built from")
			}
			var cited []any
			for _, k := range s.Cite {
				r := find(data, k)
				if r == nil {
					add("key-unknown", "summary cites %s, which is not in the databank", k)
					continue
				}
				cited = append(cited, r)
			}
			support := map[string]bool{}
			for _, w := range strings.Fields(words.Normalize(strings.Join(textsOf(cited), " "))) {
				support[w] = true
			}
			var missing []string
			for tok := range words.SpecificTokens(s.Text) {
				for _, w := range strings.Fields(tok) {
					if !support[w] {
						missing = append(missing, `"`+tok+`"`)
						break
					}
				}
			}
			slices.Sort(missing)
			if len(missing) > 0 {
				add("summary-new-fact", "the summary names %s, which its cited records don't contain", strings.Join(missing, ", "))
			}
		}
	}
	owner := map[string]string{} // collection → section, so one collection prints in one place
	for _, section := range sel.Sections {
		if len(section.Items) == 0 {
			add("selection-invalid", "section %q has no items", section.Section)
		}
		for _, item := range section.Items {
			r := known(item.Key, false)
			if r == nil {
				continue
			}
			collection, _, _ := strings.Cut(item.Key, "/")
			if collection == "summary" {
				add("collection-not-allowed", `%s: put the summary under "summary", not in a section`, item.Key)
			}
			if prev, ok := owner[collection]; ok && prev != section.Section {
				add("selection-invalid", "%s: %s already appear under %q; a derived view prints a collection in one section", item.Key, collection, prev)
			}
			owner[collection] = section.Section
			if (len(item.Contributions) > 0 || item.Description) && collection != "positions" {
				add("selection-invalid", "%s: contributions and description only go with positions", item.Key)
			}
			for _, ck := range item.Contributions {
				if !strings.HasPrefix(ck, "contributions/") {
					add("selection-invalid", "%s: %s is not a contributions/<key> reference", item.Key, ck)
					continue
				}
				if c := known(ck, true); c != nil && c["position"] != r["key"] {
					add("contribution-not-of-position", "%s belongs to positions/%v, not %s", ck, c["position"], item.Key)
				}
			}
			if len(item.Only) > 0 {
				if collection != "skills" {
					add("selection-invalid", `%s: "only" goes with skills`, item.Key)
				}
				names := map[string]bool{}
				for _, it := range list(r["items"]) {
					names[str(obj(it)["name"])] = true
				}
				for _, n := range item.Only {
					if !names[n] {
						add("skill-unknown", "%s has no skill %q", item.Key, n)
					}
				}
			}
		}
	}
	return ps
}

// Tailored builds the derived view of a selection over a (public) databank: the base view's style and
// masthead, the selection's sections, and only the selected records, in the selection's order. It
// returns nil and the problems when the selection does not fit the databank. langs are the store's
// languages: its text carries each of them, though only the selection's own is printed.
func Tailored(data Data, baseView, key string, sel *domain.Selection, langs []string) (Data, []Problem) {
	if ps := SelectionProblems(sel, data, langs); len(ps) > 0 {
		return nil, ps
	}
	base := Project(data, baseView, false)
	if base == nil {
		return nil, []Problem{{"selection-invalid", fmt.Sprintf("no base view %q", baseView)}}
	}
	view := clone(obj(base["view"]))
	view["key"], view["language"], view["isDefault"] = key, sel.Lang, false
	delete(view, "hideContact")
	out := Data{
		"schemaVersion": data["schemaVersion"], "generatedAt": data["generatedAt"], "view": view,
		"profile": base["profile"], "contact": base["contact"], "links": base["links"], "groups": []any{},
	}
	if style, ok := base["style"].(map[string]any); ok {
		out["style"] = style // the base view's style (D17)
	}
	for _, name := range always {
		out[name] = []any{}
	}
	var sections []any
	order := 0
	// every is one text in all of the store's languages.
	every := func(text func(lang string) string) Data {
		out := Data{}
		for _, l := range langs {
			out[l] = text(l)
		}
		return out
	}
	addSection := func(name string, label Data, contains []string) {
		order++
		cs := make([]any, len(contains))
		for i, c := range contains {
			cs[i] = c
		}
		sections = append(sections, Data{"key": fmt.Sprintf("%s-%d", name, order), "view": key,
			"label": label, "order": float64(order), "contains": cs,
			"collapsed": false, "visibility": "public"})
	}
	push := func(collection string, r any) { out[collection] = append(out[collection].([]any), r) }

	if s := sel.Summary; s != nil {
		label := every(func(l string) string { return inLang(sectionTitles["summary"], l) })
		for _, sec := range list(base["sections"]) {
			if slices.Contains(strs(obj(sec)["contains"]), "summary") {
				l := obj(obj(sec)["label"])
				label = every(func(lang string) string { return str(l[lang]) })
				break
			}
		}
		if s.Record != "" {
			block := clone(find(data, s.Record))
			block["order"] = float64(0)
			push("summary", block)
		} else {
			push("summary", Data{"key": "tailored", "order": float64(0), "text": every(func(string) string { return s.Text })})
		}
		addSection("summary", label, []string{"summary"})
	}

	for _, section := range sel.Sections {
		var contains []string
		for _, item := range section.Items {
			collection, _, _ := strings.Cut(item.Key, "/")
			r := clone(find(data, item.Key))
			switch collection {
			case "positions":
				if !item.Description {
					delete(r, "description")
				}
				for _, ck := range item.Contributions {
					push("contributions", find(data, ck))
				}
			case "skills":
				if len(item.Only) > 0 {
					var kept []any
					for _, n := range item.Only {
						for _, it := range list(r["items"]) {
							if str(obj(it)["name"]) == n {
								kept = append(kept, it)
							}
						}
					}
					r["items"] = kept
				}
			}
			if !slices.Contains(contains, collection) {
				contains = append(contains, collection)
			}
			push(collection, r)
		}
		var label Data
		if t, ok := sectionTitles[section.Section]; ok && section.Section != "summary" {
			label = every(func(l string) string { return inLang(t, l) })
		} else {
			t := strings.ToUpper(section.Section[:1]) + section.Section[1:]
			label = every(func(string) string { return t })
		}
		if section.Title != nil {
			label = every(func(string) string { return *section.Title })
		}
		addSection(section.Section, label, contains)
	}
	out["sections"] = sections
	return out, nil
}

// GroupSupervision prints supervisions of the same student, year and role as one line ("Co-director
// of an undergraduate thesis and a student research fellowship"), as project-cover-letter's CV did.
// The student's name stays out: a tailored CV goes to third parties. It runs on a validated view, as a
// grouped line has no single role or kind.
func GroupSupervision(v *domain.ViewExport, lang string) {
	joins, ok := supervisionJoins[lang]
	if !ok {
		joins = supervisionJoins["en"]
	}
	and, of := joins[0], joins[1]
	var order []string
	groups := map[string][]domain.Supervision{}
	for _, r := range v.Supervision {
		id := fmt.Sprint(r.Student, "|", r.Year, "|", r.Role)
		if _, ok := groups[id]; !ok {
			order = append(order, id)
		}
		groups[id] = append(groups[id], r)
	}
	var out []domain.Supervision
	for _, id := range order {
		rs := groups[id]
		g := rs[0]
		role := g.Role
		if t, ok := supervisionRoles[role]; ok {
			role = inLang(t, lang)
		}
		var kinds, institutions []string
		g.Topic = nil
		for _, r := range rs {
			k := r.Kind
			if t, ok := supervisionKinds[k]; ok {
				k = inLang(t, lang)
			}
			if k != "" {
				kinds = append(kinds, k)
			}
			if r.Institution != "" && !slices.Contains(institutions, r.Institution) {
				institutions = append(institutions, r.Institution)
			}
			if g.Topic == nil && r.Topic != nil {
				g.Topic = r.Topic
			}
		}
		g.Student = role // the renderer's title line: never the student's name
		if len(kinds) > 0 {
			g.Student = role + of + strings.Join(kinds, and)
		}
		g.Role, g.Kind = "", ""
		g.Institution = strings.Join(institutions, "; ")
		out = append(out, g)
	}
	v.Supervision = out
}
