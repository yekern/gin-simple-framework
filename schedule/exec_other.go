//go:build !unix

package schedule

import "os/exec"

// configureExecProcess keeps exec.CommandContext's default Cancel (kill the
// direct child). runExec sets WaitDelay so grandchildren holding pipes cannot
// block Wait indefinitely.
func configureExecProcess(cmd *exec.Cmd) {}
