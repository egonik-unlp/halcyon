package projection_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"halcyon/internal/domain"
	"halcyon/internal/fixture"
	"halcyon/internal/projection"
)

func publicSet(t *testing.T, edits ...fixture.Edit) *projection.PublicSet {
	t.Helper()
	b := fixture.Build(t, nil, edits...)
	p, err := projection.PublicFrom(b)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func allJSON(t *testing.T, p *projection.PublicSet) []byte {
	var buf bytes.Buffer
	b, _ := json.Marshal(p.Databank)
	buf.Write(b)
	for _, v := range p.Views {
		b, _ := json.Marshal(v.Export)
		buf.Write(b)
	}
	return buf.Bytes()
}

func TestPrivateContactPoints(t *testing.T) {
	p := publicSet(t)
	if out := allJSON(t, p); bytes.Contains(out, []byte("555 0100")) || !bytes.Contains(out, []byte("ada@example.org")) {
		t.Fatal("the private phone reached public output (or the public email did not)")
	}
}

func TestPrivateClients(t *testing.T) {
	p := publicSet(t)
	out := allJSON(t, p)
	if bytes.Contains(out, []byte("Globex")) || bytes.Contains(out, []byte("364 sensors")) {
		t.Fatal("a private client's name or free text reached public output")
	}
	for _, c := range p.Databank.Contributions {
		if c.Key != "data-platform" {
			continue
		}
		if c.Client != nil || c.Summary != nil || c.Outcomes != nil || c.Evidence != nil || c.Bullet == nil || len(c.Technologies) == 0 {
			t.Fatalf("private-client contribution kept the wrong fields: %+v", c)
		}
	}
	// Its name in a published field fails the build, naming the contribution.
	b := fixture.Build(t, nil, fixture.SetField("contributions/data-platform/bullet.en", "Built Globex's platform."))
	_, err := projection.PublicFrom(b)
	var be *projection.BuildError
	if !errors.As(err, &be) || !strings.Contains(err.Error(), "contributions/data-platform/bullet.en") {
		t.Fatalf("leak did not fail the build: %v", err)
	}
}

func TestMissingTranslationFailsPublicBuild(t *testing.T) {
	b := fixture.Build(t, nil, fixture.SetField("positions/acme/role.es", nil))
	if _, err := projection.PublicFrom(b); err == nil || !strings.Contains(err.Error(), "role.es") {
		t.Fatalf("public build passed with a missing translation: %v", err)
	}
}

func TestDisclosureForRender(t *testing.T) {
	client := "Globex"
	full := domain.PublicContribution{Key: "k", Client: &client, ClientVisibility: "public", Methods: []string{"m"}, Technologies: []string{"t"},
		Summary: &domain.Bilingual{"en": "364 sensors", "es": "364 sensores"}}
	if got := projection.ForRender(full); got.Client == nil {
		t.Fatal("full disclosure lost the client")
	}
	anon := "anonymized"
	full.Disclosure = &anon
	if got := projection.ForRender(full); got.Client != nil || got.Summary == nil {
		t.Fatal("anonymized must drop the client and keep the rest")
	}
	generic := "generic-only"
	full.Disclosure = &generic
	got := projection.ForRender(full)
	if got.Client != nil || got.Summary != nil || len(got.Methods) != 0 || len(got.Technologies) != 0 {
		t.Fatalf("generic-only kept details: %+v", got)
	}
}

func TestAllowanceDoesNotSpread(t *testing.T) {
	b := fixture.Build(t, nil)
	a := projection.Allowances{"app-a": {"globex"}}
	letter := "At Globex I built a sensor platform."
	if got := projection.UnallowedClients(letter, b.Data, a, "app-a"); len(got) != 0 {
		t.Fatalf("allowed client flagged for A: %v", got)
	}
	if got := projection.UnallowedClients(letter, b.Data, a, "app-b"); len(got) != 1 || got[0] != "Globex" {
		t.Fatalf("allowance spread to B: %v", got)
	}
}

func TestViewsArrangeRecordsStay(t *testing.T) {
	// Hiding a project on the industry CV.
	p := publicSet(t, fixture.SetField("sections/projects/exclude", []any{"nimbus"}))
	keys := func(view string) []string {
		for _, v := range p.Views {
			if v.Key == view {
				var out []string
				for _, pr := range v.Export.Projects {
					out = append(out, pr.Key)
				}
				return out
			}
		}
		return nil
	}
	if got := keys("industry"); len(got) != 1 || got[0] != "halo" {
		t.Fatalf("industry projects: %v", got)
	}
	if got := keys("academic"); len(got) != 2 {
		t.Fatalf("academic lost a project: %v", got)
	}
	if len(p.Databank.Projects) != 2 {
		t.Fatal("databank lost a project")
	}
	if p.DefaultView != "industry" || p.Default().View.Key != "industry" {
		t.Fatalf("default view %q", p.DefaultView)
	}
}

func TestContributionsFollowIncludeOrder(t *testing.T) {
	p := publicSet(t, fixture.SetField("sections/experience/include", []any{"initech", "acme", "data-platform", "search-tool"}))
	ind := p.Views[0].Export
	if ind.Positions[0].Key != "initech" || ind.Positions[1].Key != "acme" {
		t.Fatalf("positions order: %v, %v", ind.Positions[0].Key, ind.Positions[1].Key)
	}
	if len(ind.Contributions) != 2 || ind.Contributions[0].Key != "data-platform" {
		t.Fatalf("contributions: %+v", ind.Contributions)
	}
	// A contribution whose position the view does not show is dropped.
	p = publicSet(t, fixture.SetField("sections/experience/include", []any{"initech", "search-tool"}))
	if n := len(p.Views[0].Export.Contributions); n != 0 {
		t.Fatalf("orphan contribution kept: %d", n)
	}
}
