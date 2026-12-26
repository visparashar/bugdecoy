package mutmut_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/visparashar/catchcheck/internal/diffscope"
	"github.com/visparashar/catchcheck/internal/engine"
	"github.com/visparashar/catchcheck/internal/engine/enginetest"
	"github.com/visparashar/catchcheck/internal/engines/mutmut"
	"github.com/visparashar/catchcheck/internal/mutant"
)

func TestOwns(t *testing.T) {
	e := mutmut.Engine{}
	for path, want := range map[string]bool{
		"src/pricing/core.py": true, "app/__init__.py": true,
		"tests/test_core.py": false, "test_x.py": false, "x_test.py": false, "conftest.py": false,
		"setup.py": false, "mutants/src/a.py": false, "docs/conf.py": false, "a.js": false,
	} {
		if got := e.Owns(path); got != want {
			t.Errorf("Owns(%q) = %v", path, got)
		}
	}
	if e.Name() != "mutmut" || e.Language() != "Python" || e.Tool() != "mutmut" {
		t.Error("identity is wrong")
	}
}

func TestModuleName(t *testing.T) {
	for path, want := range map[string]string{
		"src/pricing/core.py":     "pricing.core",
		"pricing/core.py":         "pricing.core",
		"src/pricing/__init__.py": "pricing",
		"app.py":                  "app",
	} {
		if got := mutmut.ModuleName(path); got != want {
			t.Errorf("ModuleName(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestShowLines(t *testing.T) {
	before, after := mutmut.ShowLines(string(enginetest.ReadFile(t, "testdata/show_total_3.txt")))
	if before != "if quantity >= 10:" || after != "if quantity > 10:" {
		t.Errorf("ShowLines = %q, %q", before, after)
	}
}

func TestStatus(t *testing.T) {
	for code, want := range map[int]mutant.Status{
		1: mutant.Killed, 3: mutant.Killed, 0: mutant.Survived, 5: mutant.NoCoverage, 33: mutant.NoCoverage,
		34: mutant.Skipped, 36: mutant.Timeout, -24: mutant.Timeout, 37: mutant.NotViable, -11: mutant.Error, 35: mutant.Error,
	} {
		if got := mutmut.Status(code); got != want {
			t.Errorf("Status(%d) = %q, want %q", code, got, want)
		}
	}
}

func TestLoadRecordedResults(t *testing.T) {
	show := func(name string) string {
		if name == "pricing.core.x_total__mutmut_3" {
			return string(enginetest.ReadFile(t, "testdata/show_total_3.txt"))
		}
		return ""
	}
	ms, err := mutmut.Load("testdata", []string{"src/pricing/core.py", "src/pricing/absent.py"}, show)
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 11 {
		t.Fatalf("got %d mutants, want the 11 that were run", len(ms))
	}
	var boundary *mutant.Mutant
	survived := 0
	for i, m := range ms {
		if m.Status == mutant.Survived {
			survived++
		}
		if (m.Function != "total" && m.Function != "shipping") || m.File != "src/pricing/core.py" {
			t.Errorf("mutant = %+v", m)
		}
		if m.Line == 9 && m.Mutated == "if quantity > 10:" {
			boundary = &ms[i]
		}
	}
	if survived != 5 {
		t.Errorf("survived = %d, want 5", survived)
	}
	if boundary == nil {
		t.Fatal("boundary mutant missing")
	}
	if boundary.Kind != mutant.KindBoundary || boundary.Description != "`>=` became `>`" {
		t.Errorf("boundary = %+v", *boundary)
	}
	if len(boundary.CoveredBy) != 1 || boundary.CoveredBy[0] != "tests/test_core.py::test_total" {
		t.Errorf("covered by %v", boundary.CoveredBy)
	}
}

func TestImportWalksMutantsDir(t *testing.T) {
	ms, err := mutmut.Engine{}.Import("testdata", "testdata/mutants")
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 11 {
		t.Fatalf("got %d mutants", len(ms))
	}
	if ms[0].Original == "" {
		t.Error("original line was not read from the source")
	}
}

func TestLoadRejectsCorruptMeta(t *testing.T) {
	dir := t.TempDir()
	enginetest.WriteFile(t, filepath.Join(dir, "mutants/a.py.meta"), []byte("{"))
	if _, err := mutmut.Load(dir, []string{"a.py"}, nil); err == nil {
		t.Error("no error for a corrupt .meta file")
	}
}

func TestMethodNames(t *testing.T) {
	dir := t.TempDir()
	enginetest.WriteFile(t, filepath.Join(dir, "a.py"), []byte("class C:\n    def m(self):\n        return 1\n"))
	enginetest.WriteFile(t, filepath.Join(dir, "mutants/a.py.meta"), []byte(
		`{"exit_code_by_key":{"a.xǁCǁm__mutmut_1":0},"source_span_by_key":{"a.xǁCǁm__mutmut_1":[3,15,3,16]}}`))
	ms, err := mutmut.Load(dir, []string{"a.py"}, nil)
	if err != nil || len(ms) != 1 {
		t.Fatalf("Load = %v, %v", ms, err)
	}
	if ms[0].Function != "C.m" || ms[0].Original != "return 1" || ms[0].Column != 16 {
		t.Errorf("mutant = %+v", ms[0])
	}
}

func setup(t *testing.T, exec *enginetest.Exec) engine.Request {
	return engine.Request{
		Root:    t.TempDir(),
		Scope:   &diffscope.Scope{},
		Files:   []string{"src/pricing/core.py", "src/pricing/__init__.py"},
		WorkDir: t.TempDir(),
		Exec:    exec,
	}
}

func TestRunSelectsChangedModules(t *testing.T) {
	exec := &enginetest.Exec{Paths: map[string]string{"mutmut": "/bin/mutmut"}}
	req := setup(t, exec)
	exec.Handler = func(c engine.Command) (engine.Outcome, error) {
		if c.Args[0] == "run" {
			src, _ := os.ReadFile("testdata/mutants/src/pricing/core.py.meta")
			enginetest.WriteFile(t, filepath.Join(req.Root, "mutants/src/pricing/core.py.meta"), src)
			enginetest.WriteFile(t, filepath.Join(req.Root, "mutants/src/pricing/__init__.py.meta"), []byte("{}"))
			return engine.Outcome{}, nil
		}
		return engine.Outcome{ExitCode: 1}, nil // `show` fails: lines come from the source
	}
	ms, err := mutmut.Engine{}.Run(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 11 {
		t.Fatalf("got %d mutants", len(ms))
	}
	run := exec.Calls[0]
	if strings.Join(run.Args, " ") != "run pricing.core.x* pricing.x*" || run.Dir != req.Root {
		t.Errorf("run command = %+v", run)
	}
	exec.Calls = nil
	req.Args = []string{"--max-children", "2"}
	if _, err := (mutmut.Engine{}).Run(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(exec.Calls[0].Args, " "); got != "run --max-children 2 pricing.core.x* pricing.x*" {
		t.Errorf("extra arguments: %s", got)
	}
}

func TestRunFailures(t *testing.T) {
	var f *engine.Failure
	if _, err := (mutmut.Engine{}).Run(context.Background(), setup(t, &enginetest.Exec{})); !errors.As(err, &f) || !strings.Contains(f.Reason, "not found") {
		t.Errorf("missing binary: %v", err)
	}
	red := &enginetest.Exec{Paths: map[string]string{"mutmut": "m"}, Handler: func(engine.Command) (engine.Outcome, error) {
		return engine.Outcome{ExitCode: 1, Output: "FAILED tests"}, nil
	}}
	if _, err := (mutmut.Engine{}).Run(context.Background(), setup(t, red)); !errors.As(err, &f) || !strings.Contains(f.Log, "FAILED") {
		t.Errorf("red tests: %v", err)
	}
	broken := &enginetest.Exec{Paths: map[string]string{"mutmut": "m"}, Handler: func(engine.Command) (engine.Outcome, error) {
		return engine.Outcome{}, errors.New("cannot start")
	}}
	if _, err := (mutmut.Engine{}).Run(context.Background(), setup(t, broken)); err == nil {
		t.Error("start error was swallowed")
	}
}

func TestDescriptions(t *testing.T) {
	dir := t.TempDir()
	enginetest.WriteFile(t, filepath.Join(dir, "a.py"), []byte("x = f(1)\ny = 2\nz = g()\nw = 4\n"))
	enginetest.WriteFile(t, filepath.Join(dir, "mutants/a.py.meta"), []byte(`{
		"exit_code_by_key":{"a.x_f__mutmut_1":0,"a.x_f__mutmut_2":0,"a.x_f__mutmut_3":0,"a.x_f__mutmut_4":0,"a.x_f__mutmut_5":0,"a.x_f__mutmut_6":0},
		"source_span_by_key":{"a.x_f__mutmut_1":[1,0,1,8],"a.x_f__mutmut_2":[2,0,2,5],"a.x_f__mutmut_3":[3,0,3,7],"a.x_f__mutmut_4":[4,0,4,5],"a.x_f__mutmut_5":[1],"a.x_f__mutmut_6":[2,0,2,5]}}`))
	shows := map[string]string{
		"a.x_f__mutmut_1": "--- a.py\n+++ a.py\n-x = f(1)\n+x = None\n",
		"a.x_f__mutmut_2": "--- a.py\n+++ a.py\n-y = 2\n+y = 2\n",
		"a.x_f__mutmut_3": "--- a.py\n+++ a.py\n-z = g()\n+z = \n",
		"a.x_f__mutmut_4": "--- a.py\n+++ a.py\n-w = 4\n+w = 4 or 1\n",
	}
	ms, err := mutmut.Load(dir, []string{"a.py"}, func(name string) string { return shows[name] })
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"`f(1)` became `None`", "mutated this line", "removed `g()`", "inserted `or 1`",
		"a mutation on this line (`mutmut show a.x_f__mutmut_6` shows it)"}
	if len(ms) != len(want) {
		t.Fatalf("got %d mutants, want %d (a span without a column is skipped)", len(ms), len(want))
	}
	for i, w := range want {
		if ms[i].Description != w {
			t.Errorf("mutant %d: description %q, want %q", i, ms[i].Description, w)
		}
	}
	if ms[4].Original != "y = 2" || ms[4].Mutated != "" {
		t.Errorf("without show output the source line is used: %+v", ms[4])
	}
}

func TestImportIgnoresOtherFiles(t *testing.T) {
	dir := t.TempDir()
	enginetest.WriteFile(t, filepath.Join(dir, "mutants/notes.txt"), []byte("x"))
	enginetest.WriteFile(t, filepath.Join(dir, "mutants/pkg/a.py"), []byte("x"))
	enginetest.WriteFile(t, filepath.Join(dir, "mutants/pkg/b.py.meta"), []byte(`{"exit_code_by_key":{"pkg.b.x_g__mutmut_1":1},"source_span_by_key":{"pkg.b.x_g__mutmut_1":[1,0,1,1]}}`))
	ms, err := mutmut.Engine{}.Import(dir, filepath.Join(dir, "mutants"))
	if err != nil || len(ms) != 1 || ms[0].File != "pkg/b.py" || ms[0].Status != mutant.Killed {
		t.Errorf("Import = %+v, %v", ms, err)
	}
	if _, err := (mutmut.Engine{}).Import(dir, filepath.Join(dir, "missing")); err == nil {
		t.Error("no error for a missing directory")
	}
}

func TestRunUsesShowOutput(t *testing.T) {
	exec := &enginetest.Exec{Paths: map[string]string{"mutmut": "m"}}
	req := setup(t, exec)
	exec.Handler = func(c engine.Command) (engine.Outcome, error) {
		if c.Args[0] == "run" {
			src, _ := os.ReadFile("testdata/mutants/src/pricing/core.py.meta")
			enginetest.WriteFile(t, filepath.Join(req.Root, "mutants/src/pricing/core.py.meta"), src)
			enginetest.WriteFile(t, filepath.Join(req.Root, "mutants/src/pricing/__init__.py.meta"), []byte("{}"))
			return engine.Outcome{}, nil
		}
		if c.Args[1] == "pricing.core.x_total__mutmut_3" {
			return engine.Outcome{Output: string(enginetest.ReadFile(t, "testdata/show_total_3.txt"))}, nil
		}
		return engine.Outcome{}, nil
	}
	ms, err := mutmut.Engine{}.Run(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, m := range ms {
		if m.Mutated == "if quantity > 10:" {
			found = true
		}
	}
	if !found {
		t.Error("the mutated line from `mutmut show` was not used")
	}
}

func TestRunSelectsChangedFunctions(t *testing.T) {
	exec := &enginetest.Exec{Paths: map[string]string{"mutmut": "/bin/mutmut"}}
	req := setup(t, exec)
	src := enginetest.ReadFile(t, "testdata/src/pricing/core.py")
	enginetest.WriteFile(t, filepath.Join(req.Root, "src/pricing/core.py"), src)
	lines := diffscope.LineSet{}
	lines.Add(8, 10)
	req.Scope = &diffscope.Scope{Files: map[string]diffscope.LineSet{"src/pricing/core.py": lines}}
	req.Files = []string{"src/pricing/core.py"}
	enginetest.WriteFile(t, filepath.Join(req.Root, "mutants/src/pricing/core.py.meta"), []byte("{}"))
	enginetest.WriteFile(t, filepath.Join(req.Root, "mutants/src/pricing/missing.py.meta"), []byte("{}"))
	if _, err := (mutmut.Engine{}).Run(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(exec.Calls[0].Args, " "); got != "run pricing.core.x_total__mutmut_*" {
		t.Errorf("run command: %s", got)
	}
	// Without a scope, or for a file that cannot be read, the whole module runs.
	exec.Calls = nil
	req.Scope = nil
	req.Files = []string{"src/pricing/missing.py"}
	if _, err := (mutmut.Engine{}).Run(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(exec.Calls[0].Args, " "); got != "run pricing.missing.x*" {
		t.Errorf("run command: %s", got)
	}
}

// mutmut skips files outside its source_paths without a word. They must not
// pass for clean, while a file excluded with do_not_mutate, which mutmut
// copies, is the user's own choice.
func TestRunReportsFilesMutmutDidNotSee(t *testing.T) {
	exec := &enginetest.Exec{Paths: map[string]string{"mutmut": "m"}}
	req := setup(t, exec)
	req.Files = []string{"src/pricing/core.py", "src/pricing/excluded.py", "tools/gen.py"}
	enginetest.WriteFile(t, filepath.Join(req.Root, "mutants/src/pricing/core.py.meta"), enginetest.ReadFile(t, "testdata/mutants/src/pricing/core.py.meta"))
	enginetest.WriteFile(t, filepath.Join(req.Root, "mutants/src/pricing/excluded.py"), []byte("x = 1\n"))
	ms, err := mutmut.Engine{}.Run(context.Background(), req)
	var f *engine.Failure
	if !errors.As(err, &f) || strings.Join(f.Files, " ") != "tools/gen.py" || !strings.Contains(f.Hint, "source_paths") {
		t.Errorf("err = %+v", err)
	}
	if len(ms) != 11 {
		t.Errorf("got %d mutants, want the 11 of the file that was checked", len(ms))
	}
}

func TestResultsStayOutOfGit(t *testing.T) {
	for name, own := range map[string]string{"new": "", "kept": "!keep.py\n"} {
		t.Run(name, func(t *testing.T) {
			exec := &enginetest.Exec{Paths: map[string]string{"mutmut": "/bin/mutmut"}, Handler: func(c engine.Command) (engine.Outcome, error) {
				enginetest.WriteFile(t, filepath.Join(c.Dir, "mutants/a.py"), []byte("x"))
				return engine.Outcome{ExitCode: 1}, nil
			}}
			req := setup(t, exec)
			ignore := filepath.Join(req.Root, "mutants/.gitignore")
			want := "# mutmut's results are not source.\n*\n"
			if own != "" {
				enginetest.WriteFile(t, ignore, []byte(own))
				want = own
			}
			_, _ = mutmut.Engine{}.Run(context.Background(), req)
			if got := string(enginetest.ReadFile(t, ignore)); got != want {
				t.Errorf(".gitignore = %q, want %q", got, want)
			}
		})
	}
}
