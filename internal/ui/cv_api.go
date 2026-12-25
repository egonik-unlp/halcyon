package ui

import (
	"context"
	"encoding/json"
	"errors"
	langs "halcyon/internal/lang"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"halcyon/internal/cli"
	"halcyon/internal/databank"
	"halcyon/internal/domain"
	"halcyon/internal/projection"
	"halcyon/internal/reconcile"
	"halcyon/internal/render"
	"halcyon/internal/store"
	"halcyon/internal/sweep"
	"halcyon/internal/voice"
)

func contextOf() context.Context { return context.Background() }

// The CV endpoints, ported from project-cv's serve.ts. Each write is a decision in the store (every
// edit is revertible field by field) and answers with the new state, as the legacy server did.
func (s *Server) routes() {
	s.api("GET /api/state", func(r *http.Request) (any, error) { return s.state() })
	s.api("GET /api/revision", s.revision)
	s.api("GET /api/summary", s.summary)

	s.api("POST /api/decision", s.answer)
	s.api("DELETE /api/decision", s.revert)
	s.api("PUT /api/field", s.setField)
	s.api("PUT /api/fields", s.setFields)
	s.api("POST /api/record", s.addRecord)
	s.api("DELETE /api/record", s.deleteRecord)
	s.api("POST /api/style", s.addStyle)
	s.api("GET /api/latex", s.latexSource)
	s.api("POST /api/latex", s.latexCompile)
	s.api("POST /api/export", s.export)
	s.mux.HandleFunc("GET /pdf/{name}", s.pdf)

	s.voiceRoutes()
	s.inboxRoutes()
	s.dashboardRoutes()

	s.mux.HandleFunc("/", s.staticFiles)
}

func (s *Server) state() (*cvState, error) {
	rev, err := s.Store.Revision(contextOf())
	if err != nil {
		return nil, err
	}
	return readCVState(s.Store.R(), rev, s.Now())
}

// revisionInfo is what the page polls: the store revision and the last write, so a change made from
// the CLI or the agent shows as a banner instead of silently going stale.
type revisionInfo struct {
	Revision int64  `json:"revision"`
	Actor    string `json:"actor,omitempty"`
	Op       string `json:"op,omitempty"`
	At       string `json:"at,omitempty"`
}

func (s *Server) revision(r *http.Request) (any, error) {
	rev, err := s.Store.Revision(contextOf())
	if err != nil {
		return nil, err
	}
	info := revisionInfo{Revision: rev}
	s.Store.R().QueryRow(`SELECT actor, op, ts FROM log ORDER BY id DESC LIMIT 1`).Scan(&info.Actor, &info.Op, &info.At)
	return info, nil
}

// summaryInfo is what the top bar counts besides the CV's own questions: what waits in the Inbox
// (proposals and voice drafts) and the sweep matches waiting for confirmation. Push is the last push
// to the companion, once there is one (task 6.9). Each is a count query; nothing is built.
type summaryInfo struct {
	revisionInfo
	Inbox   int `json:"inbox"`
	Matches int `json:"matches"`
	Push    any `json:"push"`
}

func (s *Server) summary(r *http.Request) (any, error) {
	rv, err := s.revision(r)
	if err != nil {
		return nil, err
	}
	q := s.Store.R()
	out := summaryInfo{revisionInfo: rv.(revisionInfo)}
	if err := q.QueryRow(`SELECT count(*) FROM proposals WHERE status IN ('pending', 'needs-answer')`).Scan(&out.Inbox); err != nil {
		return nil, err
	}
	obs, rules, err := voice.PendingDrafts(q)
	if err != nil {
		return nil, err
	}
	out.Inbox += obs + rules
	if err := q.QueryRow(`SELECT count(*) FROM gmail_messages WHERE disposition = ?`, sweep.Pending).Scan(&out.Matches); err != nil {
		return nil, err
	}
	out.Push = s.pushLine()
	return out, nil
}

// pushLine is the top bar's push entry (ui/topbar.js): when the last push went out, or when and why
// the last one failed. Nil while the companion is not set up or nothing was pushed yet: no line then.
func (s *Server) pushLine() any {
	if s.Push == nil {
		return nil
	}
	st := s.Push.Status()
	// Shown is the revision the companion's page names; Current says it holds everything up to the
	// store's revision now (a later write that changed nothing on the dashboard needs no push).
	type line struct {
		At      string `json:"at"`
		Error   string `json:"error,omitempty"`
		Shown   int64  `json:"shown,omitempty"`
		Current bool   `json:"current"`
	}
	switch {
	case st.Error != "":
		return line{At: st.FailedAt, Error: st.Error, Shown: st.ShownRevision}
	case st.Configured && st.PushedAt != "":
		return line{At: st.PushedAt, Shown: st.ShownRevision, Current: !st.Pending && st.PushedRevision == st.Revision}
	}
	return nil
}

