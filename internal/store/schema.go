package store

// migrations are applied in order, each inside one transaction, and PRAGMA user_version records how
// many have run (design D7). Never edit a migration that has shipped: append a new one.
//
// Conventions:
//   - every table is STRICT and has an explicit primary key, which is also the dump order (D16);
//   - `*_json` columns hold canonical() JSON (internal/canonical), so dumps are byte-stable;
//   - booleans are INTEGER 0/1, times are RFC 3339 UTC strings.
var migrations = []string{
	// 1 — the whole phase-0..6 data model.
	`
CREATE TABLE revision (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  n  INTEGER NOT NULL
) STRICT;
INSERT INTO revision (id, n) VALUES (1, 0);

CREATE TABLE log (
  id        INTEGER PRIMARY KEY,
  ts        TEXT NOT NULL,
  actor     TEXT NOT NULL CHECK (actor IN ('cli', 'mcp', 'ui', 'batch', 'migration')),
  op        TEXT NOT NULL,
  keys_json TEXT NOT NULL DEFAULT '[]',
  detail    TEXT NOT NULL DEFAULT ''
) STRICT;
CREATE TRIGGER log_no_update BEFORE UPDATE ON log BEGIN SELECT RAISE(ABORT, 'log is append-only'); END;
CREATE TRIGGER log_no_delete BEFORE DELETE ON log BEGIN SELECT RAISE(ABORT, 'log is append-only'); END;

-- Raw bytes, content-addressed.
CREATE TABLE blobs (
  sha256 TEXT PRIMARY KEY,
  mime   TEXT NOT NULL,
  size   INTEGER NOT NULL,
  bytes  BLOB NOT NULL
) STRICT;
CREATE TRIGGER blobs_immutable BEFORE UPDATE ON blobs BEGIN SELECT RAISE(ABORT, 'blobs are immutable'); END;

-- One immutable raw document per distinct content. Only authorship, label and lang may change.
CREATE TABLE documents (
  id          TEXT PRIMARY KEY,
  kind        TEXT NOT NULL,
  sha256      TEXT NOT NULL UNIQUE REFERENCES blobs (sha256),
  path        TEXT NOT NULL DEFAULT '',
  lang        TEXT NOT NULL DEFAULT '',
  authorship  TEXT NOT NULL CHECK (authorship IN ('self', 'ai-assisted', 'other')),
  label       TEXT NOT NULL DEFAULT '',
  ingested_at TEXT NOT NULL
) STRICT;
CREATE TRIGGER documents_immutable BEFORE UPDATE OF id, kind, sha256 ON documents
BEGIN SELECT RAISE(ABORT, 'document content is immutable; ingest a new document'); END;

-- A reconciliation source: a named, prioritised document whose records become claims. The id is the
-- legacy source id, which decisions name; document_id points at its current version.
CREATE TABLE sources (
  id              TEXT PRIMARY KEY,
  document_id     TEXT NOT NULL REFERENCES documents (id),
  label           TEXT NOT NULL DEFAULT '',
  origin_document TEXT NOT NULL DEFAULT '',
  lang            TEXT NOT NULL DEFAULT '',
  priority        REAL NOT NULL DEFAULT 0,
  draft           INTEGER NOT NULL DEFAULT 0,
  exhaustive_json TEXT NOT NULL DEFAULT '[]',
  notes           TEXT NOT NULL DEFAULT '',
  ord             INTEGER NOT NULL
) STRICT;

-- One claim per document, entity, field and language. Claims are extracted once from an immutable
-- document and never edited; ord keeps the document's own record and field order.
CREATE TABLE claims (
  document_id TEXT NOT NULL REFERENCES documents (id),
  ord         INTEGER NOT NULL,
  collection  TEXT NOT NULL,
  key         TEXT NOT NULL,
  field       TEXT NOT NULL,
  value_json  TEXT NOT NULL,
  flag        TEXT NOT NULL DEFAULT '',
  note        TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (document_id, ord)
) STRICT;
CREATE TRIGGER claims_immutable BEFORE UPDATE ON claims BEGIN SELECT RAISE(ABORT, 'claims are immutable'); END;

-- choice is a source id, '__custom__' or '__omit__' (D9: paths are collection/key/field[.lang]).
CREATE TABLE decisions (
  path        TEXT PRIMARY KEY,
  choice      TEXT NOT NULL,
  value_json  TEXT,
  fingerprint TEXT NOT NULL,
  note        TEXT NOT NULL DEFAULT '',
  decided_at  TEXT NOT NULL,
  stale       INTEGER NOT NULL DEFAULT 0,
  origin      TEXT NOT NULL DEFAULT '',
  ord         INTEGER NOT NULL DEFAULT 0  -- creation order: records typed in by hand assemble in it
) STRICT;

CREATE TABLE decision_history (
  id          INTEGER PRIMARY KEY,
  path        TEXT NOT NULL,
  choice      TEXT NOT NULL,
  value_json  TEXT,
  fingerprint TEXT NOT NULL,
  note        TEXT NOT NULL DEFAULT '',
  decided_at  TEXT NOT NULL,
  replaced_at TEXT NOT NULL
) STRICT;

-- The single review queue (fact-proposals).
CREATE TABLE proposals (
  id               TEXT PRIMARY KEY,
  kind             TEXT NOT NULL DEFAULT 'facts' CHECK (kind IN ('facts', 'hints')),
  status           TEXT NOT NULL CHECK (status IN ('pending', 'needs-answer', 'accepted', 'rejected')),
  document_id      TEXT NOT NULL REFERENCES documents (id),
  label            TEXT NOT NULL DEFAULT '',
  received         TEXT NOT NULL DEFAULT '',
  origin           TEXT NOT NULL DEFAULT '',
  notes            TEXT NOT NULL DEFAULT '',
  questions_json   TEXT NOT NULL DEFAULT '[]',
  schema_gaps_json TEXT NOT NULL DEFAULT '[]',
  answered_json    TEXT NOT NULL DEFAULT '[]',
  excluded_json    TEXT NOT NULL DEFAULT '[]',
  accepted_source  TEXT NOT NULL DEFAULT '',
  decided_at       TEXT NOT NULL DEFAULT '',
  reason           TEXT NOT NULL DEFAULT '',
  run_id           INTEGER
) STRICT;

CREATE TABLE proposal_relations (
  proposal_id TEXT NOT NULL REFERENCES proposals (id),
  kind        TEXT NOT NULL CHECK (kind IN ('supersedes_all', 'supersedes_shared', 'depends_on', 'related')),
  other_id    TEXT NOT NULL,
  sentence    TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (proposal_id, kind, other_id)
) STRICT;

-- Letter-only material (letter-hints). key is '<file id>#<hint key>'.
CREATE TABLE hints (
  key                 TEXT PRIMARY KEY,
  proposal_id         TEXT NOT NULL REFERENCES proposals (id),
  fact                TEXT NOT NULL,
  can_say             TEXT NOT NULL,
  must_not_say_json   TEXT NOT NULL DEFAULT '[]',
  must_not_imply_json TEXT NOT NULL DEFAULT '[]',
  fits_when_json      TEXT NOT NULL DEFAULT '[]',
  confidence          TEXT NOT NULL,
  evidence_json       TEXT NOT NULL DEFAULT '[]',
  why_not_on_cv       TEXT NOT NULL DEFAULT ''
) STRICT;

-- Wiki pages: voice, research (per application), profile (targets, search).
CREATE TABLE pages (
  slug           TEXT PRIMARY KEY,
  kind           TEXT NOT NULL CHECK (kind IN ('voice', 'research', 'profile')),
  application_id TEXT NOT NULL DEFAULT '',
  title          TEXT NOT NULL DEFAULT '',
  body_md        TEXT NOT NULL,
  updated_at     TEXT NOT NULL
) STRICT;

-- Voice rules are set only by the owner (never by batch); observations are compiled drafts with
-- citations; feedback is recorded only when they comment explicitly.
CREATE TABLE voice_rules (
  id         INTEGER PRIMARY KEY,
  text       TEXT NOT NULL,
  section    TEXT NOT NULL DEFAULT '',
  lang       TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  origin     TEXT NOT NULL DEFAULT ''
) STRICT;
CREATE TABLE voice_observations (
  id         INTEGER PRIMARY KEY,
  text       TEXT NOT NULL,
  lang       TEXT NOT NULL DEFAULT '',
  cites_json TEXT NOT NULL DEFAULT '[]',
  draft      INTEGER NOT NULL DEFAULT 1,
  run_id     INTEGER,
  created_at TEXT NOT NULL
) STRICT;
CREATE TABLE voice_feedback (
  id             INTEGER PRIMARY KEY,
  application_id TEXT NOT NULL DEFAULT '',
  draft_text     TEXT NOT NULL,
  edited_text    TEXT NOT NULL DEFAULT '',
  comment        TEXT NOT NULL,
  lang           TEXT NOT NULL DEFAULT '',
  created_at     TEXT NOT NULL
) STRICT;
CREATE TABLE voice_rule_proposals (
  id         INTEGER PRIMARY KEY,
  text       TEXT NOT NULL,
  rationale  TEXT NOT NULL DEFAULT '',
  cites_json TEXT NOT NULL DEFAULT '[]',
  status     TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'accepted', 'rejected')),
  run_id     INTEGER,
  created_at TEXT NOT NULL
) STRICT;

-- The application package (job-applications). data_json keeps what has no column of its own
-- (input, languages, formats, client allowances, unreviewed facts, legacy snapshot, …).
CREATE TABLE applications (
  id                  TEXT PRIMARY KEY,
  company             TEXT NOT NULL,
  role                TEXT NOT NULL DEFAULT '',
  status              TEXT NOT NULL DEFAULT 'draft',
  channel             TEXT NOT NULL DEFAULT '',
  posting_document_id TEXT NOT NULL DEFAULT '',
  created_at          TEXT NOT NULL,
  data_json           TEXT NOT NULL DEFAULT '{}'
) STRICT;

-- Every file that belongs to an application, by its name inside the package.
CREATE TABLE application_files (
  application_id TEXT NOT NULL REFERENCES applications (id),
  name           TEXT NOT NULL,
  document_id    TEXT NOT NULL REFERENCES documents (id),
  PRIMARY KEY (application_id, name)
) STRICT;

-- letter | cv | answers, per language, tied to the store revision they were made at.
CREATE TABLE artifacts (
  id             TEXT PRIMARY KEY,
  application_id TEXT NOT NULL REFERENCES applications (id),
  kind           TEXT NOT NULL CHECK (kind IN ('letter', 'cv', 'answers')),
  lang           TEXT NOT NULL,
  body           TEXT NOT NULL DEFAULT '',
  selection_json TEXT NOT NULL DEFAULT '{}',
  revision       INTEGER NOT NULL DEFAULT 0,
  pdf_document   TEXT NOT NULL DEFAULT '',
  tex_document   TEXT NOT NULL DEFAULT '',
  pages          INTEGER NOT NULL DEFAULT 0,
  check_json     TEXT NOT NULL DEFAULT '{}',
  created_at     TEXT NOT NULL
) STRICT;

CREATE TABLE citations (
  artifact_id  TEXT NOT NULL REFERENCES artifacts (id),
  ord          INTEGER NOT NULL,
  sentence     TEXT NOT NULL,
  framing      INTEGER NOT NULL DEFAULT 0,
  targets_json TEXT NOT NULL DEFAULT '[]',
  PRIMARY KEY (artifact_id, ord)
) STRICT;

CREATE TABLE events (
  application_id TEXT NOT NULL REFERENCES applications (id),
  id             TEXT NOT NULL,
  type           TEXT NOT NULL,
  date           TEXT NOT NULL,
  date_known     INTEGER NOT NULL DEFAULT 1,
  source_json    TEXT NOT NULL DEFAULT '{}',
  data_json      TEXT NOT NULL DEFAULT '{}',
  PRIMARY KEY (application_id, id)
) STRICT;

-- Legacy links from an application to the proposals it raised.
CREATE TABLE application_proposals (
  application_id TEXT NOT NULL REFERENCES applications (id),
  proposal_id    TEXT NOT NULL,
  data_json      TEXT NOT NULL DEFAULT '{}',
  PRIMARY KEY (application_id, proposal_id)
) STRICT;

CREATE TABLE candidates (
  id             TEXT PRIMARY KEY,
  state          TEXT NOT NULL CHECK (state IN ('new', 'approved', 'dismissed', 'applied')),
  company        TEXT NOT NULL,
  role           TEXT NOT NULL,
  application_id TEXT NOT NULL DEFAULT '',
  first_seen     TEXT NOT NULL DEFAULT '',
  decided_at     TEXT NOT NULL DEFAULT '',
  dismiss_reason TEXT NOT NULL DEFAULT '',
  data_json      TEXT NOT NULL DEFAULT '{}'
) STRICT;

-- Standing answers to recurring form questions, with when and in what context they were agreed.
CREATE TABLE standing_answers (
  key        TEXT PRIMARY KEY,
  question   TEXT NOT NULL,
  answer     TEXT NOT NULL,
  lang       TEXT NOT NULL DEFAULT '',
  agreed_at  TEXT NOT NULL DEFAULT '',
  context    TEXT NOT NULL DEFAULT '',
  section    TEXT NOT NULL DEFAULT '',
  ord        INTEGER NOT NULL DEFAULT 0
) STRICT;

CREATE TABLE gmail_inboxes (
  key           TEXT PRIMARY KEY,
  address       TEXT NOT NULL DEFAULT '',
  history_id    TEXT NOT NULL DEFAULT '',
  last_swept_at TEXT NOT NULL DEFAULT ''
) STRICT;

CREATE TABLE gmail_messages (
  inbox        TEXT NOT NULL,
  message_id   TEXT NOT NULL,
  date         TEXT NOT NULL DEFAULT '',
  sender       TEXT NOT NULL DEFAULT '',
  subject      TEXT NOT NULL DEFAULT '',
  snippet      TEXT NOT NULL DEFAULT '',
  document_id  TEXT NOT NULL DEFAULT '',
  disposition  TEXT NOT NULL DEFAULT 'pending',
  processed_at TEXT NOT NULL DEFAULT '',
  data_json    TEXT NOT NULL DEFAULT '{}',
  PRIMARY KEY (inbox, message_id)
) STRICT;

-- Matches are proposed by the agent and confirmed by the owner; only a confirmed match becomes an event.
CREATE TABLE sweep_matches (
  inbox          TEXT NOT NULL,
  message_id     TEXT NOT NULL,
  application_id TEXT NOT NULL,
  event_type     TEXT NOT NULL,
  confidence     TEXT NOT NULL DEFAULT '',
  status         TEXT NOT NULL DEFAULT 'proposed' CHECK (status IN ('proposed', 'confirmed', 'rejected')),
  event_id       TEXT NOT NULL DEFAULT '',
  decided_at     TEXT NOT NULL DEFAULT '',
  note           TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (inbox, message_id, application_id)
) STRICT;

CREATE TABLE companies_registry (
  company      TEXT PRIMARY KEY,
  added_from   TEXT NOT NULL DEFAULT '',
  added_at     TEXT NOT NULL DEFAULT '',
  queries_json TEXT NOT NULL DEFAULT '[]'
) STRICT;

CREATE TABLE batch_runs (
  id             INTEGER PRIMARY KEY,
  job            TEXT NOT NULL,
  model          TEXT NOT NULL DEFAULT '',
  prompt_version TEXT NOT NULL DEFAULT '',
  inputs_json    TEXT NOT NULL DEFAULT '[]',
  outputs_json   TEXT NOT NULL DEFAULT '[]',
  status         TEXT NOT NULL DEFAULT 'running',
  started_at     TEXT NOT NULL,
  ended_at       TEXT NOT NULL DEFAULT ''
) STRICT;

-- Imports from the legacy repositories: what each item looked like when it came in, so a re-import
-- can tell "changed in legacy" from "changed in halcyon" (legacy-migration).
CREATE TABLE import_marks (
  kind        TEXT NOT NULL,
  item        TEXT NOT NULL,
  legacy_hash TEXT NOT NULL,
  store_hash  TEXT NOT NULL,
  imported_at TEXT NOT NULL,
  PRIMARY KEY (kind, item)
) STRICT;

-- Derived search index, rebuilt from documents and pages; neither dumped nor counted as state.
CREATE VIRTUAL TABLE fts USING fts5(ref UNINDEXED, kind UNINDEXED, body);
`,
	// 2 — what each cited record looked like when its artifact was written (citation-check: lint
	// reports citations whose target changed afterwards). The fingerprint is domain.RecordFingerprint;
	// origin says where it was taken ("check" at the first check after a write, or "snapshot <id>" for
	// migrated letters).
	`
CREATE TABLE citation_baselines (
  artifact_id TEXT NOT NULL REFERENCES artifacts (id),
  target      TEXT NOT NULL,
  fingerprint TEXT NOT NULL,
  origin      TEXT NOT NULL,
  PRIMARY KEY (artifact_id, target)
) STRICT;
`,
	// 3 — Gmail through the API (D20). The company registry keeps what legacy companies.json had per
	// company (a hand-made query, a skip reason, the review mark on an unchecked plain sender match);
	// each inbox keeps the hash of the filter set last synced to it, when it was authorized and why it
	// needs signing in again (never a token: those live in .halcyon/secrets.json, D15). settings holds
	// small store-wide values such as the registry's `since` date.
	`
ALTER TABLE companies_registry ADD COLUMN query TEXT NOT NULL DEFAULT '';
ALTER TABLE companies_registry ADD COLUMN skip TEXT NOT NULL DEFAULT '';
ALTER TABLE companies_registry ADD COLUMN review INTEGER NOT NULL DEFAULT 0;
ALTER TABLE gmail_inboxes ADD COLUMN filters_hash TEXT NOT NULL DEFAULT '';
ALTER TABLE gmail_inboxes ADD COLUMN authorized_at TEXT NOT NULL DEFAULT '';
ALTER TABLE gmail_inboxes ADD COLUMN auth_error TEXT NOT NULL DEFAULT '';
CREATE TABLE settings (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
) STRICT;
`,
	// 4 — configurable languages (add-onboarding, design L9). A store that already holds text gets the
	// `languages` setting from the language suffixes its claims use ("role.en"): English first when
	// present, the rest in alphabetical order. The codes are the catalog's at the time (internal/lang);
	// a suffix outside it is not a language and is ignored. An empty store gets nothing: its owner
	// chooses.
	`
INSERT INTO settings (key, value)
SELECT 'languages', langs FROM (
  SELECT group_concat(code, ',') AS langs FROM (
    SELECT DISTINCT substr(field, instr(field, '.') + 1) AS code FROM claims
    WHERE instr(field, '.') > 0 AND substr(field, instr(field, '.') + 1) IN ('en', 'es', 'de', 'fr', 'pt', 'it')
    ORDER BY code <> 'en', code
  )
)
WHERE langs IS NOT NULL AND NOT EXISTS (SELECT 1 FROM settings WHERE key = 'languages');
`,
}

