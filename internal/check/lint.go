package check

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"halcyon/internal/domain"
	"halcyon/internal/store"
)

// Finding is one thing lint noticed across the store.
type Finding struct {
	Kind    string `json:"kind"`    // stale-citation | record-in-no-view | open-question | superseded-pending | hint-unused
	Subject string `json:"subject"` // the artifact, record, path, proposal or hint concerned
	Message string `json:"message"`
}

// LintReport is everything lint found, in a stable order.
type LintReport struct {
	Findings []Finding      `json:"findings"`
	Counts   map[string]int `json:"counts"`
	// Unbaselined counts artifacts whose citations have no baseline yet (never checked since written).
	Unbaselined int `json:"unbaselined"`
}

// LintKinds are the kinds of finding, in report order.
var LintKinds = []string{"stale-citation", "record-in-no-view", "open-question", "superseded-pending", "hint-unused"}

// masthead and structure are collections no section shows by design.
var notSectioned = map[string]bool{"views": true, "groups": true, "sections": true, "styles": true, "contact": true, "links": true}

// Lint looks for drift across the whole store (spec citation-check, store-wide lint).
func Lint(q store.Queryer, now time.Time) (*LintReport, error) {
	c, err := Load(q, now)
	if err != nil {
		return nil, err
	}
	r := &LintReport{Findings: []Finding{}, Counts: map[string]int{}}
	add := func(kind, subject, format string, args ...any) {
		r.Findings = append(r.Findings, Finding{Kind: kind, Subject: subject, Message: fmt.Sprintf(format, args...)})
		r.Counts[kind]++
	}

	// Citations whose target changed after the artifact was written.
	rows, err := q.Query(`SELECT b.artifact_id, b.target, b.fingerprint, b.origin FROM citation_baselines b ORDER BY b.artifact_id, b.target`)
	if err != nil {
		return nil, err
	}
	type baseline struct{ artifact, target, fp, origin string }
	var bs []baseline
	for rows.Next() {
		var b baseline
		if err := rows.Scan(&b.artifact, &b.target, &b.fp, &b.origin); err != nil {
			rows.Close()
			return nil, err
		}
		bs = append(bs, b)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, b := range bs {
		cur, ok := c.Fingerprint(b.target)
		switch {
		case !ok:
			add("stale-citation", b.artifact, "cites %s, which is no longer in the databank", b.target)
		case cur != b.fp:
			add("stale-citation", b.artifact, "cites %s, which changed after it was written (baseline: %s)", b.target, b.origin)
		}
	}
	if err := q.QueryRow(`SELECT count(DISTINCT c.artifact_id) FROM citations c
		WHERE c.targets_json <> '[]' AND NOT EXISTS (SELECT 1 FROM citation_baselines b WHERE b.artifact_id = c.artifact_id)`).Scan(&r.Unbaselined); err != nil {
		return nil, err
	}

	// Records shown in no view.
	if c.Public != nil {
		shown := map[string]bool{}
		for _, v := range c.Public.Views {
			b, err := json.Marshal(v.Export)
			if err != nil {
				return nil, err
			}
			var m map[string]any
			if err := json.Unmarshal(b, &m); err != nil {
				return nil, err
			}
			for coll, list := range m {
				l, _ := list.([]any)
				for _, rec := range l {
					if rm, ok := rec.(map[string]any); ok {
						shown[coll+"/"+fmt.Sprint(rm["key"])] = true
					}
				}
			}
		}
		for _, coll := range domain.Collections {
			if notSectioned[coll] {
				continue
			}
			list, _ := c.records[coll].([]any)
			for _, rec := range list {
				rm, _ := rec.(map[string]any)
				ref := coll + "/" + fmt.Sprint(rm["key"])
				if !shown[ref] {
					add("record-in-no-view", ref, "appears in no view, so nothing renders it")
				}
			}
		}
	}

	// Open reconciliation questions.
	if c.Built != nil {
		qs := slices.Clone(c.Built.Questions)
		sort.SliceStable(qs, func(i, j int) bool { return qs[i].Path < qs[j].Path })
		for _, qu := range qs {
			add("open-question", qu.Path, "%s: %s", qu.Kind, qu.Reason)
		}
	}

	// Proposals still waiting although a newer one replaces them.
	byID := map[string]string{}
	for _, p := range c.Proposals {
		byID[p.ID] = p.Status
	}
	for _, p := range c.Proposals {
		if !p.Waiting() {
			continue
		}
		if len(p.ReplacedBy) > 0 {
			add("superseded-pending", p.ID, "still %s, but %s replaces it entirely (`halcyon proposals reject --replaced`)", p.Status, strings.Join(p.ReplacedBy, ", "))
			continue
		}
		var partly []string
		for _, o := range c.Proposals {
			for _, rel := range o.Relations {
				if rel.Kind == "supersedes_shared" && rel.Other == p.ID && o.Status != "rejected" {
					partly = append(partly, o.ID)
				}
			}
		}
		if len(partly) > 0 {
			add("superseded-pending", p.ID, "still %s, but %s replaces the records they share", p.Status, strings.Join(partly, ", "))
		}
	}

	// Hints no letter has used.
	used := map[string]bool{}
	crow, err := q.Query(`SELECT targets_json FROM citations`)
	if err != nil {
		return nil, err
	}
	for crow.Next() {
		var t string
		if err := crow.Scan(&t); err != nil {
			crow.Close()
			return nil, err
		}
		var targets []string
		_ = json.Unmarshal([]byte(t), &targets)
		for _, x := range targets {
			used[x] = true
		}
	}
	crow.Close()
	if err := crow.Err(); err != nil {
		return nil, err
	}
	for _, h := range c.Hints {
		if h.Status == "rejected" || used[h.Cite()] {
			continue
		}
		state := "usable"
		if why := h.Unusable(); why != "" {
			state = why
		}
		add("hint-unused", h.Cite(), "no letter cites it (%s)", state)
	}

	sort.SliceStable(r.Findings, func(i, j int) bool {
		return slices.Index(LintKinds, r.Findings[i].Kind) < slices.Index(LintKinds, r.Findings[j].Kind)
	})
	return r, nil
}
