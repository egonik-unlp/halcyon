// Package lang is the catalog of the languages a store may write its CVs and letters in (design L2).
// Everything that depends on a language lives here, in one entry per language: the babel options and
// PDF language of the typeset documents, month names, the words the renderer prints, the labels of the
// counts a metrics section can show, and the name the UI shows. A store picks an ordered subset in its
// `languages` setting; adding a language is adding an entry.
//
// Every entry is a Latin-script language that pdfTeX typesets with T1 fonts and `tgheros`, so any engine
// of design D5 compiles it.
package lang

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// Language is one catalog entry.
type Language struct {
	Code string
	// Name is the language's English name, as the UI labels it ("German").
	Name string
	// Babel is the option list of \usepackage[…]{babel}, without the brackets.
	Babel string
	// PDF is the document language a letter declares (pdflang).
	PDF string
	// Months are short month names for CV dates; LongMonths are a letter's.
	Months     [12]string
	LongMonths [12]string
	// dateFormat lays out a letter's date from day, month name and year.
	dateFormat func(day int, month string, year int) string
	// Words are the renderer's fixed words, by key (see WordKeys).
	Words map[string]string
	// Metrics label the named counts (journalPublications…); Nouns name collections in counts.
	Metrics map[string]string
	Nouns   map[string]string
	// YearsIn is how a count of years in a collection reads: YearsIn + " " + noun.
	YearsIn string
}

// WordKeys are the keys every entry's Words carries.
var WordKeys = []string{"present", "submitted", "accepted", "inProgress", "advisors", "advisor", "grade", "entries",
	"onRequest", "liveDemo", "hours"}

// LetterDate is a letter's date line in this language ("3 December 2026", "3 de diciembre de 2026").
func (l Language) LetterDate(t time.Time) string {
	return l.dateFormat(t.Day(), l.LongMonths[t.Month()-1], t.Year())
}

// Word is one of the renderer's words.
func (l Language) Word(key string) string { return l.Words[key] }

