package cargomutants_test

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/visparashar/catchcheck/internal/diffscope"
	"github.com/visparashar/catchcheck/internal/engine"
	"github.com/visparashar/catchcheck/internal/engine/enginetest"
	"github.com/visparashar/catchcheck/internal/engines/cargomutants"
	"github.com/visparashar/catchcheck/internal/mutant"
)

func TestOwns(t *testing.T) {
	e := cargomutants.Engine{}
	for path, want := range map[string]bool{
		"src/lib.rs": true, "crates/core/src/x.rs": true,
		"tests/it.rs": false, "benches/b.rs": false, "examples/e.rs": false, "build.rs": false, "src/lib.go": false,
	} {
		if got := e.Owns(path); got != want {
			t.Errorf("Owns(%q) = %v", path, got)
		}
	}
	if e.Name() != "cargo-mutants" || e.Language() != "Rust" || e.Tool() != "cargo-mutants" {
		t.Error("identity is wrong")
	}
}

func TestImportRecordedOutcomes(t *testing.T) {
	for _, path := range []string{"testdata/mutants.out", "testdata/mutants.out/outcomes.json"} {
		ms, err := cargomutants.Engine{}.Import("", path)
		if err != nil {
			t.Fatal(err)
		}
		if len(ms) != 8 {
			t.Fatalf("%s: got %d mutants, want 8", path, len(ms))
		}
		var missed, caught int
		for _, m := range ms {
			switch m.Status {
			case mutant.Survived:
				missed++
			case mutant.Killed:
				caught++
			}
			if m.File != "src/lib.rs" || m.Function != "total" || m.Engine != "cargo-mutants" {
				t.Errorf("mutant = %+v", m)
			}
		}
		if missed != 6 || caught != 2 {
			t.Errorf("missed %d, caught %d; want 6 and 2", missed, caught)
		}
	}
}

func TestParseDetails(t *testing.T) {
	ms, err := cargomutants.Engine{}.Import("", "testdata/mutants.out")
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, m := range ms {
		if m.Description == "replace >= with < in total" {
			found = true
			if m.Line != 4 || m.Kind != mutant.KindCondition || m.Mutated != "if quantity < 10 {" {
				t.Errorf("mutant = %+v", m)
			}
		}
	}
	if !found {
		t.Error("the >= mutant is missing")
	}
}

