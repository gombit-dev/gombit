//go:build windows

package procgroup

import (
	"os/exec"
)

// Windows has no POSIX process groups. Teardown uses `taskkill /T` so
// grandchildren (air rebuilds, npm/pnpm → node/vite) exit with the child.
// CREATE_NEW_PROCESS_GROUP is not used; it does not make Process.Kill
// terminate the tree.

// Prepare does nothing on Windows.
func Prepare(_ *exec.Cmd) {}

// Signal asks cmd and its descendants to stop.
func Signal(cmd *exec.Cmd) error {
	return taskkillTree(cmd, false)
}

// Kill terminates cmd and its descendants.
func Kill(cmd *exec.Cmd) error {
	return taskkillTree(cmd, true)
}

func taskkillTree(cmd *exec.Cmd, force bool) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	args := windowsTaskkillArgs(cmd.Process.Pid, force)
	return exec.Command("taskkill", args...).Run() //nolint:gosec // fixed taskkill invocation
}

// alive is false: taskkill finds descendants through cmd, which has exited.
func alive(*exec.Cmd) bool { return false }
