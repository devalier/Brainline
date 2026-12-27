package agent

import (
	"os/exec"
	"strconv"
)

func group(c *exec.Cmd) {
	c.Cancel = func() error {
		return exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(c.Process.Pid)).Run()
	}
}
func killGroup(*exec.Cmd) {}

func shell(cmd string) (string, []string) { return "cmd", []string{"/C", cmd} }
