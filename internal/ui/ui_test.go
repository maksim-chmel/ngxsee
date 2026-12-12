package ui

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"go/parser"
	"go/token"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

func makeCert(t *testing.T, path string, days int, names ...string) {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(now.UnixNano()),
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

// fixture makes a small server: a redirect, a site that is fine, one that
// expires soon, one that has expired and one without a certificate.
func fixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	makeCert(t, filepath.Join(dir, "ssl/good.crt"), 80, "good.test")
	makeCert(t, filepath.Join(dir, "ssl/soon.crt"), 5, "soon.test")
	makeCert(t, filepath.Join(dir, "ssl/old.crt"), -4, "old.test")
	conf := `events {}
http {
  upstream app { server 127.0.0.1:8080; }
  server { listen 80; server_name good.test; return 301 https://good.test$request_uri; }
  server { listen 443 ssl; server_name good.test; ssl_certificate ` + dir + `/ssl/good.crt; ssl_certificate_key k; root /var/www; }
  server { listen 443 ssl; server_name soon.test; ssl_certificate ` + dir + `/ssl/soon.crt; ssl_certificate_key k; location / { proxy_pass http://app; } }
  server { listen 443 ssl; server_name old.test; ssl_certificate ` + dir + `/ssl/old.crt; ssl_certificate_key k; }
  server { listen 443 ssl; server_name nocert.test; }
}
`
	if err := os.WriteFile(filepath.Join(dir, "nginx.conf"), []byte(conf), 0o644); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, "nginx.conf")
}

