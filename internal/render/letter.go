package render

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"text/template"
	"time"

	"halcyon/internal/domain"
	"halcyon/templates"
)

// Letterhead is the top of a letter: who writes it and how to reach them.
type Letterhead struct {
	Name     string   `json:"name"`
	Headline string   `json:"headline,omitempty"`
	Contact  []string `json:"contact"` // location, email, website
}

var siteRe = regexp.MustCompile(`(?i)github\.io|site`)

// LetterheadFrom takes the letterhead from a view (a projection of the public databank): the profile's
// name, headline and location, the first email the view shows, and the personal site among its links.
// It is project-cover-letter's resolveLetterhead, over the view instead of the industry view by name.
func LetterheadFrom(v *domain.ViewExport, lang string) Letterhead {
	lh := Letterhead{Name: v.Profile.FullName, Headline: pick(&v.Profile.Headline, lang)}
	if l := v.Profile.Location; l != nil {
		var parts []string
		for _, p := range []string{l.City, l.Country} {
			if p != "" {
				parts = append(parts, p)
			}
		}
		if len(parts) > 0 {
			lh.Contact = append(lh.Contact, strings.Join(parts, ", "))
		}
	}
	for _, c := range v.Contact {
		if c.Kind == "email" && c.Value != "" {
			lh.Contact = append(lh.Contact, c.Value)
			break
		}
	}
	for _, l := range v.Links {
		if siteRe.MatchString(l.Platform + " " + l.URL) {
			lh.Contact = append(lh.Contact, schemeRe.ReplaceAllString(l.URL, ""))
			break
		}
	}
	return lh
}

var (
	emailRe  = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)
	domainRe = regexp.MustCompile(`(?i)^[a-z0-9.-]+\.[a-z]{2,}(/\S*)?$`)
	boldRe   = regexp.MustCompile(`\*\*(.+?)\*\*`)
	italicRe = regexp.MustCompile(`(^|[^*])\*([^\s*][^*]*?)\*`)
	paraRe   = regexp.MustCompile(`\n\s*\n`)
)

// contactLine joins the contact points; the email and the website are links, the location is text.
func contactLine(contact []string) string {
	out := make([]string, len(contact))
	for i, c := range contact {
		shown := Tex(c)
		switch {
		case emailRe.MatchString(c):
			out[i] = `\href{mailto:` + c + `}{` + shown + `}`
		case domainRe.MatchString(c):
			out[i] = `\href{https://` + url(c) + `}{` + shown + `}`
		default:
			out[i] = shown
		}
	}
	return strings.Join(out, ` \textperiodcentered{} `)
}

// MarkdownBody turns a letter's Markdown into LaTeX: paragraphs, **bold**, *italic*, and a line
// break for a single newline (salutation lines), as project-cover-letter did.
func MarkdownBody(md string) string {
	md = strings.TrimSpace(strings.ReplaceAll(md, "\r\n", "\n"))
	var paras []string
	for _, p := range paraRe.Split(md, -1) {
		lines := strings.Split(strings.TrimSpace(p), "\n")
		for i, l := range lines {
			l = Tex(l)
			l = boldRe.ReplaceAllString(l, `\textbf{$1}`)
			l = italicRe.ReplaceAllString(l, `$1\emph{$2}`)
			lines[i] = l
		}
		paras = append(paras, strings.Join(lines, "\\\\\n"))
	}
	return strings.Join(paras, "\n\n")
}

var letterMonths = map[string][]string{
	"en": {"January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"},
	"es": {"enero", "febrero", "marzo", "abril", "mayo", "junio", "julio", "agosto", "septiembre", "octubre", "noviembre", "diciembre"},
}

// LetterDate is a letter's date line ("3 December 2026", "3 de diciembre de 2026").
func LetterDate(t time.Time, lang string) string {
	m := letterMonths[lang][t.Month()-1]
	if lang == "es" {
		return fmt.Sprintf("%d de %s de %d", t.Day(), m, t.Year())
	}
	return fmt.Sprintf("%d %s %d", t.Day(), m, t.Year())
}

// Letter is one cover letter to typeset.
type Letter struct {
	Lang       string
	Recipient  string // the company
	Date       time.Time
	Body       string // Markdown: salutation, paragraphs, closing
	Letterhead Letterhead
}

var letterTemplate = template.Must(template.New("letter.tex").Delims("[[", "]]").ParseFS(templates.FS, "letter.tex"))

// LetterTex is a letter's complete LaTeX document.
func LetterTex(l Letter) (string, error) {
	if !slices.Contains([]string{"en", "es"}, l.Lang) {
		return "", fmt.Errorf("a letter's language is en or es, got %q", l.Lang)
	}
	babel, pdfLang := "english", "en-GB"
	if l.Lang == "es" {
		babel, pdfLang = "spanish,es-noshorthands,es-nolists", "es-AR"
	}
	var b strings.Builder
	err := letterTemplate.Execute(&b, map[string]any{
		"BabelOptions": "[" + babel + "]",
		"PDFLang":      pdfLang,
		"Title":        Tex(l.Letterhead.Name + " — " + l.Recipient),
		"Name":         Tex(l.Letterhead.Name),
		"Headline":     Tex(l.Letterhead.Headline),
		"Contact":      contactLine(l.Letterhead.Contact),
		"Date":         Tex(LetterDate(l.Date, l.Lang)),
		"Recipient":    Tex(l.Recipient),
		"Body":         MarkdownBody(l.Body),
	})
	return b.String(), err
}
