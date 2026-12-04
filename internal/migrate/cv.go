package migrate

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"halcyon/internal/canonical"
	"halcyon/internal/databank"
	"halcyon/internal/reconcile"
	"halcyon/internal/store"
)

func contextBackground() context.Context { return context.Background() }

// importSources stores every project-cv source file as an immutable document, its records as claims,
// and points the source id at the document's current version.
func (im *importer) importSources() error {
	files, err := reconcile.LoadSourcesDir(im.cv("sources"))
	if err != nil {
		return err
	}
	for i, f := range files {
		s := f.Source
		im.sourceIDs[f.Name] = s.ID
		storeHash := func() (string, error) {
			return im.rowsHash(`SELECT document_id FROM sources WHERE id = ?`, s.ID)
		}
		err := im.item("source", s.ID, hashBytes(f.Bytes), storeHash, func(update bool) error {
			_, err := databank.PutSource(im.tx, s, f.Bytes, im.legacyRel(im.cv("sources", f.Name)), i)
			return err
		})
		if err != nil {
			return err
		}
		// Legacy sources keep project-cv's file order; sources created in halcyon sort after them.
		if _, err := im.tx.Exec(`UPDATE sources SET ord = ? WHERE id = ? AND ord != ?`, i, s.ID, i); err != nil {
			return err
		}
	}
	return nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// importDecisions verifies every legacy decision against the legacy fingerprint algorithm (which is
// halcyon's own, D11) and stores it; one that no longer matches its candidates in project-cv either is
// stored as stale, so its question is open here exactly as it is there.
func (im *importer) importDecisions() error {
	raw, err := os.ReadFile(im.cv("decisions.json"))
	if err != nil {
		return err
	}
	decisions, err := reconcile.ParseDecisionsFile(raw)
	if err != nil {
		return err
	}
	files, err := reconcile.LoadSourcesDir(im.cv("sources"))
	if err != nil {
		return err
	}
	var sources []reconcile.Source
	drafts := map[string]bool{}
	for _, f := range files {
		sources = append(sources, f.Source)
		if f.Source.Draft {
			drafts[f.Source.ID] = true
		}
	}
	cs, err := reconcile.Collect(sources, decisions, im.now)
	if err != nil {
		return err
	}
	res := reconcile.Resolve(cs, decisions, sources)
	translations := map[string]string{}
	for _, q := range reconcile.Questions(cs, reconcile.Decisions{}, reconcile.QuestionOptions{IncludeTranslations: true, DraftSources: drafts, ResolvedValues: res.Values}) {
		if q.Kind == reconcile.KindTranslation {
			translations[q.Path] = q.Fingerprint
		}
	}

	present := map[string]bool{}
	for _, d := range decisions.Ordered() {
		d := d
		present[d.Path] = true
		current := cs.FingerprintFor(d.Path)
		if fp, ok := translations[d.Path]; ok && !cs.Has(d.Path) {
			current = fp
		}
		stale := current != d.Fingerprint
		legacy := map[string]any{"source": d.Source, "fingerprint": d.Fingerprint, "note": d.Note, "decidedAt": d.DecidedAt}
		if d.HasValue {
			legacy["value"] = d.Value
		}
		storeHash := func() (string, error) {
			return im.rowsHash(`SELECT choice, value_json, fingerprint, note, decided_at FROM decisions WHERE path = ?`, d.Path)
		}
		err := im.item("decision", d.Path, hashBytes(canonical.Marshal(legacy)), storeHash, func(update bool) error {
			var value any
			if d.HasValue {
				value = canonical.String(d.Value)
			}
			if update {
				if _, err := im.tx.Exec(`INSERT INTO decision_history (path, choice, value_json, fingerprint, note, decided_at, replaced_at)
					SELECT path, choice, value_json, fingerprint, note, decided_at, ? FROM decisions WHERE path = ?`, store.Timestamp(im.tx.Now()), d.Path); err != nil {
					return err
				}
			}
			_, err := im.tx.Exec(`INSERT INTO decisions (path, choice, value_json, fingerprint, note, decided_at, stale, origin, ord)
				VALUES (?, ?, ?, ?, ?, ?, ?, 'project-cv', ?)
				ON CONFLICT (path) DO UPDATE SET choice = excluded.choice, value_json = excluded.value_json,
				  fingerprint = excluded.fingerprint, note = excluded.note, decided_at = excluded.decided_at,
				  stale = excluded.stale`,
				d.Path, d.Source, value, d.Fingerprint, d.Note, d.DecidedAt, boolInt(stale), d.Ord)
			return err
		})
		if err != nil {
			return err
		}
		if stale {
			im.r.StaleDecisions = append(im.r.StaleDecisions, d.Path)
		}
	}

	// A decision removed from project-cv after an earlier import is kept here and reported.
	rows, err := im.tx.Query(`SELECT item FROM import_marks WHERE kind = 'decision'`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			return err
		}
		if !present[path] {
			im.r.Notes = append(im.r.Notes, fmt.Sprintf("decision %s was removed in project-cv; halcyon keeps it (revert it with `halcyon edit --revert` if that was meant)", path))
		}
	}
	return rows.Err()
}

