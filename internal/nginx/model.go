package nginx

import (
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Listen is one "listen" directive.
type Listen struct {
	Addr    string // "" when only a port is given
	Port    int    // 0 for a unix socket
	SSL     bool
	Default bool
	Raw     string
}

func (l Listen) String() string { return l.Raw }

// Site is one server block, of the http or the stream part of nginx.
type Site struct {
	Kind      string // "http" or "stream"
	Names     []string
	Listens   []Listen
	File      string
	Line      int
	Root      string
	Backends  []string // "proxy_pass http://app:8080", with upstream servers spelled out
	Redirect  string   // "301 https://example.com$request_uri" when the server only redirects
	Locations int
	CertPaths []string
	HasSSL    bool
	Logs      []Log // access_log and error_log; see logs.go
}

// Name is what the list shows for the site.
func (s Site) Name() string {
	for _, n := range s.Names {
		if n != "" && n != "_" {
			return n
		}
	}
	if len(s.Listens) > 0 {
		return "(default) " + s.Listens[0].Raw
	}
	return "(default)"
}

// Cert is what is known about one certificate file.
type Cert struct {
	Path      string
	Err       string // why it could not be read; the other fields are empty then
	Subject   string
	Issuer    string
	DNSNames  []string
	NotBefore time.Time
	NotAfter  time.Time
	Sites     []int // indexes into Report.Sites that use it
	leaf      *x509.Certificate
}

// DaysLeft is the number of whole days until the certificate expires; negative
// when it has already expired.
func (c Cert) DaysLeft(now time.Time) int {
	d := c.NotAfter.Sub(now)
	days := int(d.Hours() / 24)
	if d < 0 && d.Hours() > -24 {
		return -1
	}
	return days
}

// Notice is one line of "needs attention".
type Notice struct {
	Warn bool
	Text string
}

// Report is everything that is known about a configuration at one moment.
type Report struct {
	Config   *Config
	At       time.Time
	Sites    []Site
	Certs    []Cert
	Notices  []Notice
	Unlinked []string     // files in sites-available that sites-enabled does not point to
	Flagged  map[int]bool // indexes into Sites that a line of Notices is about
}

const (
	WarnDays = 14 // a certificate with fewer days left is a warning
	SoonDays = 30 // a certificate with fewer days left is mentioned
)

// Inspect builds the report: sites, certificates and what needs attention.
func Inspect(cfg *Config, now time.Time) *Report {
	r := &Report{Config: cfg, At: now, Flagged: map[int]bool{}}
	ups := map[string][]string{}
	collectUpstreams(cfg.Root, ups)
	mainErr := targets(cfg.Root, "error_log")
	for _, d := range cfg.Root {
		if d.Name == "http" || d.Name == "stream" {
			ctx := context{kind: d.Name, certs: values(d.Block, "ssl_certificate"), ups: ups,
				access: targets(d.Block, "access_log"), errlog: targets(d.Block, "error_log")}
			if len(ctx.errlog) == 0 {
				ctx.errlog = mainErr
			}
			r.walk(d.Block, ctx)
		}
	}
	r.readCerts()
	r.checkLogs()
	r.FindUnlinked()
	r.notices()
	return r
}

type context struct {
	kind   string
	certs  []string
	ups    map[string][]string
	access []string // access_log and error_log set above the server
	errlog []string
}

func values(block []Directive, name string) []string {
	var out []string
	for _, d := range block {
		if d.Name == name && len(d.Args) == 1 {
			out = append(out, d.Args[0])
		}
	}
	return out
}

func collectUpstreams(dirs []Directive, out map[string][]string) {
	for _, d := range dirs {
		if d.Name == "upstream" && len(d.Args) == 1 {
			for _, s := range d.Block {
				if s.Name == "server" && len(s.Args) > 0 {
					out[d.Args[0]] = append(out[d.Args[0]], s.Args[0])
				}
			}
		}
		if d.Block != nil {
			collectUpstreams(d.Block, out)
		}
	}
}

func (r *Report) walk(dirs []Directive, ctx context) {
	for _, d := range dirs {
		switch d.Name {
		case "server":
			r.Sites = append(r.Sites, buildSite(d, ctx))
		case "http", "stream":
			// nested only in odd configs; ignore
		default:
			if d.Name == "if" || d.Block == nil {
				continue
			}
		}
	}
}

func buildSite(d Directive, ctx context) Site {
	s := Site{Kind: ctx.kind, File: d.File, Line: d.Line}
	sslOn := false
	certs := values(d.Block, "ssl_certificate")
	for _, x := range d.Block {
		switch x.Name {
		case "server_name":
			s.Names = append(s.Names, x.Args...)
		case "listen":
			if l, ok := parseListen(x.Args); ok {
				s.Listens = append(s.Listens, l)
			}
		case "root":
			if len(x.Args) == 1 {
				s.Root = x.Args[0]
			}
		case "ssl":
			if len(x.Args) == 1 && x.Args[0] == "on" {
				sslOn = true
			}
		case "return":
			if len(x.Args) >= 2 && strings.HasPrefix(x.Args[0], "3") && s.Redirect == "" {
				s.Redirect = x.Args[0] + " " + x.Args[1]
			}
		case "proxy_pass", "fastcgi_pass", "grpc_pass", "uwsgi_pass":
			s.addBackend(x, ctx)
		case "location":
			s.Locations++
			collectBackends(&s, x.Block, ctx)
		}
	}
	for i := range s.Listens {
		if sslOn {
			s.Listens[i].SSL = true
		}
		if s.Listens[i].SSL {
			s.HasSSL = true
		}
	}
	if len(certs) == 0 && s.HasSSL { // a certificate set in http{} serves only the ssl servers
		certs = ctx.certs
	}
	s.CertPaths = certs
	s.Logs = siteLogs(d, ctx)
	return s
}

func collectBackends(s *Site, dirs []Directive, ctx context) {
	for _, x := range dirs {
		switch x.Name {
		case "proxy_pass", "fastcgi_pass", "grpc_pass", "uwsgi_pass":
			s.addBackend(x, ctx)
		}
		if x.Block != nil && (x.Name == "location" || x.Name == "if" || x.Name == "limit_except") {
			collectBackends(s, x.Block, ctx)
		}
	}
}

func (s *Site) addBackend(d Directive, ctx context) {
	if len(d.Args) != 1 {
		return
	}
	target := d.Args[0]
	host := strings.TrimPrefix(strings.TrimPrefix(target, "https://"), "http://")
	if i := strings.IndexAny(host, "/?"); i >= 0 {
		host = host[:i]
	}
	text := d.Name + " " + target
	if servers, ok := ctx.ups[host]; ok {
		text += " → " + strings.Join(servers, ", ")
	}
	for _, b := range s.Backends {
		if b == text {
			return
		}
	}
	s.Backends = append(s.Backends, text)
}

// parseListen reads the arguments of a listen directive.
func parseListen(args []string) (Listen, bool) {
	if len(args) == 0 {
		return Listen{}, false
	}
	l := Listen{Raw: strings.Join(args, " ")}
	first := args[0]
	switch {
	case strings.HasPrefix(first, "unix:"):
		l.Addr = first
	case strings.HasPrefix(first, "["):
		end := strings.Index(first, "]")
		if end < 0 {
			return Listen{}, false
		}
		l.Addr = first[:end+1]
		if rest := first[end+1:]; strings.HasPrefix(rest, ":") {
			l.Port, _ = strconv.Atoi(rest[1:])
		} else {
			l.Port = 80
		}
	default:
		if n, err := strconv.Atoi(first); err == nil {
			l.Port = n
		} else if host, port, err := net.SplitHostPort(first); err == nil {
			l.Addr = host
			l.Port, _ = strconv.Atoi(port)
		} else {
			l.Addr, l.Port = first, 80
		}
	}
	for _, a := range args[1:] {
		switch a {
		case "ssl":
			l.SSL = true
		case "default_server", "default":
			l.Default = true
		}
	}
	return l, true
}

// ---- certificates ------------------------------------------------------------

const maxCertFile = 1 << 20

func (r *Report) readCerts() {
	index := map[string]int{}
	for si := range r.Sites {
		for _, p := range r.Sites[si].CertPaths {
			full := p
			if !strings.Contains(p, "$") {
				full = r.Config.Resolve(p)
			}
			ci, ok := index[full]
			if !ok {
				ci = len(r.Certs)
				index[full] = ci
				r.Certs = append(r.Certs, readCert(full, r.Config.Prefix))
			}
			r.Certs[ci].Sites = append(r.Certs[ci].Sites, si)
		}
	}
	sort.SliceStable(r.Certs, func(i, j int) bool {
		a, b := r.Certs[i], r.Certs[j]
		if (a.Err != "") != (b.Err != "") {
			return a.Err != ""
		}
		if !a.NotAfter.Equal(b.NotAfter) {
			return a.NotAfter.Before(b.NotAfter)
		}
		return a.Path < b.Path
	})
}

func readCert(path, prefix string) Cert {
	c := Cert{Path: path}
	if strings.Contains(path, "$") {
		c.Err = "the path uses a variable, so it was not read"
		return c
	}
	f, err := os.Open(path)
	if err != nil {
		c.Err = simplifyErr(err)
		return c
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxCertFile+1))
	if err != nil {
		c.Err = simplifyErr(err)
		return c
	}
	if len(data) > maxCertFile {
		c.Err = "the file is larger than 1 MiB"
		return c
	}
	for {
		var block *pem.Block
		block, data = pem.Decode(data)
		if block == nil {
			break
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		leaf, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			c.Err = "not a valid certificate: " + err.Error()
			return c
		}
		c.leaf = leaf
		c.Subject = leaf.Subject.CommonName
		if c.Subject == "" && len(leaf.DNSNames) > 0 {
			c.Subject = leaf.DNSNames[0]
		}
		c.Issuer = leaf.Issuer.CommonName
		c.DNSNames = leaf.DNSNames
		c.NotBefore, c.NotAfter = leaf.NotBefore, leaf.NotAfter
		return c
	}
	c.Err = "no certificate found in the file"
	return c
}

