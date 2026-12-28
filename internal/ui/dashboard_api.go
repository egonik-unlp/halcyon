package ui

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"

	"halcyon/internal/apps"
	"halcyon/internal/domain"
	"halcyon/internal/hints"
	"halcyon/internal/projection"
	"halcyon/internal/proposals"
	"halcyon/internal/push"
	"halcyon/internal/search"
	"halcyon/internal/store"
	"halcyon/internal/sweep"
)

// The Dashboard tab (task 5.5, spec web-ui "The local dashboard edits state but never runs a model"),
// ported from project-cover-letter's gui.ts. It shows the same projection the companion gets, with
// edit controls; its writes are the four the legacy dashboard allowed (an event, an event's note, a
// candidate decision, a match decision) plus an application's contacts, and go through the same
// services as the CLI. No endpoint
// here starts a model run. What never leaves the machine (research, citations, form answers, checks)
// is under /api/local/.

func (s *Server) dashboardRoutes() {
	s.api("GET /api/dashboard", func(r *http.Request) (any, error) {
		// The revision first, as a push reads it: a write in between shows up at the next fetch.
		rev, err := s.Store.Revision(contextOf())
		if err != nil {
			return nil, err
		}
		d, err := projection.DashboardFromStore(s.Store.R(), s.Now(), true)
		if err != nil {
			return nil, err
		}
		d.Revision = rev
		return d, nil
	})
	s.api("POST /api/edit/{kind}", s.dashboardEdit)
	s.mux.HandleFunc("GET /api/app/{id}/file/{name...}", s.appFile)
	s.api("GET /api/local/app/{id}", s.localExtras)
	// Where the companion stands, for the top bar: set up or not, pushed, waiting, failing.
	s.api("GET /api/push", func(r *http.Request) (any, error) {
		if s.Push == nil {
			return push.WatchStatus{}, nil
		}
		return s.Push.Status(), nil
	})
}

var (
	eventIDRe = regexp.MustCompile(`^e\d+$`)
	isoDay    = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
)

