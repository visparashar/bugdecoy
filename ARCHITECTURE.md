# Architecture

This document is the map of the code: what each part does, how a run flows
through it, and how to add a language. Read it before changing anything
non-trivial.

## The idea in one paragraph

Mutation testing makes small, deliberate bugs ("mutants") in the code and runs
the tests against each one. If a test fails, the mutant is *killed* and the
tests demonstrably check that behaviour. If every test still passes, the
mutant *escaped*: the tests run that code without checking it. This tool does
three things that plain mutation testing does not:

1. **Scope:** it mutates only the lines a change touched, so a pull request is
   checked in seconds or minutes instead of hours.
2. **Hand-off:** it turns each escaped mutant into a short, specific task a
   coding agent can act on (file, line, the change, why the tests missed it,
   and the kind of test that would catch it).
3. **Re-check:** after the agent adds tests, it re-runs the same mutants and
   compares, so "the tests are now good enough" is decided by test results,
   not by anyone's opinion.

It does not implement mutation testing itself. Each language already has a
mature, trusted engine; the tool drives that engine and normalises its output.

## Big picture

```text
                    ┌──────────────────────────────────────────────┐
   git diff ───────▶│ diffscope      changed lines per file         │
                    └───────────────┬──────────────────────────────┘
                                    │ Scope
                    ┌───────────────▼──────────────────────────────┐
                    │ loop           for each engine that owns      │
                    │                changed files:                 │
                    │                  engine.Run(Request)          │──▶ PIT, Gremlins,
                    │                keep mutants on changed lines  │    mutmut, StrykerJS,
                    │                add source line, kind, hint    │◀── cargo-mutants
                    │                write report + baseline        │
                    └───────────────┬──────────────────────────────┘
                                    │ mutant.Report
          ┌─────────────────────────┼─────────────────────────┐
          ▼                         ▼                         ▼
   report (Markdown)        report.json / baseline     verify: re-run and
   for agents and people    for machines               mutant.Compare
          │                                                   │
          └──────────────▶ cli (terminal, CI)  ◀──────────────┘
                           mcp (coding agents)
```

## Packages

| Package | Responsibility | Depends on |
| --- | --- | --- |
| `cmd/catchcheck` | `main`: signal handling, calls `cli.Main` | cli |
| `internal/meta` | The tool's name and version. The only place the name lives in Go code. | – |
| `internal/mutant` | The language-neutral schema: `Mutant`, `Status`, `Kind`, `Report`, `Verification`, `Compare`, and the classification of mutations into kinds | – |
| `internal/diffscope` | Turns `git diff` (committed, staged, unstaged and untracked) into changed lines per file; builds patches for engines that read one | – |
| `internal/engine` | The adapter contract (`Engine`, `Request`, `Executor`, `Failure`) and helpers shared by adapters | diffscope, mutant |
| `internal/engines/*` | One adapter per tool: `pit`, `gremlins`, `mutmut`, `stryker`, `cargomutants`. `engines.All` is the registry. | engine |
| `internal/report` | Renders Markdown for agents and people, and the per-kind test hints | mutant, meta |
| `internal/loop` | Orchestrates a run and a re-check; owns the state directory | diffscope, engine, report |
| `internal/cli` | Commands, flags, exit codes, base branch detection | everything above |
| `internal/mcp` | The same run and re-check as MCP tools over stdio | loop, report |

Dependencies point one way: `cli`/`mcp` → `loop` → `engine`/`report` →
`mutant`/`diffscope`. Adapters never import each other or the core's
orchestration.

## A run, step by step

1. **Base.** `cli.ResolveBase` picks the ref: `--base`, else
   `origin/$GITHUB_BASE_REF` on GitHub Actions, else `origin/main`,
   `origin/master`, `main`, `master`.
2. **Scope.** `diffscope.Compute` takes `git merge-base <base> HEAD` and diffs
   it against the *working tree* with `-U0`, so uncommitted edits by an agent
   count too. Untracked files count as wholly changed. The result is
   `Scope.Files: path → set of line numbers`.
