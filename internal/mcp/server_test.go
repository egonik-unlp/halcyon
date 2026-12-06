package mcp_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"halcyon/internal/cli"
	"halcyon/internal/fixture"
	"halcyon/internal/mcp"
)

// repo is a repository root holding a fixture store.
func repo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".halcyon"), 0o755); err != nil {
		t.Fatal(err)
	}
	fixture.Store(t, filepath.Join(root, ".halcyon"))
	return root
}

// client connects an in-memory client to the server of root.
func client(t *testing.T, root string) *sdk.ClientSession {
	t.Helper()
	ctx := context.Background()
	ct, st := sdk.NewInMemoryTransports()
	ss, err := mcp.NewServer(root).Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ss.Close() })
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

func call(t *testing.T, cs *sdk.ClientSession, name string, args map[string]any) (string, bool) {
	t.Helper()
	r, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	var parts []string
	for _, c := range r.Content {
		parts = append(parts, c.(*sdk.TextContent).Text)
	}
	return strings.Join(parts, "\n"), r.IsError
}

// Commands with no tool, on purpose: setup that replaces the store, the interactive reconcile, the
// server itself, and the companion's push and invite (they send data off the machine or open an
// account: the owner runs them, and the push also runs on its own from the Stop hook).
var noTool = []string{"init", "restore", "migrate", "reconcile", "mcp", "ui", "push", "invite"}

// Every tool names a real command, and every command but the excluded ones has a tool.
func TestToolsCoverTheCommands(t *testing.T) {
	cs := client(t, repo(t))
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tools) != len(mcp.Tools()) {
		t.Fatalf("listed %d tools, table has %d", len(res.Tools), len(mcp.Tools()))
	}
	covered := map[string]bool{}
	for _, name := range mcp.Tools() {
		args, _, err := mcp.Args(name, map[string]any{})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := cli.Lookup(args[0]); !ok {
			t.Errorf("tool %s runs unknown command %q", name, args[0])
		}
		covered[args[0]] = true
	}
	for _, tool := range res.Tools {
		schema, _ := json.Marshal(tool.InputSchema)
		if !strings.Contains(string(schema), `"type":"object"`) || tool.Description == "" {
			t.Errorf("tool %s: schema %s", tool.Name, schema)
		}
	}
	for _, c := range cli.Commands() {
		if !covered[c] && !slices.Contains(noTool, c) {
			t.Errorf("command %q has no MCP tool", c)
		}
	}
}

// A write through MCP is logged under actor mcp, and reads back through the CLI.
func TestWritesAreLoggedAsMCP(t *testing.T) {
	root := repo(t)
	cs := client(t, root)
	out, isErr := call(t, cs, "app_new", map[string]any{"company": "Acme", "role": "Engineer", "posting_text": "We build rockets."})
	if isErr {
		t.Fatal(out)
	}
	var created struct {
		Application struct {
			ID string `json:"id"`
		} `json:"application"`
	}
	if err := json.Unmarshal([]byte(out), &created); err != nil || created.Application.ID == "" {
		t.Fatalf("app_new: %v\n%s", err, out)
	}
	stdout, _, code := cli.Exec(context.Background(), root, "", []string{"log", "--since", "7d"}, nil)
	if code != 0 {
		t.Fatal(string(stdout))
	}
	var entries []struct{ Actor, Op string }
	if err := json.Unmarshal(stdout, &entries); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range entries {
		if e.Op == "app new" {
			found = e.Actor == "mcp"
		}
	}
	if !found {
		t.Fatalf("app new not logged as mcp: %s", stdout)
	}
}

// Bad arguments come back as tool errors the agent can read, not protocol errors.
func TestArgumentErrors(t *testing.T) {
	cs := client(t, repo(t))
	for name, args := range map[string]map[string]any{
		"app_letter": {"id": "x", "lang": "en", "file": "a.md", "content": "Dear"},
		"lint":       {"only": "everything"},
		"app_show":   {},
		"status":     {"bogus": true},
	} {
		if out, isErr := call(t, cs, name, args); !isErr {
			t.Errorf("%s %v: no error: %s", name, args, out)
		}
	}
	// A failing command is an error result carrying the CLI's JSON and its message.
	out, isErr := call(t, cs, "app_show", map[string]any{"id": "nope"})
	if !isErr || !strings.Contains(out, `"error"`) || !strings.Contains(out, "nope") {
		t.Fatalf("app_show nope: %v %s", isErr, out)
	}
}
