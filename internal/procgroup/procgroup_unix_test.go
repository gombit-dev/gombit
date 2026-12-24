//go:build !windows

package procgroup

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// startTree runs script until it has written a pid to $PIDFILE, cancels, and
// returns that pid and Run's result.
func startTree(t *testing.T, script string, killAfter time.Duration) (int, error) {
	t.Helper()
	pidFile := filepath.Join(t.TempDir(), "pid")
	cmd := exec.Command("sh", "-c", script) // #nosec G204 -- a script of this test
	cmd.Env = append(os.Environ(), "PIDFILE="+pidFile)
	// A buffer, as CombinedOutput uses: Wait then also waits for every process
	// that has the output open.
	cmd.Stdout = new(strings.Builder)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- run(ctx, cmd, killAfter) }()

	var pid int
	waitFor(t, "the script to start", func() bool {
		data, _ := os.ReadFile(pidFile) // #nosec G304 -- in t.TempDir
		var err error
		pid, err = strconv.Atoi(strings.TrimSpace(string(data)))
		return err == nil
	})
	cancel()
	select {
	case err := <-done:
		return pid, err
	case <-time.After(10 * time.Second):
		t.Fatal("run did not return after the cancellation")
		return 0, nil
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func TestRunStopsTheWholeTree(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, script string }{
		{"a child of the command", `sleep 300 & echo $! >"$PIDFILE"; wait`},
		{"a child that ignores SIGTERM", `(trap '' TERM; exec sleep 300) & echo $! >"$PIDFILE"; wait`},
		{"a child without the output", `(trap '' TERM; exec sleep 300) >/dev/null 2>&1 & echo $! >"$PIDFILE"; wait`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pid, err := startTree(t, tc.script, 300*time.Millisecond)
			if !errors.Is(err, context.Canceled) {
				t.Errorf("run() = %v, want context.Canceled", err)
			}
			waitFor(t, "the child to be gone", func() bool { return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) })
		})
	}
}

// The processes get time to clean up, also after the command itself has exited.
func TestRunLetsTheTreeCleanUp(t *testing.T) {
	t.Parallel()
	marker := filepath.Join(t.TempDir(), "cleaned")
	script := `(trap 'sleep 0.3; echo ok >"` + marker + `"; exit' TERM; echo $PPID >"$PIDFILE"; while :; do sleep 0.05; done) >/dev/null 2>&1 & wait`
	if _, err := startTree(t, script, 5*time.Second); !errors.Is(err, context.Canceled) {
		t.Fatalf("run() = %v, want context.Canceled", err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("the child was killed before it could clean up: %v", err)
	}
}

// With the terminal, a program that asks for a password on it would be stopped
// for good. A test has no terminal, so this checks the session.
func TestRunStartsTheCommandWithoutTheTerminal(t *testing.T) {
	t.Parallel()
	cmd := exec.Command("sh", "-c", "read x") // waits for stdin to close
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	Prepare(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	sid, err := unix.Getsid(cmd.Process.Pid)
	if err != nil || sid != cmd.Process.Pid {
		t.Errorf("session = %d, %v; want one of its own, %d", sid, err, cmd.Process.Pid)
	}
	_ = stdin.Close()
	_ = cmd.Wait()
}

func TestRunReturnsTheCommandsResult(t *testing.T) {
	t.Parallel()
	out, err := CombinedOutput(context.Background(), exec.Command("sh", "-c", "echo out; echo err >&2"))
	if err != nil || string(out) != "out\nerr\n" {
		t.Fatalf("CombinedOutput() = %q, %v", out, err)
	}
	var exit *exec.ExitError
	if err := Run(context.Background(), exec.Command("sh", "-c", "exit 7")); !errors.As(err, &exit) || exit.ExitCode() != 7 {
		t.Fatalf("Run() = %v, want exit status 7", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := Run(ctx, exec.Command("no-such-command")); !errors.Is(err, context.Canceled) {
		t.Fatalf("Run() with a canceled context = %v, want context.Canceled", err)
	}
}