func ready(t *testing.T, path string, w, h int) Model {
	t.Helper()
	m := New(path)
	mod, _ := m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	m = mod.(Model)
	r, err := Load(path, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	mod, _ = m.Update(loadedMsg{r, nil})
	return mod.(Model)
}

func key(m Model, s string) Model {
	var k tea.KeyMsg
	switch s {
	case "up":
		k = tea.KeyMsg{Type: tea.KeyUp}
	case "down":
		k = tea.KeyMsg{Type: tea.KeyDown}
	case "esc":
		k = tea.KeyMsg{Type: tea.KeyEsc}
	case "enter":
		k = tea.KeyMsg{Type: tea.KeyEnter}
	case "pgdown":
		k = tea.KeyMsg{Type: tea.KeyPgDown}
	default:
		k = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
	}
	mod, _ := m.Update(k)
	return mod.(Model)
}

func TestListShowsSitesAndHealth(t *testing.T) {
	m := ready(t, fixture(t), 120, 36)
	if len(m.rows) != 5 {
		t.Fatalf("rows = %d", len(m.rows))
	}
	want := map[string]health{"good.test": healthPlain, "soon.test": healthBad, "old.test": healthBad, "nocert.test": healthBad}
	_ = want
	states := map[string]health{}
	for _, r := range m.rows {
		if r.site.HasSSL || r.cert != nil {
			states[r.site.Name()] = r.state
		}
	}
	if states["soon.test"] != healthBad || states["old.test"] != healthBad || states["nocert.test"] != healthBad {
		t.Fatalf("states = %v", states)
	}
	if states["good.test"] != healthOK {
		t.Fatalf("good.test = %v", states["good.test"])
	}
	v := m.View()
	for _, s := range []string{"ngxsee · read-only", "soon.test", "Needs attention", "Certificates", "5 sites"} {
		if !strings.Contains(v, s) {
			t.Errorf("view lacks %q", s)
		}
	}
}

func TestViewFitsEverySize(t *testing.T) {
	path := fixture(t)
	for _, sz := range [][2]int{{44, 16}, {60, 20}, {79, 24}, {80, 24}, {100, 30}, {160, 50}, {200, 60}} {
		m := ready(t, path, sz[0], sz[1])
		for _, state := range []string{"", "?", "/"} {
			mm := m
			if state != "" {
				mm = key(mm, state)
			}
			v := mm.View()
			if w, h := lipgloss.Width(v), lipgloss.Height(v); w > sz[0] || h > sz[1] {
				t.Errorf("%dx%d state %q: view is %dx%d", sz[0], sz[1], state, w, h)
			}
		}
	}
}

func TestTooSmall(t *testing.T) {
	m := ready(t, fixture(t), 30, 10)
	if !strings.Contains(m.View(), "44x16") {
		t.Fatal(m.View())
	}
	if m = key(m, "s"); m.sortBy != sortFile {
		t.Fatal("keys other than q must be ignored in a window that is too small")
	}
}

func TestSelectionAndSearch(t *testing.T) {
	m := ready(t, fixture(t), 120, 36)
	m = key(key(m, "down"), "down")
	sel := m.rows[m.cursor].site.Name()
	m = key(m, "r")
	m = key(m, "/")
	for _, c := range "soon" {
		m = key(m, string(c))
	}
	if len(m.rows) != 1 || m.rows[0].site.Name() != "soon.test" {
		t.Fatalf("rows = %d", len(m.rows))
	}
	m = key(m, "esc")
	if len(m.rows) != 5 || m.filter != "" {
		t.Fatalf("esc must clear the search: %d %q", len(m.rows), m.filter)
	}
	_ = sel
}

func TestSelectionKeptAcrossReload(t *testing.T) {
	path := fixture(t)
	m := ready(t, path, 120, 36)
	m = key(key(key(m, "down"), "down"), "down")
	name := m.rows[m.cursor].site.Name()
	r, _ := Load(path, time.Now())
	mod, _ := m.Update(loadedMsg{r, nil})
	m = mod.(Model)
	if got := m.rows[m.cursor].site.Name(); got != name {
		t.Fatalf("selection moved from %s to %s", name, got)
	}
}

func TestSortByExpiry(t *testing.T) {
	m := ready(t, fixture(t), 120, 36)
	m = key(key(m, "s"), "s") // file → name → expiry
	if m.sortBy != sortExpiry {
		t.Fatalf("sort = %v", m.sortBy)
	}
	first := m.rows[0].site.Name()
	if first != "old.test" && first != "nocert.test" {
		t.Fatalf("most urgent site should come first, got %s", first)
	}
	last := m.rows[len(m.rows)-1]
	if last.cert != nil {
		t.Fatalf("a site without TLS should come last, got %s", last.site.Name())
	}
}

func TestHelpIgnoresOtherKeys(t *testing.T) {
	m := ready(t, fixture(t), 100, 30)
	m = key(m, "?")
	if !m.helping {
		t.Fatal("? opens the help")
	}
	before := m.sortBy
	m = key(key(m, "s"), "r")
	if m.sortBy != before || !m.helping {
		t.Fatal("keys other than scrolling and closing must do nothing in the help")
	}
	if v := m.View(); !strings.Contains(v, "Read-only") {
		t.Fatal("help must say it is read-only")
	}
	if m = key(m, "esc"); m.helping {
		t.Fatal("esc closes the help")
	}
}

func TestHelpDoesNotBreakFlags(t *testing.T) {
	for _, l := range helpLines(60) {
		if strings.Contains(l, "--") && !strings.Contains(l, "--status") && !strings.Contains(l, "--json") {
			t.Errorf("odd line %q", l)
		}
	}
	for _, l := range helpLines(40) {
		if lipgloss.Width(l) > 40 {
			t.Errorf("help line is wider than the window: %q", l)
		}
	}
}

func TestUnreadableConfigShowsError(t *testing.T) {
	m := ready(t, fixture(t), 100, 30)
	mod, _ := m.Update(loadedMsg{nil, os.ErrNotExist})
	m = mod.(Model)
	if !strings.Contains(m.View(), "✕") {
		t.Fatal("an error must be visible")
	}
}

func TestStatusTable(t *testing.T) {
	var b bytes.Buffer
	if _, err := Status(fixture(t), false, &b, ""); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, s := range []string{"NAME", "soon.test", "nocert.test", "missing", "Needs attention:", "expired 3 days ago"} {
		if !strings.Contains(out, s) {
			t.Errorf("table lacks %q:\n%s", s, out)
		}
	}
}

func TestStatusJSON(t *testing.T) {
	var b bytes.Buffer
	if _, err := Status(fixture(t), true, &b, ""); err != nil {
		t.Fatal(err)
	}
	var v struct {
		Sites        []map[string]any `json:"sites"`
		Certificates []map[string]any `json:"certificates"`
		Attention    []map[string]any `json:"attention"`
	}
	if err := json.Unmarshal(b.Bytes(), &v); err != nil {
		t.Fatal(err, b.String())
	}
	if len(v.Sites) != 5 || len(v.Certificates) != 3 || len(v.Attention) == 0 {
		t.Fatalf("sites %d certs %d attention %d", len(v.Sites), len(v.Certificates), len(v.Attention))
	}
	for _, s := range v.Sites {
		if s["backends"] == nil || s["listen"] == nil {
			t.Fatalf("lists must be [] and never null: %v", s)
		}
	}
}

func TestStatusEmptyConfigSaysSo(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "nginx.conf")
	os.WriteFile(p, []byte("events {}\nhttp {\n}\n"), 0o644)
	var b bytes.Buffer
	if _, err := Status(p, false, &b, ""); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), "Nothing needs attention.") {
		t.Fatal("a configuration without servers needs a note")
	}
}

