//go:build unix

package impactdemo

import (
	"os/exec"
	"syscall"
)

// isolate puts cmd in its own process group and makes cancellation kill
// the whole group, so git's helpers (git-remote-https) die with it.
func isolate(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
