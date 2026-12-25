//go:build unix

package schedule

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// configureExecProcess puts the command in its own process group so cancellation
// kills the whole process tree, including grandchildren that would otherwise
// keep stdout/stderr pipes open.
func configureExecProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			// The process already finished; report it as done so os/exec
			// does not inject a spurious cancellation error.
			return os.ErrProcessDone
		}
		return err
	}
}