func simplifyErr(err error) string {
	switch {
	case os.IsPermission(err):
		return "permission denied (run as root?)"
	case os.IsNotExist(err):
		return "file not found"
	}
	return err.Error()
}

// ---- what needs attention ------------------------------------------------------

func (r *Report) add(warn bool, format string, a ...any) {
	r.Notices = append(r.Notices, Notice{Warn: warn, Text: fmt.Sprintf(format, a...)})
}

// flag marks a site as one that a line of "needs attention" is about.
func (r *Report) flag(si int) { r.Flagged[si] = true }

func (r *Report) notices() {
	for _, p := range r.Config.Problems {
		r.add(!p.Info, "%s", p.String())
	}
	if len(r.Sites) == 0 {
		r.add(false, "no server blocks found in %s", r.Config.Main)
	}
	for _, c := range r.Certs {
		who := r.certUsers(c)
		before := len(r.Notices)
		switch {
		case c.Err != "":
			r.add(true, "%s: %s%s", c.Path, c.Err, who)
		case c.DaysLeft(r.At) < 0:
			r.add(true, "%s expired %s ago%s", c.Subject, days(-c.DaysLeft(r.At)), who)
		case c.DaysLeft(r.At) < WarnDays:
			r.add(true, "%s expires %s%s", c.Subject, inDays(c.DaysLeft(r.At)), who)
		case c.DaysLeft(r.At) < SoonDays:
			r.add(false, "%s expires %s%s", c.Subject, inDays(c.DaysLeft(r.At)), who)
		}
		if len(r.Notices) > before {
			for _, si := range c.Sites {
				r.flag(si)
			}
		}
		for _, si := range c.Sites {
			for _, n := range r.Sites[si].Names {
				if name, ok := checkable(n); ok && c.leaf != nil && c.leaf.VerifyHostname(name) != nil {
					r.add(true, "the certificate %s does not cover %s", filepath.Base(c.Path), name)
					r.flag(si)
				}
			}
		}
	}
	for si, s := range r.Sites {
		if s.HasSSL && len(s.CertPaths) == 0 {
			r.add(true, "%s listens with ssl but has no ssl_certificate (%s:%d)", s.Name(), filepath.Base(s.File), s.Line)
			r.flag(si)
		}
	}
	r.logNotices()
	r.conflicts()
	for _, u := range r.Unlinked {
		r.add(false, "%s is in sites-available but not enabled", u)
	}
	sort.SliceStable(r.Notices, func(i, j int) bool { return r.Notices[i].Warn && !r.Notices[j].Warn })
}

