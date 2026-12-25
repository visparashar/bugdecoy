package report_test

import (
	"strings"
	"testing"

	"github.com/visparashar/catchcheck/internal/mutant"
	"github.com/visparashar/catchcheck/internal/report"
)

func reportWith(engines []mutant.EngineRun, ms ...mutant.Mutant) *mutant.Report {
	r := &mutant.Report{Base: "origin/main", MergeBase: "0123456789abcdef0123", ChangedFiles: 2, ChangedLines: 9, Engines: engines, Mutants: ms}
	r.Summary = mutant.Summarize(ms)
	return r
}

var ok = []mutant.EngineRun{{Engine: "pit", Language: "Java/Kotlin", Status: mutant.EngineOK}}

func TestHeadlineAndScore(t *testing.T) {
	failed := []mutant.EngineRun{{Engine: "pit", Language: "Java/Kotlin", Status: mutant.EngineFailed, Reason: "mvn not found"}}
	tests := []struct {
		name     string
		r        *mutant.Report
		headline string
		score    string
	}{
		{"engine failed", reportWith(failed), "No result: the mutation engine could not run", "n/a (nothing was tested)"},
		{"no changes", &mutant.Report{}, "Nothing to check: no changed lines", "n/a"},
		{"nothing mutable", reportWith(ok), "Nothing to check: the changed lines have no code", "n/a"},
		{"one caught", reportWith(ok, mutant.Mutant{Status: mutant.Killed}), "The one mutant on the changed lines was caught", "100% (1 of 1 detected)"},
		{"one escaped", reportWith(ok, mutant.Mutant{Status: mutant.NoCoverage}), "The one mutant on the changed lines escaped", "0% (0 of 1 detected)"},
		{"all caught", reportWith(ok, mutant.Mutant{Status: mutant.Killed}, mutant.Mutant{Status: mutant.Timeout}), "All 2 mutants", "100% (2 of 2 detected)"},
		{"some escaped", reportWith(ok, mutant.Mutant{Status: mutant.Killed}, mutant.Mutant{Status: mutant.Survived}), "1 of 2 mutants", "50% (1 of 2 detected)"},
		{"partial", reportWith(append(failed, ok...), mutant.Mutant{Status: mutant.Killed}), "The one mutant", "partial: an engine failed"},
	}
	for _, tt := range tests {
		if got := report.Headline(tt.r); !strings.HasPrefix(got, tt.headline) {
			t.Errorf("%s: Headline = %q", tt.name, got)
		}
		if got := report.ScoreText(tt.r); !strings.Contains(got, tt.score) {
			t.Errorf("%s: ScoreText = %q", tt.name, got)
		}
	}
}

func TestNeverShowsZeroPercentForFailedEngine(t *testing.T) {
	failed := []mutant.EngineRun{{Engine: "stryker", Language: "JavaScript/TypeScript", Status: mutant.EngineFailed,
		Reason: "stryker exited with code 1", Hint: "fix the tests", Files: []string{"src/a.ts"}, Log: "Error: boom"}}
	md := report.Markdown(reportWith(failed))
	if strings.Contains(md, "changed lines:** 0%") {
		t.Errorf("report shows 0%%:\n%s", md)
	}
	for _, want := range []string{"## Engine problems", "not a score of 0%", "stryker exited with code 1", "fix the tests", "src/a.ts", "Error: boom"} {
		if !strings.Contains(md, want) {
			t.Errorf("report lacks %q", want)
		}
	}
}

func TestMarkdownForAgent(t *testing.T) {
	m := mutant.Mutant{
		Key: "abc123", File: "src/a.ts", Line: 3, Function: "total", Status: mutant.Survived, Kind: mutant.KindBoundary,
		Description: "`>=` became `>`", Original: "if (x >= `10`)", Mutated: "if (x > 10)",
		CoveredBy: []string{"t1", "t2", "t3", "t4"},
	}
	nc := mutant.Mutant{Key: "def456", File: "src/a.ts", Line: 9, Status: mutant.NoCoverage, Kind: mutant.KindReturn, Description: "return 0"}
	md := report.Markdown(reportWith(ok, m, nc, mutant.Mutant{Status: mutant.Killed}))
	for _, want := range []string{
		"# Mutation check: 2 of 3 mutants on the changed lines escaped the tests",
		"`origin/main` (merge base `0123456789ab`)",
		"## Instructions for the coding agent",
		"Do not change production code",
		"verify",
		"### 1. `src/a.ts:3` (survived)",
		"**Code:** `if (x >= '10')`",
		"**Becomes:** `if (x > 10)`",
		"4 tests ran this line and still passed with the change in place: `t1`, `t2`, `t3`, and 1 more.",
		"exact boundary",
		"### 2. `src/a.ts:9` (not covered by any test)",
		"No test executes this line",
		"No test runs this line yet. Write a test that calls this code",
		"**Key:** `def456`",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("report lacks %q\n%s", want, md)
		}
	}
	if strings.Contains(md, "Engine problems") {
		t.Error("engine problems shown without a failure")
	}
}

