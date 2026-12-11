package nginx

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// write creates files under dir; the map key is the path inside dir.
func write(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// makeCert writes a certificate for the names that ends in days days from now.
func makeCert(t *testing.T, path string, days int, names ...string) {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: names[0]},
		Issuer:       pkix.Name{CommonName: "test ca"},
		NotBefore:    now.Add(-48 * time.Hour),
		NotAfter:     now.Add(time.Duration(days)*24*time.Hour + time.Hour),
		DNSNames:     names,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
		t.Fatal(err)
	}
}

func load(t *testing.T, dir string) *Config {
	t.Helper()
	c, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestParseBasics(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"nginx.conf": `
# a comment
user www-data;
events { worker_connections 768; }
http {
    log_format main '$remote_addr "quoted" \'x\'';
    map $uri $x { default "a;b"; }
    server { listen 80; server_name example.com; return 301 https://${host}$request_uri; }
}
`})
	c := load(t, dir)
	if len(c.Problems) != 0 {
		t.Fatal(c.Problems)
	}
	var http Directive
	for _, d := range c.Root {
		if d.Name == "http" {
			http = d
		}
	}
	if len(http.Block) != 3 {
		t.Fatalf("%+v", http.Block)
	}
	lf := http.Block[0]
	if lf.Name != "log_format" || len(lf.Args) != 2 || !strings.Contains(lf.Args[1], `"quoted"`) || !strings.Contains(lf.Args[1], "'x'") {
		t.Fatalf("quotes: %+v", lf)
	}
	if m := http.Block[1]; m.Block[0].Args[0] != "a;b" {
		t.Fatalf("a semicolon in quotes ends nothing: %+v", m)
	}
	srv := http.Block[2]
	if ret := srv.Block[2]; ret.Name != "return" || ret.Args[1] != "https://${host}$request_uri" {
		t.Fatalf("${var} must stay in one word: %+v", ret)
	}
	if srv.Line != 8 {
		t.Errorf("line %d", srv.Line)
	}
}

func TestParseErrors(t *testing.T) {
	for name, src := range map[string]string{
		"missing semicolon": "http { listen 80 }",
		"open block":        "http { server {",
		"stray brace":       "}",
		"open quote":        `http { server_name "x; }`,
		"stray semicolon":   ";",
	} {
		dir := t.TempDir()
		write(t, dir, map[string]string{"nginx.conf": src})
		if _, err := Load(dir); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestIncludes(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{
		"nginx.conf":              "http { include conf.d/*.conf; include sites-enabled/*; include missing/*.conf; include nothere.conf; }",
		"conf.d/a.conf":           "server { server_name a.test; listen 80; }",
		"conf.d/b.conf":           "server { server_name b.test; listen 80; }",
		"sites-enabled/c":         "server { server_name c.test; listen 80; }",
		"conf.d/broken.conf":      "server { listen 80",
		"conf.d/not-a-config.txt": "server { server_name ignored.test; }",
	})
	c := load(t, dir)
	r := Inspect(c, time.Now())
	var names []string
	for _, s := range r.Sites {
		names = append(names, s.Names[0])
	}
	if strings.Join(names, ",") != "a.test,b.test,c.test" {
		t.Fatalf("sites in nginx order, broken file skipped: %v", names)
	}
	var problems []string
	for _, p := range c.Problems {
		problems = append(problems, p.String())
	}
	joined := strings.Join(problems, "\n")
	if !strings.Contains(joined, "broken.conf") || !strings.Contains(joined, "included file not found: nothere.conf") {
		t.Fatalf("problems:\n%s", joined)
	}
	if strings.Contains(joined, "missing/*.conf") {
		t.Error("a glob that matches nothing is not an error in nginx")
	}
}

func TestIncludeLoopsAndLimits(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{
		"nginx.conf": "http { include a.conf; }",
		"a.conf":     "include b.conf;",
		"b.conf":     "include a.conf;",
	})
	c := load(t, dir)
	if len(c.Problems) == 0 || !strings.Contains(c.Problems[0].Text, "includes itself") {
		t.Fatalf("a loop must be reported, not followed: %v", c.Problems)
	}
	dir = t.TempDir()
	write(t, dir, map[string]string{"nginx.conf": "http { " + strings.Repeat("server { ", 70) + strings.Repeat("} ", 70) + "}"})
	if _, err := Load(dir); err == nil {
		t.Error("blocks nested too deep")
	}
	dir = t.TempDir()
	write(t, dir, map[string]string{"nginx.conf": "http { " + strings.Repeat("#"+strings.Repeat("x", 1000)+"\n", 6000) + "}"})
	if _, err := Load(dir); err == nil {
		t.Error("a file over the size limit must be refused")
	}
}

