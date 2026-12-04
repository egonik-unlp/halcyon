package projection_test

import (
	"slices"
	"strings"
	"testing"

	"halcyon/internal/domain"
	"halcyon/internal/fixture"
	"halcyon/internal/projection"
	"halcyon/internal/render"
	"halcyon/internal/views"
)

func tailored(t *testing.T, sel string, req projection.TailoredRequest) (*domain.ViewExport, []views.Problem) {
	t.Helper()
	b := fixture.Build(t, nil)
	p, err := projection.PublicFrom(b)
	if err != nil {
		t.Fatal(err)
	}
	s, err := views.ParseSelection([]byte(sel))
	if err != nil {
		t.Fatal(err)
	}
	req.Selection = s
	if req.Key == "" {
		req.Key = "cv.en"
	}
	return projection.Tailored(p, b.Data, req)
}

func rules(ps []views.Problem) []string {
	var out []string
	for _, p := range ps {
		out = append(out, p.Rule)
	}
	return out
}

func TestTailoredShowsOnlyTheSelectionInOrder(t *testing.T) {
	v, ps := tailored(t, `{"lang":"en","sections":[
		{"section":"experience","items":[{"key":"positions/initech"},{"key":"positions/acme","contributions":["contributions/data-platform","contributions/search-tool"]}]},
		{"section":"projects","items":[{"key":"projects/nimbus"}]}]}`, projection.TailoredRequest{BaseView: "industry"})
	if len(ps) > 0 {
		t.Fatal(ps)
	}
	var positions, contributions []string
	for _, p := range v.Positions {
		positions = append(positions, p.Key)
	}
	for _, c := range v.Contributions {
		contributions = append(contributions, c.Key)
	}
	if !slices.Equal(positions, []string{"initech", "acme"}) || !slices.Equal(contributions, []string{"data-platform", "search-tool"}) {
		t.Fatalf("positions %v, contributions %v", positions, contributions)
	}
	if len(v.Projects) != 1 || v.Projects[0].Key != "nimbus" {
		t.Fatalf("projects %+v", v.Projects)
	}
	// The base view's style (and so its preamble).
	base, _ := tailored(t, `{"lang":"en","sections":[{"section":"projects","items":[{"key":"projects/halo"}]}]}`, projection.TailoredRequest{BaseView: "industry"})
	pub, _ := projection.PublicFrom(fixture.Build(t, nil))
	industry := pub.Views[slices.IndexFunc(pub.Views, func(v projection.View) bool { return v.Key == "industry" })].Export
	a, _ := render.View(base, "en")
	b, _ := render.View(industry, "en")
	pre := func(s string) string { return s[:strings.Index(s, `\begin{document}`)] }
	if strings.ReplaceAll(pre(a), "cv.en", "industry") != pre(b) {
		t.Fatal("a tailored CV's preamble differs from its base view's")
	}
	// Private clients stay out: the private-client contribution prints its bullet only.
	tex, err := render.View(v, "en")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(tex, "Globex") || strings.Contains(tex, "364") || strings.Contains(tex, "555 0100") {
		t.Fatal("private detail reached a tailored CV")
	}
	if !strings.Contains(tex, "Built a sensor data platform.") || strings.Contains(tex, "Halo") {
		t.Fatal("the tailored CV does not show exactly the selection")
	}
}

func TestTailoredProblems(t *testing.T) {
	for _, c := range []struct{ sel, rule string }{
		{`{"lang":"en","sections":[{"section":"x","items":[{"key":"positions/nope"}]}]}`, "key-unknown"},
		{`{"lang":"en","sections":[{"section":"x","items":[{"key":"contact/email"}]}]}`, "collection-not-allowed"},
		{`{"lang":"en","sections":[{"section":"x","items":[{"key":"positions/initech","contributions":["contributions/search-tool"]}]}]}`, "contribution-not-of-position"},
		{`{"lang":"en","sections":[{"section":"a","items":[{"key":"projects/halo"}]},{"section":"b","items":[{"key":"projects/nimbus"}]}]}`, "selection-invalid"},
		{`{"lang":"en","summary":{"text":"Engineer who ships Kubernetes.","cite":["positions/acme"]},"sections":[{"section":"x","items":[{"key":"projects/halo"}]}]}`, "summary-new-fact"},
		{`{"lang":"en","summary":{"text":"Built the platform for Globex.","cite":["positions/acme"]},"sections":[{"section":"x","items":[{"key":"projects/halo"}]}]}`, "private-client"},
	} {
		_, ps := tailored(t, c.sel, projection.TailoredRequest{BaseView: "industry", Application: "app-a"})
		if !slices.Contains(rules(ps), c.rule) {
			t.Errorf("%s: want %s, got %v", c.sel, c.rule, ps)
		}
	}
	// The invented term is named.
	_, ps := tailored(t, `{"lang":"en","summary":{"text":"Engineer who ships Kubernetes.","cite":["positions/acme"]},"sections":[{"section":"x","items":[{"key":"projects/halo"}]}]}`, projection.TailoredRequest{})
	if len(ps) == 0 || !strings.Contains(strings.ToLower(ps[0].Message), "kubernetes") {
		t.Fatalf("summary-new-fact should name the term: %v", ps)
	}
	// A cited, supported summary passes; an allowance lets this application name the client.
	if _, ps := tailored(t, `{"lang":"en","summary":{"text":"Go engineer at Acme.","cite":["positions/acme"]},"sections":[{"section":"x","items":[{"key":"projects/halo"}]}]}`, projection.TailoredRequest{}); len(ps) > 0 {
		t.Fatal(ps)
	}
	_, ps = tailored(t, `{"lang":"en","summary":{"text":"Built the platform for Globex.","cite":["positions/acme"]},"sections":[{"section":"x","items":[{"key":"projects/halo"}]}]}`,
		projection.TailoredRequest{Application: "app-a", Allowances: projection.Allowances{"app-a": {"Globex"}}})
	if slices.Contains(rules(ps), "private-client") {
		t.Fatal("an allowed client was refused")
	}
	if _, err := views.ParseSelection([]byte(`{"lang":"en","sections":[],"extra":1}`)); err == nil {
		t.Fatal("unknown members must be refused")
	}
}
