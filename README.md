# ngxsee

**See your nginx sites and certificates at a glance. It only reads.**

A Linux terminal UI that reads your nginx configuration and shows every site, where its traffic goes and when its certificate expires. It writes nothing, does not run nginx and makes no network connections.

![ngxsee](docs/demo.gif)

## Quick start

```sh
curl -fsSL https://raw.githubusercontent.com/maksim-chmel/ngxsee/main/install.sh | sh   # install
ngxsee                                                                                  # look at /etc/nginx/nginx.conf
sudo ngxsee                                                                             # also read certificates only root can read
```

## Principles

- **It looks; it does not change.** There is no option, key or mode that writes anything. A test presses every key and compares the files.
- **It does not run programs or use the network.** It reads files. A test checks that the source does not import `os/exec` or `net/http`. Certificates are checked by reading the certificate file, not by connecting to the site.
- **It never reads private keys.** It opens the file named by `ssl_certificate`, never `ssl_certificate_key`.
- **An overview, not monitoring.** It shows the state now. It keeps no history, has no background service and sends no alerts.
- **Honest limits.** [Limitations](#limitations) says what it does not do. `nginx -t` is still the judge of whether a configuration works.
- **Checkable.** Releases are signed ([how to verify](#verifying-a-download)), and the promises above are covered by tests.

## Install

```sh
curl -fsSL https://raw.githubusercontent.com/maksim-chmel/ngxsee/main/install.sh | sh
```

On Debian and Ubuntu you can use the `.deb` from the [Releases](https://github.com/maksim-chmel/ngxsee/releases) page instead (amd64 and arm64):

```sh
sudo apt install ./ngxsee_<version>_amd64.deb
```

Or build from source (Go version specified in `go.mod`):

```sh
git clone https://github.com/maksim-chmel/ngxsee && cd ngxsee
make install
```

## Usage

```sh
ngxsee                          # /etc/nginx/nginx.conf
ngxsee /srv/proxy/nginx         # another configuration: a directory (with nginx.conf in it) or a file
ngxsee --status                 # print one reading and exit
ngxsee --json                   # the same as JSON, for scripts and cron
```

Flags go before the path. `ngxsee --help` prints this in short, and `?` inside the dashboard shows the keys and what the panels mean.

Exit status: 0 success, 1 error (for example the file cannot be read), 2 wrong command line. `--status` returns 0 even when something needs attention; read the output, or use `--json`:

```sh
ngxsee --json | jq -r '.attention[] | select(.level == "warning") | .text'
```

### What the screen shows

- **Sites:** every `server` block of `http` and `stream`, with a dot for the health of its certificate (green: 30 days or more, yellow: under 30, red: under 14, expired, unreadable or missing, grey: no TLS) and the days left, or the ports.
- **Details:** server names, listen addresses, redirect or root, backends (`proxy_pass`, `fastcgi_pass`, `grpc_pass`, `uwsgi_pass`, with the servers of an `upstream` spelled out), the file and line, and the certificate: subject, issuer, expiry and names.
- **Needs attention:**
  - certificates that expire in under 30 days (a warning under 14), have expired, cannot be read, or do not cover the `server_name`;
  - `ssl` on a server without `ssl_certificate`;
  - two servers with the same name on the same address and port;
  - files in `sites-available` that are not enabled;
  - parts of the configuration that could not be read (a missing include, a file that is too large).
- **Certificates:** the certificates in use, the one that expires first on top.

Keys: `↑↓` select, `/` search (name, address, backend, file; Enter keeps it, Esc clears it), `s` change the order (file, name, expiry), `r` read again, `?` help, `q` quit. The files are read again every 5 seconds and the selection stays on the same site.

## What ngxsee reads

The main file (or `nginx.conf` in the directory you give) and every file it includes, with globs such as `include sites-enabled/*;`, relative to the nginx prefix (the directory of the main file). It also lists the names in `sites-available` next to it. It reads the certificate files named by `ssl_certificate`, including a certificate set at `http` level that a server inherits. Nothing else is opened.

Limits keep a broken or hostile configuration from running away: 5 MiB per file, 2000 files, include depth 10.

## Limitations

- Linux only.
- It reads the files; it does not ask nginx. It does not know whether nginx is running, which configuration it loaded, or whether it accepts it. Use `nginx -t` for that.
- Paths with variables (`ssl_certificate /etc/ssl/$host.crt;`) are not followed.
- It does not check that a certificate chain is trusted, only the leaf: its dates and its names.
- Certificates and configuration are often readable only by root. Without `sudo` it says what it could not read.
- Certificates that nginx loads from somewhere else (`ssl_certificate data:...`, `ssl_certificate_cache`, a Kubernetes secret) are not seen.
- Configurations built from many `map`/`if`/`set` tricks can route in ways a static reading does not show. The backends it lists are the ones written in the file.

See [SECURITY.md](SECURITY.md) to report a problem.

## Verifying a download

`install.sh` checks the SHA256 of the archive against `checksums.txt` for you. For a manual download, `checksums.txt` is signed with cosign by the release workflow. Download `checksums.txt`, `checksums.txt.sigstore.json` and your file into one directory, then:

```sh
cosign verify-blob \
  --certificate-identity 'https://github.com/maksim-chmel/ngxsee/.github/workflows/release.yml@refs/tags/v0.1.0' \
  --certificate-oidc-issuer 'https://token.actions.githubusercontent.com' \
  --bundle checksums.txt.sigstore.json checksums.txt
sha256sum --check --ignore-missing checksums.txt
```

Use the tag of the release you downloaded in place of `v0.1.0`. `apt` does not check a `.deb` installed from a file, so this is the check that covers it.

## Development

```sh
make check
make cover
```

Tests use temporary configurations and generated certificates; they need no root and no nginx.

## See also

[wgsee](https://github.com/maksim-chmel/wgsee): the same idea for a WireGuard server.

## License

MIT
