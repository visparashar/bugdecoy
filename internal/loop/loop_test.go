package loop_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/visparashar/bugdecoy/internal/diffscope"
	"github.com/visparashar/bugdecoy/internal/engine"
	"github.com/visparashar/bugdecoy/internal/engine/enginetest"
	"github.com/visparashar/bugdecoy/internal/loop"
	"github.com/visparashar/bugdecoy/internal/mutant"
)

// fakeEngine owns .go files and reports whatever its results function says.
type fakeEngine struct {
	name    string // default "fake"
	results func(req engine.Request) ([]mutant.Mutant, error)
	calls   int
	files   []string
}

func (f *fakeEngine) Name() string {
	if f.name != "" {
		return f.name
	}
	return "fake"
}
func (f *fakeEngine) Language() string      { return "Fake" }
func (f *fakeEngine) Tool() string          { return "FakeTool" }
func (f *fakeEngine) Owns(path string) bool { return strings.HasSuffix(path, ".go") }
func (f *fakeEngine) Run(_ context.Context, req engine.Request) ([]mutant.Mutant, error) {
	f.calls++
	f.files = req.Files
	return f.results(req)
}

const base = "package calc\n\nfunc Keep() int { return 1 }\n"
const head = base + "\nfunc Total(q int) int {\n\tif q >= 10 {\n\t\treturn q * 9\n\t}\n\treturn q * 10\n}\n"

func repo(t *testing.T) string {
	return enginetest.Repo(t, map[string]string{"calc.go": base, "README.md": "x"}, map[string]string{"calc.go": head, "notes.txt": "y"})
}

func options(root string, e engine.Engine) loop.Options {
	clock := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	return loop.Options{Root: root, Base: "main", Engines: []engine.Engine{e},
		Now: func() time.Time { clock = clock.Add(time.Second); return clock }}
}

func survivedAt(line int, desc string) mutant.Mutant {
	return mutant.Mutant{Engine: "fake", File: "calc.go", Line: line, Mutator: "M", Description: desc, Status: mutant.Survived}
}

func TestRunScopesAndWritesReports(t *testing.T) {
	root := repo(t)
	e := &fakeEngine{results: func(engine.Request) ([]mutant.Mutant, error) {
		return []mutant.Mutant{
			survivedAt(6, "`>=` became `>`"),
			{Engine: "fake", File: "calc.go", Line: 7, Mutator: "M", Description: "d", Status: mutant.Killed},
			survivedAt(3, "outside the change"),
			{Engine: "fake", File: "other.go", Line: 6, Status: mutant.Survived},
		}, nil
	}}
	r, err := loop.Run(context.Background(), options(root, e))
	if err != nil {
		t.Fatal(err)
	}
	if len(e.files) != 1 || e.files[0] != "calc.go" {
		t.Errorf("engine got files %v", e.files)
	}
	if len(r.Mutants) != 2 {
		t.Fatalf("kept %d mutants, want the 2 on changed lines", len(r.Mutants))
	}
	m := r.Mutants[0]
	if m.Original != "if q >= 10 {" || m.Kind != mutant.KindBoundary || m.Hint == "" || m.Key == "" {
		t.Errorf("mutant not enriched: %+v", m)
	}
	if r.ChangedFiles != 2 || r.Base != "main" || r.Summary.Survived != 1 || r.Duration <= 0 {
		t.Errorf("report = %+v", r)
	}
	if len(r.Engines) != 1 || r.Engines[0].Status != mutant.EngineOK || r.Engines[0].Mutants != 2 {
		t.Errorf("engines = %+v", r.Engines)
	}
	state := filepath.Join(root, ".bugdecoy")
	for _, f := range []string{loop.ReportJSON, loop.ReportMD, loop.BaselineJSON, ".gitignore"} {
		if _, err := os.Stat(filepath.Join(state, f)); err != nil {
			t.Errorf("%s not written: %v", f, err)
		}
	}
	// The state directory must not show up as a change on the next run.
	again, err := loop.Run(context.Background(), options(root, e))
	if err != nil {
		t.Fatal(err)
	}
	if again.ChangedFiles != 2 {
		t.Errorf("state directory leaked into the diff: %d files", again.ChangedFiles)
	}
}

