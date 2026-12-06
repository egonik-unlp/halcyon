// Package archtest holds tests about the shape of the code base rather than its behaviour.
package archtest

import (
	"bufio"
	"bytes"
	"os/exec"
	"strings"
	"testing"
)

const (
	storePkg      = "halcyon/internal/store"
	projectionPkg = "halcyon/internal/projection"
)

// imports maps every package of the module to its direct imports within the module.
func imports(t *testing.T) map[string][]string {
	t.Helper()
	cmd := exec.Command("go", "list", "-f", `{{.ImportPath}}{{range .Imports}} {{.}}{{end}}`, "halcyon/...")
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("go list: %v\n%s", err, stderr.String())
	}
	graph := map[string][]string{}
	sc := bufio.NewScanner(&out)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) == 0 {
			continue
		}
		var mine []string
		for _, imp := range fields[1:] {
			if strings.HasPrefix(imp, "halcyon/") {
				mine = append(mine, imp)
			}
		}
		graph[fields[0]] = mine
	}
	return graph
}

// reaches reports the import chain from pkg to target, not descending into the packages in stop.
func reaches(graph map[string][]string, pkg, target string, stop map[string]bool) []string {
	seen := map[string]bool{}
	var walk func(p string, chain []string) []string
	walk = func(p string, chain []string) []string {
		if p == target {
			return append(chain, p)
		}
		if seen[p] || stop[p] {
			return nil
		}
		seen[p] = true
		for _, imp := range graph[p] {
			if c := walk(imp, append(chain, p)); c != nil {
				return c
			}
		}
		return nil
	}
	return walk(pkg, nil)
}

// TestExportersOnlySeeTheProjection is design D13: render, export and push get their data from the
// projection and never reach the store any other way.
func TestExportersOnlySeeTheProjection(t *testing.T) {
	graph := imports(t)
	if _, ok := graph["halcyon/internal/export"]; !ok {
		t.Fatal("halcyon/internal/export is missing: the rule would be vacuous")
	}
	for _, pkg := range []string{"halcyon/internal/export", "halcyon/internal/render", "halcyon/internal/push"} {
		if _, ok := graph[pkg]; !ok {
			continue // not written yet
		}
		if chain := reaches(graph, pkg, storePkg, map[string]bool{projectionPkg: true}); chain != nil {
			t.Errorf("%s reaches the store without going through the projection: %s", pkg, strings.Join(chain, " → "))
		}
	}
}

// TestEngineIsPure keeps the reconciliation engine, the views and the domain free of the store, so the
// projection can hand their values to exporters.
func TestEngineIsPure(t *testing.T) {
	graph := imports(t)
	for _, pkg := range []string{"halcyon/internal/reconcile", "halcyon/internal/views", "halcyon/internal/domain", "halcyon/internal/canonical"} {
		if chain := reaches(graph, pkg, storePkg, nil); chain != nil {
			t.Errorf("%s imports the store: %s", pkg, strings.Join(chain, " → "))
		}
	}
}

// TestRuleCatchesViolations makes sure the walk would see a violation.
func TestRuleCatchesViolations(t *testing.T) {
	graph := map[string][]string{
		"halcyon/internal/export":    {"halcyon/internal/reconcile"},
		"halcyon/internal/reconcile": {"halcyon/internal/databank"},
		"halcyon/internal/databank":  {storePkg},
	}
	if reaches(graph, "halcyon/internal/export", storePkg, map[string]bool{projectionPkg: true}) == nil {
		t.Fatal("transitive import not detected")
	}
	graph["halcyon/internal/export"] = []string{projectionPkg}
	graph[projectionPkg] = []string{storePkg}
	if reaches(graph, "halcyon/internal/export", storePkg, map[string]bool{projectionPkg: true}) != nil {
		t.Fatal("going through the projection must be allowed")
	}
}

// TestNoBatchFromTheUI is spec batch-jobs "Batch jobs are explicit": the web UI and the projection the
// companion gets cannot start a batch job, because they cannot reach the runner at all. (The CLI
// registry dispatches `batch run` only for the cli actor; MCP has no tool for it.)
func TestNoBatchFromTheUI(t *testing.T) {
	graph := imports(t)
	const batchPkg = "halcyon/internal/batch"
	if _, ok := graph[batchPkg]; !ok {
		t.Fatal(batchPkg + " is missing: the rule would be vacuous")
	}
	for _, pkg := range []string{"halcyon/internal/ui", projectionPkg, "halcyon/internal/push"} {
		if _, ok := graph[pkg]; !ok {
			continue
		}
		if chain := reaches(graph, pkg, batchPkg, nil); chain != nil {
			t.Errorf("%s can start batch jobs: %s", pkg, strings.Join(chain, " → "))
		}
	}
}
