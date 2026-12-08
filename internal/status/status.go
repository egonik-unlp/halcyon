// Package status summarises open work from the store and the log (spec agent-interface: status instead
// of a hand-written handoff), so a new session can carry on where the last one stopped.
package status

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"halcyon/internal/apps"
	"halcyon/internal/databank"
	"halcyon/internal/gmail"
	"halcyon/internal/proposals"
	"halcyon/internal/reconcile"
	"halcyon/internal/search"
	"halcyon/internal/store"
	"halcyon/internal/sweep"
)

// Package is an application that has not gone out yet, with what it waits for.
type Package struct {
	ID      string `json:"id"`
	Company string `json:"company"`
	Role    string `json:"role,omitempty"`
	State   string `json:"state"`  // drafting | not checked | check failing | ready for review | approved
	Detail  string `json:"detail"` // the blocker, or what to do next
}

// Blocked is a submission that stopped, with its reason.
type Blocked struct {
	ID      string `json:"id"`
	Company string `json:"company"`
	Date    string `json:"date"`
	Reason  string `json:"reason"`
}

// Upcoming is an interview or assessment still ahead.
type Upcoming struct {
	ID      string `json:"id"`
	Company string `json:"company"`
	Type    string `json:"type"`
	Date    string `json:"date"`
	Note    string `json:"note,omitempty"`
}

// Item is one line of a list: an id and what it is.
type Item struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

// Status is the open work.
type Status struct {
	Revision           int64            `json:"revision"`
	Packages           []Package        `json:"packages"`
	Blocked            []Blocked        `json:"blockedSubmissions"`
	Upcoming           []Upcoming       `json:"upcoming"`
	Proposals          []Item           `json:"pendingProposals"`
	NewCandidates      []Item           `json:"newCandidates"`
	ApprovedNotApplied []Item           `json:"approvedCandidates"`
	Matches            []Item           `json:"unconfirmedMatches"`
	Questions          []Item           `json:"openQuestions"`
	Inboxes            []Item           `json:"inboxes"`
	Recent             []store.LogEntry `json:"recent"`
	Reminders          []string         `json:"reminders"`
}

// Options say how much of the log to show and where the repository is (for the remote reminder).
type Options struct {
	Root   string
	Recent int // log entries to show; 0 means 15
}

var closed = map[string]bool{"rejected": true, "withdrawn": true, "offer": true, "no-reply": true}

