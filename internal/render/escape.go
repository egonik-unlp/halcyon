// Package render typesets views, tailored CVs and letters as LaTeX, and compiles them when a TeX
// engine is at hand (design D5). It receives its data only from internal/projection (D13).
package render

import "strings"

var specials = map[rune]string{
	'\\': `\textbackslash{}`, '{': `\{`, '}': `\}`, '$': `\$`, '&': `\&`, '%': `\%`, '#': `\#`,
	'_': `\_`, '^': `\^{}`, '~': `\textasciitilde{}`, '<': `\textless{}`, '>': `\textgreater{}`, '|': `\textbar{}`,
}

// namedGlyphs are spelled out rather than passed through: Greek letters and arrows are a compile
// error under pdfTeX, and typographic punctuation renders as the wrong letter under a Unicode engine
// driving a T1 font. The named commands are right in every engine and every face on offer.
var namedGlyphs = map[rune]string{
	'·': `\textperiodcentered{}`, '–': `\textendash{}`, '—': `\textemdash{}`, '…': `\ldots{}`,
	'“': "``", '”': "''", '‘': "`", '’': "'", '«': `\guillemotleft{}`, '»': `\guillemotright{}`,
	'°': `\textdegree{}`, '±': `$\pm$`, '×': `$\times$`, '≈': `$\approx$`, '≤': `$\leq$`, '≥': `$\geq$`,
	'→': `$\rightarrow$`, '⇌': `$\rightleftharpoons$`,
	'α': `$\alpha$`, 'β': `$\beta$`, 'γ': `$\gamma$`, 'δ': `$\delta$`, 'ε': `$\varepsilon$`, 'λ': `$\lambda$`,
	'μ': `$\mu$`, 'π': `$\pi$`, 'σ': `$\sigma$`, 'ω': `$\omega$`, 'Δ': `$\Delta$`, 'Ω': `$\Omega$`,
	'″': "''", '′': "'", ' ': "~",
	// Polish, as in Skłodowska: the T1 Helvetica has no precomposed glyph.
	'ł': `{\l}`, 'Ł': `{\L}`,
}

// Tex makes one string safe to drop into a LaTeX body.
func Tex(s string) string {
	var b strings.Builder
	for _, r := range s {
		if v, ok := specials[r]; ok {
			b.WriteString(v)
		} else if v, ok := namedGlyphs[r]; ok {
			b.WriteString(v)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}