func TestLoadAFileOrADirectory(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"main.conf": "events {}"})
	if _, err := Load(filepath.Join(dir, "main.conf")); err != nil {
		t.Error(err)
	}
	if _, err := Load(dir); err == nil {
		t.Error("a directory without nginx.conf")
	}
	if _, err := Load(filepath.Join(dir, "nope")); err == nil {
		t.Error("a missing path")
	}
}

func TestParseListen(t *testing.T) {
	cases := map[string]Listen{
		"80":                      {Port: 80},
		"443 ssl http2":           {Port: 443, SSL: true},
		"[::]:443 ssl":            {Addr: "[::]", Port: 443, SSL: true},
		"[::]":                    {Addr: "[::]", Port: 80},
		"127.0.0.1:8080":          {Addr: "127.0.0.1", Port: 8080},
		"*:80 default_server":     {Addr: "*", Port: 80, Default: true},
		"unix:/run/x.sock":        {Addr: "unix:/run/x.sock"},
		"localhost":               {Addr: "localhost", Port: 80},
		"0.0.0.0:443 ssl default": {Addr: "0.0.0.0", Port: 443, SSL: true, Default: true},
	}
	for in, want := range cases {
		got, ok := parseListen(strings.Fields(in))
		got.Raw = ""
		if !ok || got != want {
			t.Errorf("%q: %+v, want %+v", in, got, want)
		}
	}
	if _, ok := parseListen(nil); ok {
		t.Error("empty")
	}
}

func TestSitesBackendsAndInheritance(t *testing.T) {
	dir := t.TempDir()
	makeCert(t, filepath.Join(dir, "ssl/shared.pem"), 90, "shared.test", "app.test")
	makeCert(t, filepath.Join(dir, "ssl/own.pem"), 90, "own.test")
	write(t, dir, map[string]string{"nginx.conf": `
http {
    ssl_certificate ssl/shared.pem;
    upstream app { server 10.0.0.5:3000; server 10.0.0.6:3000; }
    server {
        listen 443 ssl; server_name app.test;
        location / { proxy_pass http://app; }
        location /api/ { proxy_pass http://app/v1/; }
        location /php { fastcgi_pass unix:/run/php.sock; }
    }
    server { listen 443 ssl; server_name own.test; ssl_certificate ssl/own.pem; root /var/www/own; }
    server { listen 80; server_name old.test; return 301 https://own.test$request_uri; }
}
stream { server { listen 5432; proxy_pass db.internal:5432; } }
`})
	r := Inspect(load(t, dir), time.Now())
	if len(r.Sites) != 4 {
		t.Fatalf("%d sites", len(r.Sites))
	}
	app, own, old, pg := r.Sites[0], r.Sites[1], r.Sites[2], r.Sites[3]
	if len(app.Backends) != 3 || app.Backends[0] != "proxy_pass http://app → 10.0.0.5:3000, 10.0.0.6:3000" {
		t.Errorf("%q", app.Backends)
	}
	if app.Locations != 3 || !app.HasSSL || app.CertPaths[0] != "ssl/shared.pem" {
		t.Errorf("%+v", app)
	}
	if own.CertPaths[0] != "ssl/own.pem" || own.Root != "/var/www/own" {
		t.Errorf("a server's own certificate wins over the inherited one: %+v", own)
	}
	if old.HasSSL || len(old.CertPaths) != 0 || old.Redirect != "301 https://own.test$request_uri" {
		t.Errorf("%+v", old)
	}
	if pg.Kind != "stream" || pg.Name() != "(default) 5432" {
		t.Errorf("%+v", pg)
	}
	if len(r.Certs) != 2 || len(r.Notices) != 0 {
		t.Errorf("certs %d, notices %v", len(r.Certs), r.Notices)
	}
}