// afterWrite runs a write and answers with the new state.
func (s *Server) afterWrite(op string, fn func(tx *store.Tx) error) (any, error) {
	if err := s.write(op, fn); err != nil {
		return nil, err
	}
	return s.state()
}

const origin = string(store.ActorUI)

// answer records one answer to a question: a source id, or the Custom / Omit marker.
func (s *Server) answer(r *http.Request) (any, error) {
	var in struct {
		Path        string           `json:"path"`
		Source      string           `json:"source"`
		Fingerprint string           `json:"fingerprint"`
		Value       *json.RawMessage `json:"value"`
		Note        string           `json:"note"`
	}
	if err := body(r, &in); err != nil {
		return nil, err
	}
	d := reconcile.Decision{Path: in.Path, Source: in.Source, Fingerprint: in.Fingerprint, Note: strings.TrimSpace(in.Note)}
	if in.Value != nil {
		if err := json.Unmarshal(*in.Value, &d.Value); err != nil {
			return nil, errf(http.StatusBadRequest, "value: %v", err)
		}
		d.HasValue = true
	}
	return s.afterWrite("reconcile", func(tx *store.Tx) error { return databank.Answer(tx, d, origin) })
}

// revert drops the decision at a path: the field shows its source value again, or its question
// comes back.
func (s *Server) revert(r *http.Request) (any, error) {
	var in struct {
		Path string `json:"path"`
	}
	if err := body(r, &in); err != nil {
		return nil, err
	}
	if in.Path == "" {
		return nil, errf(http.StatusBadRequest, "path is required")
	}
	return s.afterWrite("edit revert", func(tx *store.Tx) error {
		_, err := databank.Revert(tx, in.Path)
		return err
	})
}

// setField writes one field from the editor; `omit` drops an optional field instead.
func (s *Server) setField(r *http.Request) (any, error) {
	var in struct {
		Path  string           `json:"path"`
		Value *json.RawMessage `json:"value"`
		Omit  bool             `json:"omit"`
	}
	if err := body(r, &in); err != nil {
		return nil, err
	}
	if in.Path == "" || (in.Value == nil && !in.Omit) {
		return nil, errf(http.StatusBadRequest, "path and value are required")
	}
	if in.Omit {
		return s.afterWrite("edit omit", func(tx *store.Tx) error {
			err := databank.OmitField(tx, in.Path, origin)
			if errors.Is(err, databank.ErrRequired) {
				return errf(http.StatusConflict, "%v", err)
			}
			return err
		})
	}
	var v any
	if err := json.Unmarshal(*in.Value, &v); err != nil {
		return nil, errf(http.StatusBadRequest, "value: %v", err)
	}
	return s.afterWrite("edit set", func(tx *store.Tx) error { return databank.SetField(tx, in.Path, v, origin) })
}

// setFields writes several fields in one decision batch (a whole style preset, say).
func (s *Server) setFields(r *http.Request) (any, error) {
	var in struct {
		Fields map[string]any `json:"fields"`
	}
	if err := body(r, &in); err != nil {
		return nil, err
	}
	if len(in.Fields) == 0 {
		return nil, errf(http.StatusBadRequest, "fields is required")
	}
	return s.afterWrite("edit set", func(tx *store.Tx) error { return databank.SetFields(tx, in.Fields, origin) })
}

func (s *Server) addRecord(r *http.Request) (any, error) {
	var in struct {
		Collection string         `json:"collection"`
		Key        string         `json:"key"`
		Fields     map[string]any `json:"fields"`
	}
	if err := body(r, &in); err != nil {
		return nil, err
	}
	if in.Collection == "" || strings.TrimSpace(in.Key) == "" {
		return nil, errf(http.StatusBadRequest, "collection and key are required")
	}
	return s.afterWrite("edit add", func(tx *store.Tx) error {
		err := databank.AddRecord(tx, in.Collection, in.Key, in.Fields, origin)
		if err != nil && strings.Contains(err.Error(), "already exists") {
			return errf(http.StatusConflict, "%v", err)
		}
		return err
	})
}

// structural are the collections the Edit tab may delete records of (spec web-ui: nothing else is
// deleted from it; content is switched off per view instead).
var structural = map[string]bool{"views": true, "sections": true, "groups": true, "styles": true}

// deleteRecord strikes out a structural record (or, with restore, brings any struck-out record
// back).
func (s *Server) deleteRecord(r *http.Request) (any, error) {
	var in struct {
		Collection string `json:"collection"`
		Key        string `json:"key"`
		Restore    bool   `json:"restore"`
	}
	if err := body(r, &in); err != nil {
		return nil, err
	}
	if in.Collection == "" || in.Key == "" {
		return nil, errf(http.StatusBadRequest, "collection and key are required")
	}
	if !in.Restore && !structural[in.Collection] {
		return nil, errf(http.StatusForbidden, "%s records are not deleted from the editor: switch them off on the view, or make them private", in.Collection)
	}
	return s.afterWrite("edit delete", func(tx *store.Tx) error {
		return databank.DeleteRecord(tx, in.Collection, in.Key, in.Restore, origin)
	})
}

