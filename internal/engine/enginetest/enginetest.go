// Package enginetest provides test doubles for engine adapters.
package enginetest

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/visparashar/bugdecoy/internal/engine"
)

// Exec is a fake engine.Executor. Handler decides what each command does;
// Paths lists the executables LookPath finds.
type Exec struct {
	Paths   map[string]string
	Handler func(c engine.Command) (engine.Outcome, error)

	mu    sync.Mutex
	Calls []engine.Command
}

// Run records the command and delegates to Handler.
func (e *Exec) Run(_ context.Context, c engine.Command, log io.Writer) (engine.Outcome, error) {
	e.mu.Lock()
	e.Calls = append(e.Calls, c)
	e.mu.Unlock()
	if e.Handler == nil {
		return engine.Outcome{}, nil
	}
	out, err := e.Handler(c)
	if log != nil {
		_, _ = io.WriteString(log, out.Output)
	}
	return out, err
}

// LookPath finds names listed in Paths.
func (e *Exec) LookPath(name string) (string, error) {
	if p, ok := e.Paths[name]; ok {
		return p, nil
	}
	return "", fmt.Errorf("%s: %w", name, exec.ErrNotFound)
}

// Last returns the most recent command, failing the test if there is none.
func (e *Exec) Last(t testing.TB) engine.Command {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.Calls) == 0 {
		t.Fatal("no command was run")
	}
	return e.Calls[len(e.Calls)-1]
}

// Arg returns the value after flag in args, or "".
func Arg(args []string, flag string) string {
	for i, a := range args {
		if a == flag && i+1 < len(args) {
			return args[i+1]
		}
		if strings.HasPrefix(a, flag+"=") {
			return strings.TrimPrefix(a, flag+"=")
		}
	}
	return ""
}

// WriteFile writes data to path, creating directories, failing t on error.
func WriteFile(t testing.TB, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// ReadFile reads path, failing t on error.
func ReadFile(t testing.TB, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// Git runs git in dir for test setup, failing t on error. Commits use a
// fixed throwaway identity so tests never depend on the user's git config.
func Git(t testing.TB, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.invalid",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.invalid",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// Repo creates a git repository in a temp dir with an initial commit of
// base, then writes head on top without committing. It returns the root.
func Repo(t testing.TB, base, head map[string]string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	dir := t.TempDir()
	Git(t, dir, "init", "-q", "-b", "main")
	for p, c := range base {
		WriteFile(t, filepath.Join(dir, p), []byte(c))
	}
	Git(t, dir, "add", "-A")
	Git(t, dir, "commit", "-q", "--allow-empty", "-m", "base")
	for p, c := range head {
		WriteFile(t, filepath.Join(dir, p), []byte(c))
	}
	return dir
}
