package fixture_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "halcyon/internal/batch" // registers `halcyon batch`, as the binary and the MCP server do
	"halcyon/internal/cli"
	"halcyon/internal/render"
	"halcyon/internal/store"
)

// The persona (internal/fixture/persona/) is someone halcyon was not written for: English only, no
// publications, another country, other job sites. This walks the sequence /onboard takes her through,
// with the same documents a manual run uses (design O10).
func TestPersonaOnboarding(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".halcyon"), 0o755); err != nil {
		t.Fatal(err)
	}
	persona := func(name string) string {
		p, err := filepath.Abs(filepath.Join("persona", name))
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	run := func(args ...string) []byte {
		t.Helper()
		out, errb, code := cli.Exec(context.Background(), root, store.ActorMCP, args, nil)
		if code != 0 {
			t.Fatalf("halcyon %s: exit %d\n%s%s", strings.Join(args, " "), code, out, errb)
		}
		return out
	}
	report := func() (r struct {
		Valid  bool `json:"valid"`
		Issues []struct {
			Path string `json:"path"`
		} `json:"issues"`
	}) {
		t.Helper()
		if err := json.Unmarshal(run("report"), &r); err != nil {
			t.Fatal(err)
		}
		return r
	}

	// 1–2. A new store; the first rung is the languages, the only issue until they are set.
	run("init")
	if r := report(); r.Valid || len(r.Issues) == 0 || r.Issues[0].Path != "languages" {
		t.Fatalf("a new store should first ask for its languages: %+v", r)
	}
	run("config", "languages", "en")
	run("config", "owner.name", "Tamsin")

	// 3. Her documents, then the proposals drawn from them, accepted in order. The first is accepted
	// over a databank that does not validate yet.
	run("ingest", persona("cv.md"), "--kind", "note", "--authorship", "self", "--lang", "en", "--label", "CV")
	run("ingest", persona("interview-1.md"), "--kind", store.KindInterview, "--authorship", "self", "--lang", "en",
		"--label", "Onboarding interview, session 1")
	for _, f := range []string{"01-cv.json", "02-interview.json", "03-views.json"} {
		var p struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(run("proposals", "propose", persona("proposals/"+f), "--origin", "onboard"), &p); err != nil {
			t.Fatal(err)
		}
		run("proposals", "accept", p.ID)
	}

	// 4. The databank validates, with no question left open.
	if r := report(); !r.Valid {
		t.Fatalf("the databank does not validate: %+v", r)
	}

	// 5. Her CV typesets, in English, on its view; compiled when a TeX engine is installed.
	pdfArgs := []string{"pdf", "--view", "main", "--out", filepath.Join(root, "out", "latex")}
	if len(render.Available()) == 0 {
		pdfArgs = append(pdfArgs, "--no-compile")
	}
	var typeset []struct {
		Tex string `json:"tex"`
		OK  bool   `json:"ok"`
		Log string `json:"log"`
	}
	if err := json.Unmarshal(run(pdfArgs...), &typeset); err != nil {
		t.Fatal(err)
	}
	if len(typeset) != 1 || (len(render.Available()) > 0 && !typeset[0].OK) {
		t.Fatalf("her CV does not typeset: %+v", typeset)
	}
	tex, err := os.ReadFile(typeset[0].Tex)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Tamsin Okafor", "Kererū Payments", "pg-tidy", "english"} {
		if !strings.Contains(string(tex), want) {
			t.Errorf("the CV lacks %q", want)
		}
	}
	if strings.Contains(string(tex), "spanish") {
		t.Error("an English-only CV loads Spanish")
	}

	// 6. Her targets and search profile, then the fit gate on a posting she would want.
	run("page", "set", "profile/targets", "--file", persona("targets.md"))
	run("page", "set", "profile/search", "--file", persona("search.md"))
	var fit struct {
		Flags   []any  `json:"flags"`
		FitNote string `json:"fitNote"`
	}
	if err := json.Unmarshal(run("search", "fit", "--role", "Senior Backend Engineer", "--company", "Tōtara Logistics",
		"--location", "Wellington", "--mode", "hybrid", "--text-file", persona("posting.md")), &fit); err != nil {
		t.Fatal(err)
	}
	if len(fit.Flags) != 0 {
		t.Fatalf("the posting she wants is flagged: %+v", fit)
	}

	// 7. Her voice is compiled from what she wrote: the interview's answers, never its questions.
	evidence := string(run("batch", "context", "voice-compile"))
	if strings.Contains(evidence, "What do you do in your current job") || strings.Contains(evidence, "proudest") {
		t.Error("the interview questions reached the voice evidence")
	}
	if !strings.Contains(evidence, "I look after settlement") {
		t.Error("her answers are missing from the voice evidence")
	}
}