func TestRunSkipsEnginesWithoutFiles(t *testing.T) {
	root := enginetest.Repo(t, map[string]string{"a.txt": "a"}, map[string]string{"a.txt": "b"})
	e := &fakeEngine{results: func(engine.Request) ([]mutant.Mutant, error) { return nil, nil }}
	r, err := loop.Run(context.Background(), options(root, e))
	if err != nil {
		t.Fatal(err)
	}
	if e.calls != 0 || len(r.Engines) != 0 {
		t.Errorf("engine ran without owned files: calls %d, engines %v", e.calls, r.Engines)
	}
}

func TestRunRecordsEngineFailure(t *testing.T) {
	root := repo(t)
	for _, err := range []error{
		&engine.Failure{Engine: "fake", Reason: "tool missing", Hint: "install it", Log: "log tail"},
		errors.New("unexpected"),
	} {
		e := &fakeEngine{results: func(engine.Request) ([]mutant.Mutant, error) { return nil, err }}
		r, runErr := loop.Run(context.Background(), options(root, e))
		if runErr != nil {
			t.Fatal(runErr)
		}
		if !r.Failed() || r.Engines[0].Reason == "" {
			t.Errorf("failure not recorded: %+v", r.Engines)
		}
		if strings.Join(r.Engines[0].Files, " ") != "calc.go" {
			t.Errorf("unchecked files = %v, want all of them", r.Engines[0].Files)
		}
	}
}

func TestRunStopsWhenCancelled(t *testing.T) {
	root := repo(t)
	ctx, cancel := context.WithCancel(context.Background())
	e := &fakeEngine{results: func(engine.Request) ([]mutant.Mutant, error) {
		cancel()
		return nil, errors.New("killed")
	}}
	if _, err := loop.Run(ctx, options(root, e)); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
}

func TestRunNeedsEnginesAndValidBase(t *testing.T) {
	root := repo(t)
	if _, err := loop.Run(context.Background(), loop.Options{Root: root, Base: "main"}); err == nil {
		t.Error("no error without engines")
	}
	opts := options(root, &fakeEngine{})
	opts.Base = "missing"
	if _, err := loop.Run(context.Background(), opts); err == nil {
		t.Error("no error for an unknown base")
	}
}

