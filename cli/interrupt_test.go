package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/gombit-dev/gombit/dev"
)

func TestExecuteRootReportsAnInterruptedCommand(t *testing.T) {
	failure := errors.New("disk full")
	for _, tc := range []struct {
		name   string
		cancel bool
		err    error
		want   string // of the error; "" for none
		code   int
	}{
		{"finished", false, nil, "", 0},
		{"failed", false, failure, "disk full", 1},
		{"canceled by the command itself", false, context.Canceled, "context canceled", 1},
		{"interrupted", true, fmt.Errorf("task: %w", context.Canceled), "interrupted before it finished: task: context canceled", 130},
		{"interrupted, reported another way", true, errors.New("signal: killed"), "interrupted before it finished: signal: killed", 130},
		{"finished in spite of the signal", true, nil, "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			root := NewRoot(io.Discard, io.Discard)
			AddCommand(root, &Command{Use: "task", RunE: func(*Command, []string) error {
				if tc.cancel {
					cancel()
				}
				return tc.err
			}})
			err := ExecuteRoot(ctx, root, []string{"task"})
			if got := fmt.Sprint(err); (tc.want == "") != (err == nil) || (err != nil && got != tc.want) {
				t.Fatalf("ExecuteRoot() = %v, want %q", err, tc.want)
			}
			// The main of an older app exits 0 on context.Canceled.
			if tc.cancel && errors.Is(err, context.Canceled) {
				t.Errorf("ExecuteRoot() = %v, which is context.Canceled", err)
			}
			if got := ExitCode(err); got != tc.code {
				t.Errorf("ExitCode() = %d, want %d", got, tc.code)
			}
		})
	}
}

// A signal is how gombit dev is stopped, also while it installs the frontend.
func TestDevStoppedBySignalSucceeds(t *testing.T) {
	old := RunDev
	t.Cleanup(func() { RunDev = old })
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"stopped", fmt.Errorf("dev: npm install: %w", context.Canceled), ""},
		{"failed to stop", errors.New("dev: timed out"), "timed out"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			RunDev = func(context.Context, dev.Options) error {
				cancel()
				return tc.err
			}
			err := ExecuteRoot(ctx, NewRoot(io.Discard, io.Discard), []string{"dev", "--http", ":8080"})
			if tc.want == "" {
				if err != nil {
					t.Fatalf("dev = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) || ExitCode(err) != 1 {
				t.Fatalf("dev = %v (exit %d), want its own failure and 1", err, ExitCode(err))
			}
		})
	}
}
