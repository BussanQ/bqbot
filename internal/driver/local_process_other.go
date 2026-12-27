//go:build !unix

package driver

import "os/exec"

// Use CommandContext's process cancellation on platforms without Unix process groups.
func configureLocalProcess(cmd *exec.Cmd) {}
