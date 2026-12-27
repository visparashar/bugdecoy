#!/usr/bin/env bash
# Runs one example end to end: a base commit, a change with a weak
# agent-written test, the check, the agent's stronger test, and the re-check.
#
#   scripts/demo.sh go|rust|python|typescript|java-maven|java-gradle
#
# The example is copied to a temporary git repository; nothing in this
# repository is modified. Set BUGDECOY to use an existing binary.
set -euo pipefail

example="${1:?usage: scripts/demo.sh <example>}"
repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
src="$repo_root/examples/$example"
[[ -d "$src/base" ]] || { echo "no such example: $example" >&2; exit 1; }

bin="${BUGDECOY:-}"
if [[ -z "$bin" ]]; then
  bin="$(mktemp -d)/bugdecoy"
  (cd "$repo_root" && go build -o "$bin" ./cmd/bugdecoy)
fi

work="$(mktemp -d)"
trap '[[ -n "${KEEP:-}" ]] || rm -rf "$work"' EXIT
cp -R "$src/base/." "$work/"
cd "$work"

# A throwaway identity, so the demo never uses or changes your git config.
git_demo() {
  GIT_AUTHOR_NAME=demo GIT_AUTHOR_EMAIL=demo@example.invalid \
  GIT_COMMITTER_NAME=demo GIT_COMMITTER_EMAIL=demo@example.invalid \
  git "$@"
}
git_demo init -q -b main
if [[ -f package.json ]]; then
  npm install --no-audit --no-fund --loglevel=error >/dev/null
fi
git_demo add -A
git_demo commit -q -m "base: existing code with its old tests"

cp -R "$src/change/." "$work/"
git_demo add -A
git_demo commit -q -m "feature: new code with an agent-written test"

echo "### 1. Check the change (weak agent-written test)"
echo
set +e
"$bin" run --base main~1 --quiet
echo
echo "### 2. The agent adds a real test, then re-checks"
echo
cp -R "$src/agent-fix/." "$work/"
"$bin" verify --quiet
code=$?
set -e
echo
echo "verify exit code: $code"
exit "$code"
