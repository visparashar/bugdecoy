package report_test

import (
	"flag"
	"os"
	"path/filepath"
	"testing"

	"github.com/visparashar/catchcheck/internal/mutant"
	"github.com/visparashar/catchcheck/internal/report"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata")

// golden compares got with testdata/<name>.golden. Run
// `go test ./internal/report -update` to accept a deliberate change.
func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name+".golden")
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update to create it)", err)
	}
	if got != string(want) {
		t.Errorf("%s differs from %s; run with -update if the change is intended\n--- got\n%s", name, path, got)
	}
}

func sampleMutants() []mutant.Mutant {
	return []mutant.Mutant{
		{Key: "a1", Engine: "pit", File: "src/main/java/Calc.java", Line: 7, Function: "Calc.total", Mutator: "ConditionalsBoundaryMutator",
			Kind: mutant.KindBoundary, Description: "changed conditional boundary", Original: "if (q >= 10) {", Status: mutant.Survived,
			CoveredBy: []string{"CalcTest.positive()"}},
		{Key: "a2", Engine: "pit", File: "src/main/java/Calc.java", Line: 8, Mutator: "MathMutator", Kind: mutant.KindArithmetic,
			Description: "Replaced double multiplication with division", Original: "t = t * 0.9;", Mutated: "t = t * 0.9;", Status: mutant.NoCoverage},
		{Key: "a3", Engine: "pit", File: "src/main/java/Calc.java", Line: 9, Mutator: "M", Description: "d", Status: mutant.Killed, KilledBy: []string{"CalcTest.exact()"}},
	}
}

func TestGoldenRunReport(t *testing.T) {
	engines := []mutant.EngineRun{
		{Engine: "pit", Language: "Java/Kotlin", Status: mutant.EngineOK, Files: []string{"src/main/java/Calc.java"}},
		{Engine: "stryker", Language: "JavaScript/TypeScript", Status: mutant.EngineFailed, Reason: "stryker exited with code 1",
			Files: []string{"web/a.ts", "web/b.ts"}},
	}
	r := reportWith(engines, sampleMutants()...)
	golden(t, "run-mixed", report.Markdown(r))

	allCaught := reportWith(ok, mutant.Mutant{Key: "k", File: "a.go", Line: 1, Status: mutant.Killed})
	golden(t, "run-all-caught", report.Markdown(allCaught))

	accepted := sampleMutants()
	accepted[0].Accepted = "q is never 10 here"
	golden(t, "run-accepted", report.Markdown(reportWith(ok, accepted...)))
}

func TestGoldenVerifyReport(t *testing.T) {
	baseline := reportWith(ok, sampleMutants()...)
	fixed := sampleMutants()
	fixed[0].Status, fixed[0].KilledBy = mutant.Killed, []string{"CalcTest.boundary()", "CalcTest.nine()", "CalcTest.eleven()"}
	fixed = append(fixed, mutant.Mutant{Key: "new", File: "src/main/java/Calc.java", Line: 12, Description: "negated conditional", Status: mutant.Survived})
	golden(t, "verify-failed", report.VerifyMarkdown(mutant.Compare(baseline, reportWith(ok, fixed...))))

	fixed[1].Status = mutant.Killed
	golden(t, "verify-passed", report.VerifyMarkdown(mutant.Compare(baseline, reportWith(ok, fixed[:3]...))))

	// One accepted, one gone.
	before := sampleMutants()
	before[0].Accepted = "q is never 10 here"
	golden(t, "verify-gone", report.VerifyMarkdown(mutant.Compare(reportWith(ok, before...), reportWith(ok, before[0], before[2]))))
	golden(t, "verify-accepted", report.VerifyMarkdown(mutant.Compare(reportWith(ok, before...), reportWith(ok, before[0], fixed[1], before[2]))))
	engines := []mutant.EngineRun{{Engine: "pit", Language: "Java/Kotlin", Status: mutant.EngineFailed, Reason: "mvn was not found on PATH"}}
	golden(t, "verify-not-checked", report.VerifyMarkdown(mutant.Compare(baseline, reportWith(engines))))
}

func TestScoreTextExact(t *testing.T) {
	partial := reportWith([]mutant.EngineRun{{Status: mutant.EngineFailed}}, mutant.Mutant{Status: mutant.Killed}, mutant.Mutant{Status: mutant.Survived})
	if got := report.ScoreText(partial); got != "50% (1 of 2 detected), partial: an engine failed" {
		t.Errorf("ScoreText = %q", got)
	}
}

func TestGoldenWarnings(t *testing.T) {
	r := reportWith(nil)
	r.Warnings = []string{"Tests got shorter: `a_test.go` (3 lines fewer)"}
	golden(t, "run-warnings", report.Markdown(r))
	golden(t, "verify-warnings", report.VerifyMarkdown(mutant.Compare(reportWith(nil), r)))
}
