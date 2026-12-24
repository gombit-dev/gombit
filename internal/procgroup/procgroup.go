// Package procgroup runs child processes so that stopping one stops everything
// it started: npm's node, air's server, go's compilers.
package procgroup

import (
	"bytes"
	"context"
	"os/exec"
	"strconv"
	"time"
)

// killAfter is how long the processes of a canceled command get to stop before
// they are killed.
const killAfter = 3 * time.Second

// Run starts cmd in its own process group and waits for it. When ctx is
// canceled it stops the group, kills what is left of it after a few seconds,
// and returns ctx.Err().
//
// cmd must not come from exec.CommandContext, which would kill cmd's own
// process first and leave the others.
func Run(ctx context.Context, cmd *exec.Cmd) error {
	return run(ctx, cmd, killAfter)
}

// CombinedOutput is Run, returning what cmd printed to stdout and stderr.
func CombinedOutput(ctx context.Context, cmd *exec.Cmd) ([]byte, error) {
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := Run(ctx, cmd)
	return out.Bytes(), err
}

func run(ctx context.Context, cmd *exec.Cmd, killAfter time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	Prepare(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	stopped := make(chan struct{})
	var err error
	go func() {
		err = cmd.Wait()
		close(stopped)
	}()
	select {
	case <-stopped:
		return err
	case <-ctx.Done():
	}

	_ = Signal(cmd)
	deadline := time.After(killAfter)
	poll := time.NewTicker(10 * time.Millisecond)
	defer poll.Stop()
	exited := stopped
	for exited != nil || alive(cmd) {
		select {
		case <-exited:
			exited = nil
		case <-poll.C:
		case <-deadline:
			_ = Kill(cmd)
			// A process that left the group can still hold the output open, and
			// Wait waits for that.
			select {
			case <-stopped:
			case <-time.After(killAfter):
			}
			return ctx.Err()
		}
	}
	return ctx.Err()
}

// windowsTaskkillArgs builds `taskkill` flags that terminate a PID and its
// descendants. Used by the Windows implementation; tested on all platforms.
func windowsTaskkillArgs(pid int, force bool) []string {
	args := []string{"/T"}
	if force {
		args = append(args, "/F")
	}
	return append(args, "/PID", strconv.Itoa(pid))
}