func (r *Report) certUsers(c Cert) string { return r.siteList(c.Sites) }

// siteList is " (a, b and 3 more)" for the sites with these indexes.
func (r *Report) siteList(sites []int) string {
	var names []string
	for _, si := range sites {
		names = append(names, r.Sites[si].Name())
	}
	if len(names) == 0 {
		return ""
	}
	if len(names) > 2 {
		return fmt.Sprintf(" (%s and %d more)", strings.Join(names[:2], ", "), len(names)-2)
	}
	return " (" + strings.Join(names, ", ") + ")"
}

// checkable returns the plain host name of a server_name, or false for names
// that cannot be compared with a certificate: regular expressions, wildcards,
// the catch-all "_" and addresses.
func checkable(n string) (string, bool) {
	n = strings.TrimPrefix(n, ".")
	if n == "" || n == "_" || strings.ContainsAny(n, "*~$") || net.ParseIP(n) != nil {
		return "", false
	}
	return n, true
}

func (r *Report) conflicts() {
	type key struct {
		kind, addr string
		port       int
		name       string
	}
	first := map[key]int{}
	reported := map[key]bool{}
	for si, s := range r.Sites {
		for _, l := range s.Listens {
			addr := l.Addr
			if addr == "" || addr == "*" || addr == "0.0.0.0" {
				addr = "*"
			}
			names := s.Names
			if len(names) == 0 {
				names = []string{""}
			}
			for _, n := range names {
				k := key{s.Kind, addr, l.Port, n}
				if pi, ok := first[k]; ok && !reported[k] && (r.Sites[pi].File != s.File || r.Sites[pi].Line != s.Line) {
					prev := r.Sites[pi]
					reported[k] = true
					r.flag(pi)
					r.flag(si)
					shown := n
					if shown == "" {
						shown = "(no server_name)"
					}
					r.add(true, "two servers answer %s on port %d: %s:%d and %s:%d", shown, l.Port,
						filepath.Base(prev.File), prev.Line, filepath.Base(s.File), s.Line)
				} else if !ok {
					first[k] = si
				}
			}
		}
	}
}