func TestParseStatuses(t *testing.T) {
	data := `{"outcomes":[{"scenario":"Baseline","summary":"Success"},` +
		`{"scenario":{"Mutant":{"name":"src/a.rs:1:1: replace f -> bool with true","file":"src/a.rs","span":{"start":{"line":1,"column":1}},"genre":"FnValue"}},"summary":"Timeout"},` +
		`{"scenario":{"Mutant":{"name":"x","file":"src/a.rs","span":{"start":{"line":2,"column":1}},"genre":"FnValue"}},"summary":"Unviable"},` +
		`{"scenario":{"Mutant":{"name":"x","file":"src/a.rs","span":{"start":{"line":3,"column":1}},"genre":"FnValue"}},"summary":"Failure"}]}`
	ms, err := cargomutants.Parse([]byte(data), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []mutant.Status{mutant.Timeout, mutant.NotViable, mutant.Error}
	if len(ms) != len(want) {
		t.Fatalf("got %d mutants", len(ms))
	}
	for i, m := range ms {
		if m.Status != want[i] || m.File != "src/a.rs" {
			t.Errorf("mutant %d = %+v", i, m)
		}
	}
	if ms[0].Description != "replace f -> bool with true" {
		t.Errorf("description %q", ms[0].Description)
	}
	if _, err := cargomutants.Parse([]byte("{"), nil); err == nil {
		t.Error("no error for invalid JSON")
	}
}

func TestLoadWithoutOutput(t *testing.T) {
	ms, err := cargomutants.Load(t.TempDir())
	if err != nil || ms != nil {
		t.Errorf("Load of an empty dir = %v, %v", ms, err)
	}
}

// setup makes a repository with the given Cargo.toml files and one changed
// source file next to each of the packages, and a request for those files.
// Cargo reports the workspace that workspaces gives for a package directory,
// or the package itself. handler answers the cargo mutants calls.
func setup(t *testing.T, packages []string, workspaces map[string]string, handler func(engine.Command) (engine.Outcome, error)) (engine.Request, *enginetest.Exec) {
	base, head := map[string]string{}, map[string]string{}
	files := map[string]diffscope.LineSet{}
	for _, p := range packages {
		base[engine.Join(p, "Cargo.toml")] = "[package]\n"
		base[engine.Join(p, "src/lib.rs")] = "old\n"
		head[engine.Join(p, "src/lib.rs")] = "new\n"
		files[engine.Join(p, "src/lib.rs")] = diffscope.LineSet{1: {}}
	}
	root := enginetest.Repo(t, base, head)
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	exec := &enginetest.Exec{Paths: map[string]string{"cargo": "/bin/cargo", "cargo-mutants": "/bin/cargo-mutants"}}
	exec.Handler = func(c engine.Command) (engine.Outcome, error) {
		if c.Args[0] != "locate-project" {
			return handler(c)
		}
		dir := c.Dir
		if rel, _ := filepath.Rel(real, dir); workspaces[filepath.ToSlash(rel)] != "" {
			dir = filepath.Join(real, workspaces[filepath.ToSlash(rel)])
		}
		return engine.Outcome{Output: "/not/a/manifest\nwarning: something\n" + filepath.Join(dir, "Cargo.toml") + "\n"}, nil
	}
	scope := &diffscope.Scope{Root: root, MergeBase: "main", Files: files}
	return engine.Request{Root: root, Scope: scope, Files: scope.Paths(nil), WorkDir: t.TempDir(), Exec: exec, Git: diffscope.ExecGit{}}, exec
}

// mutate answers a cargo mutants call with one missed mutant in file.
func mutate(t *testing.T, c engine.Command, file string) (engine.Outcome, error) {
	enginetest.WriteFile(t, filepath.Join(enginetest.Arg(c.Args, "--output"), "mutants.out", "outcomes.json"), []byte(
		`{"outcomes":[{"scenario":{"Mutant":{"name":"x","file":"`+file+`","span":{"start":{"line":1,"column":1}},"genre":"FnValue"}},"summary":"MissedMutant"}]}`))
	return engine.Outcome{ExitCode: 2}, nil
}

func mutantRuns(t *testing.T, exec *enginetest.Exec) (dirs, patches []string) {
	for _, c := range exec.Calls {
		if c.Args[0] == "mutants" {
			dirs = append(dirs, c.Dir)
			patches = append(patches, string(enginetest.ReadFile(t, enginetest.Arg(c.Args, "--in-diff"))))
		}
	}
	return dirs, patches
}

func paths(ms []mutant.Mutant) string {
	var out []string
	for _, m := range ms {
		out = append(out, m.File)
	}
	return strings.Join(out, " ")
}

func TestRunWritesPatchAndReadsOutcomes(t *testing.T) {
	outcomes := enginetest.ReadFile(t, "testdata/mutants.out/outcomes.json")
	req, exec := setup(t, []string{"."}, nil, func(c engine.Command) (engine.Outcome, error) {
		enginetest.WriteFile(t, filepath.Join(enginetest.Arg(c.Args, "--output"), "mutants.out", "outcomes.json"), outcomes)
		return engine.Outcome{ExitCode: 2}, nil
	})
	req.Args = []string{"--jobs", "2"}
	ms, err := cargomutants.Engine{}.Run(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 8 || ms[0].File != "src/lib.rs" {
		t.Fatalf("got %d mutants: %s", len(ms), paths(ms))
	}
	args := strings.Join(exec.Last(t).Args, " ")
	if !strings.HasPrefix(args, "mutants --workspace ") || !strings.HasSuffix(args, " --jobs 2") {
		t.Errorf("command = %s", args)
	}
	if _, patches := mutantRuns(t, exec); !strings.Contains(patches[0], "+++ b/src/lib.rs") {
		t.Errorf("patch:\n%s", patches[0])
	}
}

// Members of one workspace run once, from its root.
func TestRunGroupsMembersByWorkspace(t *testing.T) {
	req, exec := setup(t, []string{"crates/core", "crates/util"}, map[string]string{"crates/core": ".", "crates/util": "."},
		func(c engine.Command) (engine.Outcome, error) { return mutate(t, c, "crates/core/src/lib.rs") })
	ms, err := cargomutants.Engine{}.Run(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	dirs, patches := mutantRuns(t, exec)
	if len(dirs) != 1 || filepath.Base(dirs[0]) != filepath.Base(req.Root) {
		t.Fatalf("ran in %v, want the workspace root once", dirs)
	}
	for _, want := range []string{"+++ b/crates/core/src/lib.rs", "+++ b/crates/util/src/lib.rs"} {
		if !strings.Contains(patches[0], want) {
			t.Errorf("patch lacks %q:\n%s", want, patches[0])
		}
	}
	if paths(ms) != "crates/core/src/lib.rs" {
		t.Errorf("mutants in %s", paths(ms))
	}
}

// Crates that share no workspace each get a run of their own.
func TestRunChecksEverySeparateCrate(t *testing.T) {
	req, exec := setup(t, []string{"svc-a", "svc-b"}, nil,
		func(c engine.Command) (engine.Outcome, error) { return mutate(t, c, "src/lib.rs") })
	ms, err := cargomutants.Engine{}.Run(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if paths(ms) != "svc-a/src/lib.rs svc-b/src/lib.rs" {
		t.Errorf("mutants in %q, want both crates", paths(ms))
	}
	dirs, patches := mutantRuns(t, exec)
	if len(dirs) != 2 || filepath.Base(dirs[0]) != "svc-a" || filepath.Base(dirs[1]) != "svc-b" {
		t.Fatalf("ran in %v", dirs)
	}
	for _, p := range patches {
		if strings.Count(p, "+++ ") != 1 || !strings.Contains(p, "+++ b/src/lib.rs") {
			t.Errorf("patch is not limited to its own crate:\n%s", p)
		}
	}
}

// With -C pointing at one member, the workspace is above the project root.
func TestRunInsideAWorkspace(t *testing.T) {
	req, exec := setup(t, []string{"crates/core"}, map[string]string{"crates/core": "."},
		func(c engine.Command) (engine.Outcome, error) { return mutate(t, c, "crates/core/src/lib.rs") })
	req.Root = filepath.Join(req.Root, "crates", "core")
	req.Files = []string{"src/lib.rs"}
	ms, err := cargomutants.Engine{}.Run(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if paths(ms) != "src/lib.rs" {
		t.Errorf("mutants in %q, want paths relative to the project", paths(ms))
	}
	if _, patches := mutantRuns(t, exec); !strings.Contains(patches[0], "+++ b/crates/core/src/lib.rs") {
		t.Errorf("patch is not relative to the workspace:\n%s", patches[0])
	}
}

func TestRunReportsFilesOutsideAnyPackage(t *testing.T) {
	req, _ := setup(t, []string{"svc-a"}, nil,
		func(c engine.Command) (engine.Outcome, error) { return mutate(t, c, "src/lib.rs") })
	req.Files = append(req.Files, "scripts/gen.rs")
	ms, err := cargomutants.Engine{}.Run(context.Background(), req)
	var f *engine.Failure
	if !errors.As(err, &f) || len(f.Files) != 1 || f.Files[0] != "scripts/gen.rs" {
		t.Errorf("err = %v", err)
	}
	if len(ms) != 1 {
		t.Errorf("the other crate's %d mutants were lost", len(ms))
	}
}

func TestRunFailures(t *testing.T) {
	both := map[string]string{"cargo": "c", "cargo-mutants": "m"}
	cases := map[string]struct {
		paths map[string]string
		exit  int
		want  string
	}{
		"no cargo":         {map[string]string{}, 0, "cargo was not found"},
		"no cargo-mutants": {map[string]string{"cargo": "c"}, 0, "not installed"},
		"red baseline":     {both, 4, "tests fail"},
		"usage error":      {both, 1, "code 1"},
	}
	for name, tc := range cases {
		req, exec := setup(t, []string{"."}, nil, func(engine.Command) (engine.Outcome, error) {
			return engine.Outcome{ExitCode: tc.exit}, nil
		})
		exec.Paths = tc.paths
		_, err := cargomutants.Engine{}.Run(context.Background(), req)
		var f *engine.Failure
		if !errors.As(err, &f) || !strings.Contains(f.Error(), tc.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, failing := range []string{"locate-project", "mutants"} {
		req, exec := setup(t, []string{"."}, nil, nil)
		exec.Handler = func(c engine.Command) (engine.Outcome, error) {
			if c.Args[0] == failing {
				return engine.Outcome{}, errors.New("cannot start")
			}
			return engine.Outcome{}, nil
		}
		if _, err := (cargomutants.Engine{}).Run(context.Background(), req); err == nil {
			t.Errorf("cargo %s: the start error was swallowed", failing)
		}
	}
}

// When Cargo cannot say, the package itself is tried, so that cargo-mutants
// gets to explain what is wrong.
func TestRunWithoutAnAnswerFromCargo(t *testing.T) {
	req, exec := setup(t, []string{"crates/core"}, nil, nil)
	exec.Handler = func(engine.Command) (engine.Outcome, error) {
		return engine.Outcome{ExitCode: 101, Output: "error: current package believes it's in a workspace when it's not\n"}, nil
	}
	_, err := cargomutants.Engine{}.Run(context.Background(), req)
	var f *engine.Failure
	if !errors.As(err, &f) || !strings.Contains(f.Log, "believes it's in a workspace") {
		t.Errorf("err = %v", err)
	}
	if dir := exec.Last(t).Dir; filepath.Base(dir) != "core" {
		t.Errorf("ran in %s", dir)
	}
}

func TestParseNameWithoutPositionAndMissingDiffReader(t *testing.T) {
	data := `{"outcomes":[{"scenario":{"Mutant":{"name":"odd name","file":"src/a.rs","span":{"start":{"line":1,"column":1}},"genre":"FnValue"}},"summary":"MissedMutant","diff_path":"diff/a.diff"}]}`
	ms, err := cargomutants.Parse([]byte(data), nil)
	if err != nil || len(ms) != 1 {
		t.Fatalf("Parse = %v, %v", ms, err)
	}
	if ms[0].Description != "odd name" || ms[0].Mutated != "" {
		t.Errorf("mutant = %+v", ms[0])
	}
}

func TestMutatedLineSkipsFileHeader(t *testing.T) {
	dir := t.TempDir()
	enginetest.WriteFile(t, filepath.Join(dir, "outcomes.json"), []byte(`{"outcomes":[{"scenario":{"Mutant":{"name":"src/a.rs:1:1: x","file":"src/a.rs","span":{"start":{"line":1,"column":1}},"genre":"FnValue"}},"summary":"MissedMutant","diff_path":"d.diff"},`+
		`{"scenario":{"Mutant":{"name":"src/a.rs:2:1: y","file":"src/a.rs","span":{"start":{"line":2,"column":1}},"genre":"FnValue"}},"summary":"MissedMutant","diff_path":"missing.diff"}]}`))
	enginetest.WriteFile(t, filepath.Join(dir, "d.diff"), []byte("--- a/src/a.rs\n+++ b/src/a.rs\n@@ -1 +1 @@\n-x\n+  y   /* ~ changed by cargo-mutants ~ */  z\n"))
	ms, err := cargomutants.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if ms[0].Mutated != "y z" || ms[1].Mutated != "" {
		t.Errorf("mutated lines = %q, %q", ms[0].Mutated, ms[1].Mutated)
	}
}
