package push_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"halcyon/internal/apps"
	"halcyon/internal/fixture"
	"halcyon/internal/projection"
	"halcyon/internal/push"
	"halcyon/internal/store"
)

const token = "t0ken-t0ken-t0ken-t0ken-t0ken-t0ken"

// companion is a fake Worker that keeps what the push routes send and checks what the real one checks
// about hashes and references (companion/src/app.ts).
type companion struct {
	mu       sync.Mutex
	files    map[string][]byte
	parts    map[string]string // sha -> kind
	bodies   map[string][]byte
	manifest []byte
	invites  []string
	requests []string
}

func newCompanion(t *testing.T) (*companion, *httptest.Server) {
	c := &companion{files: map[string][]byte{}, parts: map[string]string{}, bodies: map[string][]byte{}}
	srv := httptest.NewServer(c)
	t.Cleanup(srv.Close)
	return c, srv
}

func hexSum(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

func (c *companion) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.requests = append(c.requests, r.Method+" "+r.URL.Path)
	fail := func(code int, msg string) {
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": msg})
	}
	if r.Header.Get("Authorization") != "Bearer "+token {
		fail(401, "bad push token")
		return
	}
	body, _ := io.ReadAll(r.Body)
	path := r.URL.Path
	switch {
	case r.Method == "GET" && path == "/api/push/held":
		h := map[string][]string{"files": {}, "parts": {}}
		for k := range c.files {
			h["files"] = append(h["files"], k)
		}
		for k := range c.parts {
			h["parts"] = append(h["parts"], k)
		}
		json.NewEncoder(w).Encode(h)
		return
	case r.Method == "PUT" && strings.HasPrefix(path, "/api/push/file/"):
		sha := strings.TrimPrefix(path, "/api/push/file/")
		if hexSum(body) != sha {
			fail(400, "content does not match its hash")
			return
		}
		c.files[sha] = body
	case r.Method == "PUT" && strings.HasPrefix(path, "/api/push/part/"):
		sha := strings.TrimPrefix(path, "/api/push/part/")
		if hexSum(body) != sha || body[0] != '[' || body[len(body)-1] != ']' {
			fail(400, "bad part")
			return
		}
		kind := r.URL.Query().Get("of")
		if kind == "applications" {
			var list []projection.DashApplication
			json.Unmarshal(body, &list)
			for _, a := range list {
				for _, f := range a.Files {
					if c.files[f.SHA256] == nil {
						fail(409, "missing file "+f.SHA256)
						return
					}
				}
			}
		}
		c.parts[sha], c.bodies[sha] = kind, body
	case r.Method == "PUT" && path == "/api/push/state":
		var m struct {
			Head         map[string]json.RawMessage `json:"head"`
			Applications []string                   `json:"applications"`
			Candidates   []string                   `json:"candidates"`
		}
		if err := json.Unmarshal(body, &m); err != nil || m.Head == nil {
			fail(400, "not a manifest")
			return
		}
		for _, s := range m.Applications {
			if c.parts[s] != "applications" {
				fail(409, "missing part "+s)
				return
			}
		}
		for _, s := range m.Candidates {
			if c.parts[s] != "candidates" {
				fail(409, "missing part "+s)
				return
			}
		}
		c.manifest = body
	case r.Method == "PUT" && path == "/api/push/invite":
		var in struct{ Hash string }
		json.Unmarshal(body, &in)
		c.invites = append(c.invites, in.Hash)
		json.NewEncoder(w).Encode(map[string]any{"ok": true, "expiresAt": "2026-12-11T00:00:00.000Z"})
		return
	default:
		fail(404, "not found")
		return
	}
	json.NewEncoder(w).Encode(map[string]any{"ok": true})
}

// dashboard is what the fake companion would serve: the manifest's head with its parts' items.
func (c *companion) dashboard(t *testing.T) projection.Dashboard {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	var m struct {
		Head         map[string]json.RawMessage `json:"head"`
		Applications []string                   `json:"applications"`
		Candidates   []string                   `json:"candidates"`
	}
	json.Unmarshal(c.manifest, &m)
	join := func(shas []string) json.RawMessage {
		var items []string
		for _, s := range shas {
			items = append(items, strings.TrimSuffix(strings.TrimPrefix(string(c.bodies[s]), "["), "]"))
		}
		return json.RawMessage("[" + strings.Join(items, ",") + "]")
	}
	m.Head["applications"], m.Head["candidates"] = join(m.Applications), join(m.Candidates)
	b, _ := json.Marshal(m.Head)
	var d projection.Dashboard
	if err := json.Unmarshal(b, &d); err != nil {
		t.Fatal(err)
	}
	return d
}

func (c *companion) took() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.requests
	c.requests = nil
	return out
}

type setup struct {
	root string
	s    *store.Store
	app  string
	c    *companion
	url  string
}

func newSetup(t *testing.T) *setup {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, ".halcyon"), 0o700)
	s, app := fixture.DashboardStore(t, filepath.Join(root, ".halcyon"))
	c, srv := newCompanion(t)
	if err := push.SaveConfig(root, push.Config{URL: srv.URL, Token: token}); err != nil {
		t.Fatal(err)
	}
	return &setup{root: root, s: s, app: app, c: c, url: srv.URL}
}

