//go:build !windows

package procgroup

import (
	"os/exec"
	"syscall"
)

// Prepare makes cmd start in a process group of its own, and in a session of its
// own, without the terminal. In a background group of the terminal's session a
// program that asks for a password there is stopped by the kernel (SIGTTIN), and
// the command would wait for it forever. Without a terminal it fails at once.
func Prepare(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setsid = true
}

// Signal asks cmd and everything in its group to stop (SIGTERM).
func Signal(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
}

// Kill kills cmd and everything in its group.
func Kill(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
}

// alive reports whether a process of cmd's group is left.
func alive(cmd *exec.Cmd) bool {
	return syscall.Kill(-cmd.Process.Pid, 0) == nil
}
