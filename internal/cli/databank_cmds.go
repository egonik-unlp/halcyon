package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"time"

	"halcyon/internal/domain"
	"halcyon/internal/projection"
)

func init() {
	Register(&Command{Name: "databank", Summary: "read the working databank (everything, private records and disclosure included; a working output)",
		Usage: "databank [COLLECTION | COLLECTION/KEY | SINGLETON] [--collections]", Run: runDatabank})
}

// runDatabank prints the databank a letter or a tailored CV is written from: the working build, which
// keeps private clients, contact points and each contribution's disclosure, so the agent can tell
// what may be said. It is never written to a public location.
func runDatabank(env *Env, args []string) error {
	fs := flags("databank")
	collections := fs.Bool("collections", false, "")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 1 {
		return UsageError{"one COLLECTION or COLLECTION/KEY at most"}
	}
	s, err := env.Store()
	if err != nil {
		return err
	}
	_, work, _, err := projection.FromStore(s.R(), time.Now())
	if work == nil {
		return err
	}
	// A build that fails to project publicly (a missing translation) is still readable here.
	raw, err := json.Marshal(work.Data)
	if err != nil {
		return err
	}
	var data map[string]any
	if err := json.Unmarshal(raw, &data); err != nil {
		return err
	}
	var out any = data
	switch {
	case *collections:
		counts := map[string]int{}
		for k, v := range data {
			if l, ok := v.([]any); ok {
				counts[k] = len(l)
			} else if v != nil {
				counts[k] = 1
			}
		}
		out = counts
	case len(pos) == 1:
		if v, ok := data[pos[0]]; ok {
			out = v
		} else if r, _, ok := domain.FindRecord(data, pos[0]); ok {
			out = r
		} else {
			return fmt.Errorf("no record %s", pos[0])
		}
	}
	return env.Print(out, func(w io.Writer) {
		if counts, ok := out.(map[string]int); ok {
			keys := make([]string, 0, len(counts))
			for k := range counts {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				fmt.Fprintf(w, "%-20s %d\n", k, counts[k])
			}
			return
		}
		b, _ := json.MarshalIndent(out, "", "  ")
		fmt.Fprintln(w, string(b))
	})
}