func TestCertificateNotices(t *testing.T) {
	dir := t.TempDir()
	makeCert(t, filepath.Join(dir, "ssl/ok.pem"), 90, "ok.test")
	makeCert(t, filepath.Join(dir, "ssl/soon.pem"), 20, "soon.test")
	makeCert(t, filepath.Join(dir, "ssl/week.pem"), 5, "week.test")
	makeCert(t, filepath.Join(dir, "ssl/old.pem"), -4, "old.test")
	makeCert(t, filepath.Join(dir, "ssl/other.pem"), 90, "other.test")
	write(t, dir, map[string]string{"ssl/garbage.pem": "not a certificate", "nginx.conf": `
http {
  server { listen 443 ssl; server_name ok.test;    ssl_certificate ssl/ok.pem; }
  server { listen 443 ssl; server_name soon.test;  ssl_certificate ssl/soon.pem; }
  server { listen 443 ssl; server_name week.test;  ssl_certificate ssl/week.pem; }
  server { listen 443 ssl; server_name old.test;   ssl_certificate ssl/old.pem; }
  server { listen 443 ssl; server_name wrong.test; ssl_certificate ssl/other.pem; }
  server { listen 443 ssl; server_name junk.test;  ssl_certificate ssl/garbage.pem; }
  server { listen 443 ssl; server_name gone.test;  ssl_certificate ssl/missing.pem; }
  server { listen 443 ssl; server_name var.test;   ssl_certificate /etc/ssl/$host.pem; }
  server { listen 443 ssl; server_name nocert.test; }
  server { listen 443 ssl; server_name ~^wild\d+\.test$ *.wild.test _; ssl_certificate ssl/ok.pem; }
}`})
	r := Inspect(load(t, dir), time.Now())
	text := map[string]bool{}
	var all []string
	for _, n := range r.Notices {
		text[n.Text] = n.Warn
		all = append(all, n.Text)
	}
	joined := strings.Join(all, "\n")
	for _, want := range []string{
		"old.test expired 3 days ago (old.test)",
		"week.test expires in 5 days (week.test)",
		"the certificate other.pem does not cover wrong.test",
		"garbage.pem: no certificate found in the file (junk.test)",
		"missing.pem: file not found (gone.test)",
		"the path uses a variable, so it was not read",
		"nocert.test listens with ssl but has no ssl_certificate",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("%q missing:\n%s", want, joined)
		}
	}
	for t2, warn := range text {
		if strings.HasPrefix(t2, "soon.test expires in 20 days") && warn {
			t.Error("20 days is a mention, not a warning")
		}
		if strings.HasPrefix(t2, "week.test") && !warn {
			t.Error("5 days is a warning")
		}
	}
	if strings.Contains(joined, "ok.test expires") || strings.Contains(joined, "wild") || strings.Contains(joined, "does not cover _") {
		t.Errorf("names that cannot be compared must be left alone:\n%s", joined)
	}
	if !r.Notices[0].Warn || r.Notices[len(r.Notices)-1].Warn {
		t.Errorf("warnings come first:\n%s", joined)
	}
	// the broken certificates sort first, then by date
	if r.Certs[0].Err == "" {
		t.Errorf("unreadable certificates first: %+v", r.Certs[0])
	}
}

