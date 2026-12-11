# Security

ngxsee reads nginx configuration and certificate files, often as root (to read
certificates that only root may read). Please report security problems privately.

## Reporting a vulnerability

Use GitHub's private reporting: open the repository's **Security** tab and
choose **Report a vulnerability**. Please do not open a public issue for it.

Include the version (`ngxsee --version`), how you run it, and the steps to
reproduce. Do not send private keys.

## What ngxsee does and does not do

- It only reads files. It writes nothing and has no option that would. A test
  compares the files before and after.
- It does not run nginx, and makes no network connections. Without `--docker`
  it starts no program at all. With `--docker` it runs `docker ps` and
  `docker inspect` (both only read), looking for `docker` only in the system
  directories. A test checks that `os/exec` is imported only by
  `internal/docker`, that nothing else is run there, and that nothing imports
  `net/http`.
- It reads certificate files (`ssl_certificate`), never the private keys
  (`ssl_certificate_key`).
- Text from configuration files and certificates is cleaned of control
  characters before it is drawn.
- Reading is limited: 5 MiB per file, 2000 files, include depth 10, so a
  broken or hostile configuration cannot make it run away.
- It does not know whether nginx accepts the configuration. `nginx -t` decides that.
