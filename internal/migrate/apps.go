package migrate

import (
	"encoding/json"
	"fmt"
	"halcyon/internal/domain"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"halcyon/internal/canonical"
	"halcyon/internal/store"
)

// dirHash hashes every file under dir (relative name and content), so any change to an application's
// folder counts as a legacy change.
func dirHash(dir string) (string, []string, error) {
	var files []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() {
			r, _ := filepath.Rel(dir, p)
			files = append(files, filepath.ToSlash(r))
		}
		return nil
	})
	if err != nil {
		return "", nil, err
	}
	sort.Strings(files)
	var b strings.Builder
	for _, f := range files {
		c, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(f)))
		if err != nil {
			return "", nil, err
		}
		fmt.Fprintf(&b, "%s %s\n", f, hashBytes(c))
	}
	return hashBytes([]byte(b.String())), files, nil
}

func decodeObject(b []byte) (map[string]any, error) {
	v, err := canonical.Decode(b)
	if err != nil {
		return nil, err
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("expected a JSON object")
	}
	return m, nil
}

func str(m map[string]any, k string) string { s, _ := m[k].(string); return s }

func without(m map[string]any, keys ...string) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	for _, k := range keys {
		delete(out, k)
	}
	return out
}

// uploadCopy matches the clean-named copies made for upload forms ("Ada-Lovelace-CV-Acme.pdf").
var uploadCopy = regexp.MustCompile(`-(CV|Cover-Letter)(-|\.)`)

// fileKind decides how an application's file is stored.
func fileKind(name string) (kind string, a store.Authorship) {
	base := filepath.Base(name)
	switch {
	case base == "posting.md":
		return store.KindPosting, store.AuthorOther
	case base == "research.md":
		return store.KindNote, store.AuthorAIAssisted
	case strings.HasPrefix(base, "letter.") || strings.HasPrefix(base, "cv.") || strings.HasPrefix(base, "answers-") ||
		strings.HasPrefix(base, "claims.") || uploadCopy.MatchString(base):
		return store.KindArtifact, store.AuthorAIAssisted
	}
	return store.KindFile, store.AuthorOther
}

func (im *importer) appStoreHash(id string) func() (string, error) {
	return func() (string, error) {
		var parts []string
		for _, q := range []string{
			`SELECT company, role, status, channel, posting_document_id, created_at, data_json FROM applications WHERE id = ?`,
			`SELECT id, type, date, date_known, source_json, data_json FROM events WHERE application_id = ? ORDER BY id`,
			`SELECT name, document_id FROM application_files WHERE application_id = ? ORDER BY name`,
			`SELECT id, kind, lang, body, selection_json, pdf_document, tex_document FROM artifacts WHERE application_id = ? ORDER BY id`,
			`SELECT c.artifact_id, c.ord, c.sentence, c.framing, c.targets_json FROM citations c JOIN artifacts a ON a.id = c.artifact_id WHERE a.application_id = ? ORDER BY c.artifact_id, c.ord`,
			`SELECT proposal_id, data_json FROM application_proposals WHERE application_id = ? ORDER BY proposal_id`,
			`SELECT body_md FROM pages WHERE slug = 'research/' || ?`,
		} {
			h, err := im.rowsHash(q, id)
			if err != nil {
				return "", err
			}
			parts = append(parts, h)
		}
		return hashBytes([]byte(strings.Join(parts, "|"))), nil
	}
}

// importApplications brings every application folder in: the record, its events, its proposal links,
// every file as a document, letters with their citations and tailored CVs as artifacts, and the
// research page.
func (im *importer) importApplications() error {
	root := im.cl("data", "applications")
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(root, e.Name())
		raw, err := os.ReadFile(filepath.Join(dir, "application.json"))
		if err != nil {
			im.r.count("application").Read++
			im.r.Notes = append(im.r.Notes, fmt.Sprintf("data/applications/%s has no application.json; not imported", e.Name()))
			continue
		}
		app, err := decodeObject(raw)
		if err != nil {
			return fmt.Errorf("application %s: %w", e.Name(), err)
		}
		id := str(app, "id")
		if id == "" {
			id = e.Name()
		}
		h, files, err := dirHash(dir)
		if err != nil {
			return err
		}
		events, _ := app["events"].([]any)
		state, err := im.itemState("application", id, h, im.appStoreHash(id), func(update bool) error {
			if update {
				for _, q := range []string{
					`DELETE FROM citations WHERE artifact_id IN (SELECT id FROM artifacts WHERE application_id = ?)`,
					`DELETE FROM citation_baselines WHERE artifact_id IN (SELECT id FROM artifacts WHERE application_id = ?)`,
					`DELETE FROM artifacts WHERE application_id = ?`,
					`DELETE FROM events WHERE application_id = ?`,
					`DELETE FROM application_files WHERE application_id = ?`,
					`DELETE FROM application_proposals WHERE application_id = ?`,
				} {
					if _, err := im.tx.Exec(q, id); err != nil {
						return err
					}
				}
			}
			return im.storeApplication(id, dir, app, files)
		})
		if err != nil {
			return err
		}
		im.children("event", len(events), state)
	}
	return nil
}

