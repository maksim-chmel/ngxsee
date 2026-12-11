// Package nginx reads nginx configuration files and certificates. It never
// runs nginx and never writes anything: it only opens files and reads them.
package nginx

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Limits keep a broken or hostile configuration from using up memory or time.
const (
	maxFileSize  = 5 << 20 // one config file
	maxFiles     = 2000    // all files of one configuration
	maxDepth     = 10      // nesting of include
	maxTokens    = 2_000_000
	maxBlockNest = 64
)

// Directive is one line of the configuration, with its block if it has one.
type Directive struct {
	Name  string
	Args  []string
	Block []Directive // nil when the directive ends with ";"
	File  string
	Line  int
}

// Config is the parsed configuration and everything that went wrong on the way.
type Config struct {
	Main     string // the file that was asked for
	Prefix   string // directory that relative paths and includes are read from
	Root     []Directive
	Files    []string // every file that was read, in order
	Maps     []Mapping
	Problems []Problem
}

// Problem is something that stopped part of the configuration from being read.
type Problem struct {
	File string
	Line int
	Text string
	Info bool // true: expected, not a fault (a file that is only inside a container)
}

func (p Problem) String() string {
	if p.Line > 0 {
		return fmt.Sprintf("%s:%d: %s", p.File, p.Line, p.Text)
	}
	return fmt.Sprintf("%s: %s", p.File, p.Text)
}

