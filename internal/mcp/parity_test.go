package mcp_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"halcyon/internal/cli"
)

// MCP ↔ CLI parity (agent-interface, "CLI parity"): every tool answers what its CLI equivalent prints
// with --json. The CLI side is written out by hand here, so a mistake in the tool table (a flag
// renamed, a positional out of order, a list joined wrong) shows up as a difference.

const sectorHints = `{"id": "sector", "label": "Sector experience", "inbox": {"received": "2026-12-03", "from": "letter run", "status": "pending", "questions": []},
 "whyNotOnCv": "A description of sectors, not a record.",
 "hints": [{"key": "health", "fact": "Built data tools for a health client.", "canSay": "worked on health data products",
   "mustNotSay": ["Globex"], "mustNotImply": ["that he is a clinician"], "fitsWhen": ["health postings"], "confidence": "confirmed", "evidence": ["chat"]}]}`

const talkProposal = `{"id": "talk-2026", "label": "A talk on tracing", "document": "conversation", "lang": "en", "priority": 0.5,
  "inbox": {"questions": ["Which year?"], "schemaGaps": ["no field for the venue"]},
  "records": [{"collection": "projects", "key": "lumen", "fields": {"name": "Lumen", "summary": {"en": "A talk demo.", "es": "Una demo."},
  "repository": "https://example.org/lumen", "languages": ["Go"], "role": "creator", "status": "active"}}]}`

const postings = `[{"site": "linkedin", "url": "https://www.linkedin.com/jobs/view/42/", "company": "Hooli", "role": "Data Engineer", "fitNote": "no flags", "workMode": "remote"},
 {"site": "getonbrd", "url": "https://getonbrd.com/jobs/initech-be", "company": "Initech", "role": "Backend Engineer", "fitNote": "no flags", "workMode": "hybrid"}]`

// seeded is a repository with something in every corner the read tools look at.
type seeded struct {
	root, app, doc, proposal string
}

func seed(t *testing.T) seeded {
	t.Helper()
	root := repo(t)
	in := filepath.Join(root, "in")
	must(t, os.MkdirAll(in, 0o755))
	for name, body := range map[string]string{"sector.json": sectorHints, "talk.json": talkProposal, "postings.json": postings,
		"letter.md": "Dear Acme team,\n\nThe role matches the posting.\n", "posting.txt": "Acme builds rockets. Data Engineer, remote.",
		"search.md": "# Search\n\n## Sources\n\n1. LinkedIn: data engineer, remote.\n"} {
		must(t, os.WriteFile(filepath.Join(in, name), []byte(body), 0o644))
	}
	run := func(args ...string) []byte {
		t.Helper()
		out, errb, code := cli.Exec(context.Background(), root, "", args, nil)
		if code != 0 {
			t.Fatalf("seed %v: %s %s", args, out, errb)
		}
		return out
	}
	var created struct {
		Application struct {
			ID string `json:"id"`
		} `json:"application"`
	}
	must(t, json.Unmarshal(run("app", "new", "--company", "Acme", "--role", "Data Engineer", "--posting", filepath.Join(in, "posting.txt")), &created))
	run("app", "letter", created.Application.ID, "en", "--file", filepath.Join(in, "letter.md"))
	run("cand", "add", "--file", filepath.Join(in, "postings.json"))
	run("hints", "propose", filepath.Join(in, "sector.json"))
	var prop struct {
		ID string `json:"id"`
	}
	must(t, json.Unmarshal(run("proposals", "propose", filepath.Join(in, "talk.json"), "--origin", "a conversation"), &prop))
	run("page", "set", "profile/search", "--file", filepath.Join(in, "search.md"))
	run("search", "answers", "add", "--question", "Notice period", "--answer", "Immediately", "--agreed", "2026-12-03", "--context", "Acme form")
	var docs []struct {
		ID string `json:"id"`
	}
	must(t, json.Unmarshal(run("doc", "list"), &docs))
	if prop.ID == "" || len(docs) == 0 {
		t.Fatalf("seed: proposal %q, %d documents", prop.ID, len(docs))
	}
	return seeded{root: root, app: created.Application.ID, doc: docs[0].ID, proposal: prop.ID}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

type parityCase struct {
	tool  string
	args  map[string]any
	cli   []string
	stdin string
}

// viaCLI runs `halcyon --json --root ROOT argv…` through the real entry point.
func viaCLI(root string, c parityCase) (parts []string, failed bool) {
	var out, errb bytes.Buffer
	code := cli.Main(append([]string{"--json", "--root", root}, c.cli...), &out, &errb, strings.NewReader(c.stdin))
	if out.Len() > 0 {
		parts = append(parts, out.String())
	}
	if code != 0 {
		if msg := strings.TrimSpace(errb.String()); msg != "" {
			parts = append(parts, msg)
		}
	}
	return parts, code != 0
}

func viaMCP(t *testing.T, cs *sdk.ClientSession, c parityCase) (parts []string, failed bool) {
	t.Helper()
	r, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: c.tool, Arguments: c.args})
	if err != nil {
		t.Fatalf("%s: %v", c.tool, err)
	}
	for _, x := range r.Content {
		if s := x.(*sdk.TextContent).Text; s != "" {
			parts = append(parts, s)
		}
	}
	return parts, r.IsError
}