// FindUnlinked lists the files in sites-available that nothing in
// sites-enabled points to. It looks next to the main configuration file only.
func (r *Report) FindUnlinked() {
	avail := filepath.Join(r.Config.Prefix, "sites-available")
	enabled := filepath.Join(r.Config.Prefix, "sites-enabled")
	files, err := os.ReadDir(avail)
	if err != nil {
		return
	}
	on := map[string]bool{}
	if es, err := os.ReadDir(enabled); err == nil {
		for _, e := range es {
			p := filepath.Join(enabled, e.Name())
			if real, err := filepath.EvalSymlinks(p); err == nil {
				on[real] = true
			}
			on[e.Name()] = true
		}
	}
	for _, f := range files {
		if f.IsDir() || strings.HasPrefix(f.Name(), ".") {
			continue
		}
		real, _ := filepath.EvalSymlinks(filepath.Join(avail, f.Name()))
		if !on[real] && !on[f.Name()] {
			r.Unlinked = append(r.Unlinked, f.Name())
		}
	}
	sort.Strings(r.Unlinked)
}

func days(n int) string {
	if n == 1 {
		return "1 day"
	}
	return strconv.Itoa(n) + " days"
}

func inDays(n int) string {
	if n == 0 {
		return "today"
	}
	return "in " + days(n)
}
