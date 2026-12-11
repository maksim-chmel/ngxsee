#!/bin/sh
# Installs the latest ngxsee release for this machine.
#   curl -fsSL https://raw.githubusercontent.com/maksim-chmel/ngxsee/main/install.sh | sh
set -eu

REPO="${NGXSEE_REPO:-maksim-chmel/ngxsee}"
BIN_DIR="${BIN_DIR:-/usr/local/bin}"

# Everything is inside a function that is called on the last line: if the
# download of this script is cut off, nothing runs.
main() {
  case "$(uname -s)" in
    Linux) os=linux ;;
    *) echo "ngxsee supports Linux only" >&2; exit 1 ;;
  esac
  case "$(uname -m)" in
    x86_64|amd64)  arch=amd64 ;;
    aarch64|arm64) arch=arm64 ;;
    *) echo "unsupported architecture: $(uname -m)" >&2; exit 1 ;;
  esac

  base="https://github.com/${REPO}/releases/latest/download"
  file="ngxsee_${os}_${arch}.tar.gz"
  tmp="$(mktemp -d)"
  trap 'rm -rf "$tmp"' EXIT

  echo "Downloading ${base}/${file}"
  curl -fsSL -o "$tmp/$file" "$base/$file"
  curl -fsSL -o "$tmp/checksums.txt" "$base/checksums.txt"
  sum="sha256sum"
  command -v sha256sum >/dev/null 2>&1 || sum="shasum -a 256"
  (cd "$tmp" && grep " $file\$" checksums.txt | $sum -c -) || { echo "checksum mismatch" >&2; exit 1; }
  tar -xzf "$tmp/$file" -C "$tmp" ngxsee

  if [ -w "$BIN_DIR" ]; then
    install -m 755 "$tmp/ngxsee" "$BIN_DIR/ngxsee"
  elif command -v sudo >/dev/null 2>&1; then
    sudo install -m 755 "$tmp/ngxsee" "$BIN_DIR/ngxsee"
  else
    echo "cannot write to $BIN_DIR and sudo is not installed: run as root or set BIN_DIR" >&2
    exit 1
  fi

  echo "Installed to ${BIN_DIR}/ngxsee. Run: ngxsee"
}

main "$@"
