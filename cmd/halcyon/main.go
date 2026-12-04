// Command halcyon is the owner's career harness: one binary with a CLI, an MCP server and a local web
// UI over one SQLite store. See openspec/project.md.
package main

import (
	"os"

	"halcyon/internal/cli"
	_ "halcyon/internal/mcp" // registers `halcyon mcp`
)

func main() {
	os.Exit(cli.Main(os.Args[1:], os.Stdout, os.Stderr, os.Stdin))
}