func (s *Server) dashboardEdit(r *http.Request) (any, error) {
	kind := r.PathValue("kind")
	switch kind {
	case "event":
		var in struct {
			AppID       string `json:"appId"`
			Type        string `json:"type"`
			Date        string `json:"date"`
			DateUnknown bool   `json:"dateUnknown"`
			Note        string `json:"note"`
		}
		if err := body(r, &in); err != nil {
			return nil, err
		}
		if in.Date != "" && in.DateUnknown {
			return nil, errf(http.StatusBadRequest, "give either a date or date unknown, not both")
		}
		if in.Date != "" && !isoDay.MatchString(in.Date) {
			return nil, errf(http.StatusBadRequest, "date must be YYYY-MM-DD")
		}
		if len(in.Note) > 1000 {
			return nil, errf(http.StatusBadRequest, "the note is longer than 1000 characters")
		}
		if in.Type == "approved" {
			// An approval reviews the package as it stands (D19); it is recorded from the package view.
			return nil, errf(http.StatusBadRequest, "approve the package from its review, not as an event")
		}
		var e apps.Event
		err := s.write("app event", func(tx *store.Tx) (err error) {
			e, err = apps.AddEvent(tx, in.AppID, apps.NewEvent{Type: in.Type, Date: in.Date, DateUnknown: in.DateUnknown,
				Note: strings.TrimSpace(in.Note), Source: apps.Source{Kind: "manual"}})
			return err
		})
		if err != nil {
			return nil, err
		}
		return map[string]any{"ok": true, "eventId": e.ID}, nil

	case "note":
		var in struct {
			AppID   string `json:"appId"`
			EventID string `json:"eventId"`
			Note    string `json:"note"`
		}
		if err := body(r, &in); err != nil {
			return nil, err
		}
		if !eventIDRe.MatchString(in.EventID) || len(in.Note) > 1000 {
			return nil, errf(http.StatusBadRequest, "bad event id or note")
		}
		if err := s.write("app note", func(tx *store.Tx) error {
			_, err := apps.SetEventNote(tx, in.AppID, in.EventID, in.Note)
			return err
		}); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true}, nil

	case "contact":
		var in struct {
			AppID  string `json:"appId"`
			Name   string `json:"name"`
			Email  string `json:"email"`
			Role   string `json:"role"`
			Note   string `json:"note"`
			Remove string `json:"remove"`
		}
		if err := body(r, &in); err != nil {
			return nil, err
		}
		if len(in.Name) > 200 || len(in.Email) > 320 || len(in.Role) > 200 || len(in.Note) > 1000 || len(in.Remove) > 320 {
			return nil, errf(http.StatusBadRequest, "a contact field is too long")
		}
		var a *apps.Application
		err := s.write("app contact", func(tx *store.Tx) (err error) {
			if in.Remove != "" {
				a, err = apps.RemoveContact(tx, in.AppID, in.Remove)
				return err
			}
			a, _, err = apps.SetContact(tx, in.AppID, apps.Contact{Name: in.Name, Email: in.Email, Role: in.Role, Note: in.Note})
			return err
		})
		if err != nil {
			if errors.Is(err, apps.ErrNotFound) {
				return nil, errf(http.StatusNotFound, "%v", err)
			}
			return nil, errf(http.StatusBadRequest, "%v", err)
		}
		return map[string]any{"ok": true, "contacts": a.Contacts}, nil

	case "candidate":
		var in struct {
			ID       string `json:"id"`
			Decision string `json:"decision"`
			Reason   string `json:"reason"`
		}
		if err := body(r, &in); err != nil {
			return nil, err
		}
		var c *search.Candidate
		var err error
		switch in.Decision {
		case "approve":
			err = s.write("cand approve", func(tx *store.Tx) (err error) { c, err = search.Approve(tx, in.ID); return err })
		case "dismiss":
			reason := strings.TrimSpace(in.Reason)
			if reason == "" || len(reason) > 200 {
				return nil, errf(http.StatusBadRequest, "a reason is required (at most 200 characters)")
			}
			err = s.write("cand dismiss", func(tx *store.Tx) (err error) { c, err = search.Dismiss(tx, in.ID, reason); return err })
		default:
			return nil, errf(http.StatusBadRequest, "decision must be approve or dismiss")
		}
		if err != nil {
			return nil, conflictIfAlready(err)
		}
		return map[string]any{"ok": true, "state": c.State}, nil

	case "match":
		var in struct {
			Key    string `json:"key"`
			Action string `json:"action"`
			AppID  string `json:"appId"`
			Type   string `json:"type"`
		}
		if err := body(r, &in); err != nil {
			return nil, err
		}
		switch in.Action {
		case "unrelated":
			if err := s.write("sweep unrelated", func(tx *store.Tx) error { _, err := sweep.MarkUnrelated(tx, in.Key); return err }); err != nil {
				return nil, conflictIfAlready(err)
			}
			return map[string]any{"ok": true}, nil
		case "confirm":
			var res *sweep.Confirmed
			if err := s.write("sweep confirm", func(tx *store.Tx) (err error) {
				res, err = sweep.Confirm(tx, in.Key, sweep.Correction{AppID: in.AppID, Type: in.Type})
				return err
			}); err != nil {
				return nil, conflictIfAlready(err)
			}
			return map[string]any{"ok": true, "appId": res.Application, "eventId": res.Event.ID}, nil
		}
		return nil, errf(http.StatusBadRequest, "action must be confirm or unrelated")
	}
	return nil, errf(http.StatusNotFound, "no such edit")
}

func conflictIfAlready(err error) error {
	if strings.Contains(err.Error(), "already") {
		return errf(http.StatusConflict, "%v", err)
	}
	return err
}

