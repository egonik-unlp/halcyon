package ui

import (
	"net/http"
	"strconv"

	"halcyon/internal/store"
	"halcyon/internal/voice"
)

// Edit › Voice (task 5.3, spec voice-guide): the rules are the owner's and are edited only here;
// observations (compiled from their own writing) and feedback (their explicit comments) are read-only.

type citeInfo struct {
	Label      string `json:"label"`
	Kind       string `json:"kind"`
	Authorship string `json:"authorship"`
}

type voiceState struct {
	*voice.Page
	// Cites labels the documents observations cite, so each shows what it rests on.
	Cites map[string]citeInfo `json:"cites"`
	// Pending is what a compile left in the review queue (Inbox).
	Pending struct {
		Observations int `json:"observations"`
		Rules        int `json:"rules"`
	} `json:"pending"`
}

func (s *Server) voiceRoutes() {
	s.api("GET /api/voice", func(r *http.Request) (any, error) { return s.voiceState() })
	s.api("POST /api/voice/rules", func(r *http.Request) (any, error) {
		var in struct{ Text, Section, Lang string }
		if err := body(r, &in); err != nil {
			return nil, err
		}
		return s.voiceWrite("voice rule add", func(tx *store.Tx) error {
			_, err := voice.AddRule(tx, in.Text, in.Section, in.Lang)
			return err
		})
	})
	s.api("PUT /api/voice/rules/{id}", func(r *http.Request) (any, error) {
		id, err := ruleID(r)
		if err != nil {
			return nil, err
		}
		var in struct{ Text, Section, Lang string }
		if err := body(r, &in); err != nil {
			return nil, err
		}
		return s.voiceWrite("voice rule set", func(tx *store.Tx) error {
			_, err := voice.SetRule(tx, id, in.Text, in.Section, in.Lang)
			return err
		})
	})
	s.api("DELETE /api/voice/rules/{id}", func(r *http.Request) (any, error) {
		id, err := ruleID(r)
		if err != nil {
			return nil, err
		}
		return s.voiceWrite("voice rule delete", func(tx *store.Tx) error { return voice.DeleteRule(tx, id) })
	})
}

func ruleID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return 0, errf(http.StatusBadRequest, "bad rule id")
	}
	return id, nil
}

func (s *Server) voiceWrite(op string, fn func(tx *store.Tx) error) (any, error) {
	if err := s.write(op, fn); err != nil {
		return nil, err
	}
	return s.voiceState()
}

func (s *Server) voiceState() (*voiceState, error) {
	q := s.Store.R()
	p, err := voice.Read(q, false)
	if err != nil {
		return nil, err
	}
	st := &voiceState{Page: p, Cites: map[string]citeInfo{}}
	for _, o := range p.Observations {
		for _, id := range o.Cites {
			if _, ok := st.Cites[id]; ok {
				continue
			}
			st.Cites[id] = documentCite(q, id)
		}
	}
	st.Pending.Observations, st.Pending.Rules, err = voice.PendingDrafts(q)
	return st, err
}