func (im *importer) storeApplication(id, dir string, app map[string]any, files []string) error {
	docs := map[string]store.Document{}
	for _, f := range files {
		kind, a := fileKind(f)
		lang := ""
		if parts := strings.Split(filepath.Base(f), "."); len(parts) >= 3 && (parts[1] == "en" || parts[1] == "es") {
			lang = parts[1]
		}
		doc, _, err := im.ingestFile(filepath.Join(dir, filepath.FromSlash(f)), kind, lang, a, id+"/"+f)
		if err != nil {
			return err
		}
		docs[f] = doc
	}

	posting := ""
	if input, ok := app["input"].(map[string]any); ok {
		if f := str(input, "file"); f != "" {
			posting = docs[f].ID
		}
	}
	data := without(app, "id", "company", "role", "status", "channel", "createdAt", "events", "proposals", "schemaVersion")
	if _, err := im.tx.Exec(`INSERT INTO applications (id, company, role, status, channel, posting_document_id, created_at, data_json)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET company = excluded.company, role = excluded.role, status = excluded.status,
		  channel = excluded.channel, posting_document_id = excluded.posting_document_id, created_at = excluded.created_at,
		  data_json = excluded.data_json`,
		id, str(app, "company"), str(app, "role"), str(app, "status"), str(app, "channel"), posting, str(app, "createdAt"),
		canonical.String(data)); err != nil {
		return err
	}
	for _, f := range files {
		if _, err := im.tx.Exec(`INSERT INTO application_files (application_id, name, document_id) VALUES (?, ?, ?)`, id, f, docs[f].ID); err != nil {
			return err
		}
	}

	events, _ := app["events"].([]any)
	for _, ev := range events {
		m, _ := ev.(map[string]any)
		known := 1
		if b, ok := m["dateKnown"].(bool); ok && !b {
			known = 0
		}
		src := m["source"]
		if src == nil {
			src = map[string]any{}
		}
		if _, err := im.tx.Exec(`INSERT INTO events (application_id, id, type, date, date_known, source_json, data_json) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			id, str(m, "id"), str(m, "type"), str(m, "date"), known, canonical.String(src),
			canonical.String(without(m, "id", "type", "date", "dateKnown", "source"))); err != nil {
			return err
		}
	}
	proposals, _ := app["proposals"].([]any)
	for _, p := range proposals {
		m, _ := p.(map[string]any)
		if _, err := im.tx.Exec(`INSERT OR REPLACE INTO application_proposals (application_id, proposal_id, data_json) VALUES (?, ?, ?)`,
			id, str(m, "id"), canonical.String(m)); err != nil {
			return err
		}
	}

	// Letters: one artifact per language, with every sentence's citations.
	letters, _ := app["letters"].(map[string]any)
	for _, lang := range sortedKeys(letters) {
		entry, _ := letters[lang].(map[string]any)
		md := str(entry, "markdown")
		body, _ := os.ReadFile(filepath.Join(dir, md))
		art := id + "/letter." + lang
		if _, err := im.tx.Exec(`INSERT INTO artifacts (id, application_id, kind, lang, body, pdf_document, tex_document, created_at) VALUES (?, ?, 'letter', ?, ?, ?, ?, ?)`,
			art, id, lang, string(body), docs[str(entry, "pdf")].ID, docs[strings.TrimSuffix(md, ".md")+".tex"].ID, str(app, "createdAt")); err != nil {
			return err
		}
		if c := str(entry, "claims"); c != "" {
			if err := im.storeCitations(art, filepath.Join(dir, c), str(app, "snapshot")); err != nil {
				return err
			}
		}
	}
	// Tailored CVs: one artifact per language, keeping the selection.
	cvs, _ := app["cv"].(map[string]any)
	for _, lang := range sortedKeys(cvs) {
		entry, _ := cvs[lang].(map[string]any)
		sel := str(entry, "selection")
		b, err := os.ReadFile(filepath.Join(dir, sel))
		if err != nil {
			im.r.Notes = append(im.r.Notes, fmt.Sprintf("data/applications/%s lists a %s CV whose selection %s does not exist; not imported", id, lang, sel))
			continue
		}
		selection, err := canonical.Normalize(b)
		if err != nil {
			return fmt.Errorf("%s/%s: %w", id, sel, err)
		}
		if _, err := im.tx.Exec(`INSERT INTO artifacts (id, application_id, kind, lang, selection_json, pdf_document, tex_document, created_at) VALUES (?, ?, 'cv', ?, ?, ?, ?, ?)`,
			id+"/cv."+lang, id, lang, selection, docs[str(entry, "pdf")].ID, docs["cv."+lang+".tex"].ID, str(app, "createdAt")); err != nil {
			return err
		}
	}
	// Form answers drafted for review, and as sent.
	for _, name := range []string{"answers-draft.md", "answers-sent.md"} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		if _, err := im.tx.Exec(`INSERT INTO artifacts (id, application_id, kind, lang, body, created_at) VALUES (?, ?, 'answers', ?, ?, ?)`,
			id+"/"+strings.TrimSuffix(name, ".md"), id, guessLang(string(b)), string(b), str(app, "createdAt")); err != nil {
			return err
		}
	}
	if b, err := os.ReadFile(filepath.Join(dir, "research.md")); err == nil {
		if _, err := im.tx.Exec(`INSERT INTO pages (slug, kind, application_id, title, body_md, updated_at) VALUES (?, 'research', ?, ?, ?, ?)
			ON CONFLICT (slug) DO UPDATE SET body_md = excluded.body_md, updated_at = excluded.updated_at`,
			"research/"+id, id, firstHeading(string(b)), string(b), str(app, "createdAt")); err != nil {
			return err
		}
	}
	return nil
}

func sortedKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// snapshot reads one of project-cover-letter's databank snapshots (data/snapshots/<id>/snapshot.json),
// or nil when it is not there.
func (im *importer) snapshot(id string) map[string]any {
	if im.snapshots == nil {
		im.snapshots = map[string]map[string]any{}
	}
	if d, done := im.snapshots[id]; done {
		return d
	}
	var f struct {
		Data map[string]any `json:"data"`
	}
	if id != "" {
		if b, err := os.ReadFile(im.cl("data", "snapshots", id, "snapshot.json")); err == nil && json.Unmarshal(b, &f) == nil {
			im.snapshots[id] = f.Data
			return f.Data
		}
	}
	im.r.Notes = append(im.r.Notes, fmt.Sprintf("snapshot %q is not in data/snapshots; letters written against it have no citation baselines", id))
	im.snapshots[id] = nil
	return nil
}

// storeCitations brings a letter's claims and, from the databank snapshot the letter was written
// against, what each cited record looked like then (for lint).
func (im *importer) storeCitations(artifact, path, snapshot string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil // a letter without its claims file is reported by `halcyon check`
	}
	var f struct {
		Claims []struct {
			Text    string   `json:"text"`
			Cite    []string `json:"cite"`
			Framing bool     `json:"framing"`
		} `json:"claims"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	data := im.snapshot(snapshot)
	for i, c := range f.Claims {
		if _, err := im.tx.Exec(`INSERT INTO citations (artifact_id, ord, sentence, framing, targets_json) VALUES (?, ?, ?, ?, ?)`,
			artifact, i, c.Text, boolInt(c.Framing), strList(c.Cite)); err != nil {
			return err
		}
		for _, t := range c.Cite {
			rec, coll, ok := domain.FindRecord(data, t)
			if !ok || data == nil {
				continue
			}
			if _, err := im.tx.Exec(`INSERT OR IGNORE INTO citation_baselines (artifact_id, target, fingerprint, origin) VALUES (?, ?, ?, ?)`,
				artifact, t, domain.RecordFingerprint(coll, rec), "snapshot "+snapshot); err != nil {
				return err
			}
		}
	}
	return nil
}

// importCandidates brings every posting a search found, with its state and dismissal reason.
func (im *importer) importCandidates() error {
	dir := im.cl("data", "candidates")
	names, err := jsonFiles(dir)
	if err != nil {
		return err
	}
	for _, name := range names {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		c, err := decodeObject(b)
		if err != nil {
			return fmt.Errorf("candidate %s: %w", name, err)
		}
		id := str(c, "id")
		if id == "" {
			id = strings.TrimSuffix(name, ".json")
		}
		storeHash := func() (string, error) {
			return im.rowsHash(`SELECT state, company, role, application_id, first_seen, decided_at, dismiss_reason, data_json FROM candidates WHERE id = ?`, id)
		}
		err = im.item("candidate", id, hashBytes(b), storeHash, func(bool) error {
			_, err := im.tx.Exec(`INSERT INTO candidates (id, state, company, role, application_id, first_seen, decided_at, dismiss_reason, data_json)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT (id) DO UPDATE SET state = excluded.state, company = excluded.company, role = excluded.role,
				  application_id = excluded.application_id, first_seen = excluded.first_seen, decided_at = excluded.decided_at,
				  dismiss_reason = excluded.dismiss_reason, data_json = excluded.data_json`,
				id, str(c, "state"), str(c, "company"), str(c, "role"), str(c, "appId"), str(c, "firstSeen"), str(c, "decidedAt"),
				str(c, "reason"), canonical.String(without(c, "id", "state", "company", "role", "appId", "firstSeen", "decidedAt", "reason")))
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// importGmail brings the company registry (which drives the "Job Search/*" labels and filters): per
// company its hand-made query, skip reason and review mark; the registry's `since` date; and, per
// inbox, the hash of the filter file last imported into it. The exported filter file is kept as the
// XML fallback.
func (im *importer) importGmail() error {
	b, err := os.ReadFile(im.cl("data", "gmail", "companies.json"))
	if err != nil {
		return err
	}
	var reg struct {
		Companies []map[string]any  `json:"companies"`
		Since     string            `json:"since"`
		Imported  map[string]string `json:"imported"`
	}
	if err := json.Unmarshal(b, &reg); err != nil {
		return err
	}
	for _, c := range reg.Companies {
		name := str(c, "name")
		review := 0
		if r, _ := c["review"].(bool); r {
			review = 1
		}
		storeHash := func() (string, error) {
			return im.rowsHash(`SELECT added_from, added_at, query, skip, review FROM companies_registry WHERE company = ?`, name)
		}
		err := im.item("gmail-company", name, hashBytes(canonical.Marshal(c)), storeHash, func(bool) error {
			_, err := im.tx.Exec(`INSERT INTO companies_registry (company, added_from, added_at, query, skip, review) VALUES (?, ?, ?, ?, ?, ?)
				ON CONFLICT (company) DO UPDATE SET added_from = excluded.added_from, added_at = excluded.added_at,
				  query = excluded.query, skip = excluded.skip, review = excluded.review`,
				name, str(c, "addedFrom"), str(c, "addedAt"), str(c, "query"), str(c, "skip"), review)
			return err
		})
		if err != nil {
			return err
		}
	}
	if reg.Since != "" {
		storeHash := func() (string, error) { return im.rowsHash(`SELECT value FROM settings WHERE key = 'gmail.since'`) }
		err := im.item("gmail-since", "since", hashBytes([]byte(reg.Since)), storeHash, func(bool) error {
			_, err := im.tx.Exec(`INSERT INTO settings (key, value) VALUES ('gmail.since', ?)
				ON CONFLICT (key) DO UPDATE SET value = excluded.value`, reg.Since)
			return err
		})
		if err != nil {
			return err
		}
	}
	for _, inbox := range sortedStrKeys(reg.Imported) {
		h := reg.Imported[inbox]
		storeHash := func() (string, error) {
			return im.rowsHash(`SELECT filters_hash FROM gmail_inboxes WHERE key = ?`, inbox)
		}
		err := im.item("gmail-imported", inbox, hashBytes([]byte(h)), storeHash, func(bool) error {
			_, err := im.tx.Exec(`INSERT INTO gmail_inboxes (key, filters_hash) VALUES (?, ?)
				ON CONFLICT (key) DO UPDATE SET filters_hash = excluded.filters_hash`, inbox, h)
			return err
		})
		if err != nil {
			return err
		}
	}
	xmlPath := im.cl("data", "gmail", "job-search-filters.xml")
	if x, err := os.ReadFile(xmlPath); err == nil {
		storeHash := func() (string, error) { return store.DocumentID(hashBytes(x)), nil }
		return im.item("gmail-filters", "job-search-filters.xml", hashBytes(x), storeHash, func(bool) error {
			_, _, err := im.ingestFile(xmlPath, store.KindFile, "", store.AuthorOther, "Gmail filter export (fallback)")
			return err
		})
	}
	return nil
}

// importSweep brings the sweep state: when each inbox was last swept, every message already looked at
// (so none is processed twice), and the matches the agent proposed with the owner's verdict.
func (im *importer) importSweep() error {
	if b, err := os.ReadFile(im.cl("data", "sweep", "state.json")); err == nil {
		var st struct {
			LastSwept map[string]string `json:"lastSwept"`
		}
		if err := json.Unmarshal(b, &st); err != nil {
			return err
		}
		for _, inbox := range sortedStrKeys(st.LastSwept) {
			at := st.LastSwept[inbox]
			storeHash := func() (string, error) {
				return im.rowsHash(`SELECT last_swept_at FROM gmail_inboxes WHERE key = ?`, inbox)
			}
			err := im.item("sweep-inbox", inbox, hashBytes([]byte(at)), storeHash, func(bool) error {
				_, err := im.tx.Exec(`INSERT INTO gmail_inboxes (key, last_swept_at) VALUES (?, ?)
					ON CONFLICT (key) DO UPDATE SET last_swept_at = excluded.last_swept_at`, inbox, at)
				return err
			})
			if err != nil {
				return err
			}
		}
	}
	b, err := os.ReadFile(im.cl("data", "sweep", "messages.json"))
	if err != nil {
		return nil
	}
	var ledger struct {
		Messages map[string]map[string]any `json:"messages"`
	}
	if err := json.Unmarshal(b, &ledger); err != nil {
		return err
	}
	for _, key := range sortedMapKeys(ledger.Messages) {
		m := ledger.Messages[key]
		inbox, msg := str(m, "inbox"), str(m, "messageId")
		storeHash := func() (string, error) {
			return im.rowsHash(`SELECT g.disposition, g.processed_at, s.application_id, s.event_type, s.status, s.event_id
				FROM gmail_messages g LEFT JOIN sweep_matches s ON s.inbox = g.inbox AND s.message_id = g.message_id
				WHERE g.inbox = ? AND g.message_id = ?`, inbox, msg)
		}
		err := im.item("sweep-message", key, hashBytes(canonical.Marshal(m)), storeHash, func(update bool) error {
			if _, err := im.tx.Exec(`INSERT INTO gmail_messages (inbox, message_id, date, sender, subject, snippet, disposition, processed_at, data_json)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT (inbox, message_id) DO UPDATE SET date = excluded.date, sender = excluded.sender, subject = excluded.subject,
				  snippet = excluded.snippet, disposition = excluded.disposition, processed_at = excluded.processed_at, data_json = excluded.data_json`,
				inbox, msg, str(m, "date"), str(m, "from"), str(m, "subject"), str(m, "snippet"), str(m, "disposition"), str(m, "decidedAt"),
				canonical.String(without(m, "inbox", "messageId", "date", "from", "subject", "snippet", "disposition", "decidedAt"))); err != nil {
				return err
			}
			p, ok := m["proposal"].(map[string]any)
			if !ok {
				return nil
			}
			status := map[string]string{"matched": "confirmed", "pending": "proposed", "unrelated": "rejected"}[str(m, "disposition")]
			if status == "" {
				status = "proposed"
			}
			_, err := im.tx.Exec(`INSERT OR REPLACE INTO sweep_matches (inbox, message_id, application_id, event_type, confidence, status, event_id, decided_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
				inbox, msg, str(p, "appId"), str(p, "type"), str(p, "confidence"), status, str(m, "eventId"), str(m, "decidedAt"))
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func sortedStrKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func sortedMapKeys(m map[string]map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