func TestReadToolsMatchTheCLI(t *testing.T) {
	s := seed(t)
	cs := client(t, s.root)
	cases := []parityCase{
		{tool: "status", args: map[string]any{}, cli: []string{"status"}},
		{tool: "status", args: map[string]any{"recent": 3, "all": true}, cli: []string{"status", "--recent", "3", "--all"}},
		{tool: "revision", cli: []string{"revision"}},
		{tool: "config", cli: []string{"config"}},
		{tool: "config", args: map[string]any{"key": "gmail.since"}, cli: []string{"config", "gmail.since"}},
		{tool: "log", args: map[string]any{"since": "7d"}, cli: []string{"log", "--since", "7d"}},
		// The spec scenario: the tool that lists open questions and `report --json`.
		{tool: "report", cli: []string{"report"}},
		{tool: "report", args: map[string]any{"drafts": true, "no_translations": true, "only": "projects"}, cli: []string{"report", "--drafts", "--no-translations", "--only", "projects"}},
		{tool: "lint", cli: []string{"lint"}},
		{tool: "batch_runs", cli: []string{"batch", "runs"}},
		{tool: "voice_compile_context", cli: []string{"batch", "context", "voice-compile"}},
		{tool: "batch_runs", args: map[string]any{"job": "voice-compile", "limit": 5}, cli: []string{"batch", "runs", "--job", "voice-compile", "--limit", "5"}},
		{tool: "batch_show", args: map[string]any{"run": "1"}, cli: []string{"batch", "show", "1"}},
		{tool: "lint", args: map[string]any{"only": "open-question"}, cli: []string{"lint", "--only", "open-question"}},
		{tool: "check", args: map[string]any{"application": s.app, "no_save": true}, cli: []string{"check", "--application", s.app, "--no-save"}},
		{tool: "check", args: map[string]any{"artifacts": []string{s.app + "/letter.en"}, "kind": "letter", "no_save": true}, cli: []string{"check", s.app + "/letter.en", "--kind", "letter", "--no-save"}},
		{tool: "doc_list", cli: []string{"doc", "list"}},
		{tool: "doc_list", args: map[string]any{"kind": "posting"}, cli: []string{"doc", "list", "--kind", "posting"}},
		{tool: "doc_show", args: map[string]any{"id": s.doc}, cli: []string{"doc", "show", s.doc}},
		{tool: "doc_cat", args: map[string]any{"id": s.doc}, cli: []string{"doc", "cat", s.doc}},
		{tool: "app_list", cli: []string{"app", "list"}},
		{tool: "app_list", args: map[string]any{"company": "Acme", "open": true}, cli: []string{"app", "list", "--company", "Acme", "--open"}},
		{tool: "app_show", args: map[string]any{"id": s.app}, cli: []string{"app", "show", s.app}},
		{tool: "app_show", args: map[string]any{"id": "nope"}, cli: []string{"app", "show", "nope"}},
		{tool: "app_gate", args: map[string]any{"id": s.app}, cli: []string{"app", "gate", s.app}},
		{tool: "cand_list", cli: []string{"cand", "list"}},
		{tool: "cand_list", args: map[string]any{"state": "new"}, cli: []string{"cand", "list", "--state", "new"}},
		{tool: "cand_show", args: map[string]any{"id": "hooli-data-engineer"}, cli: []string{"cand", "show", "hooli-data-engineer"}},
		{tool: "cand_reasons", cli: []string{"cand", "reasons"}},
		{tool: "search_fit", args: map[string]any{"role": "Data Engineer", "company": "Acme", "location": "Remote", "mode": "remote"},
			cli: []string{"search", "fit", "--role", "Data Engineer", "--company", "Acme", "--location", "Remote", "--mode", "remote"}},
		{tool: "search_targets", cli: []string{"search", "targets"}},
		{tool: "search_answers", cli: []string{"search", "answers", "list"}},
		{tool: "hints_list", cli: []string{"hints", "list"}},
		{tool: "hints_list", args: map[string]any{"all": true}, cli: []string{"hints", "list", "--all"}},
		{tool: "hints_show", args: map[string]any{"ref": "hint:sector#health"}, cli: []string{"hints", "show", "hint:sector#health"}},
		{tool: "proposals_list", cli: []string{"proposals", "list"}},
		{tool: "proposals_list", args: map[string]any{"all": true}, cli: []string{"proposals", "list", "--all"}},
		{tool: "proposals_list", args: map[string]any{"decided": true}, cli: []string{"proposals", "list", "--decided"}},
		{tool: "proposals_show", args: map[string]any{"id": s.proposal}, cli: []string{"proposals", "show", s.proposal}},
		{tool: "databank", cli: []string{"databank"}},
		{tool: "databank", args: map[string]any{"collections": true}, cli: []string{"databank", "--collections"}},
		{tool: "databank", args: map[string]any{"ref": "profile"}, cli: []string{"databank", "profile"}},
		{tool: "databank", args: map[string]any{"ref": "projects/nope"}, cli: []string{"databank", "projects/nope"}},
		{tool: "gmail_status", cli: []string{"gmail", "status"}},
		{tool: "gmail_registry", cli: []string{"gmail", "registry"}},
		{tool: "gmail_registry", args: map[string]any{"review": true}, cli: []string{"gmail", "registry", "--review"}},
		{tool: "sweep_list", cli: []string{"sweep", "list"}},
		{tool: "sweep_list", args: map[string]any{"disposition": "matched"}, cli: []string{"sweep", "list", "--disposition", "matched"}},
		{tool: "sweep_show", args: map[string]any{"key": "u/1:nope"}, cli: []string{"sweep", "show", "u/1:nope"}},
		{tool: "sweep_state", cli: []string{"sweep", "state"}},
		{tool: "page_list", cli: []string{"page", "list"}},
		{tool: "page_list", args: map[string]any{"kind": "profile"}, cli: []string{"page", "list", "--kind", "profile"}},
		{tool: "page_show", args: map[string]any{"slug": "profile/search"}, cli: []string{"page", "show", "profile/search"}},
		{tool: "voice_show", cli: []string{"voice", "show"}},
		{tool: "voice_show", args: map[string]any{"drafts": true}, cli: []string{"voice", "show", "--drafts"}},
	}
	tested := map[string]bool{}
	for _, c := range cases {
		if c.args == nil {
			c.args = map[string]any{}
		}
		want, wantFail := viaCLI(s.root, c)
		got, gotFail := viaMCP(t, cs, c)
		// Only a check's own time may differ: it is taken when the command runs.
		if !slices.Equal(normalize(got), normalize(want)) || gotFail != wantFail {
			t.Errorf("%s %v\n  mcp (error %v): %q\n  cli (error %v): %q", c.tool, c.args, gotFail, clip(got), wantFail, clip(want))
		}
		tested[c.tool] = true
	}
	// Every read-only tool is in the list above.
	res, err := cs.ListTools(context.Background(), nil)
	must(t, err)
	for _, tool := range res.Tools {
		if tool.Annotations.ReadOnlyHint && !tested[tool.Name] {
			t.Errorf("read-only tool %s has no parity case", tool.Name)
		}
	}
}

