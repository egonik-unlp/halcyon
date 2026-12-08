package cli

import (
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"

	"halcyon/internal/lang"
	"halcyon/internal/store"
)

// configKey is one setting `halcyon config` knows: what it is for, its value when unset, and a check.
type configKey struct {
	Help    string
	Default string
	Valid   func(string) error
	// Canon, when set, checks a value and returns the form to store.
	Canon func(string) (string, error)
}

var dateSlash = regexp.MustCompile(`^\d{4}/\d{2}/\d{2}$`)

// configKeys are the store-wide settings a person sets for themselves. Nothing personal is baked into
// the binary: who the owner is and which accounts must never be read live here, in their own store.
var configKeys = map[string]configKey{
	lang.SettingKey: {
		Help: "the languages your CVs and letters are written in, comma-separated, main language first (en, or de,en); supported: " +
			strings.Join(lang.Codes(), ", "),
		Canon: func(v string) (string, error) {
			langs, err := lang.Parse(v)
			if err != nil {
				return "", err
			}
			return strings.Join(langs, ","), nil
		},
	},
	"owner.name": {
		Help: `the name research pages use for you: what you said is an item marked "(NAME)", under a heading that names you`,
	},
	"gmail.blockedDomains": {
		Help: "comma-separated mail domains whose accounts are never read (a work account, say); an authorization for one is discarded",
		Valid: func(v string) error {
			for _, d := range strings.Split(v, ",") {
				if d = strings.TrimSpace(d); d != "" && (strings.Contains(d, "@") || !strings.Contains(d, ".")) {
					return fmt.Errorf("%q is not a domain (example.com)", d)
				}
			}
			return nil
		},
	},
	"gmail.since": {
		Help: "YYYY/MM/DD: the Job Search filters and the first fetch ignore mail before it (unset: the day of your first application)",
		Valid: func(v string) error {
			if !dateSlash.MatchString(v) {
				return fmt.Errorf("gmail.since is YYYY/MM/DD, got %q", v)
			}
			return nil
		},
	},
	"export.schemaBase": {
		Help:    "prefix of the published JSON Schemas' $id (https://example.org/cv/ gives https://example.org/cv/CvView.schema.json)",
		Default: "urn:halcyon:",
	},
}

func init() {
	Register(&Command{Name: "config", Summary: "store-wide settings: your languages, who the owner is, blocked mail domains, the mail cutoff date, the schema $id prefix",
		Usage: "config [KEY [VALUE | --unset]]", Run: runConfig})
}

// ConfigEntry is one setting as `config` prints it.
type ConfigEntry struct {
	Key     string `json:"key"`
	Value   string `json:"value"`
	Set     bool   `json:"set"`
	Default string `json:"default,omitempty"`
	Help    string `json:"help"`
}

func runConfig(env *Env, args []string) error {
	fs := flags("config")
	unset := fs.Bool("unset", false, "")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 2 || (*unset && len(pos) != 1) {
		return UsageError{"config [KEY [VALUE | --unset]]"}
	}
	s, err := env.Store()
	if err != nil {
		return err
	}
	entry := func(q store.Queryer, key string) (ConfigEntry, error) {
		k := configKeys[key]
		v, ok, err := store.Setting(q, key)
		if !ok {
			v = k.Default
		}
		return ConfigEntry{Key: key, Value: v, Set: ok, Default: k.Default, Help: k.Help}, err
	}
	if len(pos) == 0 {
		keys := make([]string, 0, len(configKeys))
		for k := range configKeys {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var out []ConfigEntry
		for _, k := range keys {
			e, err := entry(s.R(), k)
			if err != nil {
				return err
			}
			out = append(out, e)
		}
		return env.Print(out, func(w io.Writer) {
			for _, e := range out {
				v := e.Value
				if !e.Set {
					v = "(unset)"
					if e.Default != "" {
						v = e.Default + " (default)"
					}
				}
				fmt.Fprintf(w, "%-22s %s\n%-22s   %s\n", e.Key, v, "", e.Help)
			}
		})
	}
	key := pos[0]
	k, known := configKeys[key]
	if !known {
		return UsageError{fmt.Sprintf("unknown setting %q (run `halcyon config` for the list)", key)}
	}
	if len(pos) == 2 || *unset {
		value := ""
		if len(pos) == 2 {
			value = strings.TrimSpace(pos[1])
			if value == "" {
				return UsageError{"give a value, or --unset"}
			}
			if k.Valid != nil {
				if err := k.Valid(value); err != nil {
					return err
				}
			}
			if k.Canon != nil {
				if value, err = k.Canon(value); err != nil {
					return err
				}
			}
		}
		if err := s.Write(env.Ctx, env.actor(), "config", func(tx *store.Tx) error {
			tx.Detail("%s=%s", key, value)
			return store.SetSetting(tx, key, value)
		}); err != nil {
			return err
		}
	}
	e, err := entry(s.R(), key)
	if err != nil {
		return err
	}
	return env.Print(e, func(w io.Writer) {
		if e.Set {
			fmt.Fprintf(w, "%s = %s\n", e.Key, e.Value)
		} else if e.Default != "" {
			fmt.Fprintf(w, "%s is unset (default %s)\n", e.Key, e.Default)
		} else {
			fmt.Fprintf(w, "%s is unset\n", e.Key)
		}
	})
}
