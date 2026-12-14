//go:build !windows

package provider

import (
	"os/exec"
	"syscall"
)

// configureProcess puts the CLI in its own process group and makes a cancelled turn kill the whole group, so the
// tools the CLI started (shells, dev servers) do not outlive a cancel.
func configureProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil {
			return cmd.Process.Kill()
		}
		return nil
	}
}
