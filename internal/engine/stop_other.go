//go:build !unix

package engine

import (
	"os/exec"
	"time"
)

// stopTree does nothing here: cancelling stops the tool itself, but processes
// the tool started may outlive it.
func stopTree(*exec.Cmd, time.Duration) (done func()) { return func() {} }
