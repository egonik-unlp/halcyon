package ui_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"halcyon/internal/proposals"
	"halcyon/internal/store"
)

const talkOld = `{"id": "talk-draft", "label": "A talk (first try)", "document": "conversation", "lang": "en", "priority": 0.5,
  "records": [{"collection": "projects", "key": "lumen", "fields": {"name": "Lumen", "summary": {"en": "A demo.", "es": "Una demo."},
  "repository": "https://example.org/lumen", "languages": ["Go"], "role": "creator", "status": "active"}}]}`

func talkNew(old string) string {
	return `{"id": "talk-2026", "label": "A talk on tracing", "document": "conversation", "lang": "en", "priority": 0.5,
  "inbox": {"questions": ["Which year?"], "schemaGaps": ["no field for the venue"]},
  "relations": {"supersedes": ["` + old + `"]},
  "records": [{"collection": "projects", "key": "lumen", "fields": {"name": "Lumen", "summary": {"en": "A talk demo.", "es": "Una demo."},
  "repository": "https://example.org/lumen", "languages": ["Go"], "role": "creator", "status": "active"}}]}`
}

func propose(t *testing.T, s *store.Store, raw string) string {
	t.Helper()
	var id string
	if err := s.Write(context.Background(), store.ActorCLI, "test", func(tx *store.Tx) error {
		p, err := proposals.Propose(tx, []byte(raw), "agent", "")
		if p != nil {
			id = p.ID
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return id
}

func inboxItem(t *testing.T, base, id string) map[string]any {
	t.Helper()
	r := call(t, "GET", base+"/api/inbox", nil)
	var list []map[string]any
	if err := jsonUnmarshal(r.raw, &list); err != nil {
		t.Fatalf("inbox: %d %s", r.code, r.raw)
	}
	for _, it := range list {
		if it["file"] == id {
			return it
		}
	}
	t.Fatalf("%s not in the inbox", id)
	return nil
}

// The Inbox answers in the legacy tab's shape, with typed relations; questions and gaps block
// accepting until settled; a decision on a stale view is refused; accepting goes through the build.
func TestInboxReview(t *testing.T) {
	base, _, s := app(t)
	old := propose(t, s, talkOld)
	id := propose(t, s, talkNew(old))

	it := inboxItem(t, base, id)
	prop := it["proposal"].(map[string]any)
	if prop["id"] != "talk-2026" || len(prop["records"].([]any)) != 1 || it["blocker"] == nil {
		t.Fatalf("item %v", it)
	}
	rels := it["relations"].([]any)
	if len(rels) != 1 || rels[0].(map[string]any)["type"] != "replaces" || rels[0].(map[string]any)["target"] != old ||
		fmt.Sprint(rels[0].(map[string]any)["shared"]) != "[projects/lumen]" {
		t.Fatalf("relations %v", rels)
	}
	seen := it["mtimeMs"]

	if r := call(t, "POST", base+"/api/inbox/"+id+"/accept", map[string]any{"mtimeMs": seen}); r.code != http.StatusBadRequest ||
		!strings.Contains(r.body["error"].(string), "open question") {
		t.Fatalf("accept with questions: %d %s", r.code, r.raw)
	}
	r := call(t, "POST", base+"/api/inbox/"+id+"/answer", map[string]any{"mtimeMs": seen, "kind": "question", "expected": "Which year?", "text": "2026"})
	if r.code != 200 {
		t.Fatalf("answer: %d %s", r.code, r.raw)
	}
	// The page still shows the old state: the next decision is refused as stale.
	r = call(t, "POST", base+"/api/inbox/"+id+"/answer", map[string]any{"mtimeMs": seen, "kind": "gap", "expected": "no field for the venue"})
	if r.code != http.StatusConflict || r.body["details"].(map[string]any)["stale"] != true {
		t.Fatalf("stale answer: %d %s", r.code, r.raw)
	}
	seen = inboxItem(t, base, id)["mtimeMs"]
	if r := call(t, "POST", base+"/api/inbox/"+id+"/answer", map[string]any{"mtimeMs": seen, "kind": "gap", "expected": "no field for the venue", "text": "fine"}); r.code != 200 {
		t.Fatalf("gap: %d %s", r.code, r.raw)
	}
	it = inboxItem(t, base, id)
	inbox := it["proposal"].(map[string]any)["inbox"].(map[string]any)
	if it["blocker"] != nil || inbox["status"] != "pending" || len(inbox["answered"].([]any)) != 2 {
		t.Fatalf("after answers: %v", it)
	}

	r = call(t, "POST", base+"/api/inbox/"+id+"/accept", map[string]any{"mtimeMs": it["mtimeMs"]})
	if r.code != 200 || r.body["acceptedAs"] != "talk-2026" {
		t.Fatalf("accept: %d %s", r.code, r.raw)
	}
	var actor string
	s.R().QueryRow(`SELECT actor FROM log ORDER BY id DESC LIMIT 1`).Scan(&actor)
	if actor != "ui" {
		t.Errorf("logged as %q", actor)
	}
	o := inboxItem(t, base, old)
	r = call(t, "POST", base+"/api/inbox/"+old+"/reject", map[string]any{"mtimeMs": o["mtimeMs"], "reason": "replaced by " + id})
	if r.code != 200 {
		t.Fatalf("reject: %d %s", r.code, r.raw)
	}
	inbox = inboxItem(t, base, old)["proposal"].(map[string]any)["inbox"].(map[string]any)
	if inbox["status"] != "rejected" || inbox["reason"] != "replaced by "+id || inbox["decidedAt"] == "" {
		t.Fatalf("rejected: %v", inbox)
	}
}

// What a voice compile drafted waits in the Inbox: an accepted rule proposal enters the rules in the
// owner's wording; a dropped observation never reaches the voice page.
func TestInboxVoiceDrafts(t *testing.T) {
	base, _, s := app(t)
	if err := s.Write(context.Background(), store.ActorBatch, "voice compile", func(tx *store.Tx) error {
		if _, err := tx.Exec(`INSERT INTO voice_observations (id, text, lang, cites_json, draft, created_at) VALUES (1, 'Short sentences.', 'en', '[]', 1, 'now'), (2, 'Likes lists.', 'en', '[]', 1, 'now')`); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO voice_rule_proposals (id, text, rationale, cites_json, created_at) VALUES (1, 'No em dashes.', 'three corrections', '["1","2","3"]', 'now')`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	r := call(t, "GET", base+"/api/inbox/voice", nil)
	if r.code != 200 || len(r.body["observations"].([]any)) != 2 || len(r.body["rules"].([]any)) != 1 {
		t.Fatalf("drafts: %d %s", r.code, r.raw)
	}
	if r := call(t, "POST", base+"/api/inbox/voice/rules/1", map[string]any{"action": "accept", "text": "Never use em dashes.", "lang": "en"}); r.code != 200 || len(r.body["rules"].([]any)) != 0 {
		t.Fatalf("accept rule: %d %s", r.code, r.raw)
	}
	call(t, "POST", base+"/api/inbox/voice/observations/1", map[string]any{"action": "accept"})
	r = call(t, "POST", base+"/api/inbox/voice/observations/2", map[string]any{"action": "reject"})
	if r.code != 200 || len(r.body["observations"].([]any)) != 0 {
		t.Fatalf("observations: %d %s", r.code, r.raw)
	}
	v := call(t, "GET", base+"/api/voice", nil)
	rules := v.body["rules"].([]any)
	if len(rules) != 1 || rules[0].(map[string]any)["text"] != "Never use em dashes." || rules[0].(map[string]any)["origin"] != "proposal:1" {
		t.Fatalf("rules %v", rules)
	}
	obs := v.body["observations"].([]any)
	if len(obs) != 1 || obs[0].(map[string]any)["text"] != "Short sentences." {
		t.Fatalf("observations %v", obs)
	}
	if r := call(t, "POST", base+"/api/inbox/voice/rules/1", map[string]any{"action": "reject"}); r.code != http.StatusNotFound {
		t.Errorf("deciding twice: %d", r.code)
	}
}
