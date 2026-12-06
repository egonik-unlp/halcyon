package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"net/http"
	"slices"
	"strconv"

	"halcyon/internal/hints"
	"halcyon/internal/proposals"
	"halcyon/internal/store"
	"halcyon/internal/voice"
)

// The Inbox (task 5.4, spec fact-proposals): the review queue in the shape project-cv's inbox tab
// read, so the ported page keeps its topics, plans and diffs. Each proposal's `file` is its id; the
// typed relations stand in for the ones the legacy tab guessed from notes. New here: hint proposals
// and what a voice compile drafted (observations, rules from recurring feedback).

// inboxRecord is one record of a facts proposal, as its source document carries it.
type inboxRecord = map[string]any

type inboxBlock struct {
	Received        string   `json:"received"`
	From            string   `json:"from"`
	Status          string   `json:"status"`
	Questions       []string `json:"questions"`
	SchemaGaps      []string `json:"schemaGaps"`
	Answered        []string `json:"answered"`
	DecidedAt       string   `json:"decidedAt,omitempty"`
	Reason          string   `json:"reason,omitempty"`
	AcceptedAs      string   `json:"acceptedAs,omitempty"`
	ExcludedRecords []string `json:"excludedRecords,omitempty"`
}

type inboxProposal struct {
	ID       string        `json:"id"`
	Label    string        `json:"label"`
	Document string        `json:"document,omitempty"`
	Lang     string        `json:"lang,omitempty"`
	Notes    string        `json:"notes,omitempty"`
	Records  []inboxRecord `json:"records"`
	Hints    []*hints.Hint `json:"hints,omitempty"`
	Inbox    inboxBlock    `json:"inbox"`
}

type inboxRelation struct {
	Type   string   `json:"type"` // replaces | replaces-part | after | related (the legacy tab's words)
	Target string   `json:"target"`
	Quote  string   `json:"quote,omitempty"`
	Shared []string `json:"shared"`
}

type inboxItem struct {
	File string `json:"file"`
	// MtimeMs is a fingerprint of the proposal's reviewable state. The page sends it back with each
	// decision, and a decision on a proposal that changed since it was shown is refused (the legacy
	// tab used the file's mtime for this).
	MtimeMs   uint32          `json:"mtimeMs"`
	Kind      string          `json:"kind"` // facts | hints
	OK        bool            `json:"ok"`
	Errors    []string        `json:"errors,omitempty"`
	Proposal  *inboxProposal  `json:"proposal,omitempty"`
	Blocker   *string         `json:"blocker"`
	Relations []inboxRelation `json:"relations"`
}

var relationWord = map[string]string{
	"supersedes_all":    "replaces",
	"supersedes_shared": "replaces-part",
	"depends_on":        "after",
	"related":           "related",
}

func (s *Server) inboxRoutes() {
	s.api("GET /api/inbox", func(r *http.Request) (any, error) { return s.inbox() })
	s.api("POST /api/inbox/{id}/answer", s.inboxAnswer)
	s.api("POST /api/inbox/{id}/accept", s.inboxAccept)
	s.api("POST /api/inbox/{id}/reject", s.inboxReject)

	s.api("GET /api/inbox/voice", func(r *http.Request) (any, error) { return s.voiceDrafts() })
	s.api("POST /api/inbox/voice/observations/{id}", s.voiceObservationDecision)
	s.api("POST /api/inbox/voice/rules/{id}", s.voiceRuleDecision)
}

func fingerprint(p *proposals.Proposal) uint32 {
	h := fnv.New32a()
	b, _ := json.Marshal([]any{p.Status, p.Questions, p.SchemaGaps, p.Answered, p.DecidedAt})
	h.Write(b)
	return h.Sum32()
}

