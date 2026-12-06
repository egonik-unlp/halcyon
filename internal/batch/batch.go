// Package batch runs and records halcyon's non-interactive jobs (spec batch-jobs, design D16). halcyon
// is a harness: it never calls a model itself. Work that needs one (compiling the voice page,
// re-reading a document) runs in Claude Code as a command, and what it produces comes back through a
// tool that checks it and writes it as drafts. The jobs that need no model (the lint sweep, the mail
// fetch) run here directly, from the CLI or a schedule.
//
// Either way a run is the same: a safety dump to .halcyon/backups/ before anything is written, a
// batch_runs row (job, model and prompt when an agent did the work, inputs, outputs, how it ended), and
// writes that go through the store's batch guard, which refuses facts, decisions and the owner's state
// (internal/store/batchguard.go).
package batch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"time"

	"halcyon/internal/canonical"
	"halcyon/internal/store"
)

// Job is one kind of batch work.
type Job interface {
	// Name is the job's name (voice-compile, lint-sweep, …).
	Name() string
	// Run does the work; it writes only through r.Write.
	Run(ctx context.Context, r *Run) error
}

// Checker is a job that can tell, from the store alone, that it has nothing to do or cannot run. The
// runner asks before the dump or the run record, so such a run leaves no trace.
type Checker interface {
	Check(q store.Queryer) error
}

// Provenance is a job whose output an agent produced: the model it ran on and the version of the
// command that instructed it, as the run records them (spec batch-jobs "Which prompt produced this").
type Provenance interface {
	Provenance() (model, prompt string)
}

// Runner runs jobs against one store.
type Runner struct {
	Root  string
	Store *store.Store
	// Actor is the entry point the run's writes are logged under (default batch). Whatever it is, the
	// writes are guarded.
	Actor store.Actor
	Now   func() time.Time
	// KeepBackups is how many safety dumps stay in .halcyon/backups/ (default 10); older ones go.
	KeepBackups int
}

// Result is what a run reports.
type Result struct {
	RunID         int64  `json:"runId"`
	Job           string `json:"job"`
	Status        string `json:"status"`
	Model         string `json:"model,omitempty"`
	PromptVersion string `json:"promptVersion,omitempty"`
	Backup        string `json:"backup"`
	Inputs        []any  `json:"inputs"`
	Outputs       []any  `json:"outputs"`
	Error         string `json:"error,omitempty"`
}

// Run is one job's run in progress.
type Run struct {
	ID     int64
	Job    string
	runner *Runner
	ctx    context.Context

	inputs, outputs []any
}

// Input records something the run read (a document id, a count).
func (r *Run) Input(v any) { r.inputs = append(r.inputs, v) }

// Output records something the run produced (a draft id, a finding).
func (r *Run) Output(v any) { r.outputs = append(r.outputs, v) }

// Write runs fn in one guarded store transaction, logged as "batch JOB: op".
func (r *Run) Write(op string, fn func(tx *store.Tx) error) error {
	return r.runner.Store.WriteDrafts(r.ctx, r.runner.actor(), "batch "+r.Job+": "+op, func(tx *store.Tx) error {
		tx.Detail("run %d", r.ID)
		return fn(tx)
	})
}

// Now is the runner's clock.
func (r *Run) Now() time.Time { return r.runner.now() }

func (rn *Runner) now() time.Time {
	if rn.Now != nil {
		return rn.Now().UTC()
	}
	return time.Now().UTC()
}

func (rn *Runner) actor() store.Actor {
	if rn.Actor == "" {
		return store.ActorBatch
	}
	return rn.Actor
}

// BackupsDir is where the safety dumps go (gitignored, D16).
func BackupsDir(root string) string { return filepath.Join(root, ".halcyon", "backups") }

var backupName = regexp.MustCompile(`^\d{8}T\d{6}\.\d{3}Z-[a-z0-9-]+$`)

