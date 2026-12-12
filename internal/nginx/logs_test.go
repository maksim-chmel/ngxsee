package nginx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func logsOf(s Site) map[string]Log {
	out := map[string]Log{}
	for _, l := range s.Logs {
		out[l.Kind+" "+l.Target] = l
	}
	return out
}

func TestLogsAndTheirState(t *testing.T) {
	dir := t.TempDir()
	logs := filepath.Join(dir, "logs")
	os.MkdirAll(logs, 0o755)
	os.WriteFile(filepath.Join(logs, "here.log"), []byte("secret line\n"), 0o644)
	write(t, dir, map[string]string{"nginx.conf": `
error_log ` + logs + `/main-error.log warn;
http {
    access_log ` + logs + `/http.log;
    server { listen 80; server_name a.test; access_log ` + logs + `/here.log main; }
    server { listen 80; server_name b.test; }
    server {
        listen 80; server_name c.test;
        access_log off;
        error_log stderr;
        location /api { access_log ` + logs + `/api.log; }
        location /x { if ($a) { access_log /var/log/ngxsee-test-no-such-dir/x.log; } }
    }
    server { listen 80; server_name d.test; access_log /ngxsee-test-gone/d.log; access_log syslog:server=u:514; access_log /dev/stdout; access_log logs/rel.log; access_log ` + logs + `/$host.log; }
}
`})
	r := Inspect(load(t, dir), time.Now())
	a, b, c, d := logsOf(r.Sites[0]), logsOf(r.Sites[1]), logsOf(r.Sites[2]), logsOf(r.Sites[3])

	if l := a["access "+logs+"/here.log"]; l.State != LogExists {
		t.Errorf("an existing file: %+v", l)
	}
	if _, inherited := a["access "+logs+"/http.log"]; inherited {
		t.Error("a server that sets access_log does not inherit the one above it")
	}
	if l := a["error "+logs+"/main-error.log"]; l.State != LogNotYet {
		t.Errorf("error_log of the main context is inherited, and a file that is not there yet in an existing directory is fine: %+v", l)
	}
	if l := b["access "+logs+"/http.log"]; l.State != LogNotYet || l.Path != logs+"/http.log" {
		t.Errorf("inherited from http: %+v", l)
	}
	if c["access off"].State != LogNotAFile || c["error stderr"].State != LogNotAFile {
		t.Errorf("off and stderr are not files: %+v", c)
	}
	if _, ok := c["access "+logs+"/api.log"]; !ok {
		t.Errorf("the log of a location belongs to the site: %+v", c)
	}
	if l := c["access /var/log/ngxsee-test-no-such-dir/x.log"]; l.State != LogNoDir {
		t.Errorf("a log inside location and if: %+v", l)
	}
	for target, want := range map[string]LogState{
		"/ngxsee-test-gone/d.log": LogNoDir,
		"syslog:server=u:514":     LogNotAFile,
		"/dev/stdout":             LogNotAFile,
		"logs/rel.log":            LogNotChecked,
		logs + "/$host.log":       LogNotChecked,
	} {
		if got := d["access "+target].State; got != want {
			t.Errorf("%s: %v, want %v", target, got, want)
		}
	}
}

func TestMissingLogDirectoryIsAWarningAndFlagsTheSite(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"nginx.conf": `http {
  server { listen 80; server_name ok.test; }
  server { listen 80; server_name one.test; access_log /ngxsee-test-gone/one.log; }
  server { listen 80; server_name two.test; error_log /ngxsee-test-gone/two.log; }
}`})
	r := Inspect(load(t, dir), time.Now())
	var found []Notice
	for _, n := range r.Notices {
		if strings.Contains(n.Text, "log files does not exist") {
			found = append(found, n)
		}
	}
	if len(found) != 1 || !found[0].Warn || !strings.Contains(found[0].Text, "/ngxsee-test-gone") ||
		!strings.Contains(found[0].Text, "one.test") || !strings.Contains(found[0].Text, "two.test") {
		t.Fatalf("one warning for one directory, naming both sites: %v", r.Notices)
	}
	if r.Flagged[0] || !r.Flagged[1] || !r.Flagged[2] {
		t.Fatalf("flagged: %v", r.Flagged)
	}
}

