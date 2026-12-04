// Package words compares texts the way the consistency checks do: accent- and punctuation-free words,
// runs of words (shingles), and the tokens that make a phrase specific rather than descriptive.
package words

import (
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

var (
	possessiveRe = regexp.MustCompile(`'s\b`)
	nonWordRe    = regexp.MustCompile(`[^a-z0-9]+`)
	sentenceRe   = regexp.MustCompile(`[.!?;:()\n]+`)
	digitRe      = regexp.MustCompile(`\d`)
)

// Normalize: lower-case words without accents or punctuation, space-joined and space-padded.
func Normalize(text string) string {
	d := norm.NFKD.String(text)
	var b strings.Builder
	for _, r := range d {
		if r >= 0x300 && r <= 0x36f {
			continue
		}
		b.WriteRune(r)
	}
	s := strings.ToLower(b.String())
	s = possessiveRe.ReplaceAllString(s, "")
	s = nonWordRe.ReplaceAllString(s, " ")
	return " " + strings.TrimSpace(s) + " "
}

// Shingles are every run of n consecutive words, in order of first appearance.
func Shingles(text string, n int) []string {
	words := strings.Fields(Normalize(text))
	var out []string
	seen := map[string]bool{}
	for i := 0; i+n <= len(words); i++ {
		s := strings.Join(words[i:i+n], " ")
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// SpecificTokens are the tokens that make a phrase specific rather than descriptive: anything with a digit, and words
// capitalised mid-sentence (proper nouns, acronyms).
func SpecificTokens(text string) map[string]bool {
	out := map[string]bool{}
	for _, sentence := range sentenceRe.Split(text, -1) {
		tokens := strings.FieldsFunc(sentence, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
		for i, tok := range tokens {
			first := []rune(tok)[0]
			if digitRe.MatchString(tok) || (i > 0 && unicode.IsUpper(first)) {
				out[strings.TrimSpace(Normalize(tok))] = true
			}
		}
	}
	return out
}
