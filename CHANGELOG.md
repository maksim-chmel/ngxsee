# Changelog

## 0.1.1

- go.mod: removed replace directives, so `go install github.com/see-tools/ngxsee@latest` works.

## 0.1.0

First public version.

- A dashboard of the sites in an nginx configuration: names, ports, where the traffic goes, the certificate and the days it has left.
- Needs attention: certificates that expire (under 30 days) or have expired, cannot be read or do not cover the server name; two servers with the same name and port; ssl without a certificate; sites in `sites-available` that are not enabled; parts of the configuration that could not be read.
- nginx in Docker: `-d` / `--docker` (and `--container NAME`) pick the container from a list and find the configuration and the certificates from its mounts. If there is no nginx on this machine, ngxsee offers to do so. It runs only `docker ps` and `docker inspect`. `--map CONTAINER_PATH=HOST_PATH` does the same by hand. Files that exist only inside the image (such as `mime.types`) are a note, not a warning.
- `--status` and `--json` print one reading and exit. `--check` does the same and sets the exit status for scripts and cron: 0 no warnings, 1 warnings, 2 the configuration could not be read.
- The logs of a site (`access_log`, `error_log`, also those of its locations and the inherited ones) in the details, and a warning when the directory of a log does not exist. Only the existence of the file and its directory is looked at; a log is never opened.
- `a` in the dashboard lists only the sites that a line of "needs attention" is about.
- Search, sort, reload and a help screen (`?`).
- Releases: archives and a `.deb` for amd64 and arm64 (the `.deb` has the man page, `man ngxsee`), an SBOM for each archive, and a signed `checksums.txt` that lists them all.
- The repository checks its own dependencies and code: Dependabot for Go modules and GitHub Actions, CodeQL.