func (s *Server) inbox() ([]*inboxItem, error) {
	q := s.Store.R()
	all, err := proposals.List(q, "")
	if err != nil {
		return nil, err
	}
	allHints, err := hints.All(q)
	if err != nil {
		return nil, err
	}
	keys := map[string][]string{}
	out := []*inboxItem{}
	for _, p := range all {
		item := &inboxItem{File: p.ID, MtimeMs: fingerprint(p), Kind: p.Kind, OK: true, Relations: []inboxRelation{}}
		prop := &inboxProposal{ID: p.ID, Label: p.Label, Notes: p.Notes, Records: []inboxRecord{}, Inbox: inboxBlock{
			Received: p.Received, From: p.Origin, Status: p.Status, Questions: p.Questions, SchemaGaps: p.SchemaGaps,
			Answered: p.Answered, DecidedAt: p.DecidedAt, Reason: p.Reason, AcceptedAs: p.AcceptedSource,
			ExcludedRecords: p.Excluded,
		}}
		if p.Kind == "facts" {
			if err := readProposalDocument(q, p.Document, prop); err != nil {
				item.OK, item.Errors = false, []string{err.Error()}
			}
		} else {
			for _, h := range allHints {
				if h.Proposal == p.ID {
					prop.Hints = append(prop.Hints, h)
				}
			}
		}
		for _, r := range prop.Records {
			keys[p.ID] = append(keys[p.ID], fmt.Sprint(r["collection"], "/", r["key"]))
		}
		item.Proposal = prop
		if why, err := proposals.AcceptBlocker(q, p); err != nil {
			return nil, err
		} else if why != "" {
			item.Blocker = &why
		}
		out = append(out, item)
	}
	for i, p := range all {
		for _, r := range p.Relations {
			shared := []string{}
			for _, k := range keys[r.Other] {
				if slices.Contains(keys[p.ID], k) {
					shared = append(shared, k)
				}
			}
			out[i].Relations = append(out[i].Relations, inboxRelation{Type: relationWord[r.Kind], Target: r.Other, Quote: r.Sentence, Shared: shared})
		}
	}
	return out, nil
}

// readProposalDocument fills the source fields (id, document, lang, records) from the stored file.
func readProposalDocument(q store.Queryer, doc string, prop *inboxProposal) error {
	raw, err := store.DocumentBytes(q, doc)
	if err != nil {
		return err
	}
	var src struct {
		ID       string        `json:"id"`
		Document string        `json:"document"`
		Lang     string        `json:"lang"`
		Records  []inboxRecord `json:"records"`
	}
	if err := json.Unmarshal(raw, &src); err != nil {
		return fmt.Errorf("the stored proposal is not valid JSON: %v", err)
	}
	prop.ID, prop.Document, prop.Lang = src.ID, src.Document, src.Lang
	if src.Records != nil {
		prop.Records = src.Records
	}
	return nil
}

// fresh finds the proposal and refuses a decision taken on a state the page no longer shows.
func (s *Server) fresh(tx store.Queryer, id string, seen json.Number) (*proposals.Proposal, error) {
	p, err := proposals.Get(tx, id)
	if err != nil {
		return nil, err
	}
	if n, err := strconv.ParseUint(seen.String(), 10, 32); err != nil || uint32(n) != fingerprint(p) {
		return nil, &detailsError{err: errf(http.StatusConflict, "this proposal changed since it was shown; reload before deciding"),
			details: map[string]bool{"stale": true}}
	}
	return p, nil
}

