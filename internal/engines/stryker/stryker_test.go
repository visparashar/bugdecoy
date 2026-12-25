package stryker_test

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/visparashar/catchcheck/internal/diffscope"
	"github.com/visparashar/catchcheck/internal/engine"
	"github.com/visparashar/catchcheck/internal/engine/enginetest"
	"github.com/visparashar/catchcheck/internal/engines/stryker"
	"github.com/visparashar/catchcheck/internal/mutant"
)

func TestOwns(t *testing.T) {
	e := stryker.Engine{}
	for path, want := range map[string]bool{
		"src/pricing.ts": true, "lib/a.js": true, "web/App.tsx": true, "x.mjs": true,
		"src/pricing.test.ts": false, "src/a.spec.js": false, "src/__tests__/a.ts": false,
		"types/a.d.ts": false, "node_modules/x/a.js": false, "dist/a.js": false, "vite.config.ts": false,
		".stryker-tmp/sandbox/src/a.ts": false, "src/a.py": false,
	} {
		if got := e.Owns(path); got != want {
			t.Errorf("Owns(%q) = %v", path, got)
		}
	}
	if e.Name() != "stryker" || e.Language() != "JavaScript/TypeScript" || e.Tool() != "StrykerJS" {
		t.Error("identity is wrong")
	}
}

func TestMutateArg(t *testing.T) {
	a, b := diffscope.LineSet{}, diffscope.LineSet{}
	a.Add(2, 5)
	a.Add(9, 9)
	b.Add(1, 1)
	scope := &diffscope.Scope{Files: map[string]diffscope.LineSet{"web/src/a.ts": a, "web/src/b.ts": b}}
	got := stryker.MutateArg(scope, "web", []string{"web/src/b.ts", "web/src/a.ts"})
	if want := "src/a.ts:2-5,src/a.ts:9-9,src/b.ts:1-1"; got != want {
		t.Errorf("MutateArg = %q, want %q", got, want)
	}
}

func TestImportRecordedReport(t *testing.T) {
	ms, err := stryker.Engine{}.Import("", "testdata/mutation.json")
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) == 0 {
		t.Fatal("no mutants")
	}
	byDesc := map[string]mutant.Mutant{}
	for _, m := range ms {
		byDesc[m.Description] = m
		if m.File != "src/pricing.ts" || m.Engine != "stryker" {
			t.Errorf("mutant = %+v", m)
		}
	}
	m, ok := byDesc["EqualityOperator: `>=` became `>` in `quantity >= 10`"]
	if !ok {
		t.Fatalf("boundary mutant missing; have %v", keys(byDesc))
	}
	if m.Kind != mutant.KindBoundary || m.Line != 3 || m.Original != "if (quantity >= 10) {" || m.Mutated != "if (quantity > 10) {" {
		t.Errorf("boundary mutant = %+v", m)
	}
	if len(m.CoveredBy) != 1 || m.CoveredBy[0] != "pricing.test.ts > total" {
		t.Errorf("covered by %v", m.CoveredBy)
	}
	neg := byDesc["EqualityOperator: `>=` became `<` in `quantity >= 10`"]
	if neg.Kind != mutant.KindCondition {
		t.Errorf("negation kind = %q", neg.Kind)
	}
	if _, ok := byDesc["BlockStatement: removed `{ amount = amount * 0.9; }`"]; !ok {
		t.Errorf("block removal missing; have %v", keys(byDesc))
	}
}

func keys(m map[string]mutant.Mutant) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestParseStatusesAndDescriptions(t *testing.T) {
	data := `{"files":{"a.js":{"source":"let x = f(a);\nfoo();\n","mutants":[` +
		`{"mutatorName":"StringLiteral","replacement":"\"\"","status":"Killed","killedBy":["1"],"location":{"start":{"line":1,"column":9},"end":{"line":1,"column":9}}},` +
		`{"mutatorName":"BlockStatement","replacement":"{}","status":"NoCoverage","location":{"start":{"line":2,"column":1},"end":{"line":2,"column":7}}},` +
		`{"mutatorName":"X","replacement":"g(a)","status":"Timeout","location":{"start":{"line":1,"column":9},"end":{"line":1,"column":13}}},` +
		`{"mutatorName":"X","replacement":"y","status":"CompileError","location":{"start":{"line":1,"column":1},"end":{"line":2,"column":3}}},` +
		`{"mutatorName":"X","replacement":"y","status":"Ignored","location":{"start":{"line":1,"column":1},"end":{"line":1,"column":2}}},` +
		`{"mutatorName":"X","replacement":"y","status":"RuntimeError","location":{"start":{"line":1,"column":1},"end":{"line":1,"column":2}}}` +
		`]}},"testFiles":{"":{"tests":[{"id":"1","name":"works"}]}}}`
	ms, err := stryker.Parse([]byte(data), "pkg")
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		status mutant.Status
		desc   string
	}{
		{mutant.Killed, "StringLiteral: inserted `\"\"`"},
		{mutant.NoCoverage, "BlockStatement: removed `foo();`"},
		{mutant.Timeout, "X: `f` became `g` in `f(a)`"},
		{mutant.NotViable, "X: `let x = f(a); fo` became `y`"},
		{mutant.Skipped, "X: `l` became `y`"},
		{mutant.Error, "X: `l` became `y`"},
	}
	if len(ms) != len(want) {
		t.Fatalf("got %d mutants", len(ms))
	}
	for i, w := range want {
		if ms[i].Status != w.status || ms[i].Description != w.desc || ms[i].File != "pkg/a.js" {
			t.Errorf("mutant %d = %q %q %q, want %q %q", i, ms[i].Status, ms[i].Description, ms[i].File, w.status, w.desc)
		}
	}
	if ms[0].KilledBy[0] != "works" {
		t.Errorf("killed by %v", ms[0].KilledBy)
	}
	if _, err := stryker.Parse([]byte("["), "."); err == nil {
		t.Error("no error for invalid JSON")
	}
}

