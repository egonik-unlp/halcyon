package render

import (
	"strings"

	"halcyon/internal/domain"
)

// DefaultStyle is the styling a view gets before anyone touches it: a restrained serif CV that
// prints the same on A4 anywhere. A new style record is seeded from exactly this.
var DefaultStyle = domain.Style{
	Paper: "a4", Margin: 20, BaseFontSize: "11pt", Typeface: "palatino", HeadingTypeface: "match",
	Density: "normal", Justify: false, PageNumbers: "plain",
	AccentColor: "#b03052", InkColor: "#1b1b19", ColorHeadings: true, ColorLinks: true,
	MastheadAlign: "left", NameCase: "normal", NameSize: "large", ShowHeadline: true,
	ContactLayout: "inline", MastheadRule: "thick",
	SectionCase: "uppercase", SectionRule: "rule", SectionAlign: "left", ShowGroupBands: true,
	PageBreakBeforeGroups: false,
	EntryLayout:           "date-right", DateColumnWidth: 24, DateFormat: "month-year", EntryTitleStyle: "bold",
	EntryBullets: "none", Technologies: "inline",
	PublicationOrder: "as-arranged", PublicationNumbering: "reverse-numbered", EmphasizeSelf: true,
	PublicationTitleStyle: "italic", SkillsLayout: "inline", CollapsedSections: "expand", SectionNotes: "print",
}

// StyleFor is a view's style record, or the default style under the view's key.
func StyleFor(s *domain.Style, viewKey string) domain.Style {
	if s != nil {
		return *s
	}
	out := DefaultStyle
	out.Key, out.View = viewKey+"-style", viewKey
	return out
}

// Typeface is one face on offer: its LaTeX packages and its nearest screen equivalent (for the UI's
// paper preview). All ship with TeX Live and work in every engine.
type Typeface struct {
	Label string
	Pkg   []string
	Sans  bool
	CSS   string
}

var Typefaces = map[string]Typeface{
	"latin-modern": {"Latin Modern", []string{"lmodern"}, false, `"Latin Modern Roman", "Computer Modern", Georgia, serif`},
	"palatino":     {"Palatino", []string{"tgpagella", "tgheros"}, false, `"TeX Gyre Pagella", Palatino, "Palatino Linotype", "Book Antiqua", Georgia, serif`},
	"times":        {"Times", []string{"tgtermes", "tgheros"}, false, `"TeX Gyre Termes", "Times New Roman", Times, serif`},
	"charter":      {"Charter", []string{"XCharter", "tgheros"}, false, `"XCharter", Charter, "Bitstream Charter", Georgia, serif`},
	"libertine":    {"Libertine", []string{"libertine"}, false, `"Linux Libertine O", "Libertinus Serif", "Linux Libertine", Georgia, serif`},
	"source-sans":  {"Source Sans", []string{"[default]sourcesanspro"}, true, `"Source Sans 3", "Source Sans Pro", ui-sans-serif, system-ui, sans-serif`},
	"helvetica":    {"Helvetica", []string{"tgheros"}, true, `"TeX Gyre Heros", Helvetica, Arial, ui-sans-serif, sans-serif`},
}

// Density is the vertical rhythm, in TeX lengths.
type Density struct{ Entry, Section, SectionAfter, Band, Stretch string }

var densities = map[string]Density{
	"compact": {"3.5pt", "9pt", "3pt", "13pt", "0.97"},
	"normal":  {"6pt", "14pt", "5pt", "20pt", "1.02"},
	"airy":    {"9.5pt", "20pt", "8pt", "28pt", "1.09"},
}

var nameSizes = map[string]string{"modest": `\Large`, "large": `\huge`, "display": `\Huge`}

func fontPackages(s domain.Style) []string {
	face := Typefaces[s.Typeface]
	var lines []string
	for _, name := range face.Pkg {
		opt := ""
		if strings.HasPrefix(name, "[") {
			end := strings.Index(name, "]")
			opt, name = name[:end+1], name[end+1:]
		}
		lines = append(lines, `\usepackage`+opt+"{"+name+"}")
	}
	if face.Sans && s.Typeface != "source-sans" {
		// sourcesanspro's `default` option does this for itself.
		lines = append(lines, `\renewcommand*\familydefault{\sfdefault}`)
	}
	return lines
}

func headFont(s domain.Style) string {
	switch s.HeadingTypeface {
	case "sans":
		return `\sffamily`
	case "serif":
		return `\rmfamily`
	}
	if Typefaces[s.Typeface].Sans {
		return `\sffamily`
	}
	return `\rmfamily`
}

func caseMacro(name, mode string) string {
	switch mode {
	case "smallcaps":
		return `\newcommand{\` + name + `}[1]{\textsc{\MakeLowercase{#1}}}`
	case "uppercase":
		return `\newcommand{\` + name + `}[1]{\MakeUppercase{#1}}`
	}
	return `\newcommand{\` + name + `}[1]{#1}`
}

func titleMacro(s domain.Style) string {
	switch s.EntryTitleStyle {
	case "bold":
		return `\newcommand{\cvtitle}[1]{\textbf{#1}}`
	case "smallcaps":
		return `\newcommand{\cvtitle}[1]{\textsc{#1}}`
	case "italic":
		return `\newcommand{\cvtitle}[1]{\textit{#1}}`
	}
	return `\newcommand{\cvtitle}[1]{#1}`
}

func sectionRule(s domain.Style) string {
	switch s.SectionRule {
	case "underline":
		return `\vspace{1.5pt}{\color{accent}\hrule height 1.2pt}`
	case "rule":
		return `\vspace{2.5pt}{\color{hairline}\hrule height 0.4pt}`
	}
	return ""
}

func bulletMacro(s domain.Style) string {
	// A margin column already marks where an entry begins; a bullet as well is one signal too many.
	if s.EntryLayout == "date-column" {
		return ""
	}
	switch s.EntryBullets {
	case "dot":
		return `{\color{accent}\raisebox{0.15ex}{\scriptsize$\bullet$}}\hspace{0.5em}`
	case "dash":
		return `{\color{accent}\textendash}\hspace{0.45em}`
	}
	return ""
}

func pubTitle(s domain.Style) string {
	switch s.PublicationTitleStyle {
	case "italic":
		return `\textit{#1}`
	case "quoted":
		return "``#1''"
	}
	return "#1"
}

func pageStyle(s domain.Style, fullName string, fancy bool) []string {
	if !fancy {
		ps := "empty"
		if s.PageNumbers == "plain" {
			ps = "plain"
		}
		return []string{`\pagestyle{` + ps + `}`, ""}
	}
	name := Tex(fullName)
	lines := []string{`\pagestyle{fancy}`, `\fancyhf{}`, `\renewcommand{\headrulewidth}{0pt}`, `\renewcommand{\footrulewidth}{0pt}`}
	switch s.PageNumbers {
	case "with-name":
		lines = append(lines, `\fancyfoot[L]{\cvfootfont `+name+`}`, `\fancyfoot[R]{\cvfootfont \thepage}`)
	case "plain":
		lines = append(lines, `\fancyfoot[C]{\cvfootfont \thepage}`)
	}
	if s.FooterNote != nil && *s.FooterNote != "" {
		// The note belongs to the document, not to every page of it.
		lines = append(lines, `\fancypagestyle{cvfirst}{%`,
			`  \fancyhf{}\renewcommand{\headrulewidth}{0pt}\renewcommand{\footrulewidth}{0pt}%`,
			`  \fancyfoot[C]{\cvfootfont `+Tex(*s.FooterNote)+`}%`, "}")
	}
	return append(lines, "")
}
