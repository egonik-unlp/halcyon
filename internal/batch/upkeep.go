package batch

import (
	"context"
	"os"

	"halcyon/internal/check"
	"halcyon/internal/cli"
	"halcyon/internal/gmail"
	"halcyon/internal/store"
)

// The two jobs that call no model (task 6.4), so a schedule can run them unattended: the lint sweep and
// the mail fetch. Neither proposes anything a person must decide; their runs record what they found.

// LintSweep runs lint across the store and records the findings in the run, marking those the previous
// sweep did not have, so a scheduled sweep says what changed. It writes nothing but the run.
type LintSweep struct{}

// GmailFetch fetches new mail from the authorized inboxes into documents and the sweep's queue, as
// `halcyon gmail fetch` does, under the batch actor. Matching mail to applications stays the agent's
// proposal and the owner's confirmation (`/sweep`).
type GmailFetch struct{ Inbox string }

func init() {
	RegisterJob("lint-sweep", Factory{
		Summary: "run lint over the store and record the findings, marking what is new since the last sweep",
		Usage:   "lint-sweep",
		New: func(_ *cli.Env, args []string) (Job, error) {
			if len(args) > 0 {
				return nil, cli.UsageError{Msg: "lint-sweep takes no arguments"}
			}
			return LintSweep{}, nil
		},
	})
	RegisterJob("gmail-fetch", Factory{
		Summary: "fetch new mail from the authorized inboxes (what `gmail fetch` does, for a schedule)",
		Usage:   "gmail-fetch [--inbox INBOX]",
		New: func(_ *cli.Env, args []string) (Job, error) {
			fs := cli.Flags("batch run gmail-fetch")
			inbox := fs.String("inbox", "", "")
			if _, err := cli.Parse(fs, args); err != nil {
				return nil, err
			}
			return GmailFetch{Inbox: *inbox}, nil
		},
	})
}

func (LintSweep) Name() string { return "lint-sweep" }

func (LintSweep) Run(_ context.Context, r *Run) error {
	q := r.runner.Store.R()
	rep, err := check.Lint(q, r.Now())
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	if prev, err := Runs(q, "lint-sweep", 0); err == nil {
		for _, p := range prev {
			if p.ID == r.ID || p.Status != "ok" {
				continue
			}
			for _, o := range p.Outputs {
				if m, ok := o.(map[string]any); ok {
					if k, _ := m["kind"].(string); k != "" {
						s, _ := m["subject"].(string)
						seen[k+"\x00"+s] = true
					}
				}
			}
			break // the latest successful sweep only
		}
	}
	r.Input(map[string]any{"counts": rep.Counts, "unbaselined": rep.Unbaselined})
	for _, f := range rep.Findings {
		out := map[string]any{"kind": f.Kind, "subject": f.Subject, "message": f.Message}
		if !seen[f.Kind+"\x00"+f.Subject] {
			out["new"] = true
		}
		r.Output(out)
	}
	return nil
}

func (GmailFetch) Name() string { return "gmail-fetch" }

func (j GmailFetch) Run(ctx context.Context, r *Run) error {
	results, err := gmail.FetchAll(ctx, r.runner.Root, r.runner.Store, store.ActorBatch, j.Inbox, os.Getenv("HALCYON_GMAIL_API"), r.Now())
	for _, res := range results {
		r.Output(res)
	}
	return err
}
