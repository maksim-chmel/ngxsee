# Changelog

## 0.1.0

First public version.

- A dashboard of the sites in an nginx configuration: names, ports, where the traffic goes, the certificate and the days it has left.
- Needs attention: certificates that expire (under 30 days) or have expired, cannot be read or do not cover the server name; two servers with the same name and port; ssl without a certificate; sites in `sites-available` that are not enabled; parts of the configuration that could not be read.
- `--status` and `--json` print one reading and exit.
- Search, sort, reload and a help screen (`?`).
- Releases: archives and a `.deb` for amd64 and arm64, with a signed `checksums.txt`.
