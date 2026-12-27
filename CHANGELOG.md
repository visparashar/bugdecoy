# Changelog

All notable changes are listed here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow
[Semantic Versioning](https://semver.org/).

A version heading such as `## v0.2.0` releases that version when it reaches
`main`, with the text under it as the release notes. Fixes go out as patch
versions before that; the releases page shows the commits in each one.

## v0.1.0

The first release.

- `run`, `verify`, `import`, `changed`, `engines` and `mcp` commands.
- Engines: PIT for Java and Kotlin (Maven and Gradle, no build changes),
  Gremlins for Go, mutmut 3 for Python, StrykerJS for JavaScript and
  TypeScript, cargo-mutants for Rust.
- Agent-ready Markdown report, JSON report and a re-check that compares
  mutants across runs without relying on line numbers.
- "No result" with a cause and a fix, and exit code 3, whenever an engine
  cannot run, instead of a misleading 0%.
- Java runs skip the methods a change did not touch, and Python runs select
  only the changed functions.
- Java runs rebuild from clean once when PIT stops because classes compiled
  on another branch are still in the build directory, and say that this
  deleted the build output.
- `--engine-arg` to pass options to one engine's tool; `verify` reuses them.
- MCP server over stdio with `mutation_check` and `mutation_verify` tools.
- `verify` passes only on proof: mutants that disappeared because the code was
  edited or removed, and mutants of an engine left out with `--engines`, fail
  the re-check.
- `.bugdecoy-accepted` lists mutants no test can catch, each with a reason, for
  review in the pull request.
- Changed files an engine skipped are reported as not checked, with exit code
  3: files outside mutmut's `source_paths`, and files outside any Go module, npm
  package or Cargo package.
- Rust runs cover every separate crate in a repository, every member of a
  workspace whose root is itself a package, and `-C` pointing at one member.
- Changes are found whatever `diff.mnemonicPrefix` and `diff.noprefix` are set to
  and whatever the files are called, including names with accents.
- Warnings for what mutants cannot show: deleted code, tests that got shorter,
  and mutants an engine skipped.
- Generated Go files are left out, and named in a warning.
- mutmut's `mutants/` folder no longer shows up in `git status`.
- `bugdecoy version` is right for builds made with `go install`.
- Cancelling a run on Linux and macOS stops the processes the engine started.
- GitHub Action, release configuration and a checksum-verified installer.
- Releases that start by themselves when the checks pass on `main`, or by hand
  from the Actions tab.
- Releases carry a signed record of where they were built, which
  `gh attestation verify` checks, and a list of contents (SBOM) for each
  archive. They are built with the newest Go.
- CodeQL, `govulncheck`, dependency review, workflow checks and OpenSSF
  Scorecard. Every GitHub Action is pinned to a commit.
- A one-page website, and the full reference in `docs/usage.md`.
- Dependabot, issue and pull request templates, security policy, governance
  and code of conduct.
