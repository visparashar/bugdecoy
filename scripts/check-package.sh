#!/usr/bin/env bash
# Installs the archives GoReleaser left in dist/ with install.sh, checksum
# check included, and runs the installed binary.
#
#   scripts/check-package.sh [version]     (the version the binary must report)
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."

bin="$(mktemp -d)"
trap 'rm -rf "$bin"' EXIT
CATCHCHECK_BASE_URL="file://$PWD/dist" CATCHCHECK_INSTALL="$bin" sh install.sh
reported="$("$bin"/* version)"
if [[ -n "${1:-}" && "${reported##* }" != "${1#v}" ]]; then
  echo "the binary reports '$reported', expected version ${1#v}" >&2
  exit 1
fi
