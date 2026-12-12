package nginx

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// LogState says what is known about a log file. Only whether the file and its
// directory exist is looked at; a log is never opened or read.
type LogState int

const (
	LogNotAFile   LogState = iota // off, stderr, syslog:, memory:, /dev/…: nothing to look at
	LogNotChecked                 // a variable in the path, a relative path, or a path inside the container
	LogExists
	LogNotYet // the file is not there yet, its directory is: nginx creates the file itself
	LogNoDir  // the directory is missing: nginx does not accept such a configuration
	LogUnknown
)

func (s LogState) String() string {
	return [...]string{"not a file", "not checked", "exists", "not created yet", "directory missing", "cannot check"}[s]
}

// Log is one access_log or error_log of a site.
type Log struct {
	Kind   string // "access" or "error"
	Target string // as written in the configuration: a path, "off", "stderr", "syslog:…"
	Path   string // where it is on this machine; "" when it is not a file or not checked
	State  LogState
}

// targets returns the first argument of every access_log or error_log (name)
// written directly in block, not in the blocks inside it.
func targets(block []Directive, name string) []string {
	var out []string
	for _, d := range block {
		if d.Name == name && d.Block == nil && len(d.Args) > 0 {
			out = append(out, d.Args[0])
		}
	}
	return out
}

// siteLogs lists the logs a server writes to: its own, or the ones it inherits
// when it sets none, and those of its locations.
func siteLogs(d Directive, ctx context) []Log {
	var out []Log
	seen := map[string]bool{}
	add := func(kind string, ts []string) {
		for _, t := range ts {
			if k := kind + " " + t; !seen[k] {
				seen[k] = true
				out = append(out, Log{Kind: kind, Target: t})
			}
		}
	}
	acc, errs := targets(d.Block, "access_log"), targets(d.Block, "error_log")
	if len(acc) == 0 {
		acc = ctx.access
	}
	if len(errs) == 0 {
		errs = ctx.errlog
	}
	add("access", acc)
	add("error", errs)
	var walk func(dirs []Directive)
	walk = func(dirs []Directive) {
		for _, x := range dirs {
			if x.Block != nil && (x.Name == "location" || x.Name == "if" || x.Name == "limit_except") {
				add("access", targets(x.Block, "access_log"))
				add("error", targets(x.Block, "error_log"))
				walk(x.Block)
			}
		}
	}
	walk(d.Block)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Kind < out[j].Kind }) // access before error
	return out
}

func (r *Report) checkLogs() {
	for si := range r.Sites {
		for li := range r.Sites[si].Logs {
			l := &r.Sites[si].Logs[li]
			l.Path, l.State = r.Config.checkLog(l.Target)
		}
	}
}

func (c *Config) checkLog(target string) (string, LogState) {
	switch {
	case target == "off", strings.HasPrefix(target, "stderr"), strings.HasPrefix(target, "syslog:"),
		strings.HasPrefix(target, "memory:"), strings.HasPrefix(target, "/dev/"):
		return "", LogNotAFile
	case strings.Contains(target, "$"), !filepath.IsAbs(target):
		// nginx's own prefix is not known here, so a relative path is not guessed
		return "", LogNotChecked
	}
	p, ok := c.mapped(target)
	if len(c.Maps) > 0 && !ok {
		return "", LogNotChecked // part of the container, not mounted from this machine
	}
	return p, statLog(p)
}

func statLog(p string) LogState {
	_, err := os.Stat(p)
	if err == nil {
		return LogExists
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return LogUnknown
	}
	st, err := os.Stat(filepath.Dir(p))
	switch {
	case err == nil && st.IsDir():
		return LogNotYet
	case errors.Is(err, fs.ErrNotExist):
		return LogNoDir
	}
	return LogUnknown
}

// logNotices warns about log files whose directory does not exist.
func (r *Report) logNotices() {
	type miss struct {
		dir   string
		sites []int
	}
	var list []*miss
	at := map[string]*miss{}
	for si, s := range r.Sites {
		for _, l := range s.Logs {
			if l.State != LogNoDir {
				continue
			}
			dir := filepath.Dir(l.Path)
			m := at[dir]
			if m == nil {
				m = &miss{dir: dir}
				at[dir], list = m, append(list, m)
			}
			if len(m.sites) == 0 || m.sites[len(m.sites)-1] != si {
				m.sites = append(m.sites, si)
			}
		}
	}
	for _, m := range list {
		r.add(true, "the directory for the log files does not exist: %s%s", m.dir, r.siteList(m.sites))
		for _, si := range m.sites {
			r.flag(si)
		}
	}
}
