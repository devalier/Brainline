//go:build !windows

package agent

import (
	"os/exec"
	"syscall"
)

// group makes stopping an agent also stop every program it started.
func group(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGTERM) }
}
func killGroup(c *exec.Cmd) {
	if c.Process != nil {
		_ = syscall.Kill(-c.Process.Pid, syscall.SIGKILL)
	}
}

func shell(cmd string) (string, []string) { return "sh", []string{"-c", cmd} }
