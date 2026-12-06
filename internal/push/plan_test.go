package push

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"halcyon/internal/fixture"
	"halcyon/internal/projection"
)

func bigDashboard(n int) *projection.Dashboard {
	d := &projection.Dashboard{Stages: map[string]int{}, EventTypes: []string{}, Candidates: []projection.DashCandidate{},
		Sweep: projection.DashSweep{Pending: []projection.DashMatch{}, LastSwept: map[string]string{}}}
	for i := range n {
		posting := strings.Repeat(fmt.Sprintf("posting %d ", i), 300) // ~3.5 KB each
		d.Applications = append(d.Applications, projection.DashApplication{
			ID: fmt.Sprintf("2026-11-%02d-co%d", i%28+1, i), Company: fmt.Sprintf("Co %d", i), Posting: &posting,
			Events: []projection.DashEvent{}, Letters: map[string]projection.DashLetter{}, CV: map[string]projection.DashCV{},
			Emails: []projection.DashEmail{}, Files: map[string]projection.FileRef{},
		})
	}
	return d
}

// A store too big for one request is cut into parts under the Worker's ceiling that hold every
// application once; the same dashboard makes the same parts, and changing one application changes one.
func TestCutKeepsPartsSmallAndStable(t *testing.T) {
	d := bigDashboard(400)
	p, err := makePlan(d)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.manifest.Applications) < 8 {
		t.Errorf("%d parts for ~1.4 MB", len(p.manifest.Applications))
	}
	seen := map[string]bool{}
	for _, pt := range p.parts {
		if len(pt.Body) > MaxPart {
			t.Errorf("part of %d bytes", len(pt.Body))
		}
		var items []projection.DashApplication
		if err := json.Unmarshal(pt.Body, &items); err != nil || len(items) == 0 {
			t.Fatalf("part %s: %v", pt.SHA, err)
		}
		for _, a := range items {
			if seen[a.ID] || p.manifest.AppParts[a.ID] != pt.SHA {
				t.Errorf("%s: seen twice, or appParts says %s", a.ID, p.manifest.AppParts[a.ID])
			}
			seen[a.ID] = true
		}
	}
	if len(seen) != 400 {
		t.Errorf("%d applications in the parts", len(seen))
	}

	again, _ := makePlan(bigDashboard(400))
	if strings.Join(again.manifest.Applications, ",") != strings.Join(p.manifest.Applications, ",") || again.headKey != p.headKey {
		t.Error("the same dashboard made different parts")
	}

	one := bigDashboard(400)
	co := "Changed Co"
	one.Applications[123].Company = co
	changedPlan, _ := makePlan(one)
	diff := 0
	for i := range p.manifest.Applications {
		if changedPlan.manifest.Applications[i] != p.manifest.Applications[i] {
			diff++
		}
	}
	if diff != 1 {
		t.Errorf("one application changed %d parts", diff)
	}

	// generatedAt alone does not count as a change.
	later := bigDashboard(400)
	later.GeneratedAt = "2027-01-01T00:00:00.000Z"
	if lp, _ := makePlan(later); lp.headKey != p.headKey {
		t.Error("a new generatedAt changed the head key")
	}
}

func TestCutRefusesAnItemOverTheCeiling(t *testing.T) {
	d := bigDashboard(1)
	huge := strings.Repeat("x", MaxPart)
	d.Applications[0].Posting = &huge
	if _, err := makePlan(d); err == nil || !strings.Contains(err.Error(), "at most 1024 KiB") {
		t.Errorf("got %v", err)
	}
}

// pushSample is what the companion's tests replay (companion/test/contract.test.ts): the files, parts
// and manifest a push of fixture.DashboardStore sends, and the dashboard it must then serve.
type pushSample struct {
	Files []struct {
		SHA256 string `json:"sha256"`
		Type   string `json:"type"`
		Base64 string `json:"base64"`
	} `json:"files"`
	Parts []struct {
		Of     string `json:"of"`
		SHA256 string `json:"sha256"`
		Body   string `json:"body"`
	} `json:"parts"`
	Manifest  manifest              `json:"manifest"`
	Dashboard *projection.Dashboard `json:"dashboard"`
}

var sampleFile = filepath.Join("..", "..", "companion", "schema", "push.sample.json")

// The sample is current with this package: change how a push is cut and this fails until `make schema`
// writes it again, and the companion's tests then replay the new one.
func TestPushSampleIsCurrent(t *testing.T) {
	s, _ := fixture.DashboardStore(t, t.TempDir())
	src := projection.Companion{Store: s}
	d, err := src.Dashboard(fixture.Now)
	if err != nil {
		t.Fatal(err)
	}
	p, err := makePlan(d)
	if err != nil {
		t.Fatal(err)
	}
	var out pushSample
	for _, sha := range sortedKeys(p.files) {
		b, err := src.File(p.files[sha])
		if err != nil {
			t.Fatal(err)
		}
		out.Files = append(out.Files, struct {
			SHA256 string `json:"sha256"`
			Type   string `json:"type"`
			Base64 string `json:"base64"`
		}{sha, p.files[sha].Type, base64.StdEncoding.EncodeToString(b)})
	}
	for _, pt := range p.parts {
		out.Parts = append(out.Parts, struct {
			Of     string `json:"of"`
			SHA256 string `json:"sha256"`
			Body   string `json:"body"`
		}{pt.Kind, pt.SHA, string(pt.Body)})
	}
	out.Manifest, out.Dashboard = p.manifest, d
	got, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	if os.Getenv("HALCYON_UPDATE_SCHEMA") == "1" {
		if err := os.WriteFile(sampleFile, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(sampleFile)
	if err != nil {
		t.Fatalf("%v (run `make schema`)", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s is out of date with how a push is cut: run `make schema`", sampleFile)
	}
}
