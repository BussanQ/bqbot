//go:build unix

package driver

import (
	"os/exec"
	"syscall"
)

func configureLocalProcess(cmd *exec.Cmd) {
	// Stop pipelines and foreground children together when the turn ends.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