// Writes: the same sequence through MCP on one copy of the repository and through the CLI on a twin
// gives the same answers (times aside) and leaves the same store behind.
func TestWriteToolsMatchTheCLI(t *testing.T) {
	s := seed(t)
	twin := t.TempDir()
	copyDir(t, filepath.Join(s.root, ".halcyon"), filepath.Join(twin, ".halcyon"))
	cs := client(t, s.root)
	cases := []parityCase{
		{tool: "app_new", args: map[string]any{"company": "Globex", "role": "Backend", "url": "https://globex.example/jobs/1", "posting_text": "Globex wants Go."},
			cli: []string{"app", "new", "--company", "Globex", "--role", "Backend", "--url", "https://globex.example/jobs/1", "--posting", "-"}, stdin: "Globex wants Go."},
		{tool: "app_edit", args: map[string]any{"id": s.app, "channel": "email", "languages": []string{"en", "es"}, "formats": []string{"pdf"}},
			cli: []string{"app", "edit", s.app, "--channel", "email", "--languages", "en,es", "--formats", "pdf"}},
		{tool: "app_event", args: map[string]any{"id": s.app, "type": "submit-blocked", "date": "2026-12-03", "source": "agent", "note": "reCAPTCHA on the form"},
			cli: []string{"app", "event", s.app, "submit-blocked", "--date", "2026-12-03", "--source", "agent", "--note", "reCAPTCHA on the form"}},
		{tool: "app_letter", args: map[string]any{"id": s.app, "lang": "es", "content": "Estimado equipo:\n\nEl puesto coincide con el aviso.\n"},
			cli: []string{"app", "letter", s.app, "es", "--file", "-"}, stdin: "Estimado equipo:\n\nEl puesto coincide con el aviso.\n"},
		{tool: "app_research", args: map[string]any{"id": s.app, "content": "# Acme\n\nRockets.\n", "title": "Acme"},
			cli: []string{"app", "research", s.app, "--file", "-", "--title", "Acme"}, stdin: "# Acme\n\nRockets.\n"},
		{tool: "check", args: map[string]any{"application": s.app}, cli: []string{"check", "--application", s.app}},
		{tool: "app_edit", args: map[string]any{"id": s.app, "status": "done"}, cli: []string{"app", "edit", s.app, "--status", "done"}},
		{tool: "app_approve", args: map[string]any{"id": s.app, "note": "ok"}, cli: []string{"app", "approve", s.app, "--note", "ok"}},
		{tool: "cand_approve", args: map[string]any{"ids": []string{"hooli-data-engineer"}}, cli: []string{"cand", "approve", "hooli-data-engineer"}},
		{tool: "cand_link", args: map[string]any{"id": "hooli-data-engineer", "app": s.app}, cli: []string{"cand", "link", "hooli-data-engineer", s.app}},
		{tool: "cand_dismiss", args: map[string]any{"id": "initech-backend-engineer", "reason": "hybrid, too far"}, cli: []string{"cand", "dismiss", "initech-backend-engineer", "hybrid, too far"}},
		{tool: "cand_enrich", args: map[string]any{"content": `[{"id": "hooli-data-engineer", "salary": "unknown"}]`},
			cli: []string{"cand", "enrich", "--file", "-"}, stdin: `[{"id": "hooli-data-engineer", "salary": "unknown"}]`},
		{tool: "proposals_answer", args: map[string]any{"id": s.proposal, "question": "Which year?", "answer": "2026"},
			cli: []string{"proposals", "answer", s.proposal, "--question", "Which year?", "--answer", "2026"}},
		{tool: "proposals_settle_gap", args: map[string]any{"id": s.proposal, "gap": "no field for the venue", "comment": "fine in the note"},
			cli: []string{"proposals", "answer", s.proposal, "--gap", "no field for the venue", "--answer", "fine in the note"}},
		{tool: "proposals_allow", args: map[string]any{"app": s.app, "id": s.proposal, "note": "for this letter"},
			cli: []string{"proposals", "allow", s.app, s.proposal, "--note", "for this letter"}},
		{tool: "proposals_accept", args: map[string]any{"id": s.proposal}, cli: []string{"proposals", "accept", s.proposal}},
		{tool: "proposals_reject_replaced", cli: []string{"proposals", "reject", "--replaced"}},
		{tool: "search_answers_add", args: map[string]any{"question": "Salary", "answer": "Negotiable", "agreed": "2026-12-03", "context": "Globex form", "key": "salary", "lang": "en"},
			cli: []string{"search", "answers", "add", "--question", "Salary", "--answer", "Negotiable", "--agreed", "2026-12-03", "--context", "Globex form", "--key", "salary", "--lang", "en"}},
		{tool: "search_answers_delete", args: map[string]any{"key": "salary"}, cli: []string{"search", "answers", "delete", "salary"}},
		{tool: "page_set", args: map[string]any{"slug": "profile/search", "content": "# Search\n\nLinkedIn only.\n"},
			cli: []string{"page", "set", "profile/search", "--file", "-"}, stdin: "# Search\n\nLinkedIn only.\n"},
		{tool: "voice_feedback", args: map[string]any{"draft": "I am passionate about data.", "comment": "No 'passionate'.", "edited": "I like data work.", "application": s.app, "lang": "en"},
			cli: []string{"voice", "feedback", "--draft", "I am passionate about data.", "--comment", "No 'passionate'.", "--edited", "I like data work.", "--application", s.app, "--lang", "en"}},
		{tool: "gmail_set", args: map[string]any{"company": "Globex", "query": "from:globex.example"}, cli: []string{"gmail", "set", "Globex", "--query", "from:globex.example"}},
		{tool: "gmail_imported", args: map[string]any{"inbox": "u/1"}, cli: []string{"gmail", "imported", "--inbox", "u/1"}},
		{tool: "edit_set", args: map[string]any{"path": "profile/main/headline/en", "value": "Data platform engineer"},
			cli: []string{"edit", "set", "profile/main/headline/en", "Data platform engineer"}},
		{tool: "edit_revert", args: map[string]any{"path": "profile/main/headline/en"}, cli: []string{"edit", "revert", "profile/main/headline/en"}},
		{tool: "edit_add", args: map[string]any{"collection": "projects", "key": "orbit"}, cli: []string{"edit", "add", "projects", "orbit"}},
		{tool: "edit_delete", args: map[string]any{"collection": "projects", "key": "orbit"}, cli: []string{"edit", "delete", "projects", "orbit"}},
		{tool: "edit_delete", args: map[string]any{"collection": "projects", "key": "orbit", "restore": true}, cli: []string{"edit", "delete", "projects", "orbit", "--restore"}},
	}
	for _, c := range cases {
		if c.args == nil {
			c.args = map[string]any{}
		}
		got, gotFail := viaMCP(t, cs, c)
		want, wantFail := viaCLI(twin, c)
		if gotFail {
			t.Errorf("%s %v failed; the sequence is meant to succeed: %q", c.tool, c.args, clip(got))
		}
		if !slices.Equal(normalize(got), normalize(want)) || gotFail != wantFail {
			t.Errorf("%s %v\n  mcp (error %v): %q\n  cli (error %v): %q", c.tool, c.args, gotFail, clip(got), wantFail, clip(want))
		}
	}
	// Both stores end in the same state.
	a, b := state(t, s.root), state(t, twin)
	if a != b {
		t.Errorf("stores differ after the same writes:\n%s", firstDiff(a, b))
	}
}