func TestDaysLeft(t *testing.T) {
	now := time.Now()
	c := Cert{NotAfter: now.Add(36 * time.Hour)}
	if c.DaysLeft(now) != 1 {
		t.Error(c.DaysLeft(now))
	}
	c.NotAfter = now.Add(-2 * time.Hour)
	if c.DaysLeft(now) != -1 {
		t.Error("expired a couple of hours ago is -1", c.DaysLeft(now))
	}
	c.NotAfter = now.Add(-49 * time.Hour)
	if c.DaysLeft(now) != -2 {
		t.Error(c.DaysLeft(now))
	}
}

func TestConflictsAndUnlinkedSites(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{
		"nginx.conf":                 "http { include sites-enabled/*; }",
		"sites-available/a":          "server { listen 80; server_name a.test; }",
		"sites-available/b":          "server { listen 80; server_name a.test; }",
		"sites-available/c":          "server { listen 80; server_name c.test; }",
		"sites-available/.hidden":    "x",
		"sites-available/unused":     "server { listen 81; }",
		"sites-available/also-other": "server { listen 82; server_name other.test; }",
	})
	os.MkdirAll(filepath.Join(dir, "sites-enabled"), 0o755)
	for _, n := range []string{"a", "b", "c"} {
		if err := os.Symlink(filepath.Join(dir, "sites-available", n), filepath.Join(dir, "sites-enabled", n)); err != nil {
			t.Fatal(err)
		}
	}
	r := Inspect(load(t, dir), time.Now())
	var all []string
	for _, n := range r.Notices {
		all = append(all, n.Text)
	}
	joined := strings.Join(all, "\n")
	if !strings.Contains(joined, "two servers answer a.test on port 80: a:1 and b:1") {
		t.Errorf("conflict:\n%s", joined)
	}
	if strings.Count(joined, "two servers") != 1 {
		t.Errorf("one conflict is reported once:\n%s", joined)
	}
	if strings.Join(r.Unlinked, ",") != "also-other,unused" {
		t.Errorf("unlinked: %v", r.Unlinked)
	}
	if !strings.Contains(joined, "unused is in sites-available but not enabled") {
		t.Errorf("\n%s", joined)
	}
}

func TestDifferentAddressesDoNotConflict(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"nginx.conf": `http {
 server { listen 10.0.0.1:80; server_name a.test; }
 server { listen 10.0.0.2:80; server_name a.test; }
 server { listen 80; server_name a.test; }
 server { listen 0.0.0.0:80; server_name b.test; }
}`})
	r := Inspect(load(t, dir), time.Now())
	for _, n := range r.Notices {
		if strings.Contains(n.Text, "two servers") {
			t.Errorf("%s", n.Text)
		}
	}
}

func TestEmptyConfigSaysSo(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"nginx.conf": "events {}"})
	r := Inspect(load(t, dir), time.Now())
	if len(r.Notices) != 1 || !strings.Contains(r.Notices[0].Text, "no server blocks") {
		t.Fatalf("%v", r.Notices)
	}
}

// Reading must leave every file as it was.
func TestInspectWritesNothing(t *testing.T) {
	dir := t.TempDir()
	makeCert(t, filepath.Join(dir, "ssl/a.pem"), 90, "a.test")
	write(t, dir, map[string]string{"nginx.conf": "http { include sites-enabled/*; }", "sites-available/a": "server { listen 443 ssl; server_name a.test; ssl_certificate ssl/a.pem; }"})
	os.MkdirAll(filepath.Join(dir, "sites-enabled"), 0o755)
	os.Symlink(filepath.Join(dir, "sites-available/a"), filepath.Join(dir, "sites-enabled/a"))
	snap := func() map[string]string {
		out := map[string]string{}
		filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
			if err == nil {
				b, _ := os.ReadFile(p)
				out[p] = info.Mode().String() + info.ModTime().String() + string(b)
			}
			return nil
		})
		return out
	}
	before := snap()
	Inspect(load(t, dir), time.Now())
	after := snap()
	if len(before) != len(after) {
		t.Fatal("files appeared or vanished")
	}
	for p, v := range before {
		if after[p] != v {
			t.Errorf("%s changed", p)
		}
	}
}

