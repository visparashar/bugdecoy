//go:build unix

package engine

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// stopTree makes cancelling cmd's context stop every process cmd started:
// it puts them in a process group of their own, asks the group to stop and
// kills what is left after grace. Call the returned function once cmd is done.
func stopTree(cmd *exec.Cmd, grace time.Duration) (done func()) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var force *time.Timer
	cmd.Cancel = func() error {
		group := -cmd.Process.Pid
		force = time.AfterFunc(grace, func() { _ = syscall.Kill(group, syscall.SIGKILL) })
		if err := syscall.Kill(group, syscall.SIGTERM); !errors.Is(err, syscall.ESRCH) {
			return err
		}
		return os.ErrProcessDone
	}
	return func() {
		if force == nil {
			return
		}
		force.Stop()
		// Anything still alive no longer has a tool waiting for it.
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