// The tool never changes anything: the files and the directory look the same
// after a reading, in the dashboard and in --status.
func TestNeverWrites(t *testing.T) {
	path := fixture(t)
	dir := filepath.Dir(path)
	snap := func() map[string]string {
		out := map[string]string{}
		filepath.Walk(dir, func(p string, i os.FileInfo, err error) error {
			if err == nil {
				out[p] = i.ModTime().String() + "|" + itoa(int(i.Size()))
			}
			return nil
		})
		return out
	}
	before := snap()
	m := ready(t, path, 120, 36)
	for _, k := range []string{"s", "r", "?", "esc", "/", "a", "enter", "down", "G"} {
		m = key(m, k)
		_ = m.View()
	}
	var b bytes.Buffer
	Status(path, true, &b, "")
	Status(path, false, &b, "")
	after := snap()
	if len(before) != len(after) {
		t.Fatal("files were added or removed")
	}
	for p, v := range before {
		if after[p] != v {
			t.Fatalf("%s changed", p)
		}
	}
}

// ngxsee promises that it starts programs only with --docker, and then only
// docker ps and docker inspect. os/exec may be imported by internal/docker and
// nowhere else, and there it may run nothing but those two commands. Nothing
// may import net/http, open connections or look up names.
func TestPromiseNoExecNoNetwork(t *testing.T) {
	banned := map[string]bool{`"net/http"`: true, `"net/rpc"`: true, `"net/smtp"`: true, `"syscall"`: true}
	files, _ := filepath.Glob("../../*.go")
	for _, dir := range []string{"../ui", "../nginx", "../docker"} {
		fs, _ := filepath.Glob(filepath.Join(dir, "*.go"))
		files = append(files, fs...)
	}
	runs := regexp.MustCompile(`exec\.Command\(cli, "(\w+)"`)
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, _ := os.ReadFile(f)
		for _, call := range []string{"net.Dial", "net.Listen", "net.Lookup", "net.Resolver"} {
			if strings.Contains(string(src), call) {
				t.Errorf("%s uses %s", f, call)
			}
		}
		af, err := parser.ParseFile(token.NewFileSet(), f, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, im := range af.Imports {
			switch {
			case banned[im.Path.Value]:
				t.Errorf("%s imports %s", f, im.Path.Value)
			case im.Path.Value == `"os/exec"` && filepath.Base(filepath.Dir(f)) != "docker":
				t.Errorf("%s imports os/exec; only internal/docker may", f)
			}
		}
		if filepath.Base(filepath.Dir(f)) == "docker" {
			all := strings.Count(string(src), "exec.Command(")
			ok := 0
			for _, m := range runs.FindAllStringSubmatch(string(src), -1) {
				if m[1] != "ps" && m[1] != "inspect" {
					t.Errorf("%s runs docker %s", f, m[1])
				}
				ok++
			}
			if all != ok {
				t.Errorf("%s: every exec.Command must be `exec.Command(cli, \"ps\"|\"inspect\", ...)`", f)
			}
		}
	}
}

func names(m Model) []string {
	var out []string
	for _, r := range m.rows {
		out = append(out, r.site.Name())
	}
	return out
}

