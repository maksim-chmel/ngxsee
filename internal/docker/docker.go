// Package docker finds out where the files of a running nginx container are on
// this machine. It runs exactly two read-only commands: docker ps and
// docker inspect. Nothing else in ngxsee starts a program, and these commands
// run only when ngxsee is started with --docker.
package docker

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/maksim-chmel/ngxsee/internal/nginx"
)

// cli is looked up only in the system directories (see TrustedPath).
const cli = "docker"

// TrustedPath is where root looks for docker. A directory taken from the
// caller's environment is never used.
const TrustedPath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin:/snap/bin"

// Container is a running container.
type Container struct{ Name, Image string }

// Mount is a directory or file of the host that the container sees.
type Mount struct{ Source, Destination string }

func run(args ...string) (string, error) {
	if _, err := exec.LookPath(cli); err != nil {
		return "", errors.New("docker CLI not found")
	}
	var out []byte
	var err error
	switch args[0] {
	case "ps":
		out, err = exec.Command(cli, "ps", "--format", "{{.Names}}\t{{.Image}}").Output()
	case "inspect":
		out, err = exec.Command(cli, "inspect", "-f", "{{range .Mounts}}{{.Source}}\t{{.Destination}}\n{{end}}", args[1]).Output()
	default:
		return "", errors.New("internal error: unexpected docker command")
	}
	if err != nil {
		msg := err.Error()
		var ee *exec.ExitError
		if errors.As(err, &ee) && len(ee.Stderr) > 0 {
			msg = strings.TrimSpace(string(ee.Stderr))
		}
		if strings.Contains(msg, "permission denied") {
			msg += "\nTry again with sudo: sudo ngxsee -d"
		}
		return "", fmt.Errorf("docker %s: %s", args[0], msg)
	}
	return string(out), nil
}

// Containers lists the running containers, those that look like nginx first.
func Containers() ([]Container, error) {
	out, err := run("ps")
	if err != nil {
		return nil, err
	}
	return ParseContainers(out), nil
}

// Mounts lists what the named container has mounted from this machine. The
// name must come from Containers (Find): a running container's name cannot
// start with "-", so it cannot be taken for an option.
func Mounts(name string) ([]Mount, error) {
	out, err := run("inspect", name)
	if err != nil {
		return nil, err
	}
	return ParseMounts(out), nil
}

// ParseContainers reads "name<TAB>image" lines.
func ParseContainers(s string) []Container {
	var list []Container
	for _, line := range strings.Split(s, "\n") {
		name, image, _ := strings.Cut(strings.TrimSpace(line), "\t")
		if name != "" {
			list = append(list, Container{Name: name, Image: image})
		}
	}
	sort.SliceStable(list, func(i, j int) bool {
		return looksLikeNginx(list[i]) && !looksLikeNginx(list[j])
	})
	return list
}

func looksLikeNginx(c Container) bool {
	return strings.Contains(strings.ToLower(c.Image+" "+c.Name), "nginx")
}

// Find returns the running container with exactly this name.
func Find(list []Container, name string) (Container, error) {
	for _, c := range list {
		if c.Name == name {
			return c, nil
		}
	}
	names := make([]string, len(list))
	for i, c := range list {
		names[i] = c.Name
	}
	return Container{}, fmt.Errorf("no running container named %q (running: %s)", name, strings.Join(names, ", "))
}

// ParseMounts reads "source<TAB>destination" lines.
func ParseMounts(s string) []Mount {
	var list []Mount
	for _, line := range strings.Split(s, "\n") {
		src, dst, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if ok && filepath.IsAbs(src) && filepath.IsAbs(dst) {
			list = append(list, Mount{filepath.Clean(src), filepath.Clean(dst)})
		}
	}
	return list
}

// Plan turns the mounts into the path of nginx.conf on this machine and the
// path mappings the configuration needs. A path given by the user wins.
func Plan(mounts []Mount, userPath string) (string, []nginx.Mapping, error) {
	var maps []nginx.Mapping
	main := userPath
	for _, m := range mounts {
		if m.Destination == "/" {
			continue
		}
		if _, err := os.Stat(m.Source); err != nil {
			continue
		}
		maps = append(maps, nginx.Mapping{From: m.Destination, To: m.Source})
		if main != "" {
			continue
		}
		switch m.Destination {
		case "/etc/nginx/nginx.conf":
			main = m.Source
		case "/etc/nginx":
			main = filepath.Join(m.Source, "nginx.conf")
		}
	}
	if main == "" {
		return "", nil, errors.New("this container does not get /etc/nginx or /etc/nginx/nginx.conf from this machine, so its configuration is only inside the image.\nPass a copy of the configuration as the path, with --map for the directories it mounts")
	}
	return main, maps, nil
}