// state is what the read tools say about a repository, times aside.
func state(t *testing.T, root string) string {
	t.Helper()
	var sb strings.Builder
	for _, args := range [][]string{{"revision"}, {"app", "list"}, {"cand", "list"}, {"proposals", "list", "--all"}, {"search", "answers", "list"}, {"report"}, {"doc", "list"}, {"page", "show", "profile/search"}, {"voice", "show"}, {"gmail", "registry"}, {"gmail", "filters"}} {
		out, _, _ := cli.Exec(context.Background(), root, "", args, nil)
		sb.WriteString(strings.Join(args, " ") + "\n" + strings.Join(normalize([]string{string(out)}), "") + "\n")
	}
	return sb.String()
}

var times = regexp.MustCompile(`\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d+)?Z`)

// normalize blanks out times.
func normalize(parts []string) []string {
	out := make([]string, len(parts))
	for i, p := range parts {
		out[i] = times.ReplaceAllString(p, "<time>")
	}
	return out
}

func clip(parts []string) []string {
	out := make([]string, len(parts))
	for i, p := range parts {
		if len(p) > 600 {
			p = p[:600] + "…"
		}
		out[i] = p
	}
	return out
}

func firstDiff(a, b string) string {
	al, bl := strings.Split(a, "\n"), strings.Split(b, "\n")
	for i := 0; i < len(al) && i < len(bl); i++ {
		if al[i] != bl[i] {
			return "mcp: " + al[i] + "\ncli: " + bl[i]
		}
	}
	return "lengths differ"
}

func copyDir(t *testing.T, from, to string) {
	t.Helper()
	must(t, os.MkdirAll(to, 0o755))
	entries, err := os.ReadDir(from)
	must(t, err)
	for _, e := range entries {
		src, err := os.Open(filepath.Join(from, e.Name()))
		must(t, err)
		dst, err := os.Create(filepath.Join(to, e.Name()))
		must(t, err)
		_, err = io.Copy(dst, src)
		must(t, err)
		src.Close()
		must(t, dst.Close())
	}
}
