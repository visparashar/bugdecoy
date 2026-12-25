package engine_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/visparashar/catchcheck/internal/engine"
	"github.com/visparashar/catchcheck/internal/engine/enginetest"
)

func TestFailureError(t *testing.T) {
	f := &engine.Failure{Engine: "pit", Reason: "mvn not found", Hint: "install maven"}
	if got := f.Error(); got != "pit: mvn not found (install maven)" {
		t.Errorf("Error() = %q", got)
	}
	f.Hint = ""
	if got := f.Error(); got != "pit: mvn not found" {
		t.Errorf("Error() without hint = %q", got)
	}
}

func TestTail(t *testing.T) {
	if got := engine.Tail("a\nb\nc\nd\n", 2); got != "c\nd" {
		t.Errorf("Tail = %q", got)
	}
	if got := engine.Tail("a\nb", 5); got != "a\nb" {
		t.Errorf("Tail of short text = %q", got)
	}
}

func TestCommandString(t *testing.T) {
	c := engine.Command{Name: "mvn", Args: []string{"-B", "test"}}
	if c.String() != "mvn -B test" {
		t.Errorf("String() = %q", c.String())
	}
}

func TestSourceLines(t *testing.T) {
	dir := t.TempDir()
	enginetest.WriteFile(t, filepath.Join(dir, "src/a.go"), []byte("package a\n\n\tx := 1  \n"))
	s := &engine.SourceLines{Root: dir}
	if got := s.Line("src/a.go", 3); got != "x := 1" {
		t.Errorf("Line = %q", got)
	}
	if got := s.Raw("src/a.go", 3); got != "\tx := 1  " {
		t.Errorf("Raw = %q", got)
	}
	for _, n := range []int{0, 4} {
		if s.Line("src/a.go", n) != "" || s.Raw("src/a.go", n) != "" {
			t.Errorf("line %d out of range returned text", n)
		}
	}
	if s.Line("missing.go", 1) != "" {
		t.Error("missing file returned text")
	}
}

func TestFindUpAndGroupByModule(t *testing.T) {
	dir := t.TempDir()
	enginetest.WriteFile(t, filepath.Join(dir, "go.mod"), nil)
	enginetest.WriteFile(t, filepath.Join(dir, "tools/go.mod"), nil)
	groups, orphans := engine.GroupByModule(dir, []string{"a.go", "pkg/b.go", "tools/c.go", "tools/x/d.go"}, "go.mod")
	want := map[string][]string{".": {"a.go", "pkg/b.go"}, "tools": {"tools/c.go", "tools/x/d.go"}}
	if !reflect.DeepEqual(groups, want) || len(orphans) != 0 {
		t.Errorf("groups = %v, orphans = %v", groups, orphans)
	}
	if got := engine.SortedKeys(groups); !reflect.DeepEqual(got, []string{".", "tools"}) {
		t.Errorf("SortedKeys = %v", got)
	}
	empty := t.TempDir()
	if _, orphans := engine.GroupByModule(empty, []string{"x/a.go"}, "go.mod"); len(orphans) != 1 {
		t.Errorf("orphans = %v", orphans)
	}
}

func TestPathHelpers(t *testing.T) {
	if engine.RelTo(".", "a/b.go") != "a/b.go" || engine.RelTo("mod", "mod/a.go") != "a.go" {
		t.Error("RelTo is wrong")
	}
	if engine.Join(".", "a.go") != "a.go" || engine.Join("", "a.go") != "a.go" || engine.Join("m", "a.go") != "m/a.go" {
		t.Error("Join is wrong")
	}
	if !engine.HasExt("a.ts", ".js", ".ts") || engine.HasExt("a.tsx", ".ts") {
		t.Error("HasExt is wrong")
	}
	if !engine.InDir("src/tests/a.py", "tests") || engine.InDir("tests.py", "tests") || engine.InDir("src/testsuite/a.py", "tests") {
		t.Error("InDir is wrong")
	}
}