// appFile serves exactly the files the projection lists for an application, as the companion does.
func (s *Server) appFile(w http.ResponseWriter, r *http.Request) {
	q := s.Store.R()
	a, err := apps.Get(q, r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	d, err := projection.DashboardFromStore(q, s.Now(), true)
	if err != nil {
		s.fail(w, err)
		return
	}
	for _, da := range d.Applications {
		if da.ID != a.ID {
			continue
		}
		ref, ok := da.Files[r.PathValue("name")]
		if !ok {
			break
		}
		b, err := store.DocumentBytes(q, ref.Document)
		if err != nil {
			s.fail(w, err)
			return
		}
		w.Header().Set("Content-Type", ref.Type)
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Write(b)
		return
	}
	s.fail(w, errf(http.StatusNotFound, "no such file"))
}

type citeRef struct {
	Ref   string  `json:"ref"`
	Label *string `json:"label"`
}

type citedClaim struct {
	Text    string    `json:"text"`
	Framing bool      `json:"framing"`
	Cite    []citeRef `json:"cite"`
}

type checkInfo struct {
	Artifact string          `json:"artifact"`
	Kind     string          `json:"kind"`
	Lang     string          `json:"lang"`
	Revision int64           `json:"revision"`
	Result   json.RawMessage `json:"result,omitempty"` // as internal/check stored it
}

type answersInfo struct {
	Lang   string       `json:"lang"`
	Body   string       `json:"body"`
	Claims []citedClaim `json:"claims"`
}

// localExtras is what the package view adds on this machine only: research, citations with what
// each rests on, form answers, check results and whether the package may be approved or submitted.
func (s *Server) localExtras(r *http.Request) (any, error) {
	q := s.Store.R()
	pkg, err := apps.Open(q, r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	out := map[string]any{"research": nil, "citations": map[string][]citedClaim{}, "answers": []answersInfo{}, "checks": []checkInfo{}}
	if pkg.Research != nil {
		out["research"] = pkg.Research.Body
	}
	labels := s.citeLabels(q)
	cited := func(cs []apps.Claim) []citedClaim {
		res := []citedClaim{}
		for _, c := range cs {
			cc := citedClaim{Text: c.Text, Framing: c.Framing, Cite: []citeRef{}}
			for _, ref := range c.Cite {
				cc.Cite = append(cc.Cite, citeRef{Ref: ref, Label: labels(ref)})
			}
			res = append(res, cc)
		}
		return res
	}
	citations := out["citations"].(map[string][]citedClaim)
	var answers []answersInfo
	var checks []checkInfo
	for _, art := range pkg.Artifacts {
		full, err := apps.GetArtifact(q, art.ID)
		if err != nil {
			return nil, err
		}
		switch art.Kind {
		case "letter":
			citations[art.Lang] = cited(full.Claims)
		case "answers":
			answers = append(answers, answersInfo{Lang: art.Lang, Body: full.Body, Claims: cited(full.Claims)})
		}
		ci := checkInfo{Artifact: art.ID, Kind: art.Kind, Lang: art.Lang, Revision: art.Revision}
		if art.Check != "" && art.Check != "{}" {
			ci.Result = json.RawMessage(art.Check)
		}
		checks = append(checks, ci)
	}
	if answers != nil {
		out["answers"] = answers
	}
	if checks != nil {
		out["checks"] = checks
	}
	ready, err := apps.ReadyBlocker(q, pkg.ID)
	if err != nil {
		return nil, err
	}
	submit, err := apps.SubmitGate(q, pkg.ID, s.Now())
	if err != nil {
		return nil, err
	}
	out["readyBlocker"], out["submitGate"] = ready, submit
	return out, nil
}

// citeLabels gives a short label for a citation, so the page shows what a claim rests on: a hint's
// safe phrasing, a proposal's label, or a databank record's title.
func (s *Server) citeLabels(q store.Queryer) func(string) *string {
	var records map[string]any
	var order []string
	loaded := false
	return func(ref string) *string {
		switch {
		case strings.HasPrefix(ref, "hint:"):
			if h, err := hints.Find(q, ref); err == nil {
				return &h.CanSay
			}
			return nil
		case strings.HasPrefix(ref, "proposal:"):
			if p, err := proposals.Get(q, strings.TrimPrefix(ref, "proposal:")); err == nil {
				return &p.Label
			}
			return nil
		}
		if !loaded {
			loaded = true
			if b, err := build(q, s.Now()); err == nil && b.Data != nil {
				records, _ = domain.ToGeneric(b.Data).(map[string]any)
				order = b.Languages
			}
		}
		collection, key, _ := strings.Cut(ref, "/")
		var rec map[string]any
		switch v := records[collection].(type) {
		case map[string]any:
			rec = v
		case []any:
			for _, x := range v {
				if m, ok := x.(map[string]any); ok && m["key"] == key {
					rec = m
					break
				}
			}
		}
		for _, field := range []string{"title", "name", "label", "organization", "degree", "role", "bullet", "headline", "text", "fullName"} {
			switch v := rec[field].(type) {
			case string:
				if strings.TrimSpace(v) != "" {
					return &v
				}
			case map[string]any:
				for _, l := range order {
					if t, ok := v[l].(string); ok && strings.TrimSpace(t) != "" {
						return &t
					}
				}
			}
		}
		return nil
	}
}
