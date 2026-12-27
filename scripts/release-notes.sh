#!/usr/bin/env bash
# Prints what CHANGELOG.md says about a version, for its release page, or
# nothing when the version has no heading there (a patch release).
#
#   scripts/release-notes.sh v0.2.0
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."

awk -v want="${1#v}" '
  /^## / {
    version = $2
    gsub(/^\[?v?|\]$/, "", version)
    inside = (version == want)
    next
  }
  inside && (started || NF) { started = 1; print }
' CHANGELOG.md
