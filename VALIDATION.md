# Validation on real projects

This file records what happened when `bugdecoy` was run on real commits of
well-known open-source projects, one or more per language. Everything here
was run, not estimated. Where something failed, the failure is written down
with its cause, and fixes made to `bugdecoy` because of it are listed.

The projects were cloned into a scratch directory and only read; nothing was
changed or pushed in them. The two "closing the loop" runs below added a
test in a separate copy, to show `verify` on real code.

## Environment

- Linux, 4 CPUs, 15 GB RAM, December 2026.
- Engines: PIT 1.31.1 (Maven plugin, pitest-junit5-plugin 1.2.3 added by
  `bugdecoy`), Gremlins (built from source with `go install`), mutmut 3.10.0, StrykerJS 9.6.1 with the Vitest
  runner, cargo-mutants 27.1.0.
- Each run is `bugdecoy run --base <parent of the change>` from the project
  root with the change checked out. "Time" is wall-clock time for the whole
  command, including the engine's own build and baseline test run.
- "Score" is the share of mutants on the changed lines that the tests
  detected (killed or timed out).

## Results

| Language | Project | Change | Changed lines | Mutants | Score | Time | Outcome |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Go | [spf13/cobra](https://github.com/spf13/cobra) | `6dec1ae` customisable default ShellCompDirective (#2238) | 15 lines | 2 | 100% | 7 s | all caught |
| Go | spf13/cobra | `4af7b64..7e34714`, 21 months of commits | 195 lines in 8 files | 4 | 100% | 7 s | all caught |
| Go | spf13/cobra | `ad460ea` unique-args validator (#2397) | 13 lines | 0 | n/a | 7 s | "Nothing to check": Gremlins has no operator for that code |
| Rust | [dtolnay/semver](https://github.com/dtolnay/semver) | PR #328 "faster Ord when Eq" plus its follow-up (`89504eb..d03aba3`) | 15 lines in 2 files | 8 | 100% | 6 s | all caught, including `&&` → `\|\|` in the new fast path |
| TypeScript | [unjs/defu](https://github.com/unjs/defu) | `e458b63` make `isPlainObject` more readable | 15 lines | 19 | 89% | 7 s | **2 escaped**: one real gap, one equivalent mutant (see below) |
| TypeScript | unjs/defu | `3942bfb` + `11ba022` prototype-pollution and inherited-property fixes | 3 source lines | 1 | 100% | 6 s | caught; Stryker has no operator for the other two lines |
| Python | [more-itertools](https://github.com/more-itertools/more-itertools) | `c4ce05e` fewer dictionary lookups in `unique_in_window` | 7 lines | 18 | 94% | 87 s | **1 escaped**: a real gap (see below) |
| Python | [pallets/click](https://github.com/pallets/click) | `7e2545f` name clash after normalisation | 27 lines | – | n/a | 40 s | **No result**: mutmut cannot test Click (see below) |
| Python | [python-humanize/humanize](https://github.com/python-humanize/humanize) | `216edb9` localise file-size suffixes | 21 lines | – | n/a | 14 s | **No result**: mutmut's own clean run fails a test (see below) |
| Java | [apache/commons-text](https://github.com/apache/commons-text) | `14657580` compare characters by value in `DamerauLevenshteinDistance` (#770) | 5 lines | 8 (of 24 PIT made for the changed method) | 100% | 73 s | all caught, after excluding one test that needs the internet (see below) |
| Java | [apache/commons-lang](https://github.com/apache/commons-lang) | `24ccdf9ce` simplify array class name parsing in `ToStringStyle` | 15 lines | 15 (of 70 PIT made for the changed method) | 93% | 199 s | **1 escaped**: a boundary in the new code (see below) |

Of the eleven runs, eight finished with a score, one found nothing the engine
could mutate, and two ended in "No result" because mutmut itself could not
run. commons-lang only finished after the fix to Java scoping described
below; before it, the run was stopped after 45 minutes. Every run that ended without
a result said so with "No result", the cause and the fix, and exited with
code 3. None of them reported 0%.

## What the escaped mutants were

### more-itertools: a real gap, closed with one test

`unique_in_window` keeps a count for each value in the sliding window. The
check showed that changing `counts[to_discard] = discarded_count - 1` to
`+ 1` left all three of its tests passing. With that bug, a value seen twice
is never yielded again after both copies leave the window.

In a copy of the project, this test was added:

```python
def test_repeat_leaves_window(self):
    actual = list(mi.unique_in_window([0, 0, 1, 2, 0], 3))
    self.assertEqual(actual, [0, 1, 2, 0])
```

`bugdecoy verify` then reported "Re-check passed: 1 of 1 escaped mutants are
now caught" (exit 0, 65 s). The function has 18 mutants on the changed lines;
the module has 3,386. Because `bugdecoy` now selects mutmut's mutants by
function (see the fixes below), only the 35 mutants of `unique_in_window` ran.

### commons-lang: a boundary in the new code

In the rewritten `getContentStartIndex`, changing `nameEnd > first` to
`nameEnd >= first` in `return nameEnd > first ? source.lastIndexOf(...) :
first;` left all five covering tests passing. Whether that is a real gap or
an equivalent mutant (when `nameEnd == first`, both branches may give the
same index) needs someone who knows the code; the report asks an agent to
decide and to say why if it leaves the mutant.

### defu: one real gap, one equivalent mutant

Both escaped mutants are in the condition that decides whether a value is a
plain object:

```ts
prototype !== null &&
prototype !== Object.prototype &&
Object.getPrototypeOf(prototype) !== null
```

- Replacing the third clause with `true` survived. It changes behaviour for
  objects created in another realm (an iframe or `node:vm`), whose prototype
  is not this realm's `Object.prototype`. In a copy of the project, a test
  calling `isPlainObject(runInNewContext("({ a: 1 })"))` killed it.
- Replacing the second clause with `true` also survived, and no test can kill
  it: when `prototype` is `Object.prototype`, the third clause is already
  false. This is an *equivalent mutant*. `verify` correctly kept reporting it
  as escaping (exit 2), and the report's instructions tell an agent to leave
  such a mutant and say why rather than change code or weaken tests.

## Failures and what was done about them

| Where | What happened | Cause | Done |
| --- | --- | --- | --- |
| commons-lang | First run: "No result: PIT found no test framework support". | Like most real Maven projects, commons-lang uses JUnit 5 but does not configure `pitest-junit5-plugin`, so PIT ran no tests. | **Fixed.** For Maven, `bugdecoy` now detects JUnit 5 and adds the plugin on the command line (`-DadditionalClasspathElements`), downloading it with Maven itself. For Gradle it sets `junit5PluginVersion` in its init script. No build file is edited. |
| commons-lang | Second run: "No result: the tests fail without any mutation". | `SystemPropertiesTest.testGetJavaAwtHeadless` passes under Maven but fails inside PIT, which starts its test JVM with `java.awt.headless=true`. | **Fixed.** The report now names the failing test classes and gives the exact flag to leave them out, and the new `--engine-arg` option passes it to PIT: `--engine-arg pit=-DexcludedTestClasses=org.apache.commons.lang3.SystemPropertiesTest`. |
| commons-text | First run: "No result: some tests fail when PIT runs them: `UrlStringLookupTest`", with the exact `--engine-arg` to leave it out. | That test fetches a page from the internet, which this machine's network does not allow. | Environment only. The suggested flag was used as printed and the second run completed (93 s). |
| commons-lang | Third and fourth runs did not finish; they were stopped after 45 and 35 minutes. | PIT cannot scope below a class, so a 15-line change mutated all of `ToStringStyle` and its nested style classes (3,400 lines). Dozens of those mutants cause unbounded recursion and crash PIT's test JVM (27 and 21 crashes in the two runs), and each crash costs one to two minutes. Faster settings (`-Dthreads=3`, a smaller heap, `-DfullMutationMatrix=false`) did not change the picture much. | **Fixed.** `bugdecoy` now reads the changed Java files, finds the methods that hold no changed line and passes them to PIT's `excludedMethods`, with the lambdas inside them. Constructors and static initialisers are always kept, and when a file cannot be understood nothing is skipped. The same change then finished in 199 s with 70 mutants instead of hundreds, and commons-text went from 93 s to 73 s with the same result. |
| click | "No result: mutmut exited with code 1". | mutmut runs the tests inside its own process, and mutmut is itself built on Click. Click's test `test_global_context_object` then sees mutmut's own Click context. | Cannot be fixed in `bugdecoy`. Recorded under Limitations in the README. |
| humanize | "No result: mutmut exited with code 1". | Running `mutmut run` directly gives the same result: mutmut's clean run fails `test_naturalsize` (`'-300 Bytes' == '300 Bytes'`), which passes under plain `pytest`. | Not caused by `bugdecoy`; the report shows mutmut's own error, so the cause is visible. |
| more-itertools | Mutating the whole 5,700-line `more.py` for a 7-line change would mean 3,386 mutants. | mutmut selects mutants by name, and `bugdecoy` asked for the whole module. | **Fixed.** `bugdecoy` now finds the function or method around each changed line and selects only its mutants (`module.x_f__mutmut_*`, `module.xǁClassǁf__mutmut_*`), falling back to the whole module when a change is outside any function. |
| semver | First attempt: "Nothing to check". | The base given (`6f4069d`) was a later commit than the change, so the merge base was the change itself. | Correct behaviour; rerun with the right base. |
| defu | `npm install` refused the project's own dependency tree. | defu uses pnpm; npm's stricter peer-dependency check rejects its `typescript` version. | Environment only: `npm install --legacy-peer-deps`. |
| cobra | One of cobra's own tests fails when run as root. | `TestFailGenFishCompletionFile` expects a permission error that root does not get. | Environment only: run as an ordinary user. |
| Gradle | Gradle builds failed to download plugins (HTTP 429). | Maven Central rate-limited this machine's Gradle requests. | Environment only: Gradle was pointed at the local Maven cache. Gradle was validated on the example project, not on a large real project. |

## The tool on itself

`make self-check` runs Gremlins on this repository's own Go code (the whole
code base, not just a diff).

| Run | Mutants | Detected | Score |
| --- | --- | --- | --- |
| First run | 681 | 497 | 73% |
| After adding tests for the escaped mutants | 685 | 601 | 87.7% |
| After the changes listed above (new, untested code) | 803 | 690 | 86% |
| After adding tests for the new escaped mutants | 802 | 707 | 88% |

"Mutants" counts those that can be scored (not those that did not compile
or crashed the engine). A mutant that makes the tests time out counts as
detected, as PIT and Stryker count it. The final run took 3.5 minutes.

Most of the 95 mutants still escaping are equivalent: buffer sizes, defensive
bounds checks that cannot be reached from the tests, and log formatting.
Statement coverage of the unit tests is 96.2%.

## How to reproduce

```sh
git clone https://github.com/more-itertools/more-itertools && cd more-itertools
git checkout c4ce05e
python -m venv .venv && . .venv/bin/activate && pip install -e . pytest mutmut==3.10.0
bugdecoy run --base c4ce05e~1
```

The other rows work the same way with the commit and base shown.
