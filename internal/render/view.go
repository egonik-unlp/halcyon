package render

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"text/template"

	"halcyon/internal/canonical"
	"halcyon/internal/domain"
	"halcyon/internal/projection"
	"halcyon/templates"
)

var months = map[string][]string{
	"en": {"Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"},
	"es": {"ene", "feb", "mar", "abr", "may", "jun", "jul", "ago", "sep", "oct", "nov", "dic"},
}

var wordsFor = map[string]map[string]string{
	"en": {"present": "present", "submitted": "submitted", "accepted": "accepted", "inProgress": "in progress",
		"advisors": "Advisors", "advisor": "Advisor", "grade": "Grade", "entries": "entries",
		"onRequest": "full list available on request", "liveDemo": "live demo", "journal": "journal publications",
		"congress": "congress presentations", "teaching": "years teaching", "research": "years in research", "hours": "h"},
	"es": {"present": "actualidad", "submitted": "enviado", "accepted": "aceptado", "inProgress": "en curso",
		"advisors": "Directores", "advisor": "Director", "grade": "Calificación", "entries": "entradas",
		"onRequest": "listado completo a pedido", "liveDemo": "demo en vivo", "journal": "publicaciones en revistas",
		"congress": "presentaciones en congresos", "teaching": "años de docencia", "research": "años de investigación", "hours": "h"},
}

// LanguageOf is the language a view is set in when the caller does not say.
func LanguageOf(v domain.View) string {
	if v.Language == "es" {
		return "es"
	}
	return "en"
}

// Languages are the documents a view produces: one per language for a `both` view.
func Languages(v domain.View) []string {
	if v.Language == "both" {
		return []string{"en", "es"}
	}
	return []string{LanguageOf(v)}
}