func TestHint(t *testing.T) {
	for _, k := range []mutant.Kind{mutant.KindBoundary, mutant.KindCondition, mutant.KindLogical, mutant.KindArithmetic,
		mutant.KindIncrement, mutant.KindReturn, mutant.KindRemoved, mutant.KindLiteral, mutant.KindAssignment, mutant.KindOther, "unknown"} {
		if report.Hint(mutant.Mutant{Kind: k, Status: mutant.Survived}) == "" {
			t.Errorf("no hint for %q", k)
		}
	}
	h := report.Hint(mutant.Mutant{Kind: mutant.KindReturn, Status: mutant.NoCoverage, Function: "Calc.total"})
	if !strings.Contains(h, "calls `Calc.total`") || !strings.Contains(h, "assert the exact value returned") {
		t.Errorf("no-coverage hint = %q", h)
	}
}

func TestWhy(t *testing.T) {
	if got := report.Why(mutant.Mutant{Status: mutant.Survived}); !strings.Contains(got, "none of them failed") {
		t.Errorf("Why without coverage data = %q", got)
	}
	if got := report.Why(mutant.Mutant{Status: mutant.Survived, CoveredBy: []string{"only"}}); !strings.HasPrefix(got, "1 test ran") {
		t.Errorf("Why with one test = %q", got)
	}
	if got := report.Why(mutant.Mutant{Status: mutant.Killed}); got != "killed" {
		t.Errorf("Why for killed = %q", got)
	}
}

func TestVerifyMarkdown(t *testing.T) {
	baseline := reportWith(ok,
		mutant.Mutant{Key: "a", File: "x.go", Line: 1, Status: mutant.Survived, Description: "d1"},
		mutant.Mutant{Key: "b", File: "x.go", Line: 2, Status: mutant.Survived, Description: "d2"},
		mutant.Mutant{Key: "c", File: "x.go", Line: 3, Status: mutant.NoCoverage, Description: "d3"})
	current := reportWith(ok,
		mutant.Mutant{Key: "a", File: "x.go", Line: 1, Status: mutant.Killed, Description: "d1", KilledBy: []string{"TestA"}},
		mutant.Mutant{Key: "b", File: "x.go", Line: 2, Status: mutant.Survived, Description: "d2"},
		mutant.Mutant{Key: "n", File: "x.go", Line: 4, Status: mutant.Survived, Description: "d4"})
	md := report.VerifyMarkdown(mutant.Compare(baseline, current))
	for _, want := range []string{
		"# Re-check failed: 1 mutant still escapes; 1 new mutant escapes; 1 mutant disappeared without being caught\n",
		"- **Now caught:** 1", "- **Still escaping:** 1", "- **Newly escaping:** 1", "- **No longer present (code changed):** 1",
		"## Still escaping", "## Newly escaping", "- `x.go:1` d1 by `TestA`", "## No longer present", "- `x.go:3` d3", "run `catchcheck run` again",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("verify report lacks %q\n%s", want, md)
		}
	}

	passed := report.VerifyMarkdown(mutant.Compare(baseline, reportWith(ok,
		mutant.Mutant{Key: "a", Status: mutant.Killed}, mutant.Mutant{Key: "b", Status: mutant.Killed}, mutant.Mutant{Key: "c", Status: mutant.Timeout})))
	if !strings.HasPrefix(passed, "# Re-check passed: 3 of 3 escaped mutants are now caught") {
		t.Errorf("passing verify report:\n%s", passed)
	}

	failed := reportWith([]mutant.EngineRun{{Engine: "pit", Status: mutant.EngineFailed, Reason: "boom"}})
	md = report.VerifyMarkdown(mutant.Compare(reportWith(ok), failed))
	if !strings.Contains(md, "an engine gave no full result, so the re-check is incomplete") || !strings.Contains(md, "## Engine problems") {
		t.Errorf("engine failure not reported:\n%s", md)
	}
}

func TestHeadlineNamesWhatItLeavesOut(t *testing.T) {
	failed := []mutant.EngineRun{{Engine: "mutmut", Language: "Python", Status: mutant.EngineFailed, Files: []string{"tools/gen.py"}}}
	caught := mutant.Mutant{Status: mutant.Killed}
	accepted := mutant.Mutant{Status: mutant.Survived, Accepted: "why"}
	for _, tt := range []struct {
		r    *mutant.Report
		want string
	}{
		{reportWith(failed, caught), "The one mutant on the changed lines was caught by the tests, but some files were not checked"},
		{reportWith(ok, caught, accepted), "The one mutant on the changed lines was caught by the tests, 1 more accepted without a test"},
		{reportWith(ok, accepted), "Nothing left to check: 1 mutant on the changed lines accepted without a test"},
		{reportWith(failed, accepted), "No result: the mutation engine could not run (see Engine problems)"},
	} {
		if got := report.Headline(tt.r); got != tt.want {
			t.Errorf("Headline = %q, want %q", got, tt.want)
		}
	}
}
