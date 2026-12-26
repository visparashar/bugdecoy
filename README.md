# catchcheck

[![CI](https://github.com/visparashar/catchcheck/actions/workflows/ci.yml/badge.svg)](https://github.com/visparashar/catchcheck/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/visparashar/catchcheck)](https://github.com/visparashar/catchcheck/releases)
[![Go Reference](https://pkg.go.dev/badge/github.com/visparashar/catchcheck.svg)](https://pkg.go.dev/github.com/visparashar/catchcheck)
[![License](https://img.shields.io/badge/license-Apache%202.0-blue)](LICENSE)

**Coverage tells you your code ran. This tells you your tests would catch a bug.**

`catchcheck` runs mutation testing on only the lines a change touched, hands the
mutants your tests missed back to your coding agent as concrete tasks, and
re-checks after the agent adds tests. Java, Kotlin, Go, Python, JavaScript,
TypeScript and Rust, through each language's established mutation engine.

![catchcheck finds four mutants the tests missed; after the coding agent adds a real test, verify passes](docs/demo.svg)

## Why

Coding agents write code and the tests for it. Those tests often call the code
without checking what it does:

```java
@Test
void totalIsPositive() {
    assertTrue(new PriceCalculator().total(12, 5.0) > 0);   // passes, 100% line coverage
}
```

Line coverage is 100%. Yet if `quantity >= 10` became `quantity > 10`, or the
discount `* 0.9` became `/ 0.9`, this test would still pass. Mutation testing
makes exactly those small changes and runs your tests against each one. A
change the tests do not notice is a bug they would not notice either.

Mutation testing tools have existed for years, but run on a whole project
they take hours and produce reports written for people. `catchcheck` closes the
loop for the way code is written now:

1. **Only the change.** It mutates the lines your branch changed (committed or
   not), so a pull request takes seconds to minutes.
2. **A task list, not a dashboard.** Each escaped mutant becomes a short item:
   the line, the change, why the tests missed it, and the kind of test that
   would catch it.
3. **Proof, not opinion.** `catchcheck verify` re-runs the same mutants after the
   agent adds tests. A test either fails on a mutant or it does not.

## What it looks like

```console
$ catchcheck run
4 of 5 mutants on the changed lines escaped the tests
Score on changed lines: 20% (1 of 5 detected)
  src/main/java/com/example/pricing/PriceCalculator.java:16  Replaced double multiplication with division
  src/main/java/com/example/pricing/PriceCalculator.java:17  changed conditional boundary
  src/main/java/com/example/pricing/PriceCalculator.java:17  negated conditional
  src/main/java/com/example/pricing/PriceCalculator.java:18  Replaced double multiplication with division

Agent-ready report: .catchcheck/report.md
After adding tests, run: catchcheck verify
```

Each item in `.catchcheck/report.md` reads like this:

```markdown
### 2. `src/main/java/com/example/pricing/PriceCalculator.java:17` (survived)

- **Code:** `if (quantity >= 10) {`
- **Change:** changed conditional boundary
- **In:** `PriceCalculator.total`
- **Why the tests missed it:** 1 test ran this line and still passed with the change in place: `PriceCalculatorTest.totalIsPositive()`.
- **Test to add:** Add a test at the exact boundary of this comparison: for `x >= 10`, call it with 9, 10 and 11 and assert the result of each.
```

After the agent writes a real test:

```console
$ catchcheck verify
Re-check passed: 4 of 4 escaped mutants are now caught
Now caught: 4, still escaping: 0, newly escaping: 0, no longer present: 0
```

The full output for every language is in [docs/demo-output](docs/demo-output).

## Supported languages

| Language | Engine | How the run is scoped | Setup your project needs |
| --- | --- | --- | --- |
| Java, Kotlin (Maven) | [PIT](https://pitest.org) | changed methods (Java) or classes (Kotlin), then changed lines | none: the JUnit 5 plugin is added on the command line |
| Java, Kotlin (Gradle) | [PIT](https://pitest.org) via gradle-pitest-plugin | changed methods (Java) or classes (Kotlin), then changed lines | none: the plugin is applied by a temporary init script |
| Go | [Gremlins](https://github.com/go-gremlins/gremlins) | changed lines (native `--diff`) | `gremlins` on `PATH` |
| Python | [mutmut](https://github.com/boxed/mutmut) 3 | changed functions, then changed lines | `mutmut` and `pytest` installed; `[tool.mutmut]` if your code is not in `src/` or a top-level package |
| JavaScript, TypeScript | [StrykerJS](https://stryker-mutator.io) | changed line ranges (native `--mutate file:a-b`) | `@stryker-mutator/core` and your runner plugin as dev dependencies |
| Rust | [cargo-mutants](https://mutants.rs) | changed lines (native `--in-diff`) | `cargo install cargo-mutants` |

Your build files are never edited. For Java, if PIT stops because classes
compiled on another branch are still in the build output, catchcheck runs
the build once more from clean, which deletes `target/` (Maven) or `build/`
(Gradle) as `mvn clean` or `gradle clean` would, and says so in its output
and the report. Several languages in one repository work:
every engine whose files changed runs, and their results are merged.

## Install

Any of these:

```sh
# Go toolchain
go install github.com/visparashar/catchcheck/cmd/catchcheck@latest

# Prebuilt binary (Linux, macOS), checksum-verified
curl -fsSL https://raw.githubusercontent.com/visparashar/catchcheck/main/install.sh | sh
```

Windows binaries are published on the releases page. The binary has no
runtime dependencies; each language needs its own engine, as listed above.
`catchcheck engines` shows which engines it can find.

## Use

```sh
catchcheck run                  # compare with origin/main (or --base <ref>) and save a baseline
catchcheck verify               # re-run the same mutants and compare with the baseline
catchcheck changed              # show the changed lines and which engine owns each file
catchcheck run --format json    # machine-readable output; markdown prints the agent report
catchcheck run --engines java   # limit to some engines (java, go, python, js, rust)
catchcheck run --engine-arg pit=-Dthreads=4   # pass an option to one engine's tool
```

`run` defaults to comparing with `$GITHUB_BASE_REF` in GitHub Actions, then
`origin/main`, `origin/master`, `main` or `master`. Use `--base HEAD` to check
only uncommitted changes.

`--engine-arg ENGINE=ARGUMENT` (repeatable) adds an argument to that
engine's own command, for example
`--engine-arg pit=-DexcludedTestClasses=com.example.FlakyTest` or
`--engine-arg rust=--jobs=2`. `verify` reuses the arguments of the run it
compares with.

### Exit codes

| Code | Meaning |
| --- | --- |
| 0 | Done. With `run`, escaped mutants do not fail unless `--fail-on-escaped` is set. |
| 1 | Usage error or the tool itself failed. |
| 2 | Mutants escaped (`run --fail-on-escaped`), or `verify` did not pass. |
| 3 | An engine could not run, or could not check every changed file, so the result is incomplete. |

### What `verify` counts as a pass

Every mutant that escaped must now be caught by a test, and no new one may
escape. A mutant that has merely disappeared, because its code was edited,
reverted or deleted, fails the re-check: nothing shows that a test would have
caught it. If the code was meant to change, `catchcheck run` checks the new
code and starts from there. Mutants of an engine left out with `--engines`
count as not re-checked.

### Mutants no test can catch

Some mutants do not change what the code does, so no test can catch them
(*equivalent mutants*). List them in `.catchcheck-accepted` at the project
root and commit it. Each line is the mutant's key from the report and the
reason:

```text
# Reviewed like code: each line is an exception to the check.
3f2a9c41d07e  the third clause already rules out Object.prototype
```

Accepted mutants no longer fail `run --fail-on-escaped` or `verify` and are left
out of the score, but every report still lists them with their reasons. An agent
may propose a line; review it in the pull request like any other change.

### Warnings

Mutants are made from code that exists, so some changes cannot show up as an
escaped mutant. `run` and `verify` name them in a warning, without changing the
exit code:

- production code that was deleted, such as a removed check,
- test files with fewer lines of code than before,
- generated Go files, which are left out,
- mutants on the changed lines that an engine chose to skip.

### A score you can trust

If an engine cannot run (it is not installed, the tests fail without any
mutation, the build breaks), you get **"No result"** with the cause, the fix
and the end of the log, and exit code 3. You never get a 0% that really means
"nothing ran". The same goes for a changed file the engine skipped, such as
Python code outside mutmut's `source_paths`: the report names it instead of
letting it pass for clean.

## With a coding agent

Add this to your `CLAUDE.md`, `AGENTS.md` or equivalent:

```markdown
After changing code and its tests, run `catchcheck run`. For every item in
`.catchcheck/report.md`, add or strengthen a test that fails on the described
change. Do not change production code to make an item disappear and do not
weaken existing tests. If no test can catch a change, add its key and the
reason to `.catchcheck-accepted` and tell me. Then run `catchcheck verify` and
repeat until it passes.
```

Or give the agent the tools directly over the Model Context Protocol. For
Claude Code:

```sh
claude mcp add catchcheck -- catchcheck mcp
```

Any MCP client can run `catchcheck mcp` as a stdio server. It offers two tools:
`mutation_check` (with optional `base` and `engines`) and `mutation_verify`.

## In CI

```yaml
# .github/workflows/mutation.yml
on: pull_request
jobs:
  mutation:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
        with:
          fetch-depth: 0          # the base branch must be available
      - uses: actions/setup-java@v4
        with: { distribution: temurin, java-version: "21" }
      - uses: visparashar/catchcheck@v0
        with:
          fail-on-escaped: "true"
```

The report is written to the job summary. See
[examples/github-workflow.yml](examples/github-workflow.yml) for a version
that also posts it as a pull request comment and sets up each language.

## How it differs

| | Scope | Mutants | Agent hand-off | Re-check | Languages |
| --- | --- | --- | --- | --- | --- |
| PIT, Stryker, mutmut, … on their own | whole project (some can narrow it) | real engine | report for people | run again and compare by hand | one each |
| [Mutahunter](https://github.com/codeintegrity-ai/mutahunter) | no diff mode documented | generated by an LLM | not documented | not documented | many ("language agnostic") |
| [MutantGate](https://github.com/luckystore1/mutantgate) | changed lines | Stryker | yes (MCP; fix prompts in a paid tier) | rescan | JS, TS |
| [Chaos-MCP](https://github.com/AraneaDev/Chaos-MCP) | changed lines | Stryker, cosmic-ray, cargo-mutants, Infection | yes (MCP) | yes | JS, TS, Python, Rust, PHP |
| [brakecheck](https://github.com/btsouth/brakecheck) | changed lines | its own Tree-sitter mutator | MCP, Claude Code hook | implied | JS, TS, Python, Go, Rust |
| **catchcheck** | changed lines | real engine per language | Markdown report, JSON, MCP | `verify`, matched by stable keys | Java, Kotlin, Go, Python, JS, TS, Rust |

What `catchcheck` adds over those: Java and Kotlin with Maven and Gradle and no
build changes, Go through Gremlins, one static binary, and a re-check that
recognises the same mutant after lines move.

Mutahunter takes a different approach: an LLM writes the mutants. That can
produce more realistic bugs, but the mutants vary between runs and each run
costs API calls. `catchcheck` uses deterministic engines, so the same code gives
the same mutants, and `verify` can prove that a specific mutant is now killed.

## Does it work on real projects?

See [VALIDATION.md](VALIDATION.md): runs on real commits of well-known
open-source projects in each language, with time taken, mutant counts, scores
and every problem found. The tool also checks itself: [its own tests are
mutation-tested by it](VALIDATION.md#the-tool-on-itself).

## Limitations

- Mutation testing needs a green test suite. If tests fail without any
  mutation, the engine reports that and `catchcheck` shows it as a failed engine.
- Java is scoped by method and Python by function before the line filter,
  falling back to the whole class or module when a file cannot be
  understood. Kotlin is scoped by class, so a one-line change in a large
  Kotlin class still pays for that class's mutants.
- mutmut runs the tests inside its own process. Projects whose tests
  depend on process-wide state can fail its clean run, and Click cannot be
  checked this way because mutmut itself uses Click (see VALIDATION.md).
- Gremlins has a small set of mutation operators; some Go changes produce no
  mutants at all, which the report says plainly.
- An *equivalent mutant* changes the code without changing its behaviour, so
  no test can kill it. Engines avoid most of them; accept the rest
  [with a reason](#mutants-no-test-can-catch).
- Deleted code and shorter tests only give a [warning](#warnings), based on
  counting lines. A test weakened without getting shorter gives none.
- The GitHub Action installs the newest Go and leaves it on the `PATH` for the
  steps after it, because Gremlins needs a recent release.
- Windows is untested. Cancelling a run there stops the engine but not the
  processes the engine started.

## Development

```sh
make test        # unit and integration tests
make lint        # golangci-lint
make demo        # every example end to end (needs the toolchains)
make self-check  # mutation-test this tool with itself (needs gremlins)
```

See [ARCHITECTURE.md](ARCHITECTURE.md) for how the code is organised and how to
add a language, and [CONTRIBUTING.md](CONTRIBUTING.md) for how to contribute.

## Roadmap

- Run the test suite on Windows in CI; Windows binaries are built but untested.
- Scope Kotlin runs by function, as Java and Python already are.
- More engines, if people ask for them: Infection for PHP, Stryker.NET for C#.

Ideas and votes are welcome as issues.

## Community

- [CONTRIBUTING.md](CONTRIBUTING.md): how to build, test and send a change.
- [SUPPORT.md](SUPPORT.md): where to ask for help.
- [SECURITY.md](SECURITY.md): how to report a security problem privately.
- [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md): the Contributor Covenant 2.1.

## License

[Apache License 2.0](LICENSE).
