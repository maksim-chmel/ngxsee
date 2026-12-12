//go:build linux

// ngxsee is a terminal UI: see your nginx sites and certificates at a glance.
// It only reads files. It never changes anything.
package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/maksim-chmel/ngxsee/internal/docker"
	"github.com/maksim-chmel/ngxsee/internal/nginx"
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
  ngxsee -d                    nginx in Docker: pick the container from a list
  ngxsee --status              print one reading and exit (--json for scripts)
  ngxsee --check >/dev/null    for cron and scripts: the exit status says if all is well

Docker:
  -d, --docker       nginx runs in a Docker container: pick it from a list; ngxsee finds
                     its files on this machine from the container's mounts
      --container    the container's name, instead of the list (needs -d)
      --map A=B      by hand: what nginx sees as path A is at path B on this machine;
                     it can be given several times (not needed with -d)

What ngxsee does:
  (nothing)          shows the dashboard
      --status       prints the state once and exits, without the dashboard
      --json         the same as JSON for scripts (implies --status)
      --check        --status, and the exit status tells: 0 no warnings, 1 warnings,
                     2 it could not read the configuration (notes are not warnings)

Other:
  -h, --help         show this help
      --version      print the version and exit

ngxsee only reads files. It writes nothing, does not run nginx and makes no
network connections. Only with -d it runs docker ps and docker inspect, nothing
else. nginx -t remains the judge of whether a configuration works.
In the dashboard, press ? for the keys and what the panels mean.

Notes:
  Flags go before the path: ngxsee --json /etc/nginx
  Exit status: 0 success, 1 error, 2 wrong command line. With --check see above.
  Documentation: https://github.com/maksim-chmel/ngxsee#readme
