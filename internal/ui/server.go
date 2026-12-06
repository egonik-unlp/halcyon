// Package ui is halcyon's local web app (spec web-ui, design D6): one server on 127.0.0.1 with the
// tabs Reconcile, Edit, Design, Preview, Inbox and Dashboard. Its JSON API calls the same services as
// the CLI and the MCP server, and every write goes through store.Write with the `ui` actor. Nothing
// here runs a model.
package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"halcyon/internal/push"
	"halcyon/internal/store"
	static "halcyon/ui"
)

// Server serves the app over one store.
type Server struct {
	Root  string
	Store *store.Store
	// Now is the clock (tests pin it).
	Now func() time.Time
	// Push, when set, pushes to the companion as the store changes; /api/push reports on it.
	Push *push.Watcher
	// port is the listening port, for the Host and Origin checks.
	port int
	mux  *http.ServeMux
}

// New makes a server for the repository at root.
func New(root string, s *store.Store) *Server {
	srv := &Server{Root: root, Store: s, Now: time.Now, mux: http.NewServeMux()}
	srv.routes()
	return srv
}

// Listen binds 127.0.0.1 only: another machine on the network cannot connect (spec web-ui).
func (s *Server) Listen(port int) (net.Listener, error) {
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return nil, err
	}
	s.port = ln.Addr().(*net.TCPAddr).Port
	return ln, nil
}

// Serve answers requests on ln until it closes.
func (s *Server) Serve(ln net.Listener) error {
	hs := &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second}
	return hs.Serve(ln)
}

// httpError is an error with its status code.
type httpError struct {
	code int
	msg  string
}

func (e *httpError) Error() string { return e.msg }

func errf(code int, format string, args ...any) error {
	return &httpError{code: code, msg: fmt.Sprintf(format, args...)}
}

// ServeHTTP checks the request comes to this server by its loopback name (which blocks DNS
// rebinding), that writes are same-origin JSON (which blocks cross-site forms), then routes it.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	write := r.Method != http.MethodGet && r.Method != http.MethodHead
	if err := s.checkOrigin(r, write); err != nil {
		s.fail(w, err)
		return
	}
	s.mux.ServeHTTP(w, r)
}

func (s *Server) checkOrigin(r *http.Request, write bool) error {
	allowed := map[string]bool{
		"127.0.0.1:" + strconv.Itoa(s.port): true,
		"localhost:" + strconv.Itoa(s.port): true,
	}
	if !allowed[r.Host] {
		return errf(http.StatusForbidden, "unexpected host")
	}
	if !write {
		return nil
	}
	if o := r.Header.Get("Origin"); o != "" && !allowed[strings.TrimPrefix(o, "http://")] {
		return errf(http.StatusForbidden, "cross-origin write")
	}
	// A body must be JSON. A form always sends a Content-Type, so a request with neither body nor
	// Content-Type (a DELETE by id, say) cannot come from a cross-site form.
	ct := r.Header.Get("Content-Type")
	if ct == "" && r.ContentLength == 0 {
		return nil
	}
	if mt, _, _ := mime.ParseMediaType(ct); mt != "application/json" {
		return errf(http.StatusUnsupportedMediaType, "expected JSON")
	}
	return nil
}

// handler is an API endpoint: it returns the value to send as JSON, or an error.
type handler func(r *http.Request) (any, error)

func (s *Server) api(pattern string, h handler) {
	s.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		v, err := h(r)
		if err != nil {
			s.fail(w, err)
			return
		}
		s.send(w, http.StatusOK, v)
	})
}

// send writes v as JSON with the store revision after the request, so the page knows which
// revision its own write produced (and that a later one came from somewhere else).
func (s *Server) send(w http.ResponseWriter, code int, v any) {
	if rev, err := s.Store.Revision(contextOf()); err == nil {
		w.Header().Set("X-Halcyon-Revision", strconv.FormatInt(rev, 10))
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.WriteHeader(code)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.Encode(v)
}

func (s *Server) fail(w http.ResponseWriter, err error) {
	code := http.StatusInternalServerError
	var he *httpError
	switch {
	case errors.As(err, &he):
		code = he.code
	case isNotFound(err):
		code = http.StatusNotFound
	default:
		// A service refusing a request (validation, a gate, a missing value) is the caller's to fix.
		code = http.StatusBadRequest
	}
	body := map[string]any{"ok": false, "error": err.Error()}
	var de *detailsError
	if errors.As(err, &de) {
		body["details"] = de.details
	}
	s.send(w, code, body)
}

// detailsError carries a list (validation issues, say) the page shows under the message.
type detailsError struct {
	err     error
	details any
}

func (e *detailsError) Error() string { return e.err.Error() }
func (e *detailsError) Unwrap() error { return e.err }

func isNotFound(err error) bool {
	msg := err.Error()
	return strings.HasPrefix(msg, "no ") || strings.Contains(msg, "not found") || strings.Contains(msg, "unknown")
}

// body decodes a JSON request body (at most 1 MiB) into v.
func body(r *http.Request, v any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	dec.UseNumber()
	if err := dec.Decode(v); err != nil && !errors.Is(err, io.EOF) {
		return errf(http.StatusBadRequest, "body must be JSON: %v", err)
	}
	return nil
}

// write runs fn in one store transaction under the `ui` actor.
func (s *Server) write(op string, fn func(tx *store.Tx) error) error {
	return s.Store.Write(contextOf(), store.ActorUI, op, fn)
}

// staticFiles serves the embedded front end.
func (s *Server) staticFiles(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		s.fail(w, errf(http.StatusMethodNotAllowed, "method not allowed"))
		return
	}
	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if name == "" {
		name = "index.html"
	}
	b, err := fs.ReadFile(static.FS, name)
	if err != nil {
		s.fail(w, errf(http.StatusNotFound, "not found"))
		return
	}
	ct := mime.TypeByExtension(path.Ext(name))
	if ct == "" {
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Write(b)
}
