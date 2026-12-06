// Package cli is halcyon's command-line entry point. Every command is a thin layer over the same
// services the MCP server and the web UI use; `--json` prints the service result as-is, which is
// what the MCP ↔ CLI parity test compares.
package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"halcyon/internal/store"
)

// Env is what a command runs with.
type Env struct {
	Ctx    context.Context
	Root   string // repository root
	Stdout io.Writer
	Stderr io.Writer
	Stdin  io.Reader
	JSON   bool
	// Actor is the entry point writes are logged under; empty means `cli`. The MCP server runs
	// the same commands with ActorMCP.
	Actor store.Actor

	store *store.Store
}

func (e *Env) actor() store.Actor {
	if e.Actor == "" {
		return store.ActorCLI
	}
	return e.Actor
}

// Store opens (once) the repository's store.
func (e *Env) Store() (*store.Store, error) {
	if e.store != nil {
		return e.store, nil
	}
	s, err := store.Open(StorePath(e.Root))
	if err != nil {
		return nil, err
	}
	e.store = s
	return s, nil
}

// Close releases the store.
func (e *Env) Close() {
	if e.store != nil {
		e.store.Close()
	}
}

// Print writes v as indented JSON when --json is set, otherwise calls human.
func (e *Env) Print(v any, human func(w io.Writer)) error {
	if e.JSON {
		enc := json.NewEncoder(e.Stdout)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		return enc.Encode(v)
	}
	human(e.Stdout)
	return nil
}

// Command is one subcommand.
type Command struct {
	Name    string
	Summary string
	Usage   string
	Run     func(env *Env, args []string) error
}

var commands = map[string]*Command{}

// Register adds a command; called from init() in each command file.
func Register(c *Command) { commands[c.Name] = c }

// UsageError marks a mistake in how a command was called.
type UsageError struct{ Msg string }

func (u UsageError) Error() string { return u.Msg }

// Main runs halcyon with os.Args-style arguments and returns the process exit code.
func Main(args []string, stdout, stderr io.Writer, stdin io.Reader) int {
	env := &Env{Ctx: context.Background(), Stdout: stdout, Stderr: stderr, Stdin: stdin}
	defer env.Close()
	return run(env, args)
}

// Exec runs one command the way `halcyon --json --root ROOT args…` would, logging writes under
// actor, and returns what it printed and its exit code. The MCP server answers every tool call
// through Exec, so a tool and its CLI equivalent cannot drift apart.
func Exec(ctx context.Context, root string, actor store.Actor, args []string, stdin io.Reader) (stdout, stderr []byte, code int) {
	var out, errb bytes.Buffer
	if stdin == nil {
		stdin = strings.NewReader("")
	}
	env := &Env{Ctx: ctx, Root: root, Actor: actor, JSON: true, Stdout: &out, Stderr: &errb, Stdin: stdin}
	code = run(env, args)
	env.Close()
	return out.Bytes(), errb.Bytes(), code
}

// Commands are the registered command names, sorted.
func Commands() []string {
	names := make([]string, 0, len(commands))
	for n := range commands {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// Lookup returns a registered command.
func Lookup(name string) (*Command, bool) {
	c, ok := commands[name]
	return c, ok
}

func run(env *Env, args []string) int {
	stdout, stderr := env.Stdout, env.Stderr
	// Global flags may come before the command.
	var rest []string
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--json":
			env.JSON = true
		case a == "--root" && i+1 < len(args):
			env.Root = args[i+1]
			i++
		case strings.HasPrefix(a, "--root="):
			env.Root = strings.TrimPrefix(a, "--root=")
		default:
			rest = append(rest, a)
		}
	}
	if len(rest) == 0 || rest[0] == "help" || rest[0] == "-h" || rest[0] == "--help" {
		printHelp(stdout, rest)
		return 0
	}
	cmd, ok := commands[rest[0]]
	if !ok {
		fmt.Fprintf(stderr, "halcyon: unknown command %q (see `halcyon help`)\n", rest[0])
		return 2
	}
	if env.Root == "" {
		root, err := FindRoot()
		if err != nil {
			fmt.Fprintln(stderr, "halcyon:", err)
			return 1
		}
		env.Root = root
	}
	if err := cmd.Run(env, rest[1:]); err != nil {
		var ue UsageError
		if errors.As(err, &ue) {
			fmt.Fprintf(stderr, "halcyon %s: %s\nusage: halcyon %s\n", cmd.Name, ue.Msg, cmd.Usage)
			return 2
		}
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		if env.JSON {
			json.NewEncoder(stdout).Encode(map[string]string{"error": err.Error()})
		}
		fmt.Fprintf(stderr, "halcyon %s: %v\n", cmd.Name, err)
		return 1
	}
	return 0
}

func printHelp(w io.Writer, rest []string) {
	if len(rest) > 1 {
		if c, ok := commands[rest[1]]; ok {
			fmt.Fprintf(w, "halcyon %s — %s\n\nusage: halcyon %s\n", c.Name, c.Summary, c.Usage)
			return
		}
	}
	fmt.Fprintln(w, "halcyon — a career harness\n\nusage: halcyon [--json] [--root DIR] <command> [args]\n\ncommands:")
	names := make([]string, 0, len(commands))
	for n := range commands {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		fmt.Fprintf(w, "  %-12s %s\n", n, commands[n].Summary)
	}
}

// FindRoot locates the repository: $HALCYON_ROOT, else the nearest ancestor of the working directory
// whose go.mod declares `module halcyon`, else the nearest ancestor holding a .halcyon directory.
func FindRoot() (string, error) {
	if r := os.Getenv("HALCYON_ROOT"); r != "" {
		return filepath.Abs(r)
	}
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for d := dir; ; d = filepath.Dir(d) {
		if b, err := os.ReadFile(filepath.Join(d, "go.mod")); err == nil && strings.HasPrefix(strings.TrimSpace(string(b)), "module halcyon") {
			return d, nil
		}
		if fi, err := os.Stat(filepath.Join(d, ".halcyon")); err == nil && fi.IsDir() {
			return d, nil
		}
		if filepath.Dir(d) == d {
			break
		}
	}
	return "", errors.New("not inside the halcyon repository (set HALCYON_ROOT or pass --root)")
}

// StorePath is the store file of a repository root.
func StorePath(root string) string { return store.DefaultPath(root) }

// flags makes a FlagSet for a command that reports usage errors instead of exiting.
func flags(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

// parse parses args, letting flags and positionals interleave (`ingest file.md --kind sample`).
func parse(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, UsageError{err.Error()}
		}
		args = fs.Args()
		if len(args) == 0 {
			return pos, nil
		}
		pos = append(pos, args[0])
		args = args[1:]
	}
}

// Flags and Parse are flags and parse for commands registered from other packages (`halcyon ui`).
func Flags(name string) *flag.FlagSet { return flags(name) }

// Parse parses args, letting flags and positionals interleave.
func Parse(fs *flag.FlagSet, args []string) ([]string, error) { return parse(fs, args) }