var catalog = []Language{
	{
		Code: "en", Name: "English", Babel: "english", PDF: "en-GB",
		Months:     [12]string{"Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"},
		LongMonths: [12]string{"January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"},
		dateFormat: func(d int, m string, y int) string { return fmt.Sprintf("%d %s %d", d, m, y) },
		Words: map[string]string{"present": "present", "submitted": "submitted", "accepted": "accepted", "inProgress": "in progress",
			"advisors": "Advisors", "advisor": "Advisor", "grade": "Grade", "entries": "entries",
			"onRequest": "full list available on request", "liveDemo": "live demo", "hours": "h"},
		Metrics: map[string]string{"journalPublications": "journal publications", "congressPresentations": "congress presentations",
			"teachingYears": "years teaching", "researchYears": "years in research", "grantsAsLead": "grants as lead",
			"grantsAsParticipant": "grants as participant"},
		Nouns: map[string]string{"positions": "positions", "contributions": "projects delivered", "appointments": "appointments",
			"education": "degrees", "theses": "theses", "fellowships": "fellowships", "stays": "research stays", "courses": "courses",
			"certifications": "certifications", "publications": "publications", "conferences": "conferences", "awards": "awards",
			"supervision": "students supervised", "projects": "projects", "skills": "skill groups"},
		YearsIn: "years in",
	},
	{
		Code: "es", Name: "Spanish", Babel: "spanish,es-noshorthands,es-nolists", PDF: "es-AR",
		Months:     [12]string{"ene", "feb", "mar", "abr", "may", "jun", "jul", "ago", "sep", "oct", "nov", "dic"},
		LongMonths: [12]string{"enero", "febrero", "marzo", "abril", "mayo", "junio", "julio", "agosto", "septiembre", "octubre", "noviembre", "diciembre"},
		dateFormat: func(d int, m string, y int) string { return fmt.Sprintf("%d de %s de %d", d, m, y) },
		Words: map[string]string{"present": "actualidad", "submitted": "enviado", "accepted": "aceptado", "inProgress": "en curso",
			"advisors": "Directores", "advisor": "Director", "grade": "Calificación", "entries": "entradas",
			"onRequest": "listado completo a pedido", "liveDemo": "demo en vivo", "hours": "h"},
		Metrics: map[string]string{"journalPublications": "publicaciones en revistas", "congressPresentations": "presentaciones en congresos",
			"teachingYears": "años de docencia", "researchYears": "años de investigación", "grantsAsLead": "subsidios como director",
			"grantsAsParticipant": "subsidios como integrante"},
		Nouns: map[string]string{"positions": "puestos", "contributions": "proyectos realizados", "appointments": "cargos",
			"education": "títulos", "theses": "tesis", "fellowships": "becas", "stays": "estancias", "courses": "cursos",
			"certifications": "certificaciones", "publications": "publicaciones", "conferences": "congresos", "awards": "premios",
			"supervision": "estudiantes dirigidos", "projects": "proyectos", "skills": "grupos de habilidades"},
		YearsIn: "años en",
	},
	{
		Code: "de", Name: "German", Babel: "shorthands=off,ngerman", PDF: "de",
		Months:     [12]string{"Jan", "Feb", "Mär", "Apr", "Mai", "Jun", "Jul", "Aug", "Sep", "Okt", "Nov", "Dez"},
		LongMonths: [12]string{"Januar", "Februar", "März", "April", "Mai", "Juni", "Juli", "August", "September", "Oktober", "November", "Dezember"},
		dateFormat: func(d int, m string, y int) string { return fmt.Sprintf("%d. %s %d", d, m, y) },
		Words: map[string]string{"present": "heute", "submitted": "eingereicht", "accepted": "angenommen", "inProgress": "laufend",
			"advisors": "Betreuer", "advisor": "Betreuer", "grade": "Note", "entries": "Einträge",
			"onRequest": "vollständige Liste auf Anfrage", "liveDemo": "Live-Demo", "hours": "Std."},
		Metrics: map[string]string{"journalPublications": "Zeitschriftenartikel", "congressPresentations": "Konferenzbeiträge",
			"teachingYears": "Jahre Lehre", "researchYears": "Jahre Forschung", "grantsAsLead": "Drittmittel als Leitung",
			"grantsAsParticipant": "Drittmittel als Mitglied"},
		Nouns: map[string]string{"positions": "Positionen", "contributions": "umgesetzte Projekte", "appointments": "Ämter",
			"education": "Abschlüsse", "theses": "Abschlussarbeiten", "fellowships": "Stipendien", "stays": "Forschungsaufenthalte",
			"courses": "Kurse", "certifications": "Zertifikate", "publications": "Publikationen", "conferences": "Konferenzen",
			"awards": "Auszeichnungen", "supervision": "betreute Studierende", "projects": "Projekte", "skills": "Kompetenzbereiche"},
		YearsIn: "Jahre in",
	},
	{
		Code: "fr", Name: "French", Babel: "shorthands=off,french", PDF: "fr",
		Months:     [12]string{"janv.", "févr.", "mars", "avr.", "mai", "juin", "juil.", "août", "sept.", "oct.", "nov.", "déc."},
		LongMonths: [12]string{"janvier", "février", "mars", "avril", "mai", "juin", "juillet", "août", "septembre", "octobre", "novembre", "décembre"},
		dateFormat: func(d int, m string, y int) string { return fmt.Sprintf("%d %s %d", d, m, y) },
		Words: map[string]string{"present": "présent", "submitted": "soumis", "accepted": "accepté", "inProgress": "en cours",
			"advisors": "Directeurs", "advisor": "Directeur", "grade": "Note", "entries": "entrées",
			"onRequest": "liste complète sur demande", "liveDemo": "démo en ligne", "hours": "h"},
		Metrics: map[string]string{"journalPublications": "articles de revue", "congressPresentations": "communications en congrès",
			"teachingYears": "années d’enseignement", "researchYears": "années de recherche", "grantsAsLead": "financements comme responsable",
			"grantsAsParticipant": "financements comme membre"},
		Nouns: map[string]string{"positions": "postes", "contributions": "projets réalisés", "appointments": "fonctions",
			"education": "diplômes", "theses": "thèses", "fellowships": "bourses", "stays": "séjours de recherche", "courses": "cours",
			"certifications": "certifications", "publications": "publications", "conferences": "congrès", "awards": "prix",
			"supervision": "étudiants encadrés", "projects": "projets", "skills": "domaines de compétence"},
		YearsIn: "années en",
	},
	{
		Code: "pt", Name: "Portuguese", Babel: "shorthands=off,portuguese", PDF: "pt",
		Months:     [12]string{"jan", "fev", "mar", "abr", "mai", "jun", "jul", "ago", "set", "out", "nov", "dez"},
		LongMonths: [12]string{"janeiro", "fevereiro", "março", "abril", "maio", "junho", "julho", "agosto", "setembro", "outubro", "novembro", "dezembro"},
		dateFormat: func(d int, m string, y int) string { return fmt.Sprintf("%d de %s de %d", d, m, y) },
		Words: map[string]string{"present": "atual", "submitted": "submetido", "accepted": "aceito", "inProgress": "em andamento",
			"advisors": "Orientadores", "advisor": "Orientador", "grade": "Nota", "entries": "entradas",
			"onRequest": "lista completa sob pedido", "liveDemo": "demo ao vivo", "hours": "h"},
		Metrics: map[string]string{"journalPublications": "artigos em periódicos", "congressPresentations": "apresentações em congressos",
			"teachingYears": "anos de docência", "researchYears": "anos de pesquisa", "grantsAsLead": "projetos financiados como coordenador",
			"grantsAsParticipant": "projetos financiados como membro"},
		Nouns: map[string]string{"positions": "cargos", "contributions": "projetos realizados", "appointments": "nomeações",
			"education": "diplomas", "theses": "teses", "fellowships": "bolsas", "stays": "estágios de pesquisa", "courses": "cursos",
			"certifications": "certificações", "publications": "publicações", "conferences": "congressos", "awards": "prêmios",
			"supervision": "alunos orientados", "projects": "projetos", "skills": "áreas de competência"},
		YearsIn: "anos em",
	},
	{
		Code: "it", Name: "Italian", Babel: "shorthands=off,italian", PDF: "it",
		Months:     [12]string{"gen", "feb", "mar", "apr", "mag", "giu", "lug", "ago", "set", "ott", "nov", "dic"},
		LongMonths: [12]string{"gennaio", "febbraio", "marzo", "aprile", "maggio", "giugno", "luglio", "agosto", "settembre", "ottobre", "novembre", "dicembre"},
		dateFormat: func(d int, m string, y int) string { return fmt.Sprintf("%d %s %d", d, m, y) },
		Words: map[string]string{"present": "presente", "submitted": "inviato", "accepted": "accettato", "inProgress": "in corso",
			"advisors": "Relatori", "advisor": "Relatore", "grade": "Voto", "entries": "voci",
			"onRequest": "elenco completo su richiesta", "liveDemo": "demo dal vivo", "hours": "h"},
		Metrics: map[string]string{"journalPublications": "articoli su rivista", "congressPresentations": "presentazioni a congressi",
			"teachingYears": "anni di insegnamento", "researchYears": "anni di ricerca", "grantsAsLead": "finanziamenti come responsabile",
			"grantsAsParticipant": "finanziamenti come partecipante"},
		Nouns: map[string]string{"positions": "posizioni", "contributions": "progetti realizzati", "appointments": "incarichi",
			"education": "titoli di studio", "theses": "tesi", "fellowships": "borse", "stays": "soggiorni di ricerca", "courses": "corsi",
			"certifications": "certificazioni", "publications": "pubblicazioni", "conferences": "congressi", "awards": "premi",
			"supervision": "studenti seguiti", "projects": "progetti", "skills": "aree di competenza"},
		YearsIn: "anni in",
	},
}

