package ui

import (
	"fmt"
	"os/exec"
	"runtime"

	"halcyon/internal/cli"
	"halcyon/internal/projection"
	"halcyon/internal/push"
)

func init() {
	cli.Register(&cli.Command{Name: "ui", Summary: "the local web app on 127.0.0.1: reconcile, edit, design, preview, inbox, dashboard",
		Usage: "ui [--port 4173] [--open] [--no-push]", Run: runUI})
}

func runUI(env *cli.Env, args []string) error {
	fs := cli.Flags("ui")
	port := fs.Int("port", 4173, "")
	open := fs.Bool("open", false, "")
	noPush := fs.Bool("no-push", false, "")
	if _, err := cli.Parse(fs, args); err != nil {
		return err
	}
	s, err := env.Store()
	if err != nil {
		return err
	}
	srv := New(env.Root, s)
	ln, err := srv.Listen(*port)
	if err != nil {
		return fmt.Errorf("%w (another `halcyon ui` may be running; try --port %d)", err, *port+1)
	}
	// Changes made here, or by anything else, reach the companion once the store settles (D23).
	if !*noPush {
		srv.Push = &push.Watcher{Root: env.Root, Src: projection.Companion{Store: s}, Log: env.Stderr}
		go srv.Push.Run(env.Ctx)
	}
	url := fmt.Sprintf("http://127.0.0.1:%d/", srv.port)
	fmt.Fprintf(env.Stderr, "halcyon ui  %s  (Ctrl-C to stop)\n", url)
	if *open {
		openBrowser(url)
	}
	return srv.Serve(ln)
}

func openBrowser(url string) {
	name := "xdg-open"
	switch runtime.GOOS {
	case "darwin":
		name = "open"
	case "windows":
		name = "explorer"
	}
	exec.Command(name, url).Start()
}
