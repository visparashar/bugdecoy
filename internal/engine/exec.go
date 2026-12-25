package engine

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"sync"
	"time"
)

// stopGrace is how long a cancelled tool gets to clean up after itself
// before it is killed.
const stopGrace = 3 * time.Second

// OSExecutor runs real processes.
type OSExecutor struct{}

// Run implements Executor. Mutation tools start test runners, which start
// more processes, so cancelling ctx stops the whole tree and not only the tool.
func (OSExecutor) Run(ctx context.Context, c Command, log io.Writer) (Outcome, error) {
	cmd := exec.CommandContext(ctx, c.Name, c.Args...)
	cmd.Dir = c.Dir
	cmd.Env = append(os.Environ(), c.Env...)
	var buf bytes.Buffer
	w := io.Writer(&buf)
	if log != nil {
		w = io.MultiWriter(&buf, log)
	}
	sw := &syncWriter{w: w}
	cmd.Stdout, cmd.Stderr = sw, sw
	stopped := stopTree(cmd, stopGrace)
	err := cmd.Run()
	stopped()
	out := Outcome{Output: buf.String()}
	var exitErr *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exitErr):
		out.ExitCode = exitErr.ExitCode()
	default:
		return out, err
	}
	if ctx.Err() != nil {
		return out, ctx.Err()
	}
	return out, nil
}

// LookPath implements Executor.
func (OSExecutor) LookPath(name string) (string, error) { return exec.LookPath(name) }

// syncWriter serialises writes from stdout and stderr, which the os/exec
// package may perform from two goroutines.
type syncWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}
