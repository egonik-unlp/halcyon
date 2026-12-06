package ui_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"halcyon/internal/cli"
	"halcyon/internal/fixture"
	"halcyon/internal/store"
	"halcyon/internal/ui"
)

// app starts the server over a fixture repository and returns its base URL and the repo root.
func app(t *testing.T) (string, string, *store.Store) {
	t.Helper()
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, ".halcyon"), 0o700)
	s := fixture.Store(t, filepath.Join(root, ".halcyon"))
	srv := ui.New(root, s)
	srv.Now = func() time.Time { return fixture.Now }
	ln, err := srv.Listen(0)
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve(ln)
	t.Cleanup(func() { ln.Close() })
	return "http://" + ln.Addr().String(), root, s
}

type reply struct {
	code int
	rev  int64
	body map[string]any
	raw  []byte
}

func call(t *testing.T, method, url string, payload any, header ...string) reply {
	t.Helper()
	var rd io.Reader
	if payload != nil {
		b, _ := json.Marshal(payload)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, url, rd)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(header); i += 2 {
		if header[i] == "Host" {
			req.Host = header[i+1]
		} else {
			req.Header.Set(header[i], header[i+1])
		}
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	r := reply{code: res.StatusCode, raw: raw}
	r.rev, _ = strconv.ParseInt(res.Header.Get("X-Halcyon-Revision"), 10, 64)
	json.Unmarshal(raw, &r.body)
	return r
}

// Listening only on loopback: another machine's connection is refused (spec web-ui).
func TestLoopbackOnly(t *testing.T) {
	base, _, _ := app(t)
	if !strings.HasPrefix(base, "http://127.0.0.1:") {
		t.Fatalf("listening on %s", base)
	}
	port := base[strings.LastIndex(base, ":")+1:]
	addrs, _ := net.InterfaceAddrs()
	tried := false
	for _, a := range addrs {
		ipn, ok := a.(*net.IPNet)
		if !ok || ipn.IP.IsLoopback() || ipn.IP.To4() == nil {
			continue
		}
		tried = true
		c, err := net.DialTimeout("tcp", net.JoinHostPort(ipn.IP.String(), port), time.Second)
		if err == nil {
			c.Close()
			t.Fatalf("reachable on %s", ipn.IP)
		}
	}
	if !tried {
		t.Log("no non-loopback IPv4 address to try")
	}
}

// Only this server's own name is answered, and writes must be same-origin JSON.
func TestHostAndOriginChecks(t *testing.T) {
	base, _, _ := app(t)
	if r := call(t, "GET", base+"/api/revision", nil, "Host", "evil.example:80"); r.code != http.StatusForbidden {
		t.Errorf("foreign Host: %d", r.code)
	}
	if r := call(t, "PUT", base+"/api/field", map[string]any{"path": "profile/main/fullName", "value": "X"}, "Origin", "http://evil.example"); r.code != http.StatusForbidden {
		t.Errorf("cross-origin write: %d", r.code)
	}
	req, _ := http.NewRequest("PUT", base+"/api/field", strings.NewReader(`path=x`))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnsupportedMediaType {
		t.Errorf("form write: %d", res.StatusCode)
	}
	if r := call(t, "GET", base+"/", nil); r.code != 200 || !bytes.Contains(r.raw, []byte("<!doctype html>")) {
		t.Errorf("index: %d", r.code)
	}
}

// A question answered in the UI is no longer listed by the CLI (spec web-ui: same answer
// everywhere), and the write is the UI's, with the new revision on the reply.
func TestSameAnswerEverywhere(t *testing.T) {
	base, root, _ := app(t)
	st := call(t, "GET", base+"/api/state", nil)
	if st.code != 200 {
		t.Fatalf("state: %d %s", st.code, st.raw)
	}
	for _, k := range []string{"spec", "questions", "decisions", "views", "projections", "typefaces", "defaultStyle", "provenance"} {
		if _, ok := st.body[k]; !ok {
			t.Errorf("state lacks %s", k)
		}
	}
	qs, _ := st.body["questions"].([]any)
	if len(qs) == 0 {
		t.Fatal("the fixture has no open question")
	}
	q := qs[0].(map[string]any)
	path := q["path"].(string)
	cands := q["candidates"].([]any)
	src := cands[0].(map[string]any)["sourceId"].(string)

	before, _, _ := cli.Exec(context.Background(), root, store.ActorCLI, []string{"report"}, nil)
	if !bytes.Contains(before, []byte(fmt.Sprintf("%q", path))) {
		t.Fatalf("the CLI does not list %s before the answer: %s", path, before)
	}
	r := call(t, "POST", base+"/api/decision", map[string]any{"path": path, "source": src, "fingerprint": q["fingerprint"]})
	if r.code != 200 {
		t.Fatalf("answer: %d %s", r.code, r.raw)
	}
	if r.rev <= st.rev {
		t.Errorf("revision %d after the write, %d before", r.rev, st.rev)
	}
	for _, q := range r.body["questions"].([]any) {
		if q.(map[string]any)["path"] == path {
			t.Fatal("the answered question is still in the UI's state")
		}
	}

	out, errb, code := cli.Exec(context.Background(), root, store.ActorCLI, []string{"report"}, nil)
	if code != 0 {
		t.Fatalf("report: %s", errb)
	}
	if bytes.Contains(out, []byte(fmt.Sprintf("%q", path))) {
		t.Fatalf("the CLI still lists %s", path)
	}

	rv := call(t, "GET", base+"/api/revision", nil)
	if rv.body["actor"] != "ui" || int64(rv.body["revision"].(float64)) != r.rev {
		t.Errorf("revision info %v, want actor ui at %d", rv.body, r.rev)
	}

	// Undo puts it back.
	r = call(t, "DELETE", base+"/api/decision", map[string]any{"path": path})
	found := false
	for _, q := range r.body["questions"].([]any) {
		found = found || q.(map[string]any)["path"] == path
	}
	if r.code != 200 || !found {
		t.Fatalf("undo: %d, question back %v", r.code, found)
	}
}

// Edits are decisions: a required field cannot be omitted, and a hand value shows as manual.
func TestFieldEdits(t *testing.T) {
	base, _, _ := app(t)
	r := call(t, "PUT", base+"/api/field", map[string]any{"path": "profile/main/fullName", "omit": true})
	if r.code != http.StatusConflict {
		t.Errorf("omitting a required field: %d %s", r.code, r.raw)
	}
	r = call(t, "PUT", base+"/api/field", map[string]any{"path": "profile/main/fullName", "value": "Ada Lovelace"})
	if r.code != 200 {
		t.Fatalf("set: %d %s", r.code, r.raw)
	}
	if prov := r.body["provenance"].(map[string]any)["profile/main/fullName"]; prov != "manual" {
		t.Errorf("provenance %v", prov)
	}
	if v := r.body["full"].(map[string]any)["profile"].(map[string]any)["fullName"]; v != "Ada Lovelace" {
		t.Errorf("fullName %v", v)
	}
}

// Turning a category off changes only that view: the section leaves the view and its records stay
// in the databank (spec web-ui, "Turning off a category"). Content records are never deleted here.
func TestTurningOffACategory(t *testing.T) {
	base, _, _ := app(t)
	st := call(t, "GET", base+"/api/state", nil)
	full := st.body["full"].(map[string]any)
	var section map[string]any
	var collection string
	for _, s := range full["sections"].([]any) {
		s := s.(map[string]any)
		contains, _ := s["contains"].([]any)
		if s["visibility"] != "public" || len(contains) != 1 {
			continue
		}
		c := contains[0].(string)
		if recs, ok := full[c].([]any); ok && len(recs) > 0 && c != "contact" && c != "links" && c != "summary" {
			section, collection = s, c
			break
		}
	}
	if section == nil {
		t.Fatal("the fixture has no public single-collection section with records")
	}
	view := section["view"].(string)
	if _, ok := st.body["projections"].(map[string]any)[view].(map[string]any)[collection]; !ok {
		t.Fatalf("%s is not on %s before", collection, view)
	}
	r := call(t, "PUT", base+"/api/field", map[string]any{"path": "sections/" + section["key"].(string) + "/visibility", "value": "private"})
	if r.code != 200 {
		t.Fatalf("switch off: %d %s", r.code, r.raw)
	}
	if recs, ok := r.body["projections"].(map[string]any)[view].(map[string]any)[collection].([]any); ok && len(recs) > 0 {
		t.Errorf("%s still on %s", collection, view)
	}
	if recs := r.body["full"].(map[string]any)[collection].([]any); len(recs) == 0 {
		t.Errorf("%s left the databank", collection)
	}
	key := full[collection].([]any)[0].(map[string]any)["key"].(string)
	if r := call(t, "DELETE", base+"/api/record", map[string]any{"collection": collection, "key": key}); r.code != http.StatusForbidden {
		t.Errorf("deleting a %s record from the editor: %d", collection, r.code)
	}
	if r := call(t, "DELETE", base+"/api/record", map[string]any{"collection": "sections", "key": section["key"]}); r.code != 200 {
		t.Errorf("deleting a section: %d %s", r.code, r.raw)
	}
}

// The rules are edited only from Edit › Voice: add, rewrite and delete go through the UI actor;
// observations and feedback are read-only here.
func TestVoiceRules(t *testing.T) {
	base, _, s := app(t)
	r := call(t, "POST", base+"/api/voice/rules", map[string]any{"text": "No em dashes.", "section": "Punctuation", "lang": "en"})
	if r.code != 200 {
		t.Fatalf("add: %d %s", r.code, r.raw)
	}
	rules := r.body["rules"].([]any)
	if len(rules) != 1 || rules[0].(map[string]any)["origin"] != "owner" {
		t.Fatalf("rules %v", rules)
	}
	id := int(rules[0].(map[string]any)["id"].(float64))
	if r := call(t, "POST", base+"/api/voice/rules", map[string]any{"text": "  "}); r.code != http.StatusBadRequest {
		t.Errorf("empty rule: %d", r.code)
	}
	r = call(t, "PUT", base+fmt.Sprintf("/api/voice/rules/%d", id), map[string]any{"text": "No em dashes, ever.", "lang": ""})
	if r.code != 200 || r.body["rules"].([]any)[0].(map[string]any)["text"] != "No em dashes, ever." {
		t.Fatalf("set: %d %s", r.code, r.raw)
	}
	var actor string
	s.R().QueryRow(`SELECT actor FROM log ORDER BY id DESC LIMIT 1`).Scan(&actor)
	if actor != "ui" {
		t.Errorf("logged as %q", actor)
	}
	r = call(t, "DELETE", base+fmt.Sprintf("/api/voice/rules/%d", id), nil)
	if r.code != 200 || len(r.body["rules"].([]any)) != 0 {
		t.Fatalf("delete: %d %s", r.code, r.raw)
	}
	if r := call(t, "DELETE", base+fmt.Sprintf("/api/voice/rules/%d", id), nil); r.code != http.StatusNotFound {
		t.Errorf("deleting a missing rule: %d", r.code)
	}
}

func jsonUnmarshal(b []byte, v any) error { return json.Unmarshal(b, v) }
