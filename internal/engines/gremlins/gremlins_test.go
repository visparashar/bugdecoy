package gremlins_test

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/visparashar/catchcheck/internal/diffscope"
	"github.com/visparashar/catchcheck/internal/engine"
	"github.com/visparashar/catchcheck/internal/engine/enginetest"
	"github.com/visparashar/catchcheck/internal/engines/gremlins"
	"github.com/visparashar/catchcheck/internal/mutant"
)

func TestOwns(t *testing.T) {
	e := gremlins.Engine{}
	for path, want := range map[string]bool{
		"pricing.go": true, "internal/x/y.go": true,
		"pricing_test.go": false, "vendor/a/b.go": false, "testdata/fixture.go": false, "main.rs": false,
	} {
		if got := e.Owns(path); got != want {
			t.Errorf("Owns(%q) = %v", path, got)
		}
	}
	if e.Name() != "gremlins" || e.Language() != "Go" || e.Tool() != "Gremlins" {
		t.Error("identity is wrong")
	}
}

func TestParseRecordedReport(t *testing.T) {
	ms, err := gremlins.Engine{}.Import("", "testdata/report.json")
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 4 {
		t.Fatalf("got %d mutants, want 4", len(ms))
	}
	m := ms[0]
	if m.File != "pricing.go" || m.Line != 6 || m.Column != 14 || m.Function != "Total" || m.Status != mutant.Survived {
		t.Errorf("first mutant = %+v", m)
	}
	if m.Kind != mutant.KindBoundary || m.Description != "conditionals boundary: `>=` became `>`" {
		t.Errorf("kind %q, description %q", m.Kind, m.Description)
	}
	if m.Original != "if quantity >= 10 {" || m.Mutated != "if quantity > 10 {" {
		t.Errorf("original %q, mutated %q", m.Original, m.Mutated)
	}
	if len(m.CoveredBy) != 1 || m.CoveredBy[0] != "example.com/pricing.TestTotal" {
		t.Errorf("covered by %v", m.CoveredBy)
	}
}

func TestParseStatusesAndModulePrefix(t *testing.T) {
	data := `{"files":[{"file_name":"sub/a.go","mutations":[` +
		`{"type":"T","status":"KILLED","line":1},{"type":"T","status":"NOT COVERED","line":2},` +
		`{"type":"T","status":"TIMED OUT","line":3},{"type":"T","status":"RUN TIMED OUT","line":4},` +
		`{"type":"T","status":"NOT VIABLE","line":5},{"type":"T","status":"SKIPPED","line":6},` +
		`{"type":"T","status":"ERRORED","line":7},{"type":"T","status":"FLAKY","line":8}]}]}`
	ms, err := gremlins.Parse([]byte(data), "tools")
	if err != nil {
		t.Fatal(err)
	}
	want := []mutant.Status{mutant.Killed, mutant.NoCoverage, mutant.Timeout, mutant.Timeout,
		mutant.NotViable, mutant.Skipped, mutant.Error, mutant.Error}
	for i, m := range ms {
		if m.Status != want[i] {
			t.Errorf("line %d: status %q, want %q", m.Line, m.Status, want[i])
		}
		if m.File != "tools/sub/a.go" {
			t.Errorf("file %q", m.File)
		}
	}
	if _, err := gremlins.Parse([]byte("not json"), "."); err == nil {
		t.Error("no error for invalid JSON")
	}
}

func request(t *testing.T, exec *enginetest.Exec) engine.Request {
	root := t.TempDir()
	enginetest.WriteFile(t, filepath.Join(root, "go.mod"), []byte("module x\n"))
	return engine.Request{
		Root:    root,
		Scope:   &diffscope.Scope{MergeBase: "abc123"},
		Files:   []string{"pricing.go"},
		WorkDir: t.TempDir(),
		Exec:    exec,
	}
}