func setup(t *testing.T, exec *enginetest.Exec, installed bool) engine.Request {
	root := t.TempDir()
	enginetest.WriteFile(t, filepath.Join(root, "package.json"), []byte("{}"))
	if installed {
		enginetest.WriteFile(t, filepath.Join(root, "node_modules/@stryker-mutator/core/package.json"), []byte("{}"))
	}
	ls := diffscope.LineSet{}
	ls.Add(2, 5)
	return engine.Request{
		Root:    root,
		Scope:   &diffscope.Scope{Files: map[string]diffscope.LineSet{"src/pricing.ts": ls}},
		Files:   []string{"src/pricing.ts"},
		WorkDir: t.TempDir(),
		Exec:    exec,
	}
}

func TestRun(t *testing.T) {
	report := enginetest.ReadFile(t, "testdata/mutation.json")
	exec := &enginetest.Exec{Paths: map[string]string{"npx": "/bin/npx"}}
	exec.Handler = func(c engine.Command) (engine.Outcome, error) {
		enginetest.WriteFile(t, filepath.Join(c.Dir, "reports/mutation/mutation.json"), report)
		return engine.Outcome{}, nil
	}
	req := setup(t, exec, true)
	req.Args = []string{"--concurrency", "2"}
	ms, err := stryker.Engine{}.Run(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) == 0 {
		t.Fatal("no mutants")
	}
	c := exec.Last(t)
	if strings.Join(c.Args[len(c.Args)-2:], " ") != "--concurrency 2" {
		t.Errorf("extra arguments not passed: %v", c.Args)
	}
	if enginetest.Arg(c.Args, "--mutate") != "src/pricing.ts:2-5" || c.Args[0] != "--no-install" {
		t.Errorf("command = %v", c.Args)
	}
}