3. **Ownership.** Each adapter's `Owns(path)` claims production files of its
   language. Test files are never claimed: mutating tests is not the point.
4. **Engine runs.** For each adapter with claimed files, the loop gives it a
   private work directory and calls `Run`. An adapter scopes its tool as
   tightly as the tool allows (see the table below) and returns every mutant
   the tool reported.
5. **Filtering and enrichment.** The loop keeps only mutants on changed lines,
   fills in the original source line, classifies the mutation into a `Kind`,
   and attaches the hint for that kind. It then gives each mutant a stable
   `Key` and computes the `Summary`.
6. **Output.** `report.json`, `report.md` and `baseline.json` go into
   `.catchcheck/`, which contains a `.gitignore` of `*` so the reports never show
   up in the next diff or in a commit.

`verify` repeats steps 2 to 5 with the baseline's merge base and then calls
`mutant.Compare(baseline, current)`.

### What passes a re-check

Only proof passes. `Compare` sorts every mutant that escaped in the baseline
into one of these, and `Passed` needs the last three, and the list of newly
escaping mutants, to be empty:

| Group | Meaning |
| --- | --- |
| `NowKilled` | a test catches it now |
| `Accepted` | listed in `.catchcheck-accepted` with a reason |
| `StillEscaped` | it still escapes, or the engine could not judge it |
| `Gone` | it no longer exists, which is what reverting or hiding the code looks like too |
| `NotChecked` | its engine failed or was left out with `--engines` |

`.catchcheck-accepted` is read by `loop.Accept` and lives outside the state
directory because it is meant to be committed and reviewed. It refers to
mutants by `Key`, so an entry stops applying when the code it was about changes.

### How each engine is scoped

| Language | Engine | Scoping | What the core adds |
| --- | --- | --- | --- |
| Java, Kotlin | PIT via Maven or Gradle | class level: `pkg.Foo*` for each changed `Foo.java`; for Java, the methods with no changed line (and their lambdas) are passed to `excludedMethods`, found by a small brace-matching scanner in `pit/methods.go` | line filter; JUnit 5 plugin added on the command line for Maven; PIT plugin applied by an init script for Gradle, so no build file is edited |
| Go | Gremlins | native: `--diff <merge-base>` | – |
| Python | mutmut 3 | function level: `pkg.mod.x_f__mutmut_*` (or `xǁClassǁf`) for each function holding a changed line, the whole module (`pkg.mod.x*`) when a change is outside any function | line filter using mutmut's recorded source spans |
| JavaScript, TypeScript | StrykerJS | native: `--mutate file:start-end` per changed range | picks the installed test-runner plugin when the project has no Stryker config |
| Rust | cargo-mutants | native: `--in-diff <patch>`, once per Cargo workspace (asked from `cargo locate-project`), with paths relative to that workspace | – |

## The schema

`internal/mutant` is the contract between adapters and everything else.

- **`Status`** is normalised: `killed`, `survived`, `no_coverage`, `timeout`,
  `not_viable`, `error`, `skipped`. *Escaped* means survived or no coverage.
  *Detected* means killed or timeout (a mutant that makes the tests hang
  is noticed, which is how PIT and Stryker count it too). Not viable, error and
  skipped are excluded from the score.
- **`Kind`** groups mutations across engines (boundary, condition, logical,
  arithmetic, increment, return, removed, literal, assignment, other). The
  hint text depends only on the kind, so every language gets the same advice.
- **`Key`** identifies a mutant across runs *without the line number*: it
  hashes the engine, file, function, mutator, description and the normalised
  code before and after. Adding a comment above a function therefore does not
  make its mutants look new. Identical mutants on identical lines are numbered
  in line order.

### Why there is never a misleading 0%

If an engine cannot run (tool missing, tests failing without mutation,
build error), its adapter returns an `engine.Failure`. The loop records it in
`Report.Engines`, the score becomes "n/a" or "partial", the report has an
"Engine problems" section with the cause, the fix and the log tail, and the
CLI exits with code 3. A setup problem is never presented as "your tests
caught nothing".

