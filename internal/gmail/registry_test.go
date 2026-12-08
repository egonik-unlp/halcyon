package gmail_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"halcyon/internal/apps"
	"halcyon/internal/fixture"
	"halcyon/internal/gmail"
	"halcyon/internal/store"
)

func write(t *testing.T, s *store.Store, fn func(tx *store.Tx) error) {
	t.Helper()
	if err := s.Write(context.Background(), store.ActorCLI, "test", fn); err != nil {
		t.Fatal(err)
	}
}

// The filter set built from legacy's registry is byte-identical to the file legacy last wrote, so the
// hashes it recorded per inbox still say whether an inbox is up to date. Legacy is only read.
func TestFiltersMatchLegacy(t *testing.T) {
	home, _ := os.UserHomeDir()
	dir := filepath.Join(home, "Documents", "git", "project-cover-letter", "data", "gmail")
	raw, err := os.ReadFile(filepath.Join(dir, "companies.json"))
	if err != nil {
		t.Skip("legacy project-cover-letter not found")
	}
	want, err := os.ReadFile(filepath.Join(dir, "job-search-filters.xml"))
	if err != nil {
		t.Fatal(err)
	}
	var legacy struct {
		Companies []gmail.Entry     `json:"companies"`
		Since     string            `json:"since"`
		Imported  map[string]string `json:"imported"`
	}
	if err := json.Unmarshal(raw, &legacy); err != nil {
		t.Fatal(err)
	}
	s := fixture.Store(t, t.TempDir())
	shuffled := append([]gmail.Entry{}, legacy.Companies...)
	rand.New(rand.NewSource(1)).Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
	write(t, s, func(tx *store.Tx) error {
		for _, e := range shuffled {
			review := 0
			if e.Review {
				review = 1
			}
			if _, err := tx.Exec(`INSERT INTO companies_registry (company, added_from, added_at, query, skip, review) VALUES (?, ?, ?, ?, ?, ?)`,
				e.Name, e.AddedFrom, e.AddedAt, e.Query, e.Skip, review); err != nil {
				return err
			}
		}
		_, err := tx.Exec(`INSERT INTO settings (key, value) VALUES ('gmail.since', ?)`, legacy.Since)
		return err
	})
	reg, err := gmail.LoadRegistry(s.R())
	if err != nil {
		t.Fatal(err)
	}
	for i, e := range reg.Companies {
		if e.Name != legacy.Companies[i].Name {
			t.Fatalf("order differs at %d: %q, legacy %q", i, e.Name, legacy.Companies[i].Name)
		}
	}
	got := gmail.FiltersXML(gmail.BuildFilters(reg))
	if got != string(want) {
		t.Fatalf("filter file differs from legacy (%d vs %d bytes)", len(got), len(want))
	}
	// The hash is legacy's: the first 12 hex digits of the file's sha256 (the hashes legacy recorded per
	// inbox are of whatever file was imported then, so they may be older than this one).
	sum := sha256.Sum256(want)
	if h := gmail.FiltersHash(got); h != hex.EncodeToString(sum[:])[:12] {
		t.Errorf("hash %s", h)
	}
}

// A submitted company is added once, with an override when it has one, and a hand edit marks it reviewed.
func TestRegister(t *testing.T) {
	s := fixture.Store(t, t.TempDir())
	write(t, s, func(tx *store.Tx) error {
		e, added, err := gmail.Register(tx, "Jobgether (partner company)", "2026-12-03-jobgether", "2026-12-03")
		if err != nil || !added || e.Name != "Jobgether" || !e.Review {
			t.Fatalf("%+v %v %v", e, added, err)
		}
		if _, added, _ := gmail.Register(tx, "JOBGETHER", "x", "2026-12-04"); added {
			t.Fatal("added twice")
		}
		// halcyon ships no companies: any name starts as a plain sender match waiting for review.
		if e, _, _ := gmail.Register(tx, "Mercado Libre", "y", "2026-12-03"); e.Query != "" || e.Skip != "" || !e.Review {
			t.Fatalf("a built-in query: %+v", e)
		}
		q := "from:jobgether.com"
		e, err = gmail.SetCompany(tx, "jobgether", gmail.Change{Query: &q})
		if err != nil || e.Query != q || e.Review {
			t.Fatalf("%+v %v", e, err)
		}
		return nil
	})
	reg, _ := gmail.LoadRegistry(s.R())
	// No gmail.since and no application: no date limit.
	if len(reg.Companies) != 2 || reg.Since != "" {
		t.Fatalf("%+v", reg)
	}
}

// Without a gmail.since setting, mail is read from the day of the store's first application; the
// setting, once there, wins.
func TestSinceDefaultsToTheFirstApplication(t *testing.T) {
	s := fixture.Store(t, t.TempDir())
	write(t, s, func(tx *store.Tx) error {
		_, _, err := apps.Create(tx, apps.NewApplication{Company: "Acme", Role: "Engineer"})
		return err
	})
	reg, err := gmail.LoadRegistry(s.R())
	if err != nil {
		t.Fatal(err)
	}
	want := fixture.Now.Format("2006/01/02")
	if reg.Since != want {
		t.Fatalf("since %q, want the first application's day %q", reg.Since, want)
	}
	for _, f := range gmail.BuildFilters(reg) {
		if !strings.HasSuffix(f.HasTheWord, "after:"+want) {
			t.Fatalf("a filter without the date: %+v", f)
		}
	}
	write(t, s, func(tx *store.Tx) error { return store.SetSetting(tx, "gmail.since", "2026/01/15") })
	if reg, _ := gmail.LoadRegistry(s.R()); reg.Since != "2026/01/15" {
		t.Fatalf("the setting does not win: %q", reg.Since)
	}
}