func TestVerifyClosesTheLoop(t *testing.T) {
	root := repo(t)
	strong := false
	e := &fakeEngine{results: func(engine.Request) ([]mutant.Mutant, error) {
		m := survivedAt(6, "`>=` became `>`")
		if strong {
			m.Status, m.KilledBy = mutant.Killed, []string{"TestBoundary"}
		}
		return []mutant.Mutant{m}, nil
	}}
	opts := options(root, e)
	verifyOpts := opts
	verifyOpts.Base = "" // verify compares with the baseline's merge base
	if _, err := loop.Verify(context.Background(), verifyOpts); !errors.Is(err, loop.ErrNoBaseline) {
		t.Fatalf("verify before run: %v", err)
	}
	first, err := loop.Run(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	v, err := loop.Verify(context.Background(), verifyOpts)
	if err != nil {
		t.Fatal(err)
	}
	if v.Passed() || len(v.StillEscaped) != 1 {
		t.Fatalf("weak tests passed verify: %+v", v)
	}
	// The agent adds a test and shifts the code down by two lines.
	enginetest.WriteFile(t, filepath.Join(root, "calc.go"), []byte(strings.Replace(head, "func Total", "// Total sums.\n// More.\nfunc Total", 1)))
	strong = true
	e.results = func(engine.Request) ([]mutant.Mutant, error) {
		m := survivedAt(8, "`>=` became `>`")
		m.Status = mutant.Killed
		return []mutant.Mutant{m}, nil
	}
	v, err = loop.Verify(context.Background(), verifyOpts)
	if err != nil {
		t.Fatal(err)
	}
	if !v.Passed() || len(v.NowKilled) != 1 || v.NowKilled[0].Key != first.Mutants[0].Key {
		t.Fatalf("verify did not match the moved mutant: %+v", v)
	}
	for _, f := range []string{loop.VerifyJSON, loop.VerifyMD} {
		if _, err := os.Stat(filepath.Join(root, ".bugdecoy", f)); err != nil {
			t.Errorf("%s not written", f)
		}
	}
	if v.Current.Base != first.MergeBase {
		t.Errorf("verify compared with %q, want the baseline's merge base", v.Current.Base)
	}
}

func TestLoadReportErrors(t *testing.T) {
	dir := t.TempDir()
	if _, err := loop.LoadReport(filepath.Join(dir, "none.json")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing file: %v", err)
	}
	bad := filepath.Join(dir, "bad.json")
	enginetest.WriteFile(t, bad, []byte("{"))
	if _, err := loop.LoadReport(bad); err == nil {
		t.Error("no error for invalid JSON")
	}
	opts := options(repo(t), &fakeEngine{})
	enginetest.WriteFile(t, filepath.Join(opts.Root, ".bugdecoy", loop.BaselineJSON), []byte("{"))
	if _, err := loop.Verify(context.Background(), opts); err == nil || errors.Is(err, loop.ErrNoBaseline) {
		t.Errorf("corrupt baseline: %v", err)
	}
}

func TestDefaultsUseRealDependencies(t *testing.T) {
	root := repo(t)
	t.Chdir(root)
	e := &fakeEngine{results: func(req engine.Request) ([]mutant.Mutant, error) {
		if _, ok := req.Exec.(engine.OSExecutor); !ok {
			t.Errorf("executor = %T", req.Exec)
		}
		if _, ok := req.Git.(diffscope.ExecGit); !ok {
			t.Errorf("git = %T", req.Git)
		}
		return nil, nil
	}}
	if _, err := loop.Run(context.Background(), loop.Options{Base: "main", Engines: []engine.Engine{e}}); err != nil {
		t.Fatal(err)
	}
	if e.calls != 1 {
		t.Error("engine did not run")
	}
}

func TestEngineArgsReachTheEngineAndVerifyReusesThem(t *testing.T) {
	root := repo(t)
	var got [][]string
	e := &fakeEngine{results: func(req engine.Request) ([]mutant.Mutant, error) {
		got = append(got, req.Args)
		return []mutant.Mutant{survivedAt(6, "`>=` became `>`")}, nil
	}}
	opts := options(root, e)
	opts.EngineArgs = map[string][]string{"fake": {"--fast"}, "other": {"--no"}}
	r, err := loop.Run(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.EngineArgs["fake"]) != 1 {
		t.Errorf("report does not record the arguments: %+v", r.EngineArgs)
	}
	verifyOpts := options(root, e)
	verifyOpts.Base = ""
	if _, err := loop.Verify(context.Background(), verifyOpts); err != nil {
		t.Fatal(err)
	}
	verifyOpts.EngineArgs = map[string][]string{"fake": {"--slow"}}
	if _, err := loop.Verify(context.Background(), verifyOpts); err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0][0] != "--fast" || got[1][0] != "--fast" || got[2][0] != "--slow" {
		t.Errorf("engine saw %v, want the run's arguments reused, then the new ones", got)
	}
}

