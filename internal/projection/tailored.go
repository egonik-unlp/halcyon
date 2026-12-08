package projection

import (
	"fmt"
	"strings"

	"halcyon/internal/domain"
	"halcyon/internal/views"
)

// TailoredRequest is one tailored CV to project (design D17).
type TailoredRequest struct {
	BaseView    string // the view whose style and masthead it takes; "" is the default view
	Key         string // the derived view's key, e.g. "cv.en"
	Selection   *domain.Selection
	Style       *domain.Style // overrides the base view's style when set
	Application string        // whose client allowances apply to an adjusted summary
	Allowances  Allowances
}

// Tailored projects a tailored CV over the public databank, so private contact points, private
// clients and disclosure-limited fields are already gone. private is the full databank, used only to
// check an adjusted summary for private client names; it never reaches the output.
func Tailored(p *PublicSet, private *domain.CV, req TailoredRequest) (*domain.ViewExport, []views.Problem) {
	if req.Selection == nil {
		return nil, []views.Problem{{Rule: "selection-invalid", Message: "no selection"}}
	}
	base := req.BaseView
	if base == "" {
		if d := p.Default(); d != nil {
			base = d.View.Key
		}
	}
	data := domain.ToGeneric(p.Databank).(map[string]any)
	derived, problems := views.Tailored(data, base, req.Key, req.Selection, p.Languages)
	if s := req.Selection.Summary; s != nil && s.Text != "" && private != nil {
		for _, n := range UnallowedClients(s.Text, private, req.Allowances, req.Application) {
			problems = append(problems, views.Problem{Rule: "private-client",
				Message: fmt.Sprintf("the summary names private client %q without an allowance for this application", n)})
		}
	}
	if len(problems) > 0 {
		return nil, problems
	}
	if req.Style != nil {
		st := domain.ToGeneric(req.Style).(map[string]any)
		st["view"] = req.Key
		derived["style"] = st
	}
	v, issues := domain.Decode[domain.ViewExport](derived, p.Languages)
	if len(issues) > 0 {
		return nil, []views.Problem{{Rule: "selection-invalid", Message: "the derived view does not satisfy the view schema: " + strings.Join(issueLines(issues), "; ")}}
	}
	views.GroupSupervision(v, req.Selection.Lang)
	return v, nil
}
