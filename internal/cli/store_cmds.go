package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"halcyon/internal/store"
)

func init() {
	Register(&Command{Name: "init", Summary: "create the store (.halcyon/halcyon.db)", Usage: "init", Run: runInit})
	Register(&Command{Name: "revision", Summary: "print the store revision", Usage: "revision", Run: runRevision})
	Register(&Command{Name: "log", Summary: "operations since a time", Usage: "log [--since yesterday|24h|7d|2026-12-01]", Run: runLog})
	Register(&Command{Name: "ingest", Summary: "store a raw document (idempotent)", Usage: "ingest <file> --kind KIND [--authorship self|ai-assisted|other] [--lang en|es] [--label TEXT]", Run: runIngest})
	Register(&Command{Name: "doc", Summary: "list, show or re-attribute documents", Usage: "doc list [--kind KIND] | doc show <id> | doc cat <id> [--out FILE] | doc authorship <id> <self|ai-assisted|other>", Run: runDoc})
	Register(&Command{Name: "dump", Summary: "write the store as sorted text files", Usage: "dump [--out dump]", Run: runDump})
	Register(&Command{Name: "restore", Summary: "rebuild an empty store from a dump", Usage: "restore [--from dump]", Run: runRestore})
}

func runInit(env *Env, args []string) error {
	path := StorePath(env.Root)
	_, statErr := os.Stat(path)
	s, err := store.Init(path)
	if err != nil {
		return err
	}
	defer s.Close()
	v, _ := s.SchemaVersion()
	created := os.IsNotExist(statErr)
	return env.Print(map[string]any{"path": path, "created": created, "schema": v}, func(w io.Writer) {
		if created {
			fmt.Fprintf(w, "created %s (schema %d)\n", rel(env.Root, path), v)
		} else {
			fmt.Fprintf(w, "%s is up to date (schema %d)\n", rel(env.Root, path), v)
		}
	})
}

func rel(root, path string) string {
	if r, err := filepath.Rel(root, path); err == nil && !strings.HasPrefix(r, "..") {
		return r
	}
	return path
}

func runRevision(env *Env, args []string) error {
	s, err := env.Store()
	if err != nil {
		return err
	}
	n, err := s.Revision(env.Ctx)
	if err != nil {
		return err
	}
	return env.Print(map[string]any{"revision": n}, func(w io.Writer) { fmt.Fprintln(w, n) })
}

func runLog(env *Env, args []string) error {
	fs := flags("log")
	since := fs.String("since", "today", "")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	s, err := env.Store()
	if err != nil {
		return err
	}
	t, err := store.ParseSince(*since, time.Now())
	if err != nil {
		return UsageError{err.Error()}
	}
	entries, err := s.LogSince(env.Ctx, t)
	if err != nil {
		return err
	}
	if entries == nil {
		entries = []store.LogEntry{}
	}
	return env.Print(entries, func(w io.Writer) {
		if len(entries) == 0 {
			fmt.Fprintln(w, "nothing logged since", *since)
		}
		for _, e := range entries {
			ts, _ := time.Parse("2006-01-02T15:04:05.000Z", e.TS)
			keys := strings.Join(e.Keys, ", ")
			if len(keys) > 90 {
				keys = keys[:87] + "…"
			}
			fmt.Fprintf(w, "%s  %-9s %-22s %s\n", ts.Local().Format("2006-01-02 15:04"), e.Actor, e.Op, keys)
			if e.Detail != "" {
				for _, line := range strings.Split(e.Detail, "\n") {
					fmt.Fprintf(w, "%40s%s\n", "", line)
				}
			}
		}
	})
}

func runIngest(env *Env, args []string) error {
	fs := flags("ingest")
	kind := fs.String("kind", "", "")
	authorship := fs.String("authorship", "other", "")
	lang := fs.String("lang", "", "")
	label := fs.String("label", "", "")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 || *kind == "" {
		return UsageError{"need one file and --kind"}
	}
	b, err := os.ReadFile(pos[0])
	if err != nil {
		return err
	}
	s, err := env.Store()
	if err != nil {
		return err
	}
	var doc store.Document
	var created bool
	err = s.Write(env.Ctx, env.actor(), "ingest", func(tx *store.Tx) error {
		doc, created, err = tx.Ingest(store.NewDocument{Kind: *kind, Bytes: b, Path: pos[0], Lang: *lang,
			Authorship: store.Authorship(*authorship), Label: *label})
		return err
	})
	if err != nil {
		return err
	}
	return env.Print(map[string]any{"document": doc, "created": created}, func(w io.Writer) {
		if created {
			fmt.Fprintf(w, "stored %s (%s, %s, %d bytes)\n", doc.ID, doc.Kind, doc.Authorship, doc.Size)
		} else {
			fmt.Fprintf(w, "already stored as %s (%s, %s) — nothing added\n", doc.ID, doc.Kind, doc.Authorship)
		}
	})
}

