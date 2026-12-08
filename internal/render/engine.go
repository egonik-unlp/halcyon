package render

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"halcyon/internal/lang"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Engine is one way of compiling LaTeX.
type Engine struct {
	Bin  string
	Args func(file, dir string) []string
}

func classic(file, dir string) []string {
	return []string{"-interaction=nonstopmode", "-halt-on-error", "-output-directory=" + dir, file}
}

// Engines are tried in this order (design D5).
var Engines = []Engine{
	{"tectonic", func(file, dir string) []string {
		return []string{"-X", "compile", "--outdir", dir, "--keep-logs", file}
	}},
	{"latexmk", func(file, dir string) []string {
		return []string{"-pdf", "-interaction=nonstopmode", "-halt-on-error", "-outdir=" + dir, file}
	}},
	{"pdflatex", classic},
	{"xelatex", classic},
	{"lualatex", classic},
}

var (
	probeOnce sync.Once
	available []Engine
)

// Available returns the installed engines, in preference order.
func Available() []string {
	probeOnce.Do(func() {
		for _, e := range Engines {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			err := exec.CommandContext(ctx, e.Bin, "--version").Run()
			cancel()
			if err == nil {
				available = append(available, e)
			}
		}
	})
	names := make([]string, len(available))
	for i, e := range available {
		names[i] = e.Bin
	}
	return names
}

// Result is what one typesetting run produced.
type Result struct {
	Tex    string `json:"tex"`    // path of the written source
	PDF    string `json:"pdf"`    // path of the PDF, "" when nothing compiled it
	Engine string `json:"engine"` // "" when none ran
	Pages  int    `json:"pages"`  // 0 when unknown
	OK     bool   `json:"ok"`
	Log    string `json:"log"` // what ran, or why nothing did
}

// ErrNoEngine is reported (in Result.Log) when no TeX engine is installed.
var ErrNoEngine = errors.New("no TeX engine found")

// Typeset writes dir/name.tex and, when compile is set, compiles it with the first engine available.
// The .tex is written whether or not anything compiles it.
func Typeset(dir, name, source string, compile bool) (*Result, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	file := filepath.Join(dir, name+".tex")
	if err := os.WriteFile(file, []byte(source), 0o644); err != nil {
		return nil, err
	}
	res := &Result{Tex: file, OK: true}
	if !compile {
		return res, nil
	}
	Available()
	if len(available) == 0 {
		res.OK = false
		res.Log = ErrNoEngine.Error() + ". The .tex file is written either way; install one of tectonic, latexmk, pdflatex, xelatex or lualatex to get a PDF."
		return res, nil
	}
	e := available[0]
	res.Engine = e.Bin
	pdf := filepath.Join(dir, name+".pdf")
	os.Remove(pdf)
	var out bytes.Buffer
	runErr := run(e, file, dir, &out)
	if _, err := os.Stat(pdf); err != nil && cacheRace(out.String(), filepath.Join(dir, name+".log")) {
		// Several tectonic runs at once can race on its font cache; a second run finds it filled.
		out.Reset()
		runErr = run(e, file, dir, &out)
	}
	var exitErr *exec.ExitError
	if runErr != nil && !errors.As(runErr, &exitErr) {
		res.OK = false
		res.Log = fmt.Sprintf("%s could not be run: %v", e.Bin, runErr)
		return res, nil
	}
	if _, err := os.Stat(pdf); err != nil {
		res.OK = false
		detail := tail(out.String(), 40)
		if log, err := os.ReadFile(filepath.Join(dir, name+".log")); err == nil {
			detail = errorsFrom(string(log))
		}
		res.Log = e.Bin + " did not produce a PDF.\n\n" + detail
		return res, nil
	}
	res.PDF = pdf
	res.Pages = PageCount(pdf)
	res.Log = e.Bin + ": ok"
	return res, nil
}

func run(e Engine, file, dir string, out *bytes.Buffer) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, e.Bin, e.Args(file, dir)...)
	cmd.Dir = dir
	cmd.Stdout, cmd.Stderr = out, out
	return cmd.Run()
}

// cacheRace recognises a font that tectonic could not load because another run was filling its cache.
func cacheRace(output, logFile string) bool {
	const sign = "Metric (TFM) file or installed font not found"
	log, _ := os.ReadFile(logFile)
	return strings.Contains(output, sign) || strings.Contains(string(log), sign)
}

func tail(text string, n int) string {
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

var texErrorRe = regexp.MustCompile(`^(!|.*?:\d+:|! LaTeX Error)`)

// errorsFrom picks the lines of a TeX log that say what went wrong, with their context.
func errorsFrom(log string) string {
	lines := strings.Split(log, "\n")
	var picked []string
	for i, l := range lines {
		if !texErrorRe.MatchString(l) {
			continue
		}
		end := min(i+4, len(lines))
		picked = append(picked, lines[i:end]...)
		picked = append(picked, "")
	}
	if len(picked) == 0 {
		return tail(log, 40)
	}
	if len(picked) > 60 {
		picked = picked[:60]
	}
	return strings.Join(picked, "\n")
}

var (
	pagesInfoRe = regexp.MustCompile(`(?m)^Pages:\s+(\d+)`)
	countRe     = regexp.MustCompile(`/Type\s*/Pages\b[^>]*?/Count\s+(\d+)`)
	pageRe      = regexp.MustCompile(`/Type\s*/Page\b`)
)

// PageCount reads how many pages a PDF has: from pdfinfo when installed, else from the page tree.
// It returns 0 when it cannot tell.
func PageCount(pdf string) int {
	if out, err := exec.Command("pdfinfo", pdf).Output(); err == nil {
		if m := pagesInfoRe.FindSubmatch(out); m != nil {
			n, _ := strconv.Atoi(string(m[1]))
			return n
		}
	}
	b, err := os.ReadFile(pdf)
	if err != nil {
		return 0
	}
	best := 0
	for _, m := range countRe.FindAllSubmatch(b, -1) {
		if n, _ := strconv.Atoi(string(m[1])); n > best {
			best = n
		}
	}
	if best > 0 {
		return best
	}
	return len(pageRe.FindAll(b, -1))
}

// Budgets are the page limits a document must fit, never reached by shrinking type: a letter fits one
// page and a tailored CV two; a view has the budget its owner sets (none by default).
const (
	LetterBudget     = 1
	TailoredCVBudget = 2
)

// OverBudget explains a document longer than its budget, or returns "".
func OverBudget(what string, pages, budget int) string {
	if budget <= 0 || pages <= budget {
		return ""
	}
	return fmt.Sprintf("%s runs to %d pages; its budget is %d. Cut content rather than shrinking the type.", what, pages, budget)
}

// InLanguage names the language of a document that did not compile (design L7): the .tex is written
// either way, and a babel failure usually means the TeX setup lacks that language's support.
func (r *Result) InLanguage(code string) *Result {
	if r == nil || r.OK || r.Engine == "" {
		return r
	}
	head := fmt.Sprintf("The %s (%s) document did not compile.", lang.Name(code), code)
	if strings.Contains(strings.ToLower(r.Log), "babel") || strings.Contains(r.Log, "hyphenation") {
		head += fmt.Sprintf(" The TeX setup seems to lack %s support (babel or its hyphenation patterns); install it, or use tectonic, which fetches it.", lang.Name(code))
	}
	r.Log = head + "\n\n" + r.Log
	return r
}