func TestRunPassesDiffAndReadsOutput(t *testing.T) {
	report := enginetest.ReadFile(t, "testdata/report.json")
	exec := &enginetest.Exec{Paths: map[string]string{"gremlins": "/bin/gremlins"}}
	exec.Handler = func(c engine.Command) (engine.Outcome, error) {
		enginetest.WriteFile(t, enginetest.Arg(c.Args, "--output"), report)
		return engine.Outcome{}, nil
	}
	req := request(t, exec)
	req.Args = []string{"--workers=1"}
	ms, err := gremlins.Engine{}.Run(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if got := exec.Last(t).Args; got[len(got)-1] != "--workers=1" {
		t.Errorf("extra arguments not passed: %v", got)
	}
	if len(ms) != 4 {
		t.Fatalf("got %d mutants", len(ms))
	}
	c := exec.Last(t)
	if c.Name != "/bin/gremlins" || enginetest.Arg(c.Args, "--diff") != "abc123" || c.Dir != req.Root {
		t.Errorf("command = %+v", c)
	}
}

func TestRunFailures(t *testing.T) {
	missing := &enginetest.Exec{}
	if _, err := (gremlins.Engine{}).Run(context.Background(), request(t, missing)); !isFailure(err, "not found") {
		t.Errorf("missing binary: %v", err)
	}

	crash := &enginetest.Exec{Paths: map[string]string{"gremlins": "g"}, Handler: func(engine.Command) (engine.Outcome, error) {
		return engine.Outcome{ExitCode: 1, Output: "coverage failed"}, nil
	}}
	var f *engine.Failure
	_, err := gremlins.Engine{}.Run(context.Background(), request(t, crash))
	if !errors.As(err, &f) || !strings.Contains(f.Log, "coverage failed") {
		t.Errorf("exit 1: %v", err)
	}

	noReport := &enginetest.Exec{Paths: map[string]string{"gremlins": "g"}}
	if _, err := (gremlins.Engine{}).Run(context.Background(), request(t, noReport)); !isFailure(err, "no report") {
		t.Errorf("no report: %v", err)
	}

	nothingWalked := &enginetest.Exec{Paths: map[string]string{"gremlins": "g"}, Handler: func(engine.Command) (engine.Outcome, error) {
		return engine.Outcome{ExitCode: 20}, nil
	}}
	if ms, err := (gremlins.Engine{}).Run(context.Background(), request(t, nothingWalked)); err != nil || len(ms) != 0 {
		t.Errorf("exit 20 should mean no mutants: %v, %v", ms, err)
	}

	cantStart := &enginetest.Exec{Paths: map[string]string{"gremlins": "g"}, Handler: func(engine.Command) (engine.Outcome, error) {
		return engine.Outcome{}, errors.New("exec format error")
	}}
	if _, err := (gremlins.Engine{}).Run(context.Background(), request(t, cantStart)); err == nil {
		t.Error("start error was swallowed")
	}

	req := request(t, &enginetest.Exec{Paths: map[string]string{"gremlins": "g"}})
	req.Root = t.TempDir() // no go.mod anywhere
	if _, err := (gremlins.Engine{}).Run(context.Background(), req); !isFailure(err, "no go.mod") {
		t.Errorf("no module: %v", err)
	}
}

func isFailure(err error, contains string) bool {
	var f *engine.Failure
	return errors.As(err, &f) && strings.Contains(f.Error(), contains)
}

func TestParseDescriptionWithoutVisibleChange(t *testing.T) {
	data := `{"files":[{"file_name":"a.go","mutations":[{"type":"INVERT_LOOPCTRL","status":"LIVED","line":3,"original":"break","mutated":"break"}]}]}`
	ms, err := gremlins.Parse([]byte(data), ".")
	if err != nil || len(ms) != 1 {
		t.Fatalf("Parse = %v, %v", ms, err)
	}
	if ms[0].Description != "invert loopctrl" {
		t.Errorf("description = %q", ms[0].Description)
	}
	data = `{"files":[{"file_name":"a.go","mutations":[{"type":"X","status":"LIVED","line":3,"original":"a","mutated":""}]}]}`
	if ms, _ := gremlins.Parse([]byte(data), "."); ms[0].Description != "x: `a` became ``" {
		t.Errorf("description = %q", ms[0].Description)
	}
}

func TestRunReportsFilesOutsideAnyModule(t *testing.T) {
	report := enginetest.ReadFile(t, "testdata/report.json")
	exec := &enginetest.Exec{Paths: map[string]string{"gremlins": "g"}}
	exec.Handler = func(c engine.Command) (engine.Outcome, error) {
		enginetest.WriteFile(t, enginetest.Arg(c.Args, "--output"), report)
		return engine.Outcome{}, nil
	}
	req := request(t, exec)
	req.Root = t.TempDir()
	enginetest.WriteFile(t, filepath.Join(req.Root, "svc/go.mod"), []byte("module x\n"))
	req.Files = []string{"scripts/gen.go", "svc/pricing.go"}
	ms, err := gremlins.Engine{}.Run(context.Background(), req)
	var f *engine.Failure
	if !errors.As(err, &f) || strings.Join(f.Files, " ") != "scripts/gen.go" {
		t.Errorf("err = %v", err)
	}
	if len(ms) != 4 {
		t.Errorf("got %d mutants, want the 4 of the module that was checked", len(ms))
	}
}
