package batch

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"halcyon/internal/cli"
	"halcyon/internal/projection"
	"halcyon/internal/push"
	"halcyon/internal/store"
)

// Factory builds a job from its command-line arguments.
type Factory struct {
	Summary string
	Usage   string
	New     func(env *cli.Env, args []string) (Job, error)
}

var jobs = map[string]Factory{}

// RegisterJob adds a job to `halcyon batch run`.
func RegisterJob(name string, f Factory) { jobs[name] = f }

// JobNames are the registered jobs, sorted.
func JobNames() []string {
	var out []string
	for n := range jobs {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

func init() {
	cli.Register(&cli.Command{Name: "batch", Summary: "jobs that only ever propose: lint sweep and mail fetch here, voice compile through Claude Code; each run recorded after a safety dump",
		Usage: "batch jobs\n" +
			"       batch run JOB [job flags]   (only from the CLI or a schedule you set up; never from the UI, the companion or MCP)\n" +
			"       batch context voice-compile   (what /voice-compile reads)\n" +
			"       batch submit voice-compile --file COMPILE.json [--model MODEL]   (what /voice-compile hands back)\n" +
			"       batch runs [--job JOB] [--limit N]\n" +
			"       batch show RUN",
		Run: runBatch})
}

// RunRecord is one row of batch_runs.
type RunRecord struct {
	ID            int64  `json:"id"`
	Job           string `json:"job"`
	Model         string `json:"model"`
	PromptVersion string `json:"promptVersion"`
	Inputs        []any  `json:"inputs"`
	Outputs       []any  `json:"outputs"`
	Status        string `json:"status"`
	StartedAt     string `json:"startedAt"`
	EndedAt       string `json:"endedAt"`
}

// Runs lists recorded runs, newest first.
func Runs(q store.Queryer, job string, limit int) ([]RunRecord, error) {
	query := `SELECT id, job, model, prompt_version, inputs_json, outputs_json, status, started_at, ended_at FROM batch_runs`
	var args []any
	if job != "" {
		query += ` WHERE job = ?`
		args = append(args, job)
	}
	query += ` ORDER BY id DESC`
	if limit > 0 {
		query += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := q.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RunRecord{}
	for rows.Next() {
		var r RunRecord
		var in, outs string
		if err := rows.Scan(&r.ID, &r.Job, &r.Model, &r.PromptVersion, &in, &outs, &r.Status, &r.StartedAt, &r.EndedAt); err != nil {
			return nil, err
		}
		json.Unmarshal([]byte(in), &r.Inputs)
		json.Unmarshal([]byte(outs), &r.Outputs)
		if r.Inputs == nil {
			r.Inputs = []any{}
		}
		if r.Outputs == nil {
			r.Outputs = []any{}
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetRun reads one run.
func GetRun(q store.Queryer, id int64) (*RunRecord, error) {
	all, err := Runs(q, "", 0)
	if err != nil {
		return nil, err
	}
	for _, r := range all {
		if r.ID == id {
			return &r, nil
		}
	}
	return nil, fmt.Errorf("no batch run %d", id)
}

func runBatch(env *cli.Env, args []string) error {
	if len(args) == 0 {
		return cli.UsageError{Msg: "batch needs a subcommand: jobs, run, runs, show"}
	}
	sub, args := args[0], args[1:]
	switch sub {
	case "jobs":
		type jobInfo struct {
			Name    string `json:"name"`
			Summary string `json:"summary"`
			Usage   string `json:"usage"`
		}
		out := []jobInfo{}
		for _, n := range JobNames() {
			out = append(out, jobInfo{n, jobs[n].Summary, jobs[n].Usage})
		}
		return env.Print(out, func(w io.Writer) {
			for _, j := range out {
				fmt.Fprintf(w, "%-16s %s\n%-16s usage: batch run %s\n", j.Name, j.Summary, "", j.Usage)
			}
		})

	case "run":
		if env.Actor != "" && env.Actor != store.ActorCLI {
			// The MCP server has no tool for this, and the web UI never calls it; refuse anyway.
			return errors.New("batch jobs start only from the command line or a schedule")
		}
		if len(args) == 0 {
			return cli.UsageError{Msg: "batch run JOB: one of " + strings.Join(JobNames(), ", ")}
		}
		f, ok := jobs[args[0]]
		if !ok {
			return cli.UsageError{Msg: fmt.Sprintf("no job %q: one of %s", args[0], strings.Join(JobNames(), ", "))}
		}
		job, err := f.New(env, args[1:])
		if err != nil {
			return err
		}
		s, err := env.Store()
		if err != nil {
			return err
		}
		rn := &Runner{Root: env.Root, Store: s}
		res, runErr := rn.Run(env.Ctx, job)
		if res == nil {
			return runErr
		}
		if err := env.Print(res, func(w io.Writer) { printResult(w, res) }); err != nil {
			return err
		}
		pushAfter(env, s)
		return runErr

	case "context":
		if len(args) != 1 || args[0] != "voice-compile" {
			return cli.UsageError{Msg: "batch context voice-compile"}
		}
		s, err := env.Store()
		if err != nil {
			return err
		}
		ev, err := VoiceEvidence(s.R())
		if err != nil {
			return err
		}
		return env.Print(ev, func(w io.Writer) {
			fmt.Fprintf(w, "%d sample(s), %d rule(s), %d accepted observation(s), %d feedback, %d pending rule proposal(s)\n",
				len(ev.Samples), len(ev.Rules), len(ev.Observations), len(ev.Feedback), len(ev.Pending))
			for _, sk := range ev.Skipped {
				fmt.Fprintf(w, "  skipped %s: not text\n", sk)
			}
		})

	case "submit":
		fs := cli.Flags("batch submit")
		file := fs.String("file", "", "")
		model := fs.String("model", "", "")
		pos, err := cli.Parse(fs, args)
		if err != nil {
			return err
		}
		if len(pos) != 1 || pos[0] != "voice-compile" || *file == "" {
			return cli.UsageError{Msg: "batch submit voice-compile --file COMPILE.json [--model MODEL]"}
		}
		path := *file
		if !filepath.IsAbs(path) {
			path = filepath.Join(env.Root, path)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		compiled, err := ParseCompiled(b)
		if err != nil {
			return err
		}
		s, err := env.Store()
		if err != nil {
			return err
		}
		actor := env.Actor
		if actor == "" {
			actor = store.ActorCLI
		}
		rn := &Runner{Root: env.Root, Store: s, Actor: actor}
		res, runErr := rn.Run(env.Ctx, VoiceSubmit{Root: env.Root, Compiled: compiled, Model: *model})
		if res == nil {
			return runErr
		}
		if err := env.Print(res, func(w io.Writer) { printResult(w, res) }); err != nil {
			return err
		}
		pushAfter(env, s)
		return runErr

	case "runs":
		fs := cli.Flags("batch runs")
		job := fs.String("job", "", "")
		limit := fs.Int("limit", 20, "")
		if _, err := cli.Parse(fs, args); err != nil {
			return err
		}
		s, err := env.Store()
		if err != nil {
			return err
		}
		rs, err := Runs(s.R(), *job, *limit)
		if err != nil {
			return err
		}
		return env.Print(rs, func(w io.Writer) {
			if len(rs) == 0 {
				fmt.Fprintln(w, "no batch runs yet")
			}
			for _, r := range rs {
				fmt.Fprintf(w, "%4d  %-14s %-7s %s  %d out  %s %s\n", r.ID, r.Job, r.Status, r.StartedAt, len(r.Outputs), r.Model, r.PromptVersion)
			}
		})

	case "show":
		if len(args) != 1 {
			return cli.UsageError{Msg: "batch show RUN"}
		}
		id, err := strconv.ParseInt(strings.TrimPrefix(args[0], "run:"), 10, 64)
		if err != nil {
			return cli.UsageError{Msg: "RUN is a run number"}
		}
		s, err := env.Store()
		if err != nil {
			return err
		}
		r, err := GetRun(s.R(), id)
		if err != nil {
			return err
		}
		return env.Print(r, func(w io.Writer) {
			fmt.Fprintf(w, "run %d  %s  %s\n", r.ID, r.Job, r.Status)
			fmt.Fprintf(w, "  started %s  ended %s\n", r.StartedAt, r.EndedAt)
			if r.Model != "" {
				fmt.Fprintf(w, "  model %s  prompt %s\n", r.Model, r.PromptVersion)
			}
			for _, v := range r.Inputs {
				fmt.Fprintf(w, "  in   %s\n", short(v))
			}
			for _, v := range r.Outputs {
				fmt.Fprintf(w, "  out  %s\n", short(v))
			}
		})
	}
	return cli.UsageError{Msg: "batch: unknown subcommand " + sub}
}

// pushAfter sends the companion what the run changed (D23: at the end of each batch). It never fails
// the run: a push that cannot go out says so on stderr, and the next push sends it.
func pushAfter(env *cli.Env, s *store.Store) {
	res, err := push.Push(env.Ctx, env.Root, projection.Companion{Store: s}, push.Options{IfChanged: true, Wait: true})
	switch {
	case err != nil:
		fmt.Fprintf(env.Stderr, "halcyon push: %v (the next push sends it)\n", err)
	case res.Line() != "":
		fmt.Fprintf(env.Stderr, "halcyon push: %s\n", res.Line())
	}
}

func short(v any) string {
	b, _ := json.Marshal(v)
	if len(b) > 160 {
		return string(b[:157]) + "…"
	}
	return string(b)
}

func printResult(w io.Writer, r *Result) {
	fmt.Fprintf(w, "run %d  %s  %s\n", r.RunID, r.Job, r.Status)
	if r.Model != "" {
		fmt.Fprintf(w, "  model %s  prompt %s\n", r.Model, r.PromptVersion)
	}
	fresh := 0
	for _, o := range r.Outputs {
		if m, ok := o.(map[string]any); ok && m["new"] == true {
			fresh++
		}
	}
	if fresh > 0 {
		fmt.Fprintf(w, "  %d in, %d out (%d new since the last run)\n", len(r.Inputs), len(r.Outputs), fresh)
	} else {
		fmt.Fprintf(w, "  %d in, %d out\n", len(r.Inputs), len(r.Outputs))
	}
	fmt.Fprintf(w, "  safety dump: %s\n", r.Backup)
	fmt.Fprintf(w, "  to undo the run: move .halcyon/halcyon.db* aside, then `halcyon restore --from %s`\n", r.Backup)
	if r.Error != "" {
		fmt.Fprintf(w, "  error: %s\n", r.Error)
	}
}