`

type options struct {
	path         string
	status, json bool
	check        bool
	version      bool
	maps         []nginx.Mapping
	docker       bool
	container    string
	pathGiven    bool
}

// mapFlag collects --map A=B.
type mapFlag struct{ list *[]nginx.Mapping }

func (mapFlag) String() string { return "" }

func (f mapFlag) Set(v string) error {
	from, to, ok := strings.Cut(v, "=")
	if !ok || !filepath.IsAbs(from) || !filepath.IsAbs(to) || filepath.Clean(from) == "/" {
		return fmt.Errorf("--map needs two absolute paths, A=B (got %q)", v)
	}
	from, to = filepath.Clean(from), filepath.Clean(to)
	if st, err := os.Stat(to); err != nil || !(st.IsDir() || st.Mode().IsRegular()) {
		return fmt.Errorf("--map: %s does not exist on this machine", to)
	}
	*f.list = append(*f.list, nginx.Mapping{From: from, To: to})
	return nil
}

func parseArgs(args []string) (options, error) {
	var o options
	fs := flag.NewFlagSet("ngxsee", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.BoolVar(&o.status, "status", false, "")
	fs.BoolVar(&o.json, "json", false, "")
	fs.BoolVar(&o.check, "check", false, "")
	fs.BoolVar(&o.version, "version", false, "")
	fs.Var(mapFlag{&o.maps}, "map", "")
	fs.BoolVar(&o.docker, "docker", false, "")
	fs.BoolVar(&o.docker, "d", false, "") // short name of --docker
	fs.StringVar(&o.container, "container", "", "")
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if o.container != "" && !o.docker {
		return o, errors.New("--container requires --docker")
	}
	o.status = o.status || o.json || o.check
	if fs.NArg() > 1 {
		return o, fmt.Errorf("unexpected argument %q: flags go before the path, e.g. ngxsee --json /etc/nginx", fs.Arg(1))
	}
	o.path = fs.Arg(0)
	o.pathGiven = o.path != ""
	if o.path == "" && !o.docker {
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
	if o.check {
		failCode = 2 // for a script "could not read" must differ from "warnings" (1)
	}
	if runtime.GOOS != "linux" {
		fatal(errors.New("ngxsee supports Linux only"))
	}
	source := ""
	if !o.docker && explicitPath(o) == "" && !fileExists(defaultConfig) {
		// Nothing here. nginx may be in a container, but ngxsee starts docker
		// only when asked: ask, on a terminal; elsewhere say what to type.
		if o.status || !interactive() {
			fatal(fmt.Errorf("no nginx configuration at %s.\nIs nginx running in Docker? Try: ngxsee -d", defaultConfig))
		}
		if !askDocker(os.Stdin, os.Stderr) {
			fatal(fmt.Errorf("no nginx configuration at %s (pass a path, or use -d for Docker)", defaultConfig))
		}
		o = withDocker(o)
	}
	if o.docker {
		// From here on ngxsee may be root and starts docker by name. Look for
		// it only in the system directories.
		os.Setenv("PATH", docker.TrustedPath)
		c, err := chooseContainer(o.container)
		if err != nil {
			fatal(err)
		}
		mounts, err := docker.Mounts(c.Name)
		if err != nil {
			fatal(err)
		}
		path, maps, err := docker.Plan(mounts, o.path)
		if err != nil {
			fatal(err)
		}
		o.path, o.maps, source = path, append(maps, o.maps...), "docker: "+c.Name
	}
	if o.status {
		warns, err := ui.Status(o.path, o.json, os.Stdout, source, o.maps...)
		if err != nil {
			fatal(err)
		}
		if o.check && warns > 0 {
			os.Exit(1)
		}
		return
	}
	if _, err := tea.NewProgram(ui.New(o.path, o.maps...).WithSource(source), tea.WithAltScreen()).Run(); err != nil {
		fatal(err)
	}
}

// withDocker switches to Docker mode after the user said yes. The default path
// was only a guess; the real one comes from the container's mounts.
func withDocker(o options) options {
	o.docker, o.path = true, ""
	return o
}

// explicitPath is the path the user typed, "" when they gave none.
func explicitPath(o options) string {
	if o.path == defaultConfig && !o.pathGiven {
		return ""
	}
	return o.path
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// interactive reports whether both input and output are a terminal.
func interactive() bool {
	for _, f := range []*os.File{os.Stdin, os.Stdout} {
		st, err := f.Stat()
		if err != nil || st.Mode()&os.ModeCharDevice == 0 {
			return false
		}
	}
	return true
}

// askDocker asks once whether to look for nginx in a Docker container.
func askDocker(in io.Reader, out io.Writer) bool {
	fmt.Fprintf(out, "No nginx configuration at %s.\nIs nginx running in Docker? Choose a container now? [y/N] ", defaultConfig)
	line, _ := bufio.NewReader(in).ReadString('\n')
	ans := strings.ToLower(strings.TrimSpace(line))
	return ans == "y" || ans == "yes"
}

// chooseContainer returns the container named with --container, or lets the
// user pick one from a list. Even a single container is not taken silently.
func chooseContainer(name string) (docker.Container, error) {
	list, err := docker.Containers()
	if err != nil {
		return docker.Container{}, err
	}
	if len(list) == 0 {
		return docker.Container{}, errors.New("no running Docker containers found")
	}
	if name != "" {
		return docker.Find(list, name)
	}
	choices := make([]ui.Choice, len(list))
	for i, c := range list {
		choices[i] = ui.Choice{Title: c.Name, Detail: c.Image}
	}
	i, err := ui.Pick("Select the nginx container", choices)
	switch {
	case errors.Is(err, ui.ErrCancelled):
		return docker.Container{}, errors.New("no container chosen")
	case err != nil:
		return docker.Container{}, fmt.Errorf("%w (without a terminal, pass --container NAME)", err)
	}
	return list[i], nil
}

// failCode is the exit status of an error: 1, and 2 with --check.
var failCode = 1

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "ngxsee:", err)
	os.Exit(failCode)
}
