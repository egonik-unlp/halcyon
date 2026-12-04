// Package templates holds the LaTeX templates and classes halcyon renders from (design D5), embedded
// in the binary. Templates use `[[ ]]` as delimiters, which never occur in LaTeX source.
package templates

import "embed"

//go:embed *.tex
var FS embed.FS
