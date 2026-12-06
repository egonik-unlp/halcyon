package batch

import (
	"context"
	"testing"

	"halcyon/internal/fixture"
)

// A lint sweep records every finding; a second sweep marks none of them new.
func TestLintSweepMarksWhatIsNew(t *testing.T) {
	root := t.TempDir()
	s := fixture.Store(t, root)
	rn := &Runner{Root: root, Store: s}
	first, err := rn.Run(context.Background(), LintSweep{})
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Outputs) == 0 {
		t.Skip("the fixture has no lint findings")
	}
	for _, o := range first.Outputs {
		if o.(map[string]any)["new"] != true {
			t.Fatalf("first sweep: %v not new", o)
		}
	}
	second, err := rn.Run(context.Background(), LintSweep{})
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Outputs) != len(first.Outputs) {
		t.Fatalf("%d then %d findings", len(first.Outputs), len(second.Outputs))
	}
	for _, o := range second.Outputs {
		if o.(map[string]any)["new"] != nil {
			t.Fatalf("second sweep: %v marked new", o)
		}
	}
}
