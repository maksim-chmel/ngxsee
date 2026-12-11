//go:build linux

// ngxsee is a terminal UI: see your nginx sites and certificates at a glance.
// It only reads files. It never changes anything.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/maksim-chmel/ngxsee/internal/ui"
)

var version = "dev"

const defaultConfig = "/etc/nginx/nginx.conf"

const usageText = `ngxsee - see your nginx sites and certificates at a glance. It only reads.

Usage:
  ngxsee [flags] [path]

Examples:
  ngxsee                       look at /etc/nginx/nginx.conf
  ngxsee /srv/proxy/nginx      a configuration in another place (a directory or a file)
  sudo ngxsee                  also read certificates that only root may read
  ngxsee --status              print one reading and exit (--json for scripts)

What ngxsee does:
  (nothing)          shows the dashboard
      --status       prints the state once and exits, without the dashboard
      --json         the same as JSON for scripts (implies --status)

Other:
  -h, --help         show this help
      --version      print the version and exit

ngxsee only reads files. It writes nothing, does not run nginx and makes no
network connections. nginx -t remains the judge of whether a configuration works.
In the dashboard, press ? for the keys and what the panels mean.

Notes:
  Flags go before the path: ngxsee --json /etc/nginx
  Exit status: 0 success, 1 error, 2 wrong command line.
  Documentation: https://github.com/maksim-chmel/ngxsee#readme
`

type options struct {
	path         string
	status, json bool
	version      bool
}

func parseArgs(args []string) (options, error) {
	var o options
	fs := flag.NewFlagSet("ngxsee", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.BoolVar(&o.status, "status", false, "")
	fs.BoolVar(&o.json, "json", false, "")
	fs.BoolVar(&o.version, "version", false, "")
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	o.status = o.status || o.json
	if fs.NArg() > 1 {
		return o, fmt.Errorf("unexpected argument %q: flags go before the path, e.g. ngxsee --json /etc/nginx", fs.Arg(1))
	}
	o.path = fs.Arg(0)
	if o.path == "" {
		o.path = defaultConfig
	}
	return o, nil
}

func main() {
	o, err := parseArgs(os.Args[1:])
	switch {
	case errors.Is(err, flag.ErrHelp):
		fmt.Print(usageText)
		return
	case err != nil:
		fmt.Fprintf(os.Stderr, "ngxsee: %v\nTry: ngxsee --help\n", err)
		os.Exit(2)
	}
	if o.version {
		fmt.Println("ngxsee", version)
		return
	}
	if runtime.GOOS != "linux" {
		fatal(errors.New("ngxsee supports Linux only"))
	}
	if o.status {
		if err := ui.Status(o.path, o.json, os.Stdout); err != nil {
			fatal(err)
		}
		return
	}
	if _, err := tea.NewProgram(ui.New(o.path), tea.WithAltScreen()).Run(); err != nil {
		fatal(err)
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "ngxsee:", err)
	os.Exit(1)
}