// v1Tables are the state tables created by migration 1. Frozen: a later migration that adds a table
// adds its triggers with revisionTriggers(newTable) and appends it to stateTables.
var v1Tables = []string{
	"blobs", "documents", "sources", "claims", "decisions", "decision_history",
	"proposals", "proposal_relations", "hints", "pages",
	"voice_rules", "voice_observations", "voice_feedback", "voice_rule_proposals",
	"applications", "application_files", "artifacts", "citations", "events", "application_proposals",
	"candidates", "standing_answers",
	"gmail_inboxes", "gmail_messages", "sweep_matches", "companies_registry",
	"batch_runs", "import_marks",
}

// stateTables are the tables whose changes move the store revision (D10) and that the dump carries,
// in dump order. revision and log are dumped as well, but they are not state for the trigger.
var stateTables = append(append(append([]string{}, v1Tables...), v2Tables...), v3Tables...)

// v2Tables are the state tables created by migration 2.
var v2Tables = []string{"citation_baselines"}

// v3Tables are the state tables created by migration 3.
var v3Tables = []string{"settings"}

// revisionTriggers returns the AFTER INSERT/UPDATE/DELETE triggers that bump the revision (D10).
func revisionTriggers(tables ...string) string {
	s := ""
	for _, t := range tables {
		for _, op := range []string{"INSERT", "UPDATE", "DELETE"} {
			s += "CREATE TRIGGER rev_" + t + "_" + op + " AFTER " + op + " ON " + t +
				" BEGIN UPDATE revision SET n = n + 1 WHERE id = 1; END;\n"
		}
	}
	return s
}

func init() {
	migrations[0] += revisionTriggers(v1Tables...)
	migrations[1] += revisionTriggers(v2Tables...)
	migrations[2] += revisionTriggers(v3Tables...)
}