func TestOSExecutor(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	var log bytes.Buffer
	out, err := engine.OSExecutor{}.Run(context.Background(),
		engine.Command{Dir: t.TempDir(), Name: "sh", Args: []string{"-c", "echo out; echo err >&2; echo $X; exit 7"}, Env: []string{"X=set"}}, &log)
	if err != nil {
		t.Fatal(err)
	}
	if out.ExitCode != 7 {
		t.Errorf("exit code = %d, want 7", out.ExitCode)
	}
	for _, want := range []string{"out", "err", "set"} {
		if !strings.Contains(out.Output, want) || !strings.Contains(log.String(), want) {
			t.Errorf("output lacks %q: %q", want, out.Output)
		}
	}
	if _, err := (engine.OSExecutor{}).Run(context.Background(), engine.Command{Name: "/no/such/binary"}, nil); err == nil {
		t.Error("no error for a missing binary")
	}
	if _, err := (engine.OSExecutor{}).LookPath("sh"); err != nil {
		t.Error(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := (engine.OSExecutor{}).Run(ctx, engine.Command{Name: "sh", Args: []string{"-c", "sleep 5"}}, nil); err == nil {
		t.Error("no error for a cancelled context")
	}
}

func TestSourceLinesBoundsAndLongLines(t *testing.T) {
	dir := t.TempDir()
	long := strings.Repeat("y", 300*1024)
	enginetest.WriteFile(t, filepath.Join(dir, "a.txt"), []byte("first\n"+long+"\nlast"))
	s := &engine.SourceLines{Root: dir}
	if s.Line("a.txt", 1) != "first" || s.Raw("a.txt", 1) != "first" {
		t.Error("first line not returned")
	}
	if s.Line("a.txt", 3) != "last" || s.Raw("a.txt", 3) != "last" {
		t.Error("last line not returned")
	}
	if len(s.Line("a.txt", 2)) != len(long) {
		t.Error("a long line was cut or lost")
	}
}

func TestFindUpStopsAtRoot(t *testing.T) {
	dir := t.TempDir()
	if _, ok := engine.FindUp(dir, "a/b/c", "go.mod"); ok {
		t.Error("found a marker that does not exist")
	}
	enginetest.WriteFile(t, filepath.Join(dir, "go.mod"), nil)
	if rel, ok := engine.FindUp(dir, "a/b/c", "go.mod"); !ok || rel != "." {
		t.Errorf("FindUp = %q, %v", rel, ok)
	}
	if rel, ok := engine.FindUp(dir, "", "go.mod"); !ok || rel != "" {
		t.Errorf("FindUp from the root = %q, %v", rel, ok)
	}
}

func TestOSExecutorWithoutLog(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	out, err := engine.OSExecutor{}.Run(context.Background(), engine.Command{Name: "sh", Args: []string{"-c", "echo quiet"}}, nil)
	if err != nil || out.ExitCode != 0 || !strings.Contains(out.Output, "quiet") {
		t.Errorf("Run without a log = %+v, %v", out, err)
	}
}

// Mutation tools start test runners. Cancelling must stop those too, even
// when they ignore the polite signal, instead of waiting for them.
//
// The scripts loop over short sleeps: a process that is being started while
// the signal is sent can miss it, and must not decide how long this takes.
func TestCancelStopsTheWholeProcessTree(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh and process groups")
	}
	for name, tt := range map[string]struct {
		script string
		atMost time.Duration
	}{
		"polite":   {"sh -c 'echo started; for i in 1 2 3 4 5 6 7 8 9 10; do sleep 0.5; done; touch survived' & wait", 2 * time.Second},
		"stubborn": {"trap '' TERM; sh -c 'trap \"\" TERM; echo started; for i in 1 2 3 4 5 6 7 8 9 10; do sleep 3; done; touch survived'", 6 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			started := time.Now()
			_, err := engine.OSExecutor{}.Run(ctx, engine.Command{Dir: dir, Name: "sh", Args: []string{"-c", tt.script}},
				writerFunc(func(p []byte) (int, error) { cancel(); return len(p), nil }))
			if !errors.Is(err, context.Canceled) {
				t.Errorf("err = %v, want context.Canceled", err)
			}
			if took := time.Since(started); took > tt.atMost {
				t.Errorf("Run returned %v after the cancel", took)
			}
			if _, err := os.Stat(filepath.Join(dir, "survived")); err == nil {
				t.Error("a process outlived the cancel")
			}
		})
	}
}

// A cancelled tool may clean up after itself, and what it leaves running
// without telling anyone is stopped as well.
func TestCancelLetsTheToolCleanUp(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh and process groups")
	}
	t.Parallel()
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// "started" comes from the process that is left running, once it ignores
	// the signal, so that only the final kill can stop it.
	script := `trap 'sleep 0.3; touch cleaned; exit' TERM
(trap '' TERM; echo started; exec >/dev/null 2>&1; sleep 1.5; touch survived) &
while :; do sleep 0.05; done`
	_, err := engine.OSExecutor{}.Run(ctx, engine.Command{Dir: dir, Name: "sh", Args: []string{"-c", script}},
		writerFunc(func(p []byte) (int, error) { cancel(); return len(p), nil }))
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "cleaned")); err != nil {
		t.Error("the tool was killed before it could clean up")
	}
	time.Sleep(2 * time.Second)
	if _, err := os.Stat(filepath.Join(dir, "survived")); err == nil {
		t.Error("a process outlived the cancel")
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }
