// Package secrets keeps what must never enter the store (D15): OAuth tokens, the push token, the model
// key. They live in .halcyon/secrets.json, readable by the owner only (0600), or in environment variables.
// The store is dumped and committed; a secret in it would end up in git.
package secrets

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// Path is the secrets file of a repository root.
func Path(root string) string { return filepath.Join(root, ".halcyon", "secrets.json") }

// File is the secrets file: one JSON object per section ("gmail", "push", …), kept as written so a
// section this build does not know survives a save.
type File struct {
	path     string
	sections map[string]json.RawMessage
}

// Load reads the secrets file; a missing file is an empty one. A file others can read is refused:
// fix it with `chmod 600`.
func Load(root string) (*File, error) {
	f := &File{path: Path(root), sections: map[string]json.RawMessage{}}
	info, err := os.Stat(f.path)
	if errors.Is(err, fs.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return nil, err
	}
	if info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%s is readable by others (mode %o): run `chmod 600 %s`", f.path, info.Mode().Perm(), f.path)
	}
	b, err := os.ReadFile(f.path)
	if err != nil {
		return nil, err
	}
	if len(b) > 0 {
		if err := json.Unmarshal(b, &f.sections); err != nil {
			return nil, fmt.Errorf("%s: %w", f.path, err)
		}
	}
	return f, nil
}

// Get decodes a section into v; it reports whether the section exists.
func (f *File) Get(section string, v any) (bool, error) {
	raw, ok := f.sections[section]
	if !ok {
		return false, nil
	}
	return true, json.Unmarshal(raw, v)
}

// Set replaces a section; Save writes it.
func (f *File) Set(section string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	f.sections[section] = b
	return nil
}

// Save writes the file atomically with mode 0600.
func (f *File) Save() error {
	if err := os.MkdirAll(filepath.Dir(f.path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(f.sections, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(f.path), ".secrets-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), f.path)
}