The opposite mistake is worse: a file nobody looked at that passes for clean.
When an engine checked some files but not others, its adapter returns the
mutants it has together with a `Failure` that names the rest in `Files`. The
headline then says that some files were not checked, and the exit code is 3.

Deleted code, shrunken tests, generated Go files and skipped mutants are not
failures, but no mutant speaks for them. `internal/loop/warnings.go` puts them
in `Report.Warnings`, which every output shows. They never change the exit code.

## Adding a language

1. **Pick the engine.** Prefer a maintained tool with a machine-readable
   report and, ideally, native line or diff scoping.
2. **Create `internal/engines/<name>/`** with a type implementing
   `engine.Engine`:
   - `Name`, `Language`, `Tool`: identity strings.
   - `Owns(path)`: production source files only. Exclude tests, generated
     code, vendored code and build output.
   - `Run(ctx, req)`: find the tool with `req.Exec.LookPath`, build one
     `engine.Command` per module or package, scope it as tightly as the tool
     allows using `req.Scope`, append `req.Args` (the user's `--engine-arg`
     values) to the command that runs the mutations, run it with
     `req.Exec.Run`, and parse the report.
     Return an `*engine.Failure` with a one-sentence reason, a concrete hint
     and `engine.Tail(output, 30)` whenever the result cannot be trusted. Find
     out what the tool does with a file it skips, and return those files in
     `Failure.Files` next to the mutants of the others.
   - Optionally `Import(root, path)` (`engine.Importer`), so users can feed in
     a report from their own tool run.
3. **Map the tool's output** in an exported `Parse` function: paths relative
   to the project root (use `engine.Join` for module prefixes), 1-based lines,
   a normalised `Status`, the mutator name, a human description, and the
   covering and killing tests when the tool reports them. Set `Kind` when the
   adapter knows better than `mutant.Classify` (Stryker does, for operators).
4. **Register it** in `internal/engines/engines.go` (`All` and the language
   aliases in `Select`).
5. **Test it** the way the existing adapters are tested:
   - record a real report from the tool into `testdata/` and test `Parse`
     against it;
   - test `Run` with `enginetest.Exec`, a fake executor that writes the
     recorded report where the tool would and lets you assert the exact
     command line;
   - test every failure path (tool missing, non-zero exit, no report).
6. **Add an example** under `examples/<language>/` with `base/`, `change/`
   (new code plus a weak test) and `agent-fix/` (a real test), and add it to
   the `examples` job in `.github/workflows/ci.yml`. `scripts/demo.sh` must
   show escaped mutants first and a passing re-check after the fix.
7. **Document it** in the language table of the README and in the scoping
   table above.

## Design decisions

- **Go for the core.** It compiles to one static binary for Linux, macOS and
  Windows, starts instantly and needs no runtime, so a Java, Python or Rust
  project can use the tool without adopting another ecosystem. It has no
  dependencies outside the standard library.
- **Wrap real engines, never generate mutants with an LLM.** Whether a mutant
  was killed is a deterministic fact from running the tests. Mature engines
  bring years of work on equivalent-mutant avoidance, speed and language
  details that would be expensive and risky to redo.
- **Scope in the engine when possible, filter in the core always.** Native
  scoping saves time; the core's line filter guarantees the same semantics
  for every engine, including those that can only scope by class or module.
- **Diff against the working tree.** The same command works in CI and while an
  agent is still editing, without committing first.
- **Cancelling stops everything.** Mutation tools start test runners, so on
  Unix `OSExecutor` puts each tool in a process group of its own and stops the
  whole group.
- **The build is never modified.** Configuration that the user's build lacks
  (the JUnit 5 plugin, the Gradle plugin) is added for the run only, on the
  command line or in a temporary init script.
- **The report is Markdown first.** Agents read Markdown well and so do
  people; the same file works as a PR job summary. JSON carries the same data
  for machines.
