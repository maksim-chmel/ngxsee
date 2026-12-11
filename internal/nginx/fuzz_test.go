package nginx

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Whatever is in a configuration file, reading it must neither panic nor hang.
func FuzzLoadInspect(f *testing.F) {
	for _, s := range []string{
		"", "events {}", "http { server { listen 80; server_name a; } }",
		"http { include *.conf; server { listen 443 ssl; ssl_certificate x; } }",
		"http { upstream u { server a; } server { proxy_pass http://u; } }",
		`http { server_name "unterminated`, "}}}}{{{{;;;;", "include \x00;", "http { map $a $b { default 'x; } }",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, body string) {
		dir := t.TempDir()
		p := filepath.Join(dir, "nginx.conf")
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Skip()
		}
		cfg, err := Load(p)
		if err != nil {
			return
		}
		Inspect(cfg, time.Now())
	})
}

func FuzzParseListen(f *testing.F) {
	for _, s := range []string{"80", "443 ssl", "[::]:443 ssl http2", "unix:/run/x.sock", "1.2.3.4:80 default_server", "", ":", "[", "[::", "99999999999999999999"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		parseListen([]string{s})
		parseListen([]string{s, "ssl"})
	})
}