func TestVerifyFailsWhenTheCodeIsRemovedInsteadOfTested(t *testing.T) {
	root := repo(t)
	e := &fakeEngine{results: func(engine.Request) ([]mutant.Mutant, error) {
		return []mutant.Mutant{survivedAt(6, "`>=` became `>`")}, nil
	}}
	if _, err := loop.Run(context.Background(), options(root, e)); err != nil {
		t.Fatal(err)
	}
	enginetest.WriteFile(t, filepath.Join(root, "calc.go"), []byte(base))
	v, err := loop.Verify(context.Background(), options(root, e))
	if err != nil {
		t.Fatal(err)
	}
	if v.Passed() || len(v.Gone) != 1 {
		t.Errorf("reverting the code passed: %+v", v)
	}
}

func TestVerifyCannotPassForEnginesItLeftOut(t *testing.T) {
	survive := func(req engine.Request) ([]mutant.Mutant, error) {
		return []mutant.Mutant{survivedAt(6, "`>=` became `>`")}, nil
	}
	kill := func(req engine.Request) ([]mutant.Mutant, error) {
		m := survivedAt(6, "`>=` became `>`")
		m.Status = mutant.Killed
		return []mutant.Mutant{m}, nil
	}
	broken := func(req engine.Request) ([]mutant.Mutant, error) {
		return nil, &engine.Failure{Engine: "fake", Reason: "tool missing"}
	}
	other := &fakeEngine{name: "other", results: func(engine.Request) ([]mutant.Mutant, error) { return nil, nil }}
	for name, tt := range map[string]struct {
		run    func(engine.Request) ([]mutant.Mutant, error)
		passed bool
		open   int
	}{
		"escaped mutants": {survive, false, 1},
		"no result yet":   {broken, false, 0},
		"all caught":      {kill, true, 0},
	} {
		root := repo(t)
		if _, err := loop.Run(context.Background(), options(root, &fakeEngine{results: tt.run})); err != nil {
			t.Fatal(err)
		}
		v, err := loop.Verify(context.Background(), options(root, other))
		if err != nil {
			t.Fatal(err)
		}
		if v.Passed() != tt.passed || v.Current.Failed() == tt.passed || len(v.NotChecked) != tt.open || len(v.Gone) != 0 {
			t.Errorf("%s: passed %v, not checked %d, gone %d, engines %+v", name, v.Passed(), len(v.NotChecked), len(v.Gone), v.Current.Engines)
		}
	}
}

func TestRunKeepsPartialResults(t *testing.T) {
	root := repo(t)
	e := &fakeEngine{results: func(engine.Request) ([]mutant.Mutant, error) {
		return []mutant.Mutant{survivedAt(6, "`>=` became `>`")}, &engine.Failure{Engine: "fake", Reason: "skipped one", Files: []string{"tools/x.go"}}
	}}
	r, err := loop.Run(context.Background(), options(root, e))
	if err != nil {
		t.Fatal(err)
	}
	if !r.Failed() || len(r.Escaped()) != 1 || r.Engines[0].Mutants != 1 || strings.Join(r.Engines[0].Files, " ") != "tools/x.go" {
		t.Errorf("report = %+v", r)
	}
}

func TestEngineNotesReachTheReportAndTheUser(t *testing.T) {
	root := repo(t)
	e := &fakeEngine{results: func(req engine.Request) ([]mutant.Mutant, error) {
		req.Note("deleted the build output")
		return []mutant.Mutant{survivedAt(6, "`>=` became `>`")}, nil
	}}
	opts := options(root, e)
	var notes strings.Builder
	opts.Notes = &notes
	r, err := loop.Run(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Engines) != 1 || len(r.Engines[0].Notes) != 1 {
		t.Fatalf("engines: %+v", r.Engines)
	}
	if notes.String() != "Note (fake): deleted the build output\n" {
		t.Errorf("notes written: %q", notes.String())
	}
	md := string(enginetest.ReadFile(t, filepath.Join(root, ".bugdecoy", loop.ReportMD)))
	if !strings.Contains(md, "- **Note (fake):** deleted the build output") {
		t.Errorf("report lacks the note:\n%s", md)
	}
}