var byCode = func() map[string]Language {
	m := map[string]Language{}
	for _, l := range catalog {
		m[l.Code] = l
	}
	return m
}()

// Get is the catalog entry of a code.
func Get(code string) (Language, bool) { l, ok := byCode[code]; return l, ok }

// Must is Get for a code already checked against the catalog (a configured language); an unknown code
// falls back to English rather than failing a render.
func Must(code string) Language {
	if l, ok := byCode[code]; ok {
		return l
	}
	return byCode["en"]
}

// Known reports whether code is in the catalog.
func Known(code string) bool { _, ok := byCode[code]; return ok }

// Codes are the catalog's codes, in catalog order.
func Codes() []string {
	out := make([]string, len(catalog))
	for i, l := range catalog {
		out[i] = l.Code
	}
	return out
}

// Name is a code's English name, or the code itself when it is not in the catalog.
func Name(code string) string {
	if l, ok := byCode[code]; ok {
		return l.Name
	}
	return code
}

// SettingKey is the store setting that holds a store's languages, main first.
const SettingKey = "languages"

// Parse reads a `languages` value ("en", "de,en"): codes separated by commas, the first being the main
// language. Every code must be in the catalog, and none may repeat.
func Parse(value string) ([]string, error) {
	var out []string
	for _, c := range strings.Split(value, ",") {
		c = strings.ToLower(strings.TrimSpace(c))
		if c == "" {
			continue
		}
		if !Known(c) {
			return nil, fmt.Errorf("%q is not a supported language (supported: %s)", c, strings.Join(Codes(), ", "))
		}
		if slices.Contains(out, c) {
			return nil, fmt.Errorf("%q is listed twice", c)
		}
		out = append(out, c)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("give at least one language (supported: %s)", strings.Join(Codes(), ", "))
	}
	return out, nil
}

// Main is the main language of a list: its first entry, or "" for none.
func Main(langs []string) string {
	if len(langs) == 0 {
		return ""
	}
	return langs[0]
}

// MetricLabel is how a count reads in a language: a named count's own label, or for a generic
// `<collection>Count`/`<collection>Years` count the collection's noun. ok is false when the language
// has no label for it.
func (l Language) MetricLabel(name string) (string, bool) {
	if s, ok := l.Metrics[name]; ok {
		return s, true
	}
	if c, ok := strings.CutSuffix(name, "Count"); ok {
		if n, ok := l.Nouns[c]; ok {
			return n, true
		}
	}
	if c, ok := strings.CutSuffix(name, "Years"); ok {
		if n, ok := l.Nouns[c]; ok {
			return l.YearsIn + " " + n, true
		}
	}
	return "", false
}