// inboxProposal is project-cv's InboxProposal (src/schema.ts).
type inboxProposal struct {
	ID       string             `json:"id"`
	Label    string             `json:"label"`
	Document string             `json:"document"`
	Lang     string             `json:"lang"`
	Notes    string             `json:"notes"`
	Records  []reconcile.Record `json:"records"`
	Inbox    struct {
		Received        string   `json:"received"`
		From            string   `json:"from"`
		Status          string   `json:"status"`
		Questions       []string `json:"questions"`
		SchemaGaps      []string `json:"schemaGaps"`
		Answered        []string `json:"answered"`
		AcceptedAs      string   `json:"acceptedAs"`
		DecidedAt       string   `json:"decidedAt"`
		Reason          string   `json:"reason"`
		ExcludedRecords []string `json:"excludedRecords"`
	} `json:"inbox"`
}

func strList(xs []string) string {
	out := make([]any, len(xs))
	for i, x := range xs {
		out[i] = x
	}
	return canonical.String(out)
}

// importProposals brings project-cv's inbox into the single review queue, with their status, and turns
// the relations their notes express in prose into typed relations.
func (im *importer) importProposals() error {
	dir := im.cv("inbox")
	names, err := jsonFiles(dir)
	if err != nil {
		return err
	}
	type loaded struct {
		stem string
		p    inboxProposal
	}
	var all []loaded
	stored := map[string]bool{}
	for _, name := range names {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		var p inboxProposal
		if err := json.Unmarshal(b, &p); err != nil || p.ID == "" || p.Inbox.Status == "" {
			im.r.count("proposal").Read++
			im.r.Notes = append(im.r.Notes, fmt.Sprintf("project-cv/inbox/%s does not match the inbox contract; not imported", name))
			continue
		}
		stem := strings.TrimSuffix(name, ".json")
		all = append(all, loaded{stem, p})
		storeHash := func() (string, error) {
			return im.rowsHash(`SELECT status, questions_json, schema_gaps_json, answered_json, excluded_json, accepted_source, decided_at, reason FROM proposals WHERE id = ?`, stem)
		}
		err = im.item("proposal", stem, hashBytes(b), storeHash, func(update bool) error {
			doc, _, err := im.ingestFile(filepath.Join(dir, name), store.KindProposal, p.Lang, store.AuthorOther, p.Label)
			if err != nil {
				return err
			}
			accepted := ""
			if p.Inbox.AcceptedAs != "" {
				accepted = im.sourceIDs[p.Inbox.AcceptedAs]
				if accepted == "" {
					accepted = strings.TrimSuffix(p.Inbox.AcceptedAs, ".json")
				}
			}
			stored[stem] = true
			_, err = im.tx.Exec(`INSERT INTO proposals (id, kind, status, document_id, label, received, origin, notes, questions_json, schema_gaps_json, answered_json, excluded_json, accepted_source, decided_at, reason)
				VALUES (?, 'facts', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT (id) DO UPDATE SET status = excluded.status, document_id = excluded.document_id, label = excluded.label,
				  received = excluded.received, origin = excluded.origin, notes = excluded.notes, questions_json = excluded.questions_json,
				  schema_gaps_json = excluded.schema_gaps_json, answered_json = excluded.answered_json, excluded_json = excluded.excluded_json,
				  accepted_source = excluded.accepted_source, decided_at = excluded.decided_at, reason = excluded.reason`,
				stem, p.Inbox.Status, doc.ID, p.Label, p.Inbox.Received, p.Inbox.From, p.Notes,
				strList(p.Inbox.Questions), strList(p.Inbox.SchemaGaps), strList(p.Inbox.Answered), strList(p.Inbox.ExcludedRecords),
				accepted, p.Inbox.DecidedAt, p.Inbox.Reason)
			return err
		})
		if err != nil {
			return err
		}
	}

	// Typed relations, from project-cv's own reading of the notes (src/inbox.ts relationsOf).
	items := make([]RelationItem, len(all))
	for i, l := range all {
		items[i] = RelationItem{Stem: l.stem, ID: l.p.ID, Notes: l.p.Notes}
	}
	for _, rel := range RelationsOf(items) {
		if !stored[rel.Proposal] {
			continue
		}
		if _, err := im.tx.Exec(`DELETE FROM proposal_relations WHERE proposal_id = ?`, rel.Proposal); err != nil {
			return err
		}
	}
	for _, rel := range RelationsOf(items) {
		if !stored[rel.Proposal] {
			continue
		}
		if _, err := im.tx.Exec(`INSERT OR IGNORE INTO proposal_relations (proposal_id, kind, other_id, sentence) VALUES (?, ?, ?, ?)`,
			rel.Proposal, rel.Kind, rel.Other, rel.Sentence); err != nil {
			return err
		}
		if rel.Kind == "related" {
			im.r.Unclassified = append(im.r.Unclassified, rel)
		}
	}
	return nil
}