func (s *Server) inboxAnswer(r *http.Request) (any, error) {
	var in struct {
		MtimeMs  json.Number `json:"mtimeMs"`
		Kind     string      `json:"kind"`
		Expected string      `json:"expected"`
		Text     string      `json:"text"`
	}
	if err := body(r, &in); err != nil {
		return nil, err
	}
	if in.Kind != "question" && in.Kind != "gap" {
		return nil, errf(http.StatusBadRequest, "kind must be question or gap")
	}
	id := r.PathValue("id")
	err := s.write("proposals answer", func(tx *store.Tx) error {
		if _, err := s.fresh(tx, id, in.MtimeMs); err != nil {
			return err
		}
		var err error
		if in.Kind == "gap" {
			_, err = proposals.SettleGap(tx, id, in.Expected, in.Text)
		} else {
			_, err = proposals.Answer(tx, id, in.Expected, in.Text)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true}, nil
}

func (s *Server) inboxAccept(r *http.Request) (any, error) {
	var in struct {
		MtimeMs json.Number `json:"mtimeMs"`
		Exclude []string    `json:"exclude"`
	}
	if err := body(r, &in); err != nil {
		return nil, err
	}
	id := r.PathValue("id")
	var res *proposals.AcceptResult
	err := s.write("proposals accept", func(tx *store.Tx) error {
		if _, err := s.fresh(tx, id, in.MtimeMs); err != nil {
			return err
		}
		var err error
		res, err = proposals.Accept(tx, id, in.Exclude)
		return err
	})
	var refused *proposals.BuildRefused
	if errors.As(err, &refused) {
		return nil, &detailsError{err: errf(http.StatusConflict, "the build does not pass with this source; nothing was changed"), details: refused.Details}
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{"acceptedAs": res.Source, "newQuestions": res.NewQuestions, "kind": res.Proposal.Kind}, nil
}

func (s *Server) inboxReject(r *http.Request) (any, error) {
	var in struct {
		MtimeMs json.Number `json:"mtimeMs"`
		Reason  string      `json:"reason"`
	}
	if err := body(r, &in); err != nil {
		return nil, err
	}
	id := r.PathValue("id")
	err := s.write("proposals reject", func(tx *store.Tx) error {
		if _, err := s.fresh(tx, id, in.MtimeMs); err != nil {
			return err
		}
		_, err := proposals.Reject(tx, id, in.Reason)
		return err
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"file": id, "status": "rejected"}, nil
}

/* ------------------------------------------------------------ voice drafts -- */

type voiceDraftState struct {
	Observations []voice.Observation  `json:"observations"`
	Rules        []voice.RuleProposal `json:"rules"`
	Runs         map[string]runInfo   `json:"runs"` // the batch runs that drafted them, by id
	Cites        map[string]citeInfo  `json:"cites"`
}

// runInfo is where a draft came from (spec batch-jobs "Which prompt produced this").
type runInfo struct {
	ID            int64  `json:"id"`
	Job           string `json:"job"`
	Model         string `json:"model"`
	PromptVersion string `json:"promptVersion"`
	StartedAt     string `json:"startedAt"`
}

func (s *Server) voiceDrafts() (*voiceDraftState, error) {
	q := s.Store.R()
	obs, rules, err := voice.Drafts(q)
	if err != nil {
		return nil, err
	}
	st := &voiceDraftState{Observations: obs, Rules: rules, Cites: map[string]citeInfo{}, Runs: map[string]runInfo{}}
	addRun := func(id int64) {
		key := strconv.FormatInt(id, 10)
		if _, ok := st.Runs[key]; ok || id == 0 {
			return
		}
		var ri runInfo
		if err := q.QueryRow(`SELECT id, job, model, prompt_version, started_at FROM batch_runs WHERE id = ?`, id).
			Scan(&ri.ID, &ri.Job, &ri.Model, &ri.PromptVersion, &ri.StartedAt); err == nil {
			st.Runs[key] = ri
		}
	}
	for _, r := range rules {
		addRun(r.RunID)
	}
	for _, o := range obs {
		addRun(o.RunID)
		for _, id := range o.Cites {
			if _, ok := st.Cites[id]; !ok {
				st.Cites[id] = documentCite(q, id)
			}
		}
	}
	return st, nil
}

func documentCite(q store.Queryer, id string) citeInfo {
	var c citeInfo
	if err := q.QueryRow(`SELECT label, kind, authorship FROM documents WHERE id = ?`, id).Scan(&c.Label, &c.Kind, &c.Authorship); err != nil {
		c.Label = id
	}
	return c
}

func draftID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return 0, errf(http.StatusBadRequest, "bad id")
	}
	return id, nil
}

func (s *Server) voiceObservationDecision(r *http.Request) (any, error) {
	id, err := draftID(r)
	if err != nil {
		return nil, err
	}
	var in struct{ Action string }
	if err := body(r, &in); err != nil {
		return nil, err
	}
	var fn func(*store.Tx, int64) error
	switch in.Action {
	case "accept":
		fn = voice.AcceptObservation
	case "reject":
		fn = voice.RejectObservation
	default:
		return nil, errf(http.StatusBadRequest, "action must be accept or reject")
	}
	if err := s.write("voice observation "+in.Action, func(tx *store.Tx) error { return fn(tx, id) }); err != nil {
		return nil, err
	}
	return s.voiceDrafts()
}

func (s *Server) voiceRuleDecision(r *http.Request) (any, error) {
	id, err := draftID(r)
	if err != nil {
		return nil, err
	}
	var in struct{ Action, Text, Section, Lang string }
	if err := body(r, &in); err != nil {
		return nil, err
	}
	switch in.Action {
	case "accept":
		err = s.write("voice rule accept", func(tx *store.Tx) error {
			_, err := voice.AcceptRuleProposal(tx, id, in.Text, in.Section, in.Lang)
			return err
		})
	case "reject":
		err = s.write("voice rule reject", func(tx *store.Tx) error { return voice.RejectRuleProposal(tx, id) })
	default:
		return nil, errf(http.StatusBadRequest, "action must be accept or reject")
	}
	if err != nil {
		return nil, err
	}
	return s.voiceDrafts()
}
