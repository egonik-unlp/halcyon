package store

import "strings"

// Batch output is only proposals (spec batch-jobs, design D1): a write under ActorBatch runs with
// temporary triggers that abort it if it touches what only the owner decides. They are created at the
// start of the transaction and dropped before it commits, on the transaction's own connection, so no
// other writer ever sees them; a rollback takes them away as well (the temp schema is transactional).
//
// Each entry is a table and, per operation, the condition under which the row is refused ("" means
// always). Tables not listed are open to batch: documents and blobs, Gmail's fetch state, proposals
// and drafts while they stay pending, and batch_runs itself.
type guardRule struct {
	table            string
	insert, upd, del string
	reason           string
}

const always = "1"

var batchGuard = []guardRule{
	// Accepted facts and the owner's answers.
	{table: "sources", insert: always, upd: always, del: always, reason: "accepted sources"},
	{table: "claims", insert: always, upd: always, del: always, reason: "accepted claims"},
	{table: "decisions", insert: always, upd: always, del: always, reason: "decisions"},
	{table: "decision_history", insert: always, upd: always, del: always, reason: "decisions"},
	{table: "hints", insert: always, upd: always, del: always, reason: "accepted hints"},
	{table: "standing_answers", insert: always, upd: always, del: always, reason: "standing answers"},
	// The voice page: rules belong to the owner; observations only as drafts.
	{table: "voice_rules", insert: always, upd: always, del: always, reason: "voice rules"},
	{table: "voice_feedback", insert: always, upd: always, del: always, reason: "voice feedback"},
	{table: "voice_observations", insert: "NEW.draft <> 1", upd: "NEW.draft <> 1 OR OLD.draft <> 1", del: "OLD.draft <> 1",
		reason: "accepted voice observations"},
	{table: "voice_rule_proposals", insert: "NEW.status <> 'pending'", upd: "NEW.status <> 'pending' OR OLD.status <> 'pending'",
		del: "OLD.status <> 'pending'", reason: "decided rule proposals"},
	// The review queue: batch may add and revise pending proposals, never decide them.
	{table: "proposals", insert: "NEW.status NOT IN ('pending', 'needs-answer')",
		upd: "NEW.status NOT IN ('pending', 'needs-answer') OR OLD.status NOT IN ('pending', 'needs-answer')",
		del: always, reason: "decided proposals"},
	// Pages (voice, research, profile) and the application record are the owner's.
	{table: "pages", insert: always, upd: always, del: always, reason: "pages"},
	{table: "applications", insert: always, upd: always, del: always, reason: "applications"},
	{table: "application_files", insert: always, upd: always, del: always, reason: "application files"},
	{table: "artifacts", insert: always, upd: always, del: always, reason: "artifacts"},
	{table: "citations", insert: always, upd: always, del: always, reason: "citations"},
	{table: "events", insert: always, upd: always, del: always, reason: "events"},
	{table: "candidates", insert: always, upd: always, del: always, reason: "candidates"},
	// Configuration: the company registry, targets and other settings.
	{table: "settings", insert: always, upd: always, del: always, reason: "settings"},
	{table: "companies_registry", insert: always, upd: always, del: always, reason: "the company registry"},
	{table: "sweep_matches", insert: "NEW.status <> 'proposed'", upd: "NEW.status <> 'proposed'", del: always,
		reason: "decided matches"},
}

func guardOps(g guardRule) [][3]string {
	return [][3]string{{"INSERT", g.insert, "i"}, {"UPDATE", g.upd, "u"}, {"DELETE", g.del, "d"}}
}

// batchGuardSQL creates the temporary triggers; batchUnguardSQL drops them.
func batchGuardSQL() string {
	var b strings.Builder
	for _, g := range batchGuard {
		for _, op := range guardOps(g) {
			if op[1] == "" {
				continue
			}
			b.WriteString("CREATE TEMP TRIGGER batch_guard_" + g.table + "_" + op[2] + " BEFORE " + op[0] + " ON main." + g.table)
			if op[1] != always {
				b.WriteString(" WHEN " + op[1])
			}
			b.WriteString(" BEGIN SELECT RAISE(ABORT, 'batch may not write " + g.reason + " (" + g.table + ")'); END;\n")
		}
	}
	return b.String()
}

func batchUnguardSQL() string {
	var b strings.Builder
	for _, g := range batchGuard {
		for _, op := range guardOps(g) {
			if op[1] != "" {
				b.WriteString("DROP TRIGGER IF EXISTS temp.batch_guard_" + g.table + "_" + op[2] + ";\n")
			}
		}
	}
	return b.String()
}