func pick(b *domain.Bilingual, lang string) string {
	if b == nil {
		return ""
	}
	if lang == "es" {
		return b.Es
	}
	return b.En
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func num(f float64) string { return canonical.Number(f) }

// dotted joins the non-empty parts of a subtitle with " · " (escaped afterwards).
func dotted(parts ...string) string {
	var kept []string
	for _, p := range parts {
		if p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, " · ")
}

// sep joins fragments that are already LaTeX with a separator a line may break after, never before.
const sep = `\cvdot{}`

func joined(parts ...string) string {
	var kept []string
	for _, p := range parts {
		if p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, sep)
}

// words turns an enum value's dashes into spaces.
func words(s string) string { return strings.ReplaceAll(s, "-", " ") }

type renderer struct {
	style domain.Style
	lang  string
	w     map[string]string
	cv    *domain.ViewExport
}

func (r *renderer) date(d string) string {
	if d == "" {
		return ""
	}
	parts := strings.Split(d, "-")
	year := parts[0]
	if len(parts) < 2 || parts[1] == "" || r.style.DateFormat == "year" {
		return year
	}
	month := parts[1]
	if r.style.DateFormat == "numeric" {
		return month + "/" + year
	}
	m, err := strconv.Atoi(month)
	if err != nil || m < 1 || m > 12 {
		return "undefined " + year
	}
	return months[r.lang][m-1] + " " + year
}

// period is LaTeX: the dash is named (a literal en dash disappears under a Unicode engine) and the
// range stays breakable for a narrow date column.
func (r *renderer) period(p domain.Period) string {
	if p.Start == "" {
		return ""
	}
	start := r.date(string(p.Start))
	end := r.w["present"]
	if !p.Ongoing && p.End != nil && *p.End != "" {
		end = r.date(string(*p.End))
	}
	if start == end {
		return start
	}
	return start + `\cvdash{}` + end
}

// entries wraps a run of \cventry calls in the container the style chose.
func (r *renderer) entries(n int, each func(i int) []string) []string {
	if n == 0 {
		return nil
	}
	out := []string{`\begin{cventries}`}
	for i := 0; i < n; i++ {
		if i > 0 && r.style.EntryBullets == "rule" && r.style.EntryLayout != "date-column" {
			out = append(out, `\cvsep`)
		}
		out = append(out, each(i)...)
	}
	return append(out, `\end{cventries}`)
}

// entry is \cventry{date}{title}{subtitle}, with the date folded in when inline. when and sub are
// already LaTeX.
func (r *renderer) entry(when, title, sub, body string, tags, bullets []string) []string {
	inline := r.style.EntryLayout == "date-inline"
	var line string
	if inline {
		line = `\cventry{}{` + title + `}{` + joined(when, sub) + `}`
	} else {
		line = `\cventry{` + when + `}{` + title + `}{` + sub + `}`
	}
	out := []string{line}
	if body != "" {
		out = append(out, `\cvbody{`+body+`}`)
	}
	if len(bullets) > 0 {
		out = append(out, `\begin{cvbullets}`)
		for _, b := range bullets {
			out = append(out, `\item `+b)
		}
		out = append(out, `\end{cvbullets}`)
	}
	if len(tags) > 0 && r.style.Technologies != "hidden" {
		if r.style.Technologies == "tagged" {
			var b strings.Builder
			for _, t := range tags {
				b.WriteString(`\cvtag{` + Tex(t) + `}`)
			}
			out = append(out, `{\raggedright `+b.String()+`\par}`)
		} else {
			out = append(out, `{\cvsubfont `+Tex(strings.Join(tags, " · "))+`\par}`)
		}
	}
	return out
}

var schemeRe = regexp.MustCompile(`^https?://`)

// urlEscaper protects the characters \href cannot take raw when it sits inside another macro's
// argument (an entry title): a "#code" fragment is otherwise read as a macro parameter.
var urlEscaper = strings.NewReplacer("#", `\#`, "%", `\%`)

func url(u string) string { return urlEscaper.Replace(u) }

// collection renders one collection's records (no heading: that belongs to the section). ok is false
// for a collection with no renderer of its own (contributions print under their positions).
func (r *renderer) collection(name string) (lines []string, count int, present bool) {
	cv, w, lang := r.cv, r.w, r.lang
	switch name {
	case "summary":
		items := append([]domain.SummaryBlock{}, cv.Summary...)
		sort.SliceStable(items, func(i, j int) bool { return items[i].Order < items[j].Order })
		for _, b := range items {
			lines = append(lines, Tex(pick(&b.Text, lang)), `\par\vspace{4pt}`)
		}
		return lines, len(items), true
	case "metrics":
		if cv.Metrics == nil {
			return nil, 0, false
		}
		m := cv.Metrics
		cells := []string{
			`\cvstat{` + num(m.JournalPublications) + `}{` + Tex(w["journal"]) + `}`,
			`\cvstat{` + num(m.CongressPresentations) + `}{` + Tex(w["congress"]) + `}`,
			`\cvstat{` + num(m.TeachingYears) + `}{` + Tex(w["teaching"]) + `}`,
			`\cvstat{` + num(m.ResearchYears) + `}{` + Tex(w["research"]) + `}`,
		}
		return []string{`\vspace{2pt}`, `\noindent ` + strings.Join(cells, `\hfill{}`) + `\par`, `\vspace{2pt}`}, 1, true
	case "positions":
		// A position carries the contributions this view selected for it, as bullets.
		return r.entries(len(cv.Positions), func(i int) []string {
			x := cv.Positions[i]
			var bullets []string
			for _, c := range cv.Contributions {
				if c.Position != x.Key {
					continue
				}
				c = projection.ForRender(c)
				text := c.Bullet
				if text == nil {
					text = &c.Title
				}
				bullets = append(bullets, Tex(pick(text, lang)))
			}
			return r.entry(r.period(x.Period), Tex(x.Organization), Tex(pick(&x.Role, lang)), Tex(pick(x.Description, lang)), x.Technologies, bullets)
		}), len(cv.Positions), true
	case "appointments":
		return r.entries(len(cv.Appointments), func(i int) []string {
			x := cv.Appointments[i]
			return r.entry(r.period(x.Period), Tex(pick(&x.Title, lang)), Tex(dotted(x.Institution, words(x.Character), words(x.Dedication))), Tex(pick(x.Notes, lang)), nil, nil)
		}), len(cv.Appointments), true
	case "education":
		return r.entries(len(cv.Education), func(i int) []string {
			x := cv.Education[i]
			var status, grade string
			if x.Status == "in-progress" {
				status = w["inProgress"]
			}
			if x.GradeAverage != nil {
				grade = w["grade"] + ": " + num(*x.GradeAverage)
			}
			return r.entry(r.period(x.Period), Tex(pick(&x.Degree, lang)), Tex(dotted(deref(x.Faculty), x.Institution)), Tex(dotted(status, grade, pick(x.Note, lang))), nil, nil)
		}), len(cv.Education), true
	case "theses":
		return r.entries(len(cv.Theses), func(i int) []string {
			x := cv.Theses[i]
			when := ""
			if x.Status == "in-progress" {
				when = w["inProgress"]
			}
			body := ""
			if x.Advisors != nil && len(*x.Advisors) > 0 {
				label := w["advisor"]
				if len(*x.Advisors) > 1 {
					label = w["advisors"]
				}
				body = Tex(label + ": " + strings.Join(*x.Advisors, ", "))
			}
			return r.entry(when, Tex(pick(&x.Title, lang)), Tex(x.Institution), body, nil, nil)
		}), len(cv.Theses), true
	case "fellowships":
		return r.entries(len(cv.Fellowships), func(i int) []string {
			x := cv.Fellowships[i]
			return r.entry(r.period(x.Period), Tex(pick(&x.Name, lang)), Tex(dotted(x.Grantor, x.Host)), "", nil, nil)
		}), len(cv.Fellowships), true
	case "courses":
		return r.entries(len(cv.Courses), func(i int) []string {
			x := cv.Courses[i]
			var hours, grade string
			if x.Hours != nil && *x.Hours != 0 {
				hours = num(*x.Hours) + " " + w["hours"]
			}
			if x.Grade != nil {
				grade = w["grade"] + ": " + num(*x.Grade)
			}
			return r.entry(r.period(x.Period), Tex(pick(&x.Title, lang)), Tex(dotted(x.Institution, deref(x.Instructor))), Tex(dotted(hours, grade)), nil, nil)
		}), len(cv.Courses), true
	case "certifications":
		return r.entries(len(cv.Certifications), func(i int) []string {
			x := cv.Certifications[i]
			title := Tex(x.Name)
			if x.URL != nil && *x.URL != "" {
				title = `\href{` + url(*x.URL) + `}{` + Tex(x.Name) + `}`
			}
			cred := ""
			if x.CredentialID != nil && *x.CredentialID != "" {
				if x.URL != nil && *x.URL != "" {
					cred = `\href{` + url(*x.URL) + `}{\nolinkurl{` + *x.CredentialID + `}}`
				} else {
					cred = `\nolinkurl{` + *x.CredentialID + `}`
				}
			}
			date := ""
			if x.Date != nil {
				date = string(*x.Date)
			}
			return r.entry(r.date(date), title, joined(Tex(dotted(x.Issuer, deref(x.CefrLevel), deref(x.Grade))), cred), "", nil, nil)
		}), len(cv.Certifications), true
	case "conferences":
		return r.entries(len(cv.Conferences), func(i int) []string {
			x := cv.Conferences[i]
			return r.entry(r.period(x.Period), Tex(x.Event), Tex(dotted(words(x.Role), x.Place)), Tex(deref(x.Contribution)), nil, nil)
		}), len(cv.Conferences), true
	case "awards":
		return r.entries(len(cv.Awards), func(i int) []string {
			x := cv.Awards[i]
			return r.entry(r.date(string(x.Date)), Tex(pick(&x.Name, lang)), Tex(dotted(deref(x.Placement), x.Organizer)), "", nil, nil)
		}), len(cv.Awards), true
	case "projects":
		return r.entries(len(cv.Projects), func(i int) []string {
			x := cv.Projects[i]
			// The name links to the repository; the URL below serves a reader on paper.
			title := Tex(x.Name)
			if x.Repository != "" {
				title = `\href{` + url(x.Repository) + `}{` + Tex(x.Name) + `}`
			}
			where := schemeRe.ReplaceAllString(x.Repository, "")
			var link, demo, role string
			if where != "" {
				link = `\href{` + url(x.Repository) + `}{\nolinkurl{` + where + `}}`
			}
			if x.Demo != nil && *x.Demo != "" {
				demo = `\href{` + url(*x.Demo) + `}{` + Tex(w["liveDemo"]) + `}`
			}
			if x.Role != "creator" {
				role = words(x.Role)
			}
			return r.entry(Tex(dotted(words(x.Status), role)), title, joined(link, demo), Tex(pick(&x.Summary, lang)), x.Languages, nil)
		}), len(cv.Projects), true
	case "supervision":
		return r.entries(len(cv.Supervision), func(i int) []string {
			x := cv.Supervision[i]
			return r.entry(num(x.Year), Tex(x.Student), Tex(dotted(words(x.Role), words(x.Kind), x.Institution)), Tex(pick(x.Topic, lang)), nil, nil)
		}), len(cv.Supervision), true
	case "publications":
		return r.publications(), len(cv.Publications), true
	case "skills":
		return r.skills(), len(cv.Skills), true
	case "stays", "contributions", "groups", "sections", "contact", "links":
		// No renderer of their own (contributions print under their positions).
		n := map[string]int{"stays": len(cv.Stays), "contributions": len(cv.Contributions)}[name]
		return nil, n, true
	}
	return nil, 0, false
}

func (r *renderer) publications() []string {
	items := r.cv.Publications
	if len(items) == 0 {
		return nil
	}
	numbered := r.style.PublicationNumbering != "none"
	surname := strings.ToLower(r.cv.Profile.FamilyName)
	width := "0pt"
	if numbered {
		width = "2.1em"
	}
	out := []string{`\begin{cvpubs}{` + width + `}`}
	for i, pub := range items {
		label := ""
		if numbered {
			n := i + 1
			// Reverse numbering gives the newest work the highest number.
			if r.style.PublicationNumbering == "reverse-numbered" {
				n = len(items) - i
			}
			label = `\cvpubmark{` + strconv.Itoa(n) + `.}`
		}
		var authors []string
		for _, a := range pub.Authors {
			if r.style.EmphasizeSelf && surname != "" && strings.Contains(strings.ToLower(a), surname) {
				authors = append(authors, `\textbf{`+Tex(a)+`}`)
			} else {
				authors = append(authors, Tex(a))
			}
		}
		status := ""
		if pub.Status != "published" {
			word, ok := r.w[pub.Status]
			if !ok {
				word = pub.Status
			}
			status = " (" + word + ")"
		}
		out = append(out, `\item[{`+label+`}]\cvpubtitle{`+Tex(pub.Title)+`}`+Tex(status)+`\par`)
		if len(authors) > 0 {
			out = append(out, `\cvauthors{`+strings.Join(authors, "; ")+`}`)
		}
		var year, volume string
		if pub.Year != nil && *pub.Year != 0 {
			year = num(*pub.Year)
		}
		if pub.Volume != nil && *pub.Volume != "" {
			volume = "vol. " + *pub.Volume
		}
		venue := dotted(pub.Venue, year, volume, deref(pub.Pages), deref(pub.Place))
		doi := ""
		if pub.DOI != nil && *pub.DOI != "" {
			doi = ` \href{https://doi.org/` + url(*pub.DOI) + `}{` + Tex(*pub.DOI) + `}`
		}
		if venue != "" || doi != "" {
			out = append(out, `\cvvenue{`+Tex(venue)+doi+`}`)
		}
	}
	return append(out, `\end{cvpubs}`)
}

func (r *renderer) skills() []string {
	items := r.cv.Skills
	if len(items) == 0 {
		return nil
	}
	// Print says how well a skill is held the way the screen does.
	listOf := func(g domain.SkillGroup) string {
		parts := make([]string, len(g.Items))
		for i, s := range g.Items {
			name := Tex(s.Name)
			switch s.Level {
			case "primary":
				parts[i] = `{\color{ink}\textbf{` + name + `}}`
			case "familiar":
				parts[i] = `{\color{faint}` + name + `}`
			default:
				parts[i] = name
			}
		}
		return joined(parts...)
	}
	line := func(g domain.SkillGroup) string {
		return `\cvskill{` + Tex(pick(&g.Label, r.lang)) + `}{` + listOf(g) + `}`
	}
	var out []string
	switch r.style.SkillsLayout {
	case "table":
		out = append(out, `\begin{tabularx}{\linewidth}{@{}>{\raggedright\arraybackslash}p{0.26\linewidth}X@{}}`)
		for _, g := range items {
			out = append(out, `  \small\textbf{`+Tex(pick(&g.Label, r.lang))+`} & `+`\small\color{muted}`+listOf(g)+` \\[2pt]`)
		}
		return append(out, `\end{tabularx}`)
	case "columns":
		// multicol can overshoot the page bottom by a fraction of a line; starting with room avoids it.
		out = append(out, fmt.Sprintf(`\needspace{%d\baselineskip}`, int(math.Min(float64(len(items)+2), 8))), `\begin{multicols}{2}\raggedcolumns`)
		for _, g := range items {
			out = append(out, line(g))
		}
		return append(out, `\end{multicols}`)
	}
	for _, g := range items {
		out = append(out, line(g))
	}
	return out
}

func (r *renderer) masthead() []string {
	p := r.cv.Profile
	s := r.style
	centered := s.MastheadAlign == "center"
	out := []string{`\begingroup`}
	if centered {
		out[0] = `\begin{center}`
	}
	out = append(out, `{\cvnamefont\cvnamecase{`+Tex(p.FullName)+`}\par}`)
	if s.ShowHeadline {
		out = append(out, `\vspace{3pt}`, `{\cvheadlinefont `+Tex(pick(&p.Headline, r.lang))+`\par}`)
	}
	var items []string
	if p.Location != nil {
		items = append(items, Tex(dotted(p.Location.City, p.Location.Country)))
	}
	for _, c := range r.cv.Contact {
		// A record added but never filled in would leave a doubled separator.
		if strings.TrimSpace(c.Value) == "" {
			continue
		}
		// \nolinkurl: an address may break at its punctuation instead of running past the margin.
		switch c.Kind {
		case "email":
			items = append(items, `\href{mailto:`+c.Value+`}{\nolinkurl{`+c.Value+`}}`)
		case "website":
			items = append(items, `\href{`+url(c.Value)+`}{\nolinkurl{`+c.Value+`}}`)
		default:
			items = append(items, Tex(c.Value))
		}
	}
	for _, l := range r.cv.Links {
		items = append(items, `\href{`+url(l.URL)+`}{`+Tex(l.Platform)+`}`)
	}
	if len(items) > 0 {
		out = append(out, `\vspace{7pt}`)
		switch s.ContactLayout {
		case "stacked":
			out = append(out, `{\cvcontactfont`)
			for _, it := range items {
				out = append(out, "  "+it+`\par`)
			}
			out = append(out, "}")
		case "two-column":
			half := (len(items) + 1) / 2
			out = append(out, `{\cvcontactfont`, `\begin{tabularx}{\linewidth}{@{}XX@{}}`)
			for i := 0; i < half; i++ {
				right := ""
				if i+half < len(items) {
					right = items[i+half]
				}
				out = append(out, "  "+items[i]+" & "+right+` \\`)
			}
			out = append(out, `\end{tabularx}`, "}")
		default:
			out = append(out, `{\cvcontactfont `+joined(items...)+`\par}`)
		}
	}
	if centered {
		out = append(out, `\end{center}`)
	} else {
		out = append(out, `\endgroup`)
	}
	switch s.MastheadRule {
	case "thin":
		out = append(out, `\vspace{9pt}{\color{hairline}\hrule height 0.4pt}`)
	case "thick":
		out = append(out, `\vspace{9pt}{\color{ink}\hrule height 1.4pt}`)
	case "accent":
		out = append(out, `\vspace{9pt}{\color{accent}\hrule height 2pt}`)
	}
	return out
}

// section is one section: heading, optional lede, and its collections in order.
func (r *renderer) section(sec domain.Section) []string {
	var body []string
	count := 0
	for _, name := range sec.Contains {
		lines, n, present := r.collection(name)
		if !present || len(lines) == 0 {
			continue
		}
		count += n
		body = append(body, lines...)
	}
	if len(body) == 0 {
		return nil
	}
	heading := pick(&sec.Label, r.lang)
	// What print does with a section the view folds away is a style decision.
	if sec.Collapsed && r.style.CollapsedSections != "expand" {
		if r.style.CollapsedSections == "omit" {
			return nil
		}
		return []string{`\cvsection{` + Tex(heading) + `}`, `\cvnote{` + Tex(fmt.Sprintf("%d %s — %s", count, r.w["entries"], r.w["onRequest"])) + `}`}
	}
	out := []string{`\cvsection{` + Tex(heading) + `}`}
	if sec.Note != nil && r.style.SectionNotes == "print" {
		out = append(out, `\cvnote{`+Tex(pick(sec.Note, r.lang))+`}`)
	}
	return append(out, body...)
}

var viewTemplate = template.Must(template.New("view.tex").Delims("[[", "]]").Funcs(template.FuncMap{
	"num":       num,
	"hex":       func(c domain.HexColor) string { return strings.ToUpper(strings.TrimPrefix(string(c), "#")) },
	"caseMacro": caseMacro,
}).ParseFS(templates.FS, "view.tex"))

// View turns one view export into a complete LaTeX document in the given language. The walk is the
// one the preview does: ungrouped sections first, then each group band with its own.
func View(cv *domain.ViewExport, lang string) (string, error) {
	style := StyleFor(cv.Style, cv.View.Key)
	r := &renderer{style: style, lang: lang, w: wordsFor[lang], cv: cv}

	sections := append([]domain.Section{}, cv.Sections...)
	sort.SliceStable(sections, func(i, j int) bool { return sections[i].Order < sections[j].Order })
	groups := append([]domain.SectionGroup{}, cv.Groups...)
	sort.SliceStable(groups, func(i, j int) bool { return groups[i].Order < groups[j].Order })
	var body []string
	for _, s := range sections {
		if s.Group == nil || *s.Group == "" {
			body = append(body, r.section(s)...)
		}
	}
	for _, g := range groups {
		var inner []string
		for _, s := range sections {
			if s.Group != nil && *s.Group == g.Key {
				inner = append(inner, r.section(s)...)
			}
		}
		if len(inner) == 0 {
			continue
		}
		if style.PageBreakBeforeGroups {
			body = append(body, `\clearpage`)
		}
		if style.ShowGroupBands {
			body = append(body, `\cvband{`+Tex(pick(&g.Label, lang))+`}`)
		}
		body = append(body, inner...)
	}

	paper := "a4paper"
	if style.Paper == "letter" {
		paper = "letterpaper"
	}
	babel := "english"
	if lang == "es" {
		babel = "spanish,es-noshorthands,es-nolists"
	}
	headingColor := "ink"
	if style.ColorHeadings {
		headingColor = "accent"
	}
	fancy := style.PageNumbers == "with-name" || (style.FooterNote != nil && *style.FooterNote != "")
	title := cv.Profile.FullName
	if title == "" {
		title = "CV"
	}
	data := map[string]any{
		"Style": style, "ClassOptions": "[" + style.BaseFontSize + "," + paper + "]", "BabelOptions": "[" + babel + "]",
		"FontPackages": fontPackages(style), "Fancy": fancy, "Density": densities[style.Density],
		"HeadFont": headFont(style), "NameSize": nameSizes[style.NameSize], "HeadingColor": headingColor,
		"TitleMacro": titleMacro(style), "SectionRule": sectionRule(style), "Bullet": bulletMacro(style),
		"PubTitle": pubTitle(style), "PageStyle": pageStyle(style, cv.Profile.FullName, fancy),
		"PDFTitle": Tex(title), "PDFAuthor": Tex(cv.Profile.FullName),
		"Masthead": r.masthead(), "Body": body,
	}
	var b strings.Builder
	if err := viewTemplate.Execute(&b, data); err != nil {
		return "", err
	}
	return b.String(), nil
}
