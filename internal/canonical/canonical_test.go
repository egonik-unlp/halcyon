package canonical

import (
	"bufio"
	"encoding/json"
	"os"
	"testing"
)

// TestGoldenAgainstJS replays values whose canonical() output was produced by project-cv's own
// TypeScript implementation (testdata/canonical.golden.jsonl).
func TestGoldenAgainstJS(t *testing.T) {
	f, err := os.Open("testdata/canonical.golden.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	n := 0
	for sc.Scan() {
		var tc struct {
			Input     string `json:"input"`
			Canonical string `json:"canonical"`
		}
		if err := json.Unmarshal(sc.Bytes(), &tc); err != nil {
			t.Fatal(err)
		}
		got, err := Normalize([]byte(tc.Input))
		if err != nil {
			t.Fatalf("%s: %v", tc.Input, err)
		}
		if got != tc.Canonical {
			t.Errorf("canonical(%s)\n  got  %s\n  want %s", tc.Input, got, tc.Canonical)
		}
		n++
	}
	if n < 30 {
		t.Fatalf("only %d golden cases read", n)
	}
}

func TestUndefinedIsDropped(t *testing.T) {
	got := String(map[string]any{"b": Undefined, "a": []any{Undefined, 1}})
	if want := `{"a":[null,1]}`; got != want {
		t.Fatalf("got %s want %s", got, want)
	}
}

func TestFingerprintOrderIndependent(t *testing.T) {
	a := Fingerprint([]Candidate{{"x", "1"}, {"a", map[string]any{"z": 1, "y": 2}}})
	b := Fingerprint([]Candidate{{"a", map[string]any{"y": 2, "z": 1}}, {"x", "1"}})
	if a != b || len(a) != 12 {
		t.Fatalf("fingerprints differ: %s %s", a, b)
	}
}

func TestStructsGoThroughJSON(t *testing.T) {
	type p struct {
		Start string  `json:"start"`
		End   *string `json:"end"`
		N     int     `json:"n,omitempty"`
	}
	if got, want := String(p{Start: "2016"}), `{"end":null,"start":"2016"}`; got != want {
		t.Fatalf("got %s want %s", got, want)
	}
}
