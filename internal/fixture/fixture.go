// Package fixture is a small fictional databank for tests: two views, two positions, a public and a
// private-client contribution, two projects, a public and a private contact point, and a second
// source that disagrees with the first about one role.
package fixture

import (
	"context"
	_ "embed"
	"strings"
	"testing"
	"time"

	"halcyon/internal/databank"
	"halcyon/internal/reconcile"
	"halcyon/internal/store"
)

var (
	//go:embed base.json
	Base []byte
	//go:embed second.json
	Second []byte
)

// Langs are the fixture store's languages, as `migrate import` sets them for the legacy repositories.
var Langs = []string{"en", "es"}

// Now is the fixture's pinned clock.
var Now = time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)

// Edit is a change applied to a source before it is parsed: the raw JSON object, generic.
type Edit func(src map[string]any)

// Sources parses the fixture sources (base, second), applying edits to base first.
func Sources(t testing.TB, edits ...Edit) ([]reconcile.Source, [][]byte) {
	t.Helper()
	base := Base
	if len(edits) > 0 {
		base = Apply(t, Base, edits...)
	}
	var srcs []reconcile.Source
	var raws [][]byte
	for _, raw := range [][]byte{base, Second} {
		s, err := reconcile.ParseSource(raw)
		if err != nil {
			t.Fatal(err)
		}
		srcs = append(srcs, s)
		raws = append(raws, raw)
	}
	return srcs, raws
}

// Build reconciles the fixture with the given decisions.
func Build(t testing.TB, decisions reconcile.Decisions, edits ...Edit) *reconcile.Built {
	t.Helper()
	srcs, _ := Sources(t, edits...)
	var per [][]reconcile.Claim
	for _, s := range srcs {
		cl, err := reconcile.ExtractClaims(s)
		if err != nil {
			t.Fatal(err)
		}
		per = append(per, cl)
	}
	if decisions == nil {
		decisions = reconcile.Decisions{}
	}
	return reconcile.Build(srcs, per, decisions, Now, reconcile.Options{Languages: Langs})
}

// Store is a fresh store holding the fixture sources.
func Store(t testing.TB, dir string, edits ...Edit) *store.Store {
	t.Helper()
	s, err := store.Init(dir + "/halcyon.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	s.Now = func() time.Time { return Now }
	srcs, raws := Sources(t, edits...)
	err = s.Write(context.Background(), store.ActorCLI, "fixture", func(tx *store.Tx) error {
		if err := store.SetSetting(tx, "languages", strings.Join(Langs, ",")); err != nil {
			return err
		}
		for i, src := range srcs {
			if _, err := databank.PutSource(tx, src, raws[i], src.ID+".json", i); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}
