//go:build !windows

package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestMainProcess is not a test: the test below runs this binary again, and
// this function makes that process gombit.
func TestMainProcess(t *testing.T) {
	args := os.Getenv("GOMBIT_TEST_MAIN_ARGS")
	if args == "" {
		t.Skip("only runs as a child of TestInterruptedBuild")
	}
	os.Args = append([]string{"gombit"}, strings.Fields(args)...)
	main()
	os.Exit(0)
}

// An interrupted build fails, with the signal's exit status, and leaves none of
// the package manager's processes behind (#511).
func TestInterruptedBuild(t *testing.T) {
	t.Parallel()
	bin := t.TempDir()
	hang := []byte("#!/bin/sh\nsleep 300 &\necho $! >\"$PIDFILE\"\nwait\n")
	for _, manager := range []string{"npm", "pnpm"} {
		// #nosec G306 -- an executable script.
		if err := os.WriteFile(filepath.Join(bin, manager), hang, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		signal syscall.Signal
		code   int
	}{{syscall.SIGINT, 130}, {syscall.SIGTERM, 143}, {syscall.SIGHUP, 129}} {
		t.Run(tc.signal.String(), func(t *testing.T) {
			t.Parallel()
			if signal.Ignored(tc.signal) {
				t.Skip("ignored in this process, as under nohup")
			}
			app := t.TempDir()
			for _, name := range []string{"frontend/package.json", "frontend/node_modules/x", "cmd/server/main.go", "internal/web/embed.go"} {
				path := filepath.Join(app, name)
				if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			pidFile := filepath.Join(t.TempDir(), "pid")
			cmd := exec.Command(os.Args[0], "-test.run=^TestMainProcess$") // #nosec G204 G702 -- this test binary
			cmd.Dir = app
			cmd.Env = append(os.Environ(), "GOMBIT_TEST_MAIN_ARGS=build --embed", "PIDFILE="+pidFile,
				"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			var child int
			waitUntil(t, "the package manager to start", func() bool {
				data, _ := os.ReadFile(pidFile) // #nosec G304 -- in t.TempDir
				var err error
				child, err = strconv.Atoi(strings.TrimSpace(string(data)))
				return err == nil
			})
			if err := cmd.Process.Signal(tc.signal); err != nil {
				t.Fatal(err)
			}
			_ = cmd.Wait()
			if got := cmd.ProcessState.ExitCode(); got != tc.code {
				t.Errorf("exit status %d, want %d; stderr: %s", got, tc.code, stderr.String())
			}
			if !strings.Contains(stderr.String(), "interrupted before it finished: gombit build") {
				t.Errorf("stderr = %q, want it to say the build was interrupted", stderr.String())
			}
			waitUntil(t, "the package manager's child to be gone", func() bool {
				return errors.Is(syscall.Kill(child, 0), syscall.ESRCH)
			})
		})
	}
}

func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}
