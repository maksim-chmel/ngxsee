package docker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseContainersPutsNginxFirst(t *testing.T) {
	l := ParseContainers("db\tpostgres:16\nweb\tnginx:1.27\n\nproxy\tjc21/nginx-proxy-manager\n")
	if len(l) != 3 || l[0].Name != "web" || l[1].Name != "proxy" || l[2].Name != "db" || l[0].Image != "nginx:1.27" {
		t.Fatalf("%+v", l)
	}
}

func TestFind(t *testing.T) {
	l := ParseContainers("web\tnginx\n")
	if _, err := Find(l, "web"); err != nil {
		t.Fatal(err)
	}
	if _, err := Find(l, "--all"); err == nil || !strings.Contains(err.Error(), "web") {
		t.Fatalf("an unknown name, even one that looks like a flag, must be refused: %v", err)
	}
}

func TestParseMountsIgnoresJunk(t *testing.T) {
	m := ParseMounts("/srv/a\t/etc/nginx\nrelative\t/x\n/srv/b\n\n/srv/c\t/etc/letsencrypt\n")
	if len(m) != 2 || m[1].Destination != "/etc/letsencrypt" {
		t.Fatalf("%+v", m)
	}
}

func TestPlanFileMountDirectoryMountAndNone(t *testing.T) {
	dir := t.TempDir()
	conf := filepath.Join(dir, "nginx.conf")
	write := func(p string) { mk(t, p) }
	write(conf)
	main, maps, err := Plan([]Mount{{conf, "/etc/nginx/nginx.conf"}, {dir, "/etc/letsencrypt"}}, "")
	if err != nil || main != conf || len(maps) != 2 {
		t.Fatalf("%s %v %v", main, maps, err)
	}
	main, _, err = Plan([]Mount{{dir, "/etc/nginx"}}, "")
	if err != nil || main != conf {
		t.Fatalf("%s %v", main, err)
	}
	if _, _, err = Plan([]Mount{{dir, "/var/log/nginx"}}, ""); err == nil {
		t.Fatal("a container without a mounted configuration must be explained")
	}
	main, _, err = Plan([]Mount{{dir, "/var/log/nginx"}}, "/my/copy/nginx.conf")
	if err != nil || main != "/my/copy/nginx.conf" {
		t.Fatal("a path from the user wins")
	}
	if _, maps, _ := Plan([]Mount{{"/no/such/dir", "/etc/nginx"}}, "/x"); len(maps) != 0 {
		t.Fatal("a source that does not exist here is not mapped")
	}
}

func mk(t *testing.T, p string) {
	t.Helper()
	if err := osWriteFile(p); err != nil {
		t.Fatal(err)
	}
}

func osWriteFile(p string) error { return os.WriteFile(p, []byte("events {}\n"), 0o644) }
