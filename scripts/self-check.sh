#!/usr/bin/env bash
# Mutation-tests this tool's own Go code with the tool itself. The code is
# copied into a temporary repository whose base commit is empty, so every
# line counts as changed and the whole code base is checked.
#
#   scripts/self-check.sh        (needs gremlins on PATH)
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
bin="${BUGDECOY:-}"
if [[ -z "$bin" ]]; then
  bin="$(mktemp -d)/bugdecoy"
  (cd "$repo_root" && go build -o "$bin" ./cmd/bugdecoy)
fi

work="$(mktemp -d)"
trap '[[ -n "${KEEP:-}" ]] || rm -rf "$work"' EXIT
cp -R "$repo_root/go.mod" "$repo_root/cmd" "$repo_root/internal" "$work/"
cd "$work"
git_demo() {
  GIT_AUTHOR_NAME=self-check GIT_AUTHOR_EMAIL=self-check@example.invalid \
  GIT_COMMITTER_NAME=self-check GIT_COMMITTER_EMAIL=self-check@example.invalid \
  git "$@"
}
git_demo init -q -b main
git_demo commit -q --allow-empty -m "empty base"
git_demo add -A
git_demo commit -q -m "the code base"
"$bin" run --base main~1 --engines go --quiet
cp .bugdecoy/report.md "$repo_root/self-check-report.md"
echo "Full report: self-check-report.md"