// RelationItem is a proposal as the relation parser sees it.
type RelationItem struct {
	Stem  string // file name without .json, which is the proposal's id in halcyon
	ID    string // the id inside the file
	Notes string
}

var relationKeywords = []struct {
	re   *regexp.Regexp
	kind string
}{
	{regexp.MustCompile(`(?i)\breject\b`), "supersedes_all"},
	{regexp.MustCompile(`(?i)\b(?:replaces?|supersedes?)\b`), "supersedes_shared"},
	{regexp.MustCompile(`(?i)\bafter\b`), "depends_on"},
}

// RelationsOf is project-cv's relationsOf: notes are split into clauses (at whitespace after "." or
// ";"); for each mention of another proposal (its file stem or its id, not inside a longer word), the
// nearest relation keyword before it in the clause decides the kind — "reject" replaces all of the
// other proposal, "replaces"/"supersedes" only the records both carry, "after" means accept the other
// first, and none leaves the two merely related.
func RelationsOf(items []RelationItem) []Mention {
	var out []Mention
	for _, item := range items {
		clauses := splitClauses(item.Notes)
		seen := map[string]bool{}
		for _, other := range items {
			if other.Stem == item.Stem {
				continue
			}
			for _, clause := range clauses {
				for _, at := range mentions(clause, other.Stem, other.ID) {
					before := clause[:at]
					kind, best := "related", -1
					for _, k := range relationKeywords {
						for _, loc := range k.re.FindAllStringIndex(before, -1) {
							if loc[0] > best {
								best, kind = loc[0], k.kind
							}
						}
					}
					if seen[other.Stem+"|"+kind] {
						continue
					}
					seen[other.Stem+"|"+kind] = true
					out = append(out, Mention{Proposal: item.Stem, Other: other.Stem, Kind: kind, Sentence: strings.TrimSpace(clause)})
				}
			}
		}
	}
	return out
}

func splitClauses(notes string) []string {
	var out []string
	start := 0
	for i := 0; i < len(notes); i++ {
		if (notes[i] == '.' || notes[i] == ';') && i+1 < len(notes) && isSpace(notes[i+1]) {
			j := i + 1
			for j < len(notes) && isSpace(notes[j]) {
				j++
			}
			out = append(out, notes[start:i+1])
			start = j
			i = j - 1
		}
	}
	return append(out, notes[start:])
}

func isSpace(b byte) bool {
	return b == ' ' || b == '\n' || b == '\t' || b == '\r' || b == '\f' || b == '\v'
}

func isWordOrDash(b byte) bool {
	return b == '_' || b == '-' || (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// mentions finds where stem or id occurs in clause without a word character or dash on either side
// (the stem is tried first at each position, as the JavaScript alternation does).
func mentions(clause, stem, id string) []int {
	var out []int
	for i := 0; i < len(clause); {
		matched := 0
		for _, needle := range []string{stem, id} {
			if needle == "" || !strings.HasPrefix(clause[i:], needle) {
				continue
			}
			if i > 0 && isWordOrDash(clause[i-1]) {
				continue
			}
			if end := i + len(needle); end < len(clause) && isWordOrDash(clause[end]) {
				continue
			}
			matched = len(needle)
			break
		}
		if matched > 0 {
			out = append(out, i)
			i += matched
		} else {
			i++
		}
	}
	return out
}