// addStyle gives a view a style record of its own, seeded from the default style as ordinary
// hand-written decisions, so it can be reverted field by field.
func (s *Server) addStyle(r *http.Request) (any, error) {
	var in struct {
		View string `json:"view"`
	}
	if err := body(r, &in); err != nil {
		return nil, err
	}
	if in.View == "" {
		return nil, errf(http.StatusBadRequest, "view is required")
	}
	fields := map[string]any{}
	def, _ := domain.ToGeneric(render.DefaultStyle).(map[string]any)
	for k, v := range def {
		if k != "key" {
			fields[k] = v
		}
	}
	fields["view"] = in.View
	return s.afterWrite("edit add", func(tx *store.Tx) error {
		return databank.AddRecord(tx, "styles", in.View+"-style", fields, origin)
	})
}

// publicView projects the store for the public and finds one view, as `halcyon pdf` does.
func (s *Server) publicView(key string) (*projection.View, error) {
	pub, _, _, err := projection.FromStore(s.Store.R(), s.Now())
	if err != nil {
		var be *projection.BuildError
		if errors.As(err, &be) {
			return nil, &detailsError{err: errf(http.StatusConflict, "%s", be.Reason), details: be.Issues}
		}
		return nil, err
	}
	for i := range pub.Views {
		if pub.Views[i].Key == key {
			return &pub.Views[i], nil
		}
	}
	return nil, errf(http.StatusNotFound, "no view %q", key)
}

// viewLang is the language asked for when the store has it, else the view's own.
func viewLang(v *projection.View, lang string, configured []string) string {
	if slices.Contains(configured, lang) {
		return lang
	}
	return render.LanguageOf(v.Export.View, langs.Main(configured))
}

// languages are the store's languages, main first.
func (s *Server) languages() []string { return databank.Languages(s.Store.R()) }

// latexSource is the LaTeX of one view, from the same projection the Preview tab shows.
func (s *Server) latexSource(r *http.Request) (any, error) {
	key := r.URL.Query().Get("view")
	v, err := s.publicView(key)
	if err != nil {
		return nil, err
	}
	lang := viewLang(v, r.URL.Query().Get("lang"), s.languages())
	tex, err := render.View(v.Export, lang)
	if err != nil {
		return nil, err
	}
	return map[string]any{"view": key, "lang": lang, "tex": tex, "engines": orEmpty(render.Available())}, nil
}

func orEmpty(l []string) []string {
	if l == nil {
		return []string{}
	}
	return l
}

// latexDir is where the Design tab's sources and PDFs go: the public export's latex/ folder.
func (s *Server) latexDir() string { return filepath.Join(s.Root, "out", "latex") }

// latexCompile writes out/latex/<view>.tex and compiles it when a TeX engine is around.
func (s *Server) latexCompile(r *http.Request) (any, error) {
	var in struct {
		View    string `json:"view"`
		Lang    string `json:"lang"`
		Compile *bool  `json:"compile"`
	}
	if err := body(r, &in); err != nil {
		return nil, err
	}
	v, err := s.publicView(in.View)
	if err != nil {
		return nil, err
	}
	lang := viewLang(v, in.Lang, s.languages())
	src, err := render.View(v.Export, lang)
	if err != nil {
		return nil, err
	}
	res, err := render.Typeset(s.latexDir(), in.View, src, in.Compile == nil || *in.Compile)
	if err != nil {
		return nil, err
	}
	res.InLanguage(lang)
	return map[string]any{"ok": res.OK, "tex": res.Tex, "pdf": res.PDF, "engine": res.Engine, "pages": res.Pages,
		"log": res.Log, "source": src}, nil
}

var pdfName = regexp.MustCompile(`^[a-z0-9-]+\.pdf$`)

// pdf serves a compiled view for the viewer in the Design tab.
func (s *Server) pdf(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !pdfName.MatchString(name) {
		s.fail(w, errf(http.StatusBadRequest, "not a PDF name"))
		return
	}
	b, err := os.ReadFile(filepath.Join(s.latexDir(), name))
	if err != nil {
		s.fail(w, errf(http.StatusNotFound, "not found"))
		return
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(b)
}

// export writes out/ exactly as `halcyon export` does (it runs that command).
func (s *Server) export(r *http.Request) (any, error) {
	out, _, code := cli.Exec(contextOf(), s.Root, store.ActorUI, []string{"export"}, nil)
	var v map[string]any
	if err := json.Unmarshal(out, &v); err != nil {
		return nil, errors.New(strings.TrimSpace(string(out)))
	}
	if code != 0 {
		msg, _ := v["error"].(string)
		return nil, errf(http.StatusConflict, "%s", msg)
	}
	v["written"] = v["public"] // the name the ported page reads
	return v, nil
}