func runDoc(env *Env, args []string) error {
	if len(args) == 0 {
		return UsageError{"need a subcommand"}
	}
	s, err := env.Store()
	if err != nil {
		return err
	}
	switch args[0] {
	case "list":
		fs := flags("doc list")
		kind := fs.String("kind", "", "")
		if _, err := parse(fs, args[1:]); err != nil {
			return err
		}
		docs, err := store.ListDocuments(s.R(), *kind)
		if err != nil {
			return err
		}
		if docs == nil {
			docs = []store.Document{}
		}
		return env.Print(docs, func(w io.Writer) {
			for _, d := range docs {
				fmt.Fprintf(w, "%s  %-9s %-11s %-3s %8d  %s\n", d.ID, d.Kind, d.Authorship, d.Lang, d.Size, firstNonEmpty(d.Label, d.Path))
			}
		})
	case "show":
		if len(args) != 2 {
			return UsageError{"doc show <id>"}
		}
		d, err := store.GetDocument(s.R(), args[1])
		if err != nil {
			return err
		}
		return env.Print(d, func(w io.Writer) {
			fmt.Fprintf(w, "%s\n  kind %s · authorship %s · lang %s · %s · %d bytes\n  sha256 %s\n  from %s\n  ingested %s\n",
				d.ID, d.Kind, d.Authorship, d.Lang, d.Mime, d.Size, d.SHA256, d.Path, d.IngestedAt)
		})
	case "cat":
		fs := flags("doc cat")
		out := fs.String("out", "", "")
		pos, err := parse(fs, args[1:])
		if err != nil {
			return err
		}
		if len(pos) != 1 {
			return UsageError{"doc cat <id> [--out FILE]"}
		}
		b, err := store.DocumentBytes(s.R(), pos[0])
		if err != nil {
			return err
		}
		if *out == "" {
			_, err = env.Stdout.Write(b)
			return err
		}
		// A file an agent can open with its own reader (a PDF, say). It holds private data: keep it
		// under .halcyon/, which is never committed.
		path := *out
		if !filepath.IsAbs(path) {
			path = filepath.Join(env.Root, path)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(path, b, 0o600); err != nil {
			return err
		}
		return env.Print(map[string]any{"id": pos[0], "path": path, "bytes": len(b)}, func(w io.Writer) {
			fmt.Fprintf(w, "%s written to %s (%d bytes)\n", pos[0], rel(env.Root, path), len(b))
		})
	case "authorship":
		if len(args) != 3 {
			return UsageError{"doc authorship <id> <self|ai-assisted|other>"}
		}
		if err := s.Write(env.Ctx, env.actor(), "doc.authorship", func(tx *store.Tx) error {
			return tx.SetAuthorship(args[1], store.Authorship(args[2]))
		}); err != nil {
			return err
		}
		return env.Print(map[string]string{"id": args[1], "authorship": args[2]}, func(w io.Writer) {
			fmt.Fprintf(w, "%s is now %s\n", args[1], args[2])
		})
	}
	return UsageError{fmt.Sprintf("unknown subcommand %q", args[0])}
}

func firstNonEmpty(xs ...string) string {
	for _, x := range xs {
		if x != "" {
			return x
		}
	}
	return ""
}

func runDump(env *Env, args []string) error {
	fs := flags("dump")
	out := fs.String("out", "dump", "")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	s, err := env.Store()
	if err != nil {
		return err
	}
	dir := *out
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(env.Root, dir)
	}
	if err := s.Dump(env.Ctx, dir); err != nil {
		return err
	}
	n, _ := s.Revision(env.Ctx)
	return env.Print(map[string]any{"dir": dir, "revision": n}, func(w io.Writer) {
		fmt.Fprintf(w, "dumped revision %d to %s\n", n, rel(env.Root, dir))
	})
}

func runRestore(env *Env, args []string) error {
	fs := flags("restore")
	from := fs.String("from", "dump", "")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	dir := *from
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(env.Root, dir)
	}
	s, err := store.Init(StorePath(env.Root))
	if err != nil {
		return err
	}
	defer s.Close()
	if err := s.Restore(env.Ctx, dir); err != nil {
		return err
	}
	n, _ := s.Revision(env.Ctx)
	return env.Print(map[string]any{"from": dir, "revision": n}, func(w io.Writer) {
		fmt.Fprintf(w, "restored revision %d from %s\n", n, rel(env.Root, dir))
	})
}