// Load reads the configuration that starts at path. A directory means the
// nginx.conf inside it. Problems with included files do not stop the rest.
func Load(path string, maps ...Mapping) (*Config, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if st.IsDir() {
		path = filepath.Join(path, "nginx.conf")
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	c := &Config{Main: path, Prefix: filepath.Dir(path), Maps: sortMaps(maps)}
	root, err := c.readFile(path, 0, map[string]bool{})
	if err != nil {
		return nil, err
	}
	c.Root = root
	return c, nil
}

func (c *Config) problem(file string, line int, format string, a ...any) {
	c.Problems = append(c.Problems, Problem{File: file, Line: line, Text: fmt.Sprintf(format, a...)})
}

// readFile parses one file and expands its includes. The main file's errors are
// returned; those of included files are collected as problems.
func (c *Config) readFile(path string, depth int, active map[string]bool) ([]Directive, error) {
	if depth > maxDepth {
		return nil, fmt.Errorf("includes are nested more than %d levels", maxDepth)
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	if active[real] {
		return nil, errors.New("the file includes itself")
	}
	if len(c.Files) >= maxFiles {
		return nil, fmt.Errorf("more than %d files", maxFiles)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxFileSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxFileSize {
		return nil, fmt.Errorf("larger than %d MiB", maxFileSize>>20)
	}
	c.Files = append(c.Files, path)
	toks, err := tokenize(string(data))
	if err != nil {
		return nil, err
	}
	p := &parser{toks: toks, file: path}
	dirs, err := p.parseBlock(0, false)
	if err != nil {
		return nil, err
	}
	active[real] = true
	defer delete(active, real)
	return c.expand(dirs, depth, active), nil
}

// expand replaces every include by the directives of the files it names.
func (c *Config) expand(dirs []Directive, depth int, active map[string]bool) []Directive {
	var out []Directive
	for _, d := range dirs {
		if d.Block != nil {
			d.Block = c.expand(d.Block, depth, active)
		}
		if d.Name != "include" {
			out = append(out, d)
			continue
		}
		if len(d.Args) != 1 {
			c.problem(d.File, d.Line, "include needs exactly one path")
			continue
		}
		pattern := d.Args[0]
		if strings.ContainsAny(pattern, "$") {
			c.problem(d.File, d.Line, "include with a variable is not followed: %s", pattern)
			continue
		}
		pattern = c.Resolve(pattern)
		matches, err := filepath.Glob(pattern)
		if err != nil {
			c.problem(d.File, d.Line, "bad include pattern %s", d.Args[0])
			continue
		}
		if len(matches) == 0 && !strings.ContainsAny(pattern, "*?[") {
			if _, isMapped := c.mapped(d.Args[0]); len(c.Maps) > 0 && filepath.IsAbs(d.Args[0]) && !isMapped {
				// nginx in a container: this file is part of the image, not
				// mounted from this machine, so it cannot be read here.
				c.Problems = append(c.Problems, Problem{File: d.File, Line: d.Line, Info: true,
					Text: fmt.Sprintf("%s is inside the container and was not read (it is not mounted from this machine)", d.Args[0])})
				continue
			}
			c.problem(d.File, d.Line, "included file not found: %s", d.Args[0])
			continue
		}
		for _, m := range matches { // Glob returns them sorted, as nginx reads them
			st, err := os.Stat(m)
			if err != nil || st.IsDir() {
				continue
			}
			sub, err := c.readFile(m, depth+1, active)
			if err != nil {
				c.problem(m, 0, "%v", err)
				continue
			}
			out = append(out, sub...)
		}
	}
	return out
}

// ---- tokens ----------------------------------------------------------------

type tokKind int

const (
	tWord tokKind = iota
	tSemi
	tOpen
	tClose
)

type token struct {
	kind tokKind
	text string
	line int
}

func tokenize(s string) ([]token, error) {
	var toks []token
	line := 1
	i := 0
	for i < len(s) {
		if len(toks) > maxTokens {
			return nil, fmt.Errorf("more than %d tokens", maxTokens)
		}
		c := s[i]
		switch {
		case c == '\n':
			line++
			i++
		case c == ' ' || c == '\t' || c == '\r':
			i++
		case c == '#':
			for i < len(s) && s[i] != '\n' {
				i++
			}
		case c == ';':
			toks = append(toks, token{tSemi, ";", line})
			i++
		case c == '{':
			toks = append(toks, token{tOpen, "{", line})
			i++
		case c == '}':
			toks = append(toks, token{tClose, "}", line})
			i++
		case c == '"' || c == '\'':
			start := line
			var b strings.Builder
			i++
			closed := false
			for i < len(s) {
				ch := s[i]
				if ch == '\\' && i+1 < len(s) {
					// nginx keeps the backslash except before the quote, a backslash and ;
					next := s[i+1]
					if next == c || next == '\\' {
						b.WriteByte(next)
					} else {
						b.WriteByte(ch)
						b.WriteByte(next)
					}
					if next == '\n' {
						line++
					}
					i += 2
					continue
				}
				if ch == c {
					closed = true
					i++
					break
				}
				if ch == '\n' {
					line++
				}
				b.WriteByte(ch)
				i++
			}
			if !closed {
				return nil, fmt.Errorf("line %d: unterminated quote", start)
			}
			toks = append(toks, token{tWord, b.String(), start})
		default:
			start := i
			for i < len(s) {
				ch := s[i]
				if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' || ch == ';' || ch == '"' || ch == '\'' {
					break
				}
				if ch == '{' || ch == '}' {
					// "${name}" is a variable, not a block
					if ch == '{' && i > start && s[i-1] == '$' {
						for i < len(s) && s[i] != '}' && s[i] != '\n' {
							i++
						}
						if i < len(s) && s[i] == '}' {
							i++
						}
						continue
					}
					break
				}
				i++
			}
			toks = append(toks, token{tWord, s[start:i], line})
		}
	}
	return toks, nil
}

// ---- parser ----------------------------------------------------------------

type parser struct {
	toks []token
	pos  int
	file string
}

// parseBlock reads directives up to the closing brace (or the end of the
// file at the top level).
func (p *parser) parseBlock(nest int, inBlock bool) ([]Directive, error) {
	if nest > maxBlockNest {
		return nil, fmt.Errorf("blocks are nested more than %d levels", maxBlockNest)
	}
	out := []Directive{}
	for p.pos < len(p.toks) {
		t := p.toks[p.pos]
		switch t.kind {
		case tClose:
			if !inBlock {
				return nil, fmt.Errorf("line %d: unexpected \"}\"", t.line)
			}
			p.pos++
			return out, nil
		case tSemi, tOpen:
			return nil, fmt.Errorf("line %d: unexpected %q", t.line, t.text)
		}
		d := Directive{Name: t.text, File: p.file, Line: t.line}
		p.pos++
	args:
		for {
			if p.pos >= len(p.toks) {
				return nil, fmt.Errorf("line %d: %q is not finished (missing \";\")", t.line, d.Name)
			}
			a := p.toks[p.pos]
			switch a.kind {
			case tWord:
				d.Args = append(d.Args, a.text)
				p.pos++
			case tSemi:
				p.pos++
				break args
			case tOpen:
				p.pos++
				blk, err := p.parseBlock(nest+1, true)
				if err != nil {
					return nil, err
				}
				d.Block = blk
				break args
			case tClose:
				return nil, fmt.Errorf("line %d: %q is not finished (missing \";\")", t.line, d.Name)
			}
		}
		out = append(out, d)
	}
	if inBlock {
		return nil, errors.New("a block is not closed: missing \"}\"")
	}
	return out, nil
}

// Mapping says that what nginx sees as From (a path inside a container) is
// found at To on this machine. It only changes where files are read from.
type Mapping struct{ From, To string }

// ContainerPrefix is where nginx in the official image looks for relative paths.
const ContainerPrefix = "/etc/nginx"

func sortMaps(m []Mapping) []Mapping {
	out := append([]Mapping(nil), m...)
	sort.SliceStable(out, func(i, j int) bool { return len(out[i].From) > len(out[j].From) })
	return out
}

func (c *Config) mapped(p string) (string, bool) {
	for _, m := range c.Maps {
		if p == m.From {
			return m.To, true
		}
		if strings.HasPrefix(p, strings.TrimSuffix(m.From, "/")+"/") {
			return filepath.Join(m.To, p[len(m.From):]), true
		}
	}
	return p, false
}

// Resolve turns a path written in the configuration into the path to read.
// Relative paths are relative to the nginx prefix; with mappings that is the
// container's /etc/nginx when a mapping covers it, otherwise the directory of
// the main file.
func (c *Config) Resolve(p string) string {
	if !filepath.IsAbs(p) {
		if len(c.Maps) > 0 {
			if m, ok := c.mapped(filepath.Join(ContainerPrefix, p)); ok {
				return m
			}
		}
		return filepath.Join(c.Prefix, p)
	}
	m, _ := c.mapped(p)
	return m
}