// Read gathers the status.
func Read(q store.Queryer, now time.Time, o Options) (*Status, error) {
	st := &Status{Packages: []Package{}, Blocked: []Blocked{}, Upcoming: []Upcoming{}, Proposals: []Item{}, NewCandidates: []Item{},
		ApprovedNotApplied: []Item{}, Matches: []Item{}, Questions: []Item{}, Inboxes: []Item{}, Recent: []store.LogEntry{}, Reminders: []string{}}
	if err := q.QueryRow(`SELECT n FROM revision WHERE id = 1`).Scan(&st.Revision); err != nil {
		return nil, err
	}
	today := now.In(time.Local).Format("2006-01-02")

	list, err := apps.List(q)
	if err != nil {
		return nil, err
	}
	for _, a := range list {
		stage := ""
		if a.Stage != nil {
			stage = a.Stage.Stage
		}
		for _, e := range a.Events {
			if (e.Type == "interview" || e.Type == "assessment") && e.DateKnown && e.Date >= today {
				st.Upcoming = append(st.Upcoming, Upcoming{ID: a.ID, Company: a.Company, Type: e.Type, Date: e.Date, Note: e.Note})
			}
		}
		if stage == "submit-blocked" {
			st.Blocked = append(st.Blocked, Blocked{ID: a.ID, Company: a.Company, Date: a.Stage.Event.Date, Reason: a.Stage.Event.Note})
			continue
		}
		sent := slices.ContainsFunc(a.Events, func(e apps.Event) bool { return e.Type == "submitted" })
		if sent || closed[stage] || a.Status == "done" && stage != "" {
			continue
		}
		p := Package{ID: a.ID, Company: a.Company, Role: a.Role}
		arts, err := apps.Artifacts(q, a.ID)
		if err != nil {
			return nil, err
		}
		switch {
		case len(arts) == 0:
			p.State, p.Detail = "drafting", "no letter, CV or answers yet"
		default:
			why, err := apps.ReadyBlocker(q, a.ID)
			if err != nil {
				return nil, err
			}
			gate, err := apps.SubmitGate(q, a.ID, now)
			if err != nil {
				return nil, err
			}
			switch {
			case strings.Contains(why, "check fails"):
				p.State, p.Detail = "check failing", why
			case why != "":
				p.State, p.Detail = "not checked", why
			case gate != "":
				p.State, p.Detail = "ready for review", gate
			default:
				p.State, p.Detail = "approved", "approved; it can be submitted"
			}
		}
		st.Packages = append(st.Packages, p)
	}
	sort.SliceStable(st.Upcoming, func(i, j int) bool { return st.Upcoming[i].Date < st.Upcoming[j].Date })

	waiting, err := proposals.List(q, "waiting")
	if err != nil {
		return nil, err
	}
	for _, p := range waiting {
		text := fmt.Sprintf("%s, %s: %s", p.Kind, p.Status, p.Label)
		if len(p.ReplacedBy) > 0 {
			text += " (replaced by " + strings.Join(p.ReplacedBy, ", ") + ")"
		}
		st.Proposals = append(st.Proposals, Item{p.ID, text})
		for _, qu := range p.Questions {
			st.Questions = append(st.Questions, Item{p.ID, qu})
		}
	}

	for state, dst := range map[string]*[]Item{"new": &st.NewCandidates, "approved": &st.ApprovedNotApplied} {
		cs, err := search.List(q, state)
		if err != nil {
			return nil, err
		}
		for _, c := range cs {
			*dst = append(*dst, Item{c.ID, strings.TrimSpace(c.Company + " — " + c.Role)})
		}
	}

	pending, err := sweep.List(q, sweep.Pending)
	if err != nil {
		return nil, err
	}
	for _, m := range pending {
		what := ""
		if p := m.Proposal; p != nil {
			target := p.AppID
			if len(p.Candidates) > 0 {
				target = strings.Join(p.Candidates, " | ")
			} else if p.NewApplication != nil {
				target = "new: " + p.NewApplication.Company
			}
			what = fmt.Sprintf("%s → %s (%s)", target, p.Type, p.Confidence)
		}
		st.Matches = append(st.Matches, Item{m.Key, strings.TrimSpace(fmt.Sprintf("%s %s — %s", what, m.Date, m.Subject))})
	}
	unread := map[string]int{}
	news, err := sweep.List(q, sweep.New)
	if err != nil {
		return nil, err
	}
	for _, m := range news {
		unread[m.Inbox]++
	}
	inboxes, err := gmail.Inboxes(q, nil)
	if err != nil {
		return nil, err
	}
	for _, in := range inboxes {
		parts := []string{"last swept " + orNever(in.LastSwept)}
		if in.NeedsSignIn != "" {
			parts = append(parts, "needs sign-in ("+in.NeedsSignIn+"): halcyon gmail auth "+in.Inbox)
		}
		if n := unread[in.Inbox]; n > 0 {
			parts = append(parts, fmt.Sprintf("%d fetched message(s) not read yet", n))
		}
		if !in.FiltersOK {
			parts = append(parts, "filters need a sync")
		}
		if in.AuthorizedAt != "" {
			parts = append(parts, "authorized "+in.AuthorizedAt[:min(10, len(in.AuthorizedAt))])
		}
		st.Inboxes = append(st.Inboxes, Item{in.Inbox, strings.Join(parts, "; ")})
	}

	l, err := databank.Load(q)
	if err != nil {
		return nil, err
	}
	b := reconcile.Build(l.Sources, l.PerSource, l.Decisions, now, l.Options(reconcile.Options{}))
	for _, qu := range b.Questions {
		st.Questions = append(st.Questions, Item{qu.Path, string(qu.Kind) + ": " + qu.Reason})
	}

	n := o.Recent
	if n <= 0 {
		n = 15
	}
	lrows, err := q.Query(`SELECT id, ts, actor, op, keys_json, detail FROM log ORDER BY id DESC LIMIT ?`, n)
	if err != nil {
		return nil, err
	}
	for lrows.Next() {
		var e store.LogEntry
		var keys string
		if err := lrows.Scan(&e.ID, &e.TS, &e.Actor, &e.Op, &keys, &e.Detail); err != nil {
			lrows.Close()
			return nil, err
		}
		_ = json.Unmarshal([]byte(keys), &e.Keys)
		st.Recent = append(st.Recent, e)
	}
	lrows.Close()
	slices.Reverse(st.Recent)

	if url := remote(o.Root); url != "" {
		st.Reminders = append(st.Reminders, fmt.Sprintf("this repository has a remote (%s): confirm it is private before pushing dump/, which holds private data", url))
	}
	return st, nil
}

var remoteURL = regexp.MustCompile(`(?m)^\s*url\s*=\s*(\S+)`)

// remote is the first remote URL in the repository's git config, or "".
func remote(root string) string {
	if root == "" {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(root, ".git", "config"))
	if err != nil {
		return ""
	}
	if m := remoteURL.FindSubmatch(b); m != nil {
		return string(m[1])
	}
	return ""
}

func orNever(s string) string {
	if s == "" {
		return "never"
	}
	return s
}
