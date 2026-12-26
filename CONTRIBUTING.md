# Contributing

Thank you for helping. Everyone taking part follows the
[code of conduct](CODE_OF_CONDUCT.md). This file covers how to set up, what a change needs
before it can be merged, and how the tests are organised. For how the code
fits together, read [ARCHITECTURE.md](ARCHITECTURE.md) first.

## Set up

You need Go 1.24 or newer. Nothing else is needed for the unit tests.

```sh
make build       # ./catchcheck
make test        # unit and integration tests, with the race detector
make lint        # golangci-lint v2 with the repository's .golangci.yml
make fmt         # gofmt -s
```

The end-to-end demos and the self-check also need the engines:

| For | Install |
| --- | --- |
| Go demo, `make self-check` | `go install github.com/go-gremlins/gremlins/cmd/gremlins@latest` |
| Java demos | JDK 17+, Maven 3.9+, Gradle 8+ |
| Python demo | Python 3.10+, `pip install mutmut pytest` |
| TypeScript demo | Node.js 20+ (the demo installs its own packages) |
| Rust demo | Rust stable, `cargo install --locked cargo-mutants` |

```sh
make demo                    # every example
scripts/demo.sh go           # one example; KEEP=1 keeps the temporary repository
make self-check              # mutation-test this repository with itself
```

## What a change needs

- **Tests.** Every behaviour change comes with a test that fails without it.
  Adapter changes are tested against a report recorded from the real tool
  (see below), not against a hand-written guess of its format.
- **Green checks.** `make test` and `make lint` pass. CI also runs every demo
  on Linux and the unit tests on macOS.
- **No regression in the self-check.** If you add code, run `make self-check`
  and add tests for any new escaped mutant that is not equivalent. Say in the
  pull request which escaped mutants you left and why.
- **Honest output.** A result the tool cannot trust is an engine failure with
  a reason and a fix, never a score. Keep it that way.
- **Docs.** Update the README and ARCHITECTURE.md when behaviour, flags or
  supported setups change, and add a line to CHANGELOG.md.

Keep pull requests small and focused. Write commit messages that say what
changed and why, in the imperative ("Scope mutmut runs to changed functions").

## How the tests are organised

| Where | What |
| --- | --- |
| `internal/*/..._test.go` | Unit tests next to the code they test. |
| `internal/engines/*/testdata/` | Reports recorded from real runs of each tool on the examples. `Parse` is tested against these. |
| `internal/engine/enginetest` | A fake executor that records commands and writes recorded reports where the tool would, plus helpers for temporary git repositories. |
| `internal/report/testdata/*.golden` | The exact Markdown the agent reads. Run `go test ./internal/report -update` after an intended wording change and review the diff. |
| `docs/demo.svg` | The README animation, written by `python3 scripts/demo_svg.py > docs/demo.svg`. |
| `examples/<language>/` | `base/`, `change/` (new code with a weak test) and `agent-fix/` (a real test). `scripts/demo.sh` runs them end to end. |

### Recording a new tool report

When a tool's output format changes, or you add an adapter:

1. Run the tool on the matching example (`KEEP=1 scripts/demo.sh <language>`
   prints the temporary directory).
2. Copy the report it wrote into the adapter's `testdata/`.
3. Update the `Parse` test to match what the tool really reported.

## Adding a language

Follow "Adding a language" in [ARCHITECTURE.md](ARCHITECTURE.md). In short:
an adapter in `internal/engines/<name>/`, registered in `engines.All`, tested
against a recorded report, with an example and a demo that shows escaped
mutants and then a passing re-check.

## Releasing

Releases happen by themselves. When every CI job has passed on `main`,
`scripts/next-version.sh` decides whether the commit is a release:

| What was merged | What is released |
| --- | --- |
| A new version heading at the top of CHANGELOG.md, such as `## v0.2.0` | That version. Name the first release and every minor or major version this way. |
| A change to the command line tool or the GitHub Action (`cmd/`, `internal/`, `go.mod`, `action.yml`) | The next patch version. |
| Only tests, docs, examples, scripts or workflows | Nothing. |

Before the first version heading, nothing is released. The "next-version" job
in a pull request's CI run says what merging it would release.

The Release workflow then builds the binaries, tries the installer on them,
pushes the tag, publishes the release and moves the major tag (`v0`) that the
GitHub Action uses. If it fails, fix the cause or use **Re-run failed jobs**;
it continues where it stopped.

To release by hand, including pre-releases such as `v0.2.0-rc.1`, use
**Actions > Release > Run workflow** on `main` and type the version.

## Reporting problems

Please include the command, the tool's version (`catchcheck version`), the
engine's version, and `.catchcheck/report.md` or the "Engine problems" part of
it. If the problem is on a public repository, the commit and base you ran on
help most.

## Licence

By contributing you agree that your contribution is licensed under the
Apache License 2.0, the licence of this project.
