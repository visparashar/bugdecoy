#!/bin/sh
# Installs the latest catchcheck release binary.
#
#   curl -fsSL https://raw.githubusercontent.com/visparashar/catchcheck/main/install.sh | sh
#
# Environment:
#   CATCHCHECK_VERSION   a tag such as v0.1.0 (default: latest)
#   CATCHCHECK_INSTALL   target directory (default: /usr/local/bin if writable, else ~/.local/bin)
#   CATCHCHECK_REPO      GitHub repository (default: visparashar/catchcheck)
#   CATCHCHECK_BASE_URL  download base URL, overriding the GitHub release URL
set -eu

name=catchcheck
repo="${CATCHCHECK_REPO:-visparashar/$name}"
version="${CATCHCHECK_VERSION:-latest}"

fail() { echo "install: $*" >&2; exit 1; }

case "$(uname -s)" in
  Linux) os=linux ;;
  Darwin) os=darwin ;;
  *) fail "unsupported system $(uname -s); download a release from https://github.com/$repo/releases" ;;
esac
case "$(uname -m)" in
  x86_64 | amd64) arch=amd64 ;;
  arm64 | aarch64) arch=arm64 ;;
  *) fail "unsupported architecture $(uname -m)" ;;
esac

if [ -n "${CATCHCHECK_BASE_URL:-}" ]; then
  base="$CATCHCHECK_BASE_URL"
elif [ "$version" = latest ]; then
  base="https://github.com/$repo/releases/latest/download"
else
  base="https://github.com/$repo/releases/download/$version"
fi

if [ -n "${CATCHCHECK_INSTALL:-}" ]; then
  dest="$CATCHCHECK_INSTALL"
elif [ -w /usr/local/bin ]; then
  dest=/usr/local/bin
else
  dest="$HOME/.local/bin"
fi

archive="${name}_${os}_${arch}.tar.gz"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

echo "Downloading $archive from $base"
curl -fsSL "$base/$archive" -o "$tmp/$archive" || fail "download failed"
curl -fsSL "$base/checksums.txt" -o "$tmp/checksums.txt" || fail "checksum download failed"

expected="$(grep " $archive\$" "$tmp/checksums.txt" | cut -d' ' -f1)"
[ -n "$expected" ] || fail "no checksum for $archive"
if command -v sha256sum >/dev/null 2>&1; then
  actual="$(sha256sum "$tmp/$archive" | cut -d' ' -f1)"
else
  actual="$(shasum -a 256 "$tmp/$archive" | cut -d' ' -f1)"
fi
[ "$expected" = "$actual" ] || fail "checksum mismatch for $archive"

tar -xzf "$tmp/$archive" -C "$tmp" "$name"
mkdir -p "$dest"
install -m 0755 "$tmp/$name" "$dest/$name"
echo "Installed $("$dest/$name" version) to $dest/$name"
case ":$PATH:" in
  *":$dest:"*) ;;
  *) echo "Add $dest to your PATH to run $name." ;;
esac
