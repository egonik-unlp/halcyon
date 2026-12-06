package batch

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"halcyon/internal/cli"
	"halcyon/internal/store"
)

func newRunner(t *testing.T) *Runner {
	t.Helper()
	root := t.TempDir()
	s, err := store.Init(store.DefaultPath(root))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	clock := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	tick := func() time.Time { clock = clock.Add(time.Second); return clock }
	s.Now = tick
	return &Runner{Root: root, Store: s, Now: tick}
}

// jobFunc is a Job made of a function.
type jobFunc struct {
	name string
	run  func(ctx context.Context, r *Run) error
}

func (j jobFunc) Name() string                          { return j.name }
func (j jobFunc) Run(ctx context.Context, r *Run) error { return j.run(ctx, r) }

// A run takes its dump before the first write, is recorded with its inputs and outputs, and its
// drafts point back at it.
func TestRunIsRecordedAfterADump(t *testing.T) {
	rn := newRunner(t)
	job := jobFunc{name: "test-job", run: func(ctx context.Context, r *Run) error {
		r.Input("doc:1")
		return r.Write("draft", func(tx *store.Tx) error {
			res, err := tx.Exec(`INSERT INTO voice_observations (text, draft, run_id, created_at) VALUES ('Short sentences.', 1, ?, 'now')`, r.ID)
			if err != nil {
				return err
			}
			id, _ := res.LastInsertId()
			r.Output(map[string]any{"observation": id})
			return nil
		})
	}}
	revAtStart, _ := rn.Store.Revision(context.Background())
	res, err := rn.Run(context.Background(), job)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != "ok" || len(res.Outputs) != 1 {
		t.Fatalf("result %+v", res)
	}
	// The dump holds the state before the run: the revision it recorded is the one at the start.
	b, err := os.ReadFile(filepath.Join(res.Backup, "revision.jsonl"))
	if err != nil || !strings.Contains(string(b), `"n":`+strconv.FormatInt(revAtStart, 10)) {
		t.Fatalf("backup revision: %s (want %d) %v", b, revAtStart, err)
	}
	r, err := GetRun(rn.Store.R(), res.RunID)
	if err != nil || r.Status != "ok" || r.EndedAt == "" || r.Inputs[0] != "doc:1" {
		t.Fatalf("recorded %+v %v", r, err)
	}
	var runID int64
	rn.Store.DB.QueryRow(`SELECT run_id FROM voice_observations`).Scan(&runID)
	if runID != res.RunID {
		t.Fatalf("draft run_id %d, want %d", runID, res.RunID)
	}
}

// A job that fails is still recorded, as failed, with its error; one that tries to write a fact is
// refused by the store and leaves nothing but the run record.
func TestFailedRunIsRecorded(t *testing.T) {
	rn := newRunner(t)
	job := jobFunc{name: "bad-job", run: func(ctx context.Context, r *Run) error {
		return r.Write("rule", func(tx *store.Tx) error {
			_, err := tx.Exec(`INSERT INTO voice_rules (text, created_at) VALUES ('x', 'now')`)
			return err
		})
	}}
	res, err := rn.Run(context.Background(), job)
	if err == nil || !strings.Contains(err.Error(), "batch may not write voice rules") {
		t.Fatalf("err %v", err)
	}
	r, _ := GetRun(rn.Store.R(), res.RunID)
	if r.Status != "failed" || len(r.Outputs) != 1 {
		t.Fatalf("recorded %+v", r)
	}
	var n int
	rn.Store.DB.QueryRow(`SELECT count(*) FROM voice_rules`).Scan(&n)
	if n != 0 {
		t.Fatal("a voice rule was written")
	}
}

// A job whose check fails leaves no trace: no dump, no run.
func TestFailedCheckWritesNothing(t *testing.T) {
	rn := newRunner(t)
	before, _ := rn.Store.Revision(context.Background())
	if _, err := rn.Run(context.Background(), VoiceSubmit{Root: rn.Root}); err == nil {
		t.Fatal("an empty compile was submitted")
	}
	after, _ := rn.Store.Revision(context.Background())
	if after != before {
		t.Fatal("wrote after a failed check")
	}
	if _, err := os.Stat(BackupsDir(rn.Root)); !os.IsNotExist(err) {
		t.Fatal("dumped after a failed check")
	}
}

// Old dumps are pruned to KeepBackups, and blobs shared with the previous dump are hard links.
func TestBackupsArePruned(t *testing.T) {
	rn := newRunner(t)
	rn.KeepBackups = 2
	if err := rn.Store.Write(context.Background(), store.ActorCLI, "seed", func(tx *store.Tx) error {
		_, _, err := tx.Ingest(store.NewDocument{Kind: "note", Bytes: []byte("some bytes")})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	noop := jobFunc{name: "noop", run: func(context.Context, *Run) error { return nil }}
	var last []string
	for i := 0; i < 3; i++ {
		res, err := rn.Run(context.Background(), noop)
		if err != nil {
			t.Fatal(err)
		}
		last = append(last, res.Backup)
	}
	if got := backups(BackupsDir(rn.Root)); len(got) != 2 || filepath.Join(BackupsDir(rn.Root), got[1]) != last[2] {
		t.Fatalf("backups %v", got)
	}
	blobs, _ := os.ReadDir(filepath.Join(last[2], "blobs"))
	if len(blobs) != 1 {
		t.Fatalf("blobs %v", blobs)
	}
	a, _ := os.Stat(filepath.Join(last[1], "blobs", blobs[0].Name()))
	b, _ := os.Stat(filepath.Join(last[2], "blobs", blobs[0].Name()))
	if !os.SameFile(a, b) {
		t.Fatal("blob copied, not linked")
	}
}

// Through MCP (or any actor but the CLI) `batch run` is refused before a job is built.
func TestRunOnlyFromTheCLI(t *testing.T) {
	rn := newRunner(t)
	rn.Store.Close()
	_, stderr, code := cli.Exec(context.Background(), rn.Root, store.ActorMCP, []string{"batch", "run", "lint-sweep"}, nil)
	if code == 0 || !strings.Contains(string(stderr), "only from the command line") {
		t.Fatalf("code %d: %s", code, stderr)
	}
}
