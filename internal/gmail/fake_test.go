package gmail_test

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// fakeGmail is enough of the Gmail API for the sweep: a mailbox, labels, filters and history.
type fakeGmail struct {
	mu       sync.Mutex
	address  string
	history  string
	expired  bool                // history.list answers 404
	revoked  bool                // every call answers 401
	messages map[string]string   // id → raw RFC 822
	matching map[string][]string // a word of the search query → ids it returns
	added    map[string][]string // label id → ids added since the stored history id
	labels   []map[string]string
	filters  []map[string]any
	gets     int
	searches []string
}

func newFake(t *testing.T) (*fakeGmail, *httptest.Server) {
	f := &fakeGmail{address: "candidate@example.com", history: "500", messages: map[string]string{},
		matching: map[string][]string{}, added: map[string][]string{}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, srv
}

func mailRaw(from, subject, date, body string) string {
	return fmt.Sprintf("From: %s\r\nSubject: %s\r\nDate: %s\r\n\r\n%s\r\n", from, subject, date, body)
}

func (f *fakeGmail) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.revoked {
		w.WriteHeader(401)
		json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"message": "Invalid Credentials"}})
		return
	}
	reply := func(v any) { json.NewEncoder(w).Encode(v) }
	p := r.URL.Path
	switch {
	case p == "/profile":
		reply(map[string]string{"emailAddress": f.address, "historyId": f.history})
	case p == "/messages":
		q := r.URL.Query().Get("q")
		f.searches = append(f.searches, q)
		var out []map[string]string
		seen := map[string]bool{}
		for word, ids := range f.matching {
			if strings.Contains(q, word) {
				for _, id := range ids {
					if !seen[id] {
						seen[id] = true
						out = append(out, map[string]string{"id": id})
					}
				}
			}
		}
		reply(map[string]any{"messages": out})
	case strings.HasPrefix(p, "/messages/"):
		id := strings.TrimPrefix(p, "/messages/")
		raw, ok := f.messages[id]
		if !ok {
			w.WriteHeader(404)
			return
		}
		f.gets++
		reply(map[string]any{"id": id, "threadId": "t" + id, "labelIds": []string{"INBOX"}, "snippet": "snippet of " + id,
			"internalDate": "1764720000000", "raw": base64.URLEncoding.EncodeToString([]byte(raw))})
	case p == "/history":
		if f.expired {
			w.WriteHeader(404)
			reply(map[string]any{"error": map[string]any{"message": "Requested entity was not found."}})
			return
		}
		label := r.URL.Query().Get("labelId")
		var hist []map[string]any
		for _, id := range f.added[label] {
			hist = append(hist, map[string]any{"messagesAdded": []any{map[string]any{"message": map[string]any{"id": id, "labelIds": []string{label}}}}})
		}
		reply(map[string]any{"history": hist})
	case p == "/labels" && r.Method == http.MethodGet:
		reply(map[string]any{"labels": f.labels})
	case p == "/labels" && r.Method == http.MethodPost:
		var body map[string]string
		json.NewDecoder(r.Body).Decode(&body)
		l := map[string]string{"id": fmt.Sprintf("Label_%d", len(f.labels)+1), "name": body["name"]}
		f.labels = append(f.labels, l)
		reply(l)
	case p == "/settings/filters" && r.Method == http.MethodGet:
		reply(map[string]any{"filter": f.filters})
	case p == "/settings/filters" && r.Method == http.MethodPost:
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		body["id"] = fmt.Sprintf("F%d", len(f.filters)+100)
		f.filters = append(f.filters, body)
		reply(body)
	case strings.HasPrefix(p, "/settings/filters/") && r.Method == http.MethodDelete:
		id := strings.TrimPrefix(p, "/settings/filters/")
		var keep []map[string]any
		for _, x := range f.filters {
			if x["id"] != id {
				keep = append(keep, x)
			}
		}
		f.filters = keep
		w.WriteHeader(204)
	default:
		w.WriteHeader(404)
	}
}

func (f *fakeGmail) labelID(name string) string {
	for _, l := range f.labels {
		if l["name"] == name {
			return l["id"]
		}
	}
	return ""
}
