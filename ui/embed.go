// Package static holds the local web UI's front end (design D6): plain HTML, CSS and ES modules,
// embedded in the binary and served by internal/ui. Ported from project-cv's ui/ and
// project-cover-letter's src/gui/, without a framework.
package static

import "embed"

//go:embed *.html *.css *.js *.svg *.ico *.png
var FS embed.FS
