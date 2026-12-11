# Changelog

## 0.1.0

First public version.

- A dashboard of the sites in an nginx configuration: names, ports, where the traffic goes, the certificate and the days it has left.
- Needs attention: certificates that expire (under 30 days) or have expired, cannot be read or do not cover the server name; two servers with the same name and port; ssl without a certificate; sites in `sites-available` that are not enabled; parts of the configuration that could not be read.
- nginx in Docker: `-d` / `--docker` (and `--container NAME`) pick the container from a list and find the configuration and the certificates from its mounts. If there is no nginx on this machine, ngxsee offers to do so. It runs only `docker ps` and `docker inspect`. `--map CONTAINER_PATH=HOST_PATH` does the same by hand. Files that exist only inside the image (such as `mime.types`) are a note, not a warning.
- `--status` and `--json` print one reading and exit.
- Search, sort, reload and a help screen (`?`).
- Releases: archives and a `.deb` for amd64 and arm64, with a signed `checksums.txt`.