// nginx in Docker: the configuration names container paths, the files are
// somewhere else on this machine.
func TestMappedPaths(t *testing.T) {
	host := t.TempDir()
	write(t, host, map[string]string{
		"config/nginx.conf":      "events {}\nhttp {\n include /etc/nginx/conf.d/*.conf;\n include sites/*.conf;\n}\n",
		"config/conf.d/app.conf": "server { listen 443 ssl; server_name app.test; ssl_certificate /etc/letsencrypt/live/app/fullchain.pem; ssl_certificate_key k; }",
		"config/sites/rel.conf":  "server { listen 80; server_name rel.test; }",
	})
	makeCert(t, filepath.Join(host, "certbot/live/app/fullchain.pem"), 60, "app.test")
	maps := []Mapping{
		{"/etc/nginx/conf.d", filepath.Join(host, "config/conf.d")},
		{"/etc/nginx", filepath.Join(host, "config")},
		{"/etc/letsencrypt", filepath.Join(host, "certbot")},
	}
	cfg, err := Load(filepath.Join(host, "config/nginx.conf"), maps...)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Problems) != 0 {
		t.Fatalf("problems: %v", cfg.Problems)
	}
	r := Inspect(cfg, time.Now())
	if len(r.Sites) != 2 || len(r.Certs) != 1 || r.Certs[0].Err != "" {
		t.Fatalf("sites %d certs %+v", len(r.Sites), r.Certs)
	}
	// without the mapping the same files are not found, and it says so
	cfg, _ = Load(filepath.Join(host, "config/nginx.conf"))
	for _, site := range Inspect(cfg, time.Now()).Sites {
		if site.Name() == "app.test" {
			t.Fatal("without --map the container paths must not resolve to the files on this machine")
		}
	}
	// a mapping must not match a longer name: /etc/nginx-x is not under /etc/nginx
	if got := (&Config{Maps: []Mapping{{"/etc/nginx", "/h"}}}).Resolve("/etc/nginx-x/a"); got != "/etc/nginx-x/a" {
		t.Fatalf("got %s", got)
	}
}

// A file that is only inside the container image (mime.types) is expected to be
// missing on this machine: a note, not a warning. A missing file that a mapping
// covers, or any missing file without --map, is still a warning.
func TestImageFileIsANoteNotAWarning(t *testing.T) {
	host := t.TempDir()
	write(t, host, map[string]string{
		"nginx.conf": "events {}\nhttp {\n include /ngxsee-test-image/mime.types;\n include /ngxsee-test-mounted/missing.conf;\n server { listen 80; server_name a.test; }\n}\n",
	})
	os.MkdirAll(filepath.Join(host, "conf.d"), 0o755)
	cfg, _ := Load(filepath.Join(host, "nginx.conf"), Mapping{"/ngxsee-test-mounted", filepath.Join(host, "conf.d")})
	warns, infos := 0, 0
	for _, n := range Inspect(cfg, time.Now()).Notices {
		if n.Warn {
			warns++
		} else if strings.Contains(n.Text, "mime.types") {
			infos++
		}
	}
	if infos != 1 || warns != 1 {
		t.Fatalf("warnings %d, notes about mime.types %d (want 1 and 1): %v", warns, infos, cfg.Problems)
	}
	cfg, _ = Load(filepath.Join(host, "nginx.conf"))
	for _, p := range cfg.Problems {
		if p.Info {
			t.Fatal("without a mapping nothing is expected to be missing")
		}
	}
}