// A log file is never opened: its content is not read, and nothing is created.
func TestLogsAreNotReadOrCreated(t *testing.T) {
	dir := t.TempDir()
	logs := filepath.Join(dir, "logs")
	os.MkdirAll(logs, 0o755)
	// a named pipe would block forever if the file were opened for reading
	if err := mkfifo(filepath.Join(logs, "pipe.log")); err != nil {
		t.Skip("no fifo here:", err)
	}
	write(t, dir, map[string]string{"nginx.conf": "http { server { listen 80; access_log " + logs + "/pipe.log; error_log " + logs + "/new.log; } }"})
	done := make(chan *Report, 1)
	go func() { done <- Inspect(load(t, dir), time.Now()) }()
	select {
	case r := <-done:
		if r.Sites[0].Logs[0].State != LogExists {
			t.Errorf("%+v", r.Sites[0].Logs)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Inspect opened a log file")
	}
	if _, err := os.Stat(filepath.Join(logs, "new.log")); err == nil {
		t.Fatal("a log file was created")
	}
}

func TestLogsInDockerMode(t *testing.T) {
	host := t.TempDir()
	write(t, host, map[string]string{
		"config/nginx.conf": "events {}\nhttp { server { listen 80; server_name a.test; access_log /var/log/nginx/a.log; error_log /ngxsee-test-image-only/e.log; } }",
		"logs/a.log":        "",
	})
	maps := []Mapping{{"/etc/nginx", filepath.Join(host, "config")}, {"/var/log/nginx", filepath.Join(host, "logs")}}
	cfg, err := Load(filepath.Join(host, "config/nginx.conf"), maps...)
	if err != nil {
		t.Fatal(err)
	}
	l := logsOf(Inspect(cfg, time.Now()).Sites[0])
	if got := l["access /var/log/nginx/a.log"]; got.State != LogExists || got.Path != filepath.Join(host, "logs/a.log") {
		t.Errorf("a mounted log is looked up on this machine: %+v", got)
	}
	if got := l["error /ngxsee-test-image-only/e.log"]; got.State != LogNotChecked {
		t.Errorf("a path that only exists inside the container is not guessed: %+v", got)
	}
}

func TestFlaggedSites(t *testing.T) {
	dir := t.TempDir()
	makeCert(t, filepath.Join(dir, "ok.pem"), 90, "ok.test")
	makeCert(t, filepath.Join(dir, "soon.pem"), 20, "soon.test")
	makeCert(t, filepath.Join(dir, "other.pem"), 90, "other.test")
	write(t, dir, map[string]string{"nginx.conf": `http {
  server { listen 443 ssl; server_name ok.test; ssl_certificate ` + dir + `/ok.pem; }
  server { listen 443 ssl; server_name soon.test; ssl_certificate ` + dir + `/soon.pem; }
  server { listen 443 ssl; server_name wrong.test; ssl_certificate ` + dir + `/other.pem; }
  server { listen 443 ssl; server_name nocert.test; }
  server { listen 80; server_name dup.test; }
  server { listen 80; server_name dup.test; }
  server { listen 80; server_name plain.test; }
}`})
	r := Inspect(load(t, dir), time.Now())
	want := map[string]bool{"ok.test": false, "soon.test": true, "wrong.test": true, "nocert.test": true, "plain.test": false}
	got := map[string]bool{}
	dups := 0
	for i, s := range r.Sites {
		if s.Name() == "dup.test" {
			if r.Flagged[i] {
				dups++
			}
			continue
		}
		got[s.Name()] = r.Flagged[i]
	}
	for name, w := range want {
		if got[name] != w {
			t.Errorf("%s: flagged = %v, want %v (%v)", name, got[name], w, r.Notices)
		}
	}
	if dups != 2 {
		t.Errorf("both servers of a conflict are flagged, got %d", dups)
	}
}
