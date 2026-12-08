package domain

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

// The editor's field descriptors are the ones project-cv's describeAll() produced (testdata is its
// output), so every control the ported UI builds keeps its kind, options and optionality.
func TestDescribeMatchesProjectCV(t *testing.T) {
	b, err := os.ReadFile("testdata/describe.golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var want map[string]any
	if err := json.Unmarshal(b, &want); err != nil {
		t.Fatal(err)
	}
	gb, err := json.Marshal(DescribeMap([]string{"en", "es"}))
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	json.Unmarshal(gb, &got)
	for name, w := range want {
		if !reflect.DeepEqual(got[name], w) {
			g, _ := json.Marshal(got[name])
			ww, _ := json.Marshal(w)
			t.Errorf("%s:\n got %s\nwant %s", name, g, ww)
		}
	}
	if len(got) != len(want) {
		t.Errorf("%d collections, want %d", len(got), len(want))
	}
}