func TestAttentionKeyShowsOnlyTroubledSites(t *testing.T) {
	m := ready(t, fixture(t), 120, 36)
	if len(m.rows) != 5 {
		t.Fatalf("rows = %d", len(m.rows))
	}
	m = key(m, "a")
	got := strings.Join(names(m), " ")
	if len(m.rows) != 3 || strings.Contains(got, "good.test") {
		t.Fatalf("only the sites with a problem: %s", got)
	}
	if !strings.Contains(m.View(), "needs attention") {
		t.Error("the list must say that it is filtered")
	}
	// it works together with the search
	m = key(key(key(m, "/"), "o"), "l")
	m = key(m, "enter")
	if got := names(m); len(got) != 1 || got[0] != "old.test" {
		t.Fatalf("search inside the filter: %v", got)
	}
	// Esc clears both
	m = key(m, "esc")
	if m.attention || m.filter != "" || len(m.rows) != 5 {
		t.Fatalf("esc must clear the filter and the search: %+v", names(m))
	}
	// a again shows everything
	m = key(key(m, "a"), "a")
	if len(m.rows) != 5 {
		t.Fatal("a toggles")
	}
}

func TestAttentionKeyWhenAllIsWell(t *testing.T) {
	dir := t.TempDir()
	makeCert(t, filepath.Join(dir, "a.crt"), 80, "a.test")
	conf := "http { server { listen 443 ssl; server_name a.test; ssl_certificate " + dir + "/a.crt; ssl_certificate_key k; } }"
	p := filepath.Join(dir, "nginx.conf")
	os.WriteFile(p, []byte(conf), 0o644)
	m := key(ready(t, p, 100, 30), "a")
	if len(m.rows) != 0 || !strings.Contains(m.View(), "no site needs attention") {
		t.Fatalf("an empty filter must say why:\n%s", m.View())
	}
	// the filter survives a new reading
	mod, _ := m.Update(loadedMsg{m.report, nil})
	if m = mod.(Model); !m.attention {
		t.Fatal("a reload must keep the filter")
	}
}

func TestAttentionKeyIsInTheHelp(t *testing.T) {
	var found bool
	for _, s := range helpSections() {
		for _, e := range s.entries {
			if e.key == "a" {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("the key a must be in the help")
	}
}

func TestDetailsShowLogs(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "logs"), 0o755)
	conf := "http { server { listen 80; server_name a.test; access_log " + dir + "/logs/a.log; error_log /ngxsee-test-gone/e.log; } }"
	p := filepath.Join(dir, "nginx.conf")
	os.WriteFile(p, []byte(conf), 0o644)
	m := ready(t, p, 160, 40)
	v := m.View()
	for _, s := range []string{"Logs", "not created yet", "directory missing", "the directory for the log files does not exist"} {
		if !strings.Contains(v, s) {
			t.Errorf("the screen lacks %q:\n%s", s, v)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "logs", "a.log")); err == nil {
		t.Fatal("a log file was created")
	}
}

func TestStatusCountsWarningsAndListsLogs(t *testing.T) {
	var b bytes.Buffer
	n, err := Status(fixture(t), true, &b, "")
	if err != nil || n == 0 {
		t.Fatalf("the fixture has warnings: %d %v", n, err)
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "nginx.conf")
	os.WriteFile(p, []byte("http { server { listen 80; server_name a.test; access_log /ngxsee-test-gone/a.log; } }"), 0o644)
	b.Reset()
	if n, err = Status(p, true, &b, ""); err != nil || n != 1 {
		t.Fatalf("a missing log directory is one warning: %d %v", n, err)
	}
	var v struct {
		Sites []struct {
			Logs []struct{ Kind, Target, State string } `json:"logs"`
		} `json:"sites"`
	}
	if err := json.Unmarshal(b.Bytes(), &v); err != nil || len(v.Sites[0].Logs) != 1 || v.Sites[0].Logs[0].State != "directory missing" {
		t.Fatalf("%v %s", err, b.String())
	}
	// only notes: no warnings
	os.WriteFile(p, []byte("http { server { listen 80; server_name a.test; } }"), 0o644)
	if n, err = Status(p, false, &b, ""); err != nil || n != 0 {
		t.Fatalf("no warnings expected: %d %v", n, err)
	}
	if _, err = Status(filepath.Join(dir, "nope.conf"), false, &b, ""); err == nil {
		t.Fatal("an unreadable configuration is an error")
	}
}
