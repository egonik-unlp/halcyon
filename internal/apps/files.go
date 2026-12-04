package apps

import (
	"fmt"
	"regexp"
	"strings"

	"golang.org/x/text/unicode/norm"

	"halcyon/internal/store"
)

// Upload is one file to hand to a form, under a clean name (design D18).
type Upload struct {
	Name     string `json:"name"`
	Document string `json:"document"`
	Artifact string `json:"artifact"`
}

var nonWord = regexp.MustCompile(`[^A-Za-z0-9]+`)

// CleanName keeps letters and digits, drops accents and joins words with dashes: "Mercado Libre" →
// "Mercado-Libre", "Ñandú S.A." → "Nandu-S-A".
func CleanName(s string) string {
	s = marksRe.ReplaceAllString(norm.NFKD.String(s), "")
	return strings.Trim(nonWord.ReplaceAllString(s, "-"), "-")
}

// Uploads lists the PDFs of an application's tailored CVs and letters under the names a recruiter
// sees: <Full-Name>-CV-<Company>.pdf and <Full-Name>-Cover-Letter-<Company>.pdf, with the language
// added when there is more than one of a kind.
func Uploads(q store.Queryer, appID, fullName string) ([]Upload, error) {
	a, err := Get(q, appID)
	if err != nil {
		return nil, err
	}
	arts, err := Artifacts(q, appID)
	if err != nil {
		return nil, err
	}
	count := map[string]int{}
	for _, x := range arts {
		if x.PDFDocument != "" {
			count[x.Kind]++
		}
	}
	label := map[string]string{"cv": "CV", "letter": "Cover-Letter"}
	person, company := CleanName(fullName), CleanName(a.Company)
	if person == "" {
		return nil, fmt.Errorf("no name for the files: the databank's profile has no full name")
	}
	out := []Upload{}
	for _, x := range arts {
		l, ok := label[x.Kind]
		if !ok || x.PDFDocument == "" {
			continue
		}
		name := person + "-" + l + "-" + company
		if count[x.Kind] > 1 {
			name += "-" + strings.ToUpper(x.Lang)
		}
		out = append(out, Upload{Name: name + ".pdf", Document: x.PDFDocument, Artifact: x.ID})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s has no rendered CV or letter yet (render with `halcyon cv render --artifact … --record`)", appID)
	}
	return out, nil
}