func (st *setup) push(t *testing.T, o push.Options) *push.Result {
	t.Helper()
	o.Now = func() time.Time { return fixture.Now }
	res, err := push.Push(context.Background(), st.root, projection.Companion{Store: st.s}, o)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func (st *setup) note(t *testing.T, text string) {
	t.Helper()
	err := st.s.Write(context.Background(), store.ActorCLI, "note", func(tx *store.Tx) error {
		_, err := apps.AddEvent(tx, st.app, apps.NewEvent{Type: "interview", Date: "2026-12-03", Note: text})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func count(reqs []string, prefix string) int {
	n := 0
	for _, r := range reqs {
		if strings.HasPrefix(r, prefix) {
			n++
		}
	}
	return n
}

func TestPushSendsEverythingOnceThenNothing(t *testing.T) {
	st := newSetup(t)
	first := st.push(t, push.Options{})
	reqs := st.c.took()
	if first.Status != push.Pushed || first.Files != 1 || count(reqs, "PUT /api/push/file/") != 1 || count(reqs, "PUT /api/push/state") != 1 {
		t.Fatalf("first push: %+v %v", first, reqs)
	}
	if first.ChangedApps != 2 {
		t.Errorf("changed apps on the first push: %d, want 2", first.ChangedApps)
	}
	want, _ := projection.DashboardFromStore(st.s.R(), fixture.Now, false)
	want.Revision = first.Revision // the page names the revision it was built from
	got := st.c.dashboard(t)
	if got.Revision == 0 || got.Revision != first.Revision {
		t.Errorf("the companion names revision %d, want %d", got.Revision, first.Revision)
	}
	wb, _ := json.Marshal(want)
	gb, _ := json.Marshal(got)
	if !bytes.Equal(wb, gb) {
		t.Errorf("the companion would serve\n%s\nwant\n%s", gb, wb)
	}

	// Spec "Nothing changed": no request.
	if res := st.push(t, push.Options{}); res.Status != push.Unchanged {
		t.Errorf("second push: %+v", res)
	}
	if res := st.push(t, push.Options{IfChanged: true}); res.Status != push.Quiet {
		t.Errorf("the hook's push: %+v", res)
	}
	if reqs := st.c.took(); len(reqs) != 0 {
		t.Errorf("requests with nothing changed: %v", reqs)
	}
}

func TestPushSendsOnlyTheChangedPart(t *testing.T) {
	st := newSetup(t)
	st.push(t, push.Options{})
	st.c.took()
	st.note(t, "called back")
	res := st.push(t, push.Options{IfChanged: true})
	reqs := st.c.took()
	if res.Status != push.Pushed || res.ChangedApps != 1 || res.Files != 0 || res.Parts != 1 {
		t.Errorf("after one note: %+v", res)
	}
	if count(reqs, "PUT /api/push/part/") != 1 || count(reqs, "PUT /api/push/file/") != 0 || count(reqs, "GET") != 0 || len(reqs) != 2 {
		t.Errorf("requests: %v", reqs)
	}
	found := false
	for _, a := range st.c.dashboard(t).Applications {
		for _, e := range a.Events {
			found = found || e.Note == "called back"
		}
	}
	if !found {
		t.Error("the companion does not have the note")
	}
}

// A write that does not change the projection moves the revision but sends nothing.
func TestPushSendsNothingForAChangeTheDashboardDoesNotShow(t *testing.T) {
	st := newSetup(t)
	first := st.push(t, push.Options{})
	st.c.took()
	if err := st.s.Write(context.Background(), store.ActorCLI, "config", func(tx *store.Tx) error {
		return store.SetSetting(tx, "owner.name", "Someone")
	}); err != nil {
		t.Fatal(err)
	}
	if res := st.push(t, push.Options{IfChanged: true}); res.Status != push.Unchanged {
		t.Errorf("got %+v", res)
	}
	if reqs := st.c.took(); len(reqs) != 0 {
		t.Errorf("requests: %v", reqs)
	}
	if res := st.push(t, push.Options{IfChanged: true}); res.Status != push.Quiet {
		t.Errorf("the revision was checked: %+v", res)
	}
	// The companion still names the revision its data was built from; the record knows the store
	// moved past it with nothing to send.
	rec := push.ReadRecord(st.root)
	if got := st.c.dashboard(t).Revision; got != first.Revision || rec.Shown != first.Revision {
		t.Errorf("companion names %d, record shows %d, want %d", got, rec.Shown, first.Revision)
	}
	if rec.Revision <= first.Revision {
		t.Errorf("the record's checked revision %d did not move past %d", rec.Revision, first.Revision)
	}
}

// The companion lost what the record says it holds (a new KV namespace, say): the push asks it what
// it holds and sends the rest.
func TestPushResyncsWhenTheCompanionLostSomething(t *testing.T) {
	st := newSetup(t)
	st.push(t, push.Options{})
	st.c.mu.Lock()
	st.c.files, st.c.parts, st.c.bodies = map[string][]byte{}, map[string]string{}, map[string][]byte{}
	st.c.mu.Unlock()
	st.note(t, "after the loss")
	res := st.push(t, push.Options{})
	if res.Status != push.Pushed || !res.Resynced || res.Files != 1 {
		t.Fatalf("got %+v", res)
	}
	if len(st.c.dashboard(t).Applications) != 2 {
		t.Error("the companion does not have both applications")
	}
}

func TestPushIsOffUntilSetUp(t *testing.T) {
	st := newSetup(t)
	os.Remove(filepath.Join(st.root, ".halcyon", "secrets.json"))
	if res := st.push(t, push.Options{}); res.Status != push.Unconfigured {
		t.Errorf("got %+v", res)
	}
	if reqs := st.c.took(); len(reqs) != 0 {
		t.Errorf("requests: %v", reqs)
	}
}

func TestPushToAnotherCompanionStartsOver(t *testing.T) {
	st := newSetup(t)
	st.push(t, push.Options{})
	other, srv := newCompanion(t)
	push.SaveConfig(st.root, push.Config{URL: srv.URL, Token: token})
	if res := st.push(t, push.Options{IfChanged: true}); res.Status != push.Pushed || res.Files != 1 {
		t.Errorf("got %+v", res)
	}
	if other.manifest == nil {
		t.Error("the new companion got no manifest")
	}
}

func TestPushDryRunSendsNothing(t *testing.T) {
	st := newSetup(t)
	res := st.push(t, push.Options{DryRun: true})
	if res.Status != push.WouldPush || res.Files != 1 || res.Parts != 2 {
		t.Errorf("got %+v", res)
	}
	if reqs := st.c.took(); len(reqs) != 0 {
		t.Errorf("requests: %v", reqs)
	}
	if push.ReadRecord(st.root).Head != "" {
		t.Error("a dry run wrote the record")
	}
}

func TestPushRefusedTokenSaysSo(t *testing.T) {
	st := newSetup(t)
	push.SaveConfig(st.root, push.Config{URL: st.url, Token: strings.Repeat("x", 40)})
	_, err := push.Push(context.Background(), st.root, projection.Companion{Store: st.s}, push.Options{})
	if err == nil || !strings.Contains(err.Error(), "refused the push token") {
		t.Errorf("got %v", err)
	}
	if push.ReadRecord(st.root).Head != "" {
		t.Error("a failed push wrote the record")
	}
}

func TestPushConfig(t *testing.T) {
	for raw, want := range map[string]string{
		"https://dash.example.com/":  "https://dash.example.com",
		"https://dash.example.com":   "https://dash.example.com",
		"http://localhost:8787":      "http://localhost:8787",
		"http://127.0.0.1:8797/":     "http://127.0.0.1:8797",
		"http://dash.example.com":    "",
		"https://dash.example.com/x": "",
		"dash.example.com":           "",
		"https://u:p@dash.example":   "",
	} {
		got, err := push.CheckURL(raw)
		if (want == "") != (err != nil) || got != want {
			t.Errorf("CheckURL(%q) = %q, %v", raw, got, err)
		}
	}
	root := t.TempDir()
	push.SaveConfig(root, push.Config{URL: "https://dash.example.com", Token: "short"})
	if _, _, err := push.LoadConfig(root); err == nil {
		t.Error("a short token was accepted")
	}
	info, _ := os.Stat(filepath.Join(root, ".halcyon", "secrets.json"))
	if info.Mode().Perm() != 0o600 {
		t.Errorf("secrets.json mode %o", info.Mode().Perm())
	}
}

func TestInviteSendsOnlyTheHash(t *testing.T) {
	st := newSetup(t)
	inv, err := push.Invite(context.Background(), st.root, nil)
	if err != nil {
		t.Fatal(err)
	}
	code, ok := strings.CutPrefix(inv.Link, st.url+"/invite#")
	if !ok || len(code) < 32 {
		t.Fatalf("link %q", inv.Link)
	}
	if len(st.c.invites) != 1 || st.c.invites[0] != hexSum([]byte(code)) {
		t.Errorf("the companion got %v", st.c.invites)
	}
	if inv.ExpiresAt == "" {
		t.Error("no expiry")
	}
}

func TestPushesTakeTurns(t *testing.T) {
	st := newSetup(t)
	var wg sync.WaitGroup
	results := make([]*push.Result, 4)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			res, err := push.Push(context.Background(), st.root, projection.Companion{Store: st.s}, push.Options{IfChanged: true})
			if err != nil {
				t.Error(err)
			}
			results[i] = res
		}(i)
	}
	wg.Wait()
	pushed := 0
	for _, r := range results {
		if r != nil && r.Status == push.Pushed {
			pushed++
		}
	}
	if reqs := st.c.took(); count(reqs, "PUT /api/push/state") != pushed || pushed == 0 {
		t.Errorf("%d pushed, requests %v", pushed, reqs)
	}
}
