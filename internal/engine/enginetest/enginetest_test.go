package enginetest_test

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/visparashar/bugdecoy/internal/engine"
	"github.com/visparashar/bugdecoy/internal/engine/enginetest"
)

func TestExec(t *testing.T) {
	e := &enginetest.Exec{Paths: map[string]string{"go": "/bin/go"}}
	if p, err := e.LookPath("go"); err != nil || p != "/bin/go" {
		t.Errorf("LookPath(go) = %q, %v", p, err)
	}
	if _, err := e.LookPath("mvn"); err == nil {
		t.Error("found a binary that is not listed")
	}
	if out, err := e.Run(context.Background(), engine.Command{Name: "a"}, nil); err != nil || out.ExitCode != 0 {
		t.Errorf("Run without handler = %+v, %v", out, err)
	}
	var log bytes.Buffer
	e.Handler = func(c engine.Command) (engine.Outcome, error) {
		return engine.Outcome{ExitCode: 3, Output: "hello"}, errors.New("x")
	}
	out, err := e.Run(context.Background(), engine.Command{Name: "b"}, &log)
	if err == nil || out.ExitCode != 3 || log.String() != "hello" {
		t.Errorf("Run = %+v, %v, log %q", out, err, log.String())
	}
	if e.Last(t).Name != "b" || len(e.Calls) != 2 {
		t.Errorf("calls = %+v", e.Calls)
	}
}

func TestArg(t *testing.T) {
	args := []string{"run", "--diff", "abc", "-DtargetClasses=a.B*", "--last"}
	for flag, want := range map[string]string{"--diff": "abc", "-DtargetClasses": "a.B*", "--last": "", "--none": ""} {
		if got := enginetest.Arg(args, flag); got != want {
			t.Errorf("Arg(%q) = %q, want %q", flag, got, want)
		}
	}
}

func TestFilesAndRepo(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a/b/c.txt")
	enginetest.WriteFile(t, p, []byte("hi"))
	if string(enginetest.ReadFile(t, p)) != "hi" {
		t.Error("round trip failed")
	}
	root := enginetest.Repo(t, map[string]string{"x.txt": "1"}, map[string]string{"y.txt": "2"})
	if got := enginetest.Git(t, root, "status", "--porcelain"); got != "?? y.txt" {
		t.Errorf("status = %q", got)
	}
	if got := enginetest.Git(t, root, "log", "--format=%an <%ae>"); got != "test <test@example.invalid>" {
		t.Errorf("author = %q", got)
	}
}
