package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"
)

const stopsOnSignalKey = "gombit:stops-on-signal"

// stopsOnSignal annotates a command that runs until a signal stops it.
var stopsOnSignal = map[string]string{stopsOnSignalKey: "true"}

// SignalContext returns a context that SIGINT, SIGTERM or SIGHUP cancels, for
// the main of a gombit binary to pass to ExecuteRoot. ExitCode needs it to know
// which signal it was.
func SignalContext(parent context.Context) (context.Context, context.CancelFunc) {
	signals := []os.Signal{os.Interrupt, syscall.SIGTERM}
	// The commands gombit runs are in process groups of their own, which a
	// closing terminal does not reach. Under nohup the signal stays ignored.
	if !signal.Ignored(syscall.SIGHUP) {
		signals = append(signals, syscall.SIGHUP)
	}
	ctx, cancel := context.WithCancelCause(parent)
	received := make(chan os.Signal, 1)
	signal.Notify(received, signals...)
	go func() {
		select {
		case sig := <-received:
			cancel(signalError{sig})
		case <-ctx.Done():
		}
	}()
	return ctx, func() {
		signal.Stop(received)
		cancel(nil)
	}
}

// ExitCode is the exit status for the error ExecuteRoot returned: 0 without
// one, 128 plus the signal's number when a signal stopped the command before it
// finished (130 for SIGINT, 143 for SIGTERM), and 1 for any other error.
func ExitCode(err error) int {
	var interrupted *interruptedError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &interrupted):
		return 128 + int(interrupted.signal)
	default:
		return 1
	}
}

// signalError is the cause of a context that a signal canceled.
type signalError struct{ os.Signal }

func (e signalError) Error() string { return "signal: " + e.String() }

// interruptedError is a command that was canceled before it finished.
type interruptedError struct {
	signal syscall.Signal
	err    error
}

func newInterruptedError(ctx context.Context, err error) error {
	interrupted := &interruptedError{signal: syscall.SIGINT, err: err}
	var cause signalError
	if errors.As(context.Cause(ctx), &cause) {
		if sig, ok := cause.Signal.(syscall.Signal); ok {
			interrupted.signal = sig
		}
	}
	return interrupted
}

// Error has no Unwrap beside it: see ExecuteRoot.
func (e *interruptedError) Error() string {
	return fmt.Sprintf("interrupted before it finished: %v", e.err)
}
