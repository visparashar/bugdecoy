#!/usr/bin/env bash
# Prints the version that the checked-out commit should be released as, or
# nothing when it needs no release. The reason goes to standard error.
#
#   scripts/next-version.sh
#
# 1. The newest version heading in CHANGELOG.md ("## v0.2.0"), when it is
#    higher than every released version. This is how the first release and
#    every minor or major version is chosen.
# 2. Otherwise the next patch version, when something users run has changed
#    since the last release. Tests, docs, examples and workflows don't count.
#
# It needs the full history and the tags (fetch-depth: 0 in GitHub Actions).
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."

# What users run: the command line tool and the GitHub Action.
shipped=(
  cmd internal go.mod go.sum action.yml
  ':(exclude,glob)**/*_test.go'
  ':(exclude,glob)**/testdata/**'
  ':(exclude)internal/engine/enginetest'
)

number='(0|[1-9][0-9]*)'
say() { echo "$*" >&2; }

# higher A B: is version A (1.2.3) higher than B?
higher() {
  local a1 a2 a3 b1 b2 b3
  IFS=. read -r a1 a2 a3 <<<"$1"
  IFS=. read -r b1 b2 b3 <<<"$2"
  if ((a1 != b1)); then ((a1 > b1)); return; fi
  if ((a2 != b2)); then ((a2 > b2)); return; fi
  ((a3 > b3))
}

# Pre-releases (v0.2.0-rc.1) are made by hand and don't count here.
last="$(git tag --list 'v*' --sort=-v:refname |
  sed -nE "s/^v($number\.$number\.$number)\$/\1/p" | sed -n 1p)"
heading="$(sed -nE "s/^## \[?v?($number\.$number\.$number)\]?([[:space:]].*)?\$/\1/p" CHANGELOG.md | sed -n 1p)"

if [[ -z "$last" ]]; then
  if [[ -z "$heading" ]]; then
    say "No release yet, and CHANGELOG.md has no version heading: nothing to release."
    exit 0
  fi
  say "First release, from the heading in CHANGELOG.md."
  echo "v$heading"
  exit 0
fi

if git merge-base --is-ancestor HEAD "v$last"; then
  say "v$last already contains this commit: nothing to release."
  exit 0
fi

if [[ -n "$heading" ]] && higher "$heading" "$last"; then
  say "CHANGELOG.md names v$heading, and the last release is v$last."
  echo "v$heading"
  exit 0
fi

changed="$(git diff --name-only "v$last" HEAD -- "${shipped[@]}")"
if [[ -z "$changed" ]]; then
  say "Nothing users run has changed since v$last: nothing to release."
  exit 0
fi
say "Changed since v$last:"
say "$changed"
IFS=. read -r major minor patch <<<"$last"
echo "v$major.$minor.$((patch + 1))"