// Run runs one job: its check first, then the safety dump, the run record, the job, and the record of
// how it ended. A job that fails still leaves its run recorded as failed; what it wrote before failing
// stays, and the dump undoes it.
func (rn *Runner) Run(ctx context.Context, job Job) (*Result, error) {
	run := &Run{Job: job.Name(), runner: rn, ctx: ctx}
	if c, ok := job.(Checker); ok {
		if err := c.Check(rn.Store.R()); err != nil {
			return nil, err
		}
	}
	model, prompt := "", ""
	if p, ok := job.(Provenance); ok {
		model, prompt = p.Provenance()
	}

	started := rn.now()
	backup, err := rn.backup(ctx, started, job.Name())
	if err != nil {
		return nil, fmt.Errorf("safety dump: %w", err)
	}

	if err := rn.Store.WriteDrafts(ctx, rn.actor(), "batch "+job.Name()+": start", func(tx *store.Tx) error {
		res, err := tx.Exec(`INSERT INTO batch_runs (job, model, prompt_version, started_at) VALUES (?, ?, ?, ?)`,
			job.Name(), model, prompt, store.Timestamp(started))
		if err != nil {
			return err
		}
		run.ID, err = res.LastInsertId()
		tx.Touch(fmt.Sprintf("batch_runs/%d", run.ID))
		tx.Detail("backup %s", filepath.Base(backup))
		return err
	}); err != nil {
		return nil, err
	}

	jobErr := job.Run(ctx, run)
	status := "ok"
	if jobErr != nil {
		status = "failed"
	}
	res := &Result{RunID: run.ID, Job: job.Name(), Status: status, Model: model, PromptVersion: prompt,
		Backup: backup, Inputs: orEmpty(run.inputs), Outputs: orEmpty(run.outputs)}
	if jobErr != nil {
		res.Error = jobErr.Error()
	}
	// The end is recorded on a fresh context: a cancelled run is still a run that ended.
	endErr := rn.Store.WriteDrafts(context.WithoutCancel(ctx), rn.actor(), "batch "+job.Name()+": end", func(tx *store.Tx) error {
		outputs := res.Outputs
		if jobErr != nil {
			outputs = append(append([]any{}, outputs...), map[string]any{"error": jobErr.Error()})
		}
		_, err := tx.Exec(`UPDATE batch_runs SET inputs_json = ?, outputs_json = ?, status = ?, ended_at = ? WHERE id = ?`,
			canonical.String(res.Inputs), canonical.String(outputs), status, store.Timestamp(rn.now()), run.ID)
		tx.Touch(fmt.Sprintf("batch_runs/%d", run.ID))
		return err
	})
	if endErr != nil {
		return res, errors.Join(jobErr, endErr)
	}
	return res, jobErr
}

func orEmpty(v []any) []any {
	if v == nil {
		return []any{}
	}
	return v
}

// backup dumps the store to .halcyon/backups/<UTC time>-<job>/. Blobs are content-addressed and never
// change, so a blob the previous dump already holds is hard-linked rather than copied.
func (rn *Runner) backup(ctx context.Context, at time.Time, job string) (string, error) {
	base := BackupsDir(rn.Root)
	if err := os.MkdirAll(base, 0o700); err != nil {
		return "", err
	}
	prev := latestBackup(base)
	dir := filepath.Join(base, at.Format("20060102T150405.000Z")+"-"+job)
	if err := rn.Store.Dump(ctx, dir); err != nil {
		return "", err
	}
	if prev != "" {
		linkSameBlobs(filepath.Join(prev, "blobs"), filepath.Join(dir, "blobs"))
	}
	keep := rn.KeepBackups
	if keep <= 0 {
		keep = 10
	}
	pruneBackups(base, keep)
	return dir, nil
}

func backups(base string) []string {
	entries, err := os.ReadDir(base)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() && backupName.MatchString(e.Name()) {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out) // the name starts with the time
	return out
}

func latestBackup(base string) string {
	b := backups(base)
	if len(b) == 0 {
		return ""
	}
	return filepath.Join(base, b[len(b)-1])
}

func linkSameBlobs(from, to string) {
	entries, err := os.ReadDir(to)
	if err != nil {
		return
	}
	for _, e := range entries {
		old := filepath.Join(from, e.Name())
		if _, err := os.Stat(old); err != nil {
			continue
		}
		tmp := filepath.Join(to, "."+e.Name()+".link")
		if os.Link(old, tmp) == nil {
			if os.Rename(tmp, filepath.Join(to, e.Name())) != nil {
				os.Remove(tmp)
			}
		}
	}
}

// pruneBackups removes the oldest batch dumps beyond keep. Only directories named the way backup names
// them are touched.
func pruneBackups(base string, keep int) {
	b := backups(base)
	for len(b) > keep {
		os.RemoveAll(filepath.Join(base, b[0]))
		b = b[1:]
	}
}
