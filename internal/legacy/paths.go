// Package legacy locates the two repositories halcyon migrates from. They are only ever read.
package legacy

import (
	"os"
	"path/filepath"
)

// Paths are the legacy repositories on this machine.
type Paths struct {
	ProjectCV   string // a project-cv checkout
	CoverLetter string // a project-cover-letter checkout
}

// Default reads $HALCYON_PROJECT_CV and $HALCYON_COVER_LETTER. There is no built-in location: set them
// (for instance in a gitignored mise.local.toml) or pass the directories to `halcyon migrate import`.
// Golden tests that need the repositories skip when they are not set.
func Default() Paths {
	return Paths{ProjectCV: os.Getenv("HALCYON_PROJECT_CV"), CoverLetter: os.Getenv("HALCYON_COVER_LETTER")}
}

// Present reports whether both repositories exist.
func (p Paths) Present() bool {
	if p.ProjectCV == "" || p.CoverLetter == "" {
		return false
	}
	for _, d := range []string{filepath.Join(p.ProjectCV, "sources"), filepath.Join(p.CoverLetter, "data")} {
		if fi, err := os.Stat(d); err != nil || !fi.IsDir() {
			return false
		}
	}
	return true
}