func TestRunFailures(t *testing.T) {
	check := func(name string, req engine.Request, want string) {
		t.Helper()
		_, err := stryker.Engine{}.Run(context.Background(), req)
		var f *engine.Failure
		if !errors.As(err, &f) || !strings.Contains(f.Error(), want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	check("no npx", setup(t, &enginetest.Exec{}, true), "npx was not found")
	check("not installed", setup(t, &enginetest.Exec{Paths: map[string]string{"npx": "n"}}, false), "not installed")
	check("red tests", setup(t, &enginetest.Exec{Paths: map[string]string{"npx": "n"}, Handler: func(engine.Command) (engine.Outcome, error) {
		return engine.Outcome{ExitCode: 1, Output: "Initial test run failed"}, nil
	}}, true), "exited with code 1")
	check("no report", setup(t, &enginetest.Exec{Paths: map[string]string{"npx": "n"}}, true), "no JSON report")
	req := setup(t, &enginetest.Exec{Paths: map[string]string{"npx": "n"}}, true)
	req.Root = t.TempDir()
	check("no package.json", req, "no package.json")
}

func TestParseEdgeLocations(t *testing.T) {
	long := strings.Repeat("a", 70)
	data := `{"files":{"a.js":{"source":"x = 1;\nreturn ` + long + `;\nok(y)\n","mutants":[` +
		// spans two lines: no mutated line can be built
		`{"mutatorName":"BlockStatement","replacement":"{}","status":"Survived","location":{"start":{"line":1,"column":1},"end":{"line":2,"column":3}}},` +
		// a 70-character snippet is shortened in the description
		`{"mutatorName":"StringLiteral","replacement":"\"\"","status":"Survived","location":{"start":{"line":2,"column":8},"end":{"line":2,"column":78}}},` +
		// positions past the end of the line or the file yield no text
		`{"mutatorName":"X","replacement":"z","status":"Survived","location":{"start":{"line":3,"column":4},"end":{"line":3,"column":99}}},` +
		`{"mutatorName":"X","replacement":"z","status":"Survived","location":{"start":{"line":9,"column":1},"end":{"line":9,"column":2}}},` +
		// the whole line changes: no shared part to point at
		`{"mutatorName":"X","replacement":"q","status":"Survived","location":{"start":{"line":3,"column":1},"end":{"line":3,"column":6}}},` +
		// exact end of line
		`{"mutatorName":"X","replacement":"w","status":"Survived","location":{"start":{"line":3,"column":4},"end":{"line":3,"column":6}}}` +
		`]}}}`
	ms, err := stryker.Parse([]byte(data), ".")
	if err != nil {
		t.Fatal(err)
	}
	if ms[0].Mutated != "" || ms[0].Description != "BlockStatement: removed `x = 1; re`" {
		t.Errorf("multi-line mutant = %q / %q", ms[0].Mutated, ms[0].Description)
	}
	if want := "StringLiteral: `" + strings.Repeat("a", 57) + "...` became `\"\"`"; ms[1].Description != want {
		t.Errorf("long snippet description = %q", ms[1].Description)
	}
	if ms[2].Mutated != "" || ms[2].Description != "X: inserted `z`" {
		t.Errorf("past end of line = %q / %q", ms[2].Mutated, ms[2].Description)
	}
	if ms[3].Original != "" || ms[3].Mutated != "" {
		t.Errorf("past end of file = %+v", ms[3])
	}
	if ms[4].Description != "X: `ok(y)` became `q`" || ms[4].Mutated != "q" {
		t.Errorf("whole line = %q / %q", ms[4].Description, ms[4].Mutated)
	}
	if ms[5].Mutated != "ok(w" || ms[5].Description != "X: `y)` became `w`" {
		t.Errorf("end of line = %q / %q", ms[5].Mutated, ms[5].Description)
	}
}

func TestRunnerArgsWithoutConfig(t *testing.T) {
	exec := &enginetest.Exec{Paths: map[string]string{"npx": "n"}}
	req := setup(t, exec, true)
	enginetest.WriteFile(t, filepath.Join(req.Root, "node_modules/@stryker-mutator/jest-runner/package.json"), []byte("{}"))
	_, _ = stryker.Engine{}.Run(context.Background(), req)
	if got := enginetest.Arg(exec.Last(t).Args, "--testRunner"); got != "jest" {
		t.Errorf("--testRunner = %q, want jest", got)
	}
	if got := enginetest.Arg(exec.Last(t).Args, "--coverageAnalysis"); got != "perTest" {
		t.Errorf("--coverageAnalysis = %q", got)
	}

	enginetest.WriteFile(t, filepath.Join(req.Root, "stryker.config.mjs"), []byte("export default {}"))
	_, _ = stryker.Engine{}.Run(context.Background(), req)
	if got := enginetest.Arg(exec.Last(t).Args, "--testRunner"); got != "" {
		t.Errorf("a project config was overridden with --testRunner %s", got)
	}

	bare := setup(t, exec, true)
	_, _ = stryker.Engine{}.Run(context.Background(), bare)
	if got := enginetest.Arg(exec.Last(t).Args, "--testRunner"); got != "" {
		t.Errorf("no runner plugin installed, yet --testRunner %s", got)
	}
}

func TestRunReportsFilesOutsideAnyPackage(t *testing.T) {
	report := enginetest.ReadFile(t, "testdata/mutation.json")
	exec := &enginetest.Exec{Paths: map[string]string{"npx": "n"}}
	exec.Handler = func(c engine.Command) (engine.Outcome, error) {
		enginetest.WriteFile(t, filepath.Join(c.Dir, "reports/mutation/mutation.json"), report)
		return engine.Outcome{}, nil
	}
	req := setup(t, exec, false)
	req.Root = t.TempDir()
	enginetest.WriteFile(t, filepath.Join(req.Root, "web/package.json"), []byte("{}"))
	enginetest.WriteFile(t, filepath.Join(req.Root, "web/node_modules/@stryker-mutator/core/package.json"), []byte("{}"))
	req.Files = []string{"scripts/gen.js", "web/src/pricing.ts"}
	ms, err := stryker.Engine{}.Run(context.Background(), req)
	var f *engine.Failure
	if !errors.As(err, &f) || strings.Join(f.Files, " ") != "scripts/gen.js" {
		t.Errorf("err = %v", err)
	}
	if len(ms) == 0 {
		t.Error("the mutants of the package that was checked were lost")
	}
}
