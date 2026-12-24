package dev

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gombit-dev/gombit/internal/devinstance"
)

// gombit dev refuses an address another program has, before it starts or
// installs anything (#510).
func TestRunRefusesAnAddressInUse(t *testing.T) {
	t.Parallel()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	_, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatalf("split: %v", err)
	}

	// ":port" is the default form: the backend listens on every address, the
	// other program only on the loopback one.
	for _, addr := range []string{listener.Addr().String(), ":" + port, "0.0.0.0:" + port} {
		stdout := &syncBuffer{}
		err := Run(context.Background(), Options{
			WorkDir:  writeDevApp(t),
			HTTPAddr: addr,
			Stdout:   stdout,
			LookPath: func(file string) (string, error) { return file, nil },
			Command: func(string, ...string) *exec.Cmd {
				t.Error("a process was started")
				return nil
			},
			Generate: func(context.Context, []byte) error {
				t.Error("the client was regenerated")
				return nil
			},
		})
		if err == nil {
			t.Fatalf("Run(%q) = nil, want the address refused", addr)
		}
		for _, want := range []string{":" + port, "--http", "GOMBIT_HTTP_ADDR"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("Run(%q) error = %q, want it to mention %q", addr, err, want)
			}
		}
		if stdout.String() != "" {
			t.Errorf("Run(%q) printed %q, want no service table", addr, stdout.String())
		}
	}
}

// The address can be taken while the frontend's dependencies install.
func TestRunRefusesAnAddressTakenDuringInstall(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("runs POSIX true")
	}
	t.Parallel()
	workDir := t.TempDir()
	writeFile(t, filepath.Join(workDir, "frontend", "package.json"), `{}`)
	writeFile(t, filepath.Join(workDir, "cmd", "server", "main.go"), "package main\n")
	addr := freeAddr(t)
	var started atomic.Int32
	err := Run(context.Background(), Options{
		WorkDir:  workDir,
		HTTPAddr: addr,
		LookPath: func(file string) (string, error) { return file, nil },
		Command: func(string, ...string) *exec.Cmd {
			if started.Add(1) == 1 {
				listener, err := net.Listen("tcp", addr)
				if err != nil {
					t.Errorf("listen: %v", err)
				} else {
					t.Cleanup(func() { _ = listener.Close() })
				}
			}
			return exec.Command("true")
		},
	})
	if err == nil || !strings.Contains(err.Error(), addr) {
		t.Fatalf("Run() error = %v, want %s refused", err, addr)
	}
	if n := started.Load(); n != 1 {
		t.Fatalf("started %d processes, want only the install", n)
	}
}

// Run gives the backend an id, a new one each time.
func TestRunGivesTheBackendAnInstanceID(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX sh process-group shutdown")
	}
	t.Parallel()
	seen := map[string]bool{}
	for range 2 {
		ctx, cancel := context.WithCancel(context.Background())
		ready := make(chan *exec.Cmd, 2)
		done := make(chan error, 1)
		opts := Options{
			WorkDir:      writeDevApp(t),
			HTTPAddr:     freeAddr(t),
			ShutdownWait: 2 * time.Second,
			LookPath:     func(file string) (string, error) { return file, nil },
			Command:      func(string, ...string) *exec.Cmd { return exec.Command("sleep", "60") },
			HTTPGet:      func(context.Context, string) ([]byte, error) { return nil, errors.New("not ready") },
			onCmdReady:   func(cmd *exec.Cmd) { ready <- cmd },
		}
		go func() { done <- Run(ctx, opts) }()
		cmds := waitCmdsReady(t, ready, 2)
		ids := envKeyValues(cmds[0].Env, devinstance.Env)
		if len(ids) != 1 || ids[0] == "" || seen[ids[0]] {
			t.Errorf("backend %s = %q, want one new id", devinstance.Env, ids)
		} else {
			seen[ids[0]] = true
		}
		cancel()
		if err := <-done; err != nil {
			t.Fatalf("Run() error = %v", err)
		}
	}
}

// The client is generated only from the server that gombit dev started.
func TestWatchOpenAPIIgnoresAnotherServer(t *testing.T) {
	t.Parallel()
	type answer struct{ instance, spec string }
	for _, tc := range []struct {
		name     string
		answers  []answer // one per poll; the last one repeats
		want     []string
		warnings int
	}{
		{"own backend", []answer{{"mine", "a"}, {"mine", "b"}}, []string{"a", "b"}, 0},
		{"another gombit dev", []answer{{"other", "x"}}, nil, 1},
		{"another server during a rebuild", []answer{{"mine", "a"}, {"", "x"}, {"", "y"}, {"mine", "b"}}, []string{"a", "b"}, 1},
		{"taken twice", []answer{{"mine", "a"}, {"", "x"}, {"mine", "a"}, {"other", "x"}}, []string{"a"}, 2},
		{"app on a framework without the id", []answer{{"", "a"}, {"", "b"}}, []string{"a", "b"}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			var polls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				n := int(polls.Add(1))
				if n > len(tc.answers)+1 { // the last answer was read twice
					cancel()
					// Not a document: the watcher may still get this answer.
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				a := tc.answers[min(n, len(tc.answers))-1]
				if a.instance != "" {
					w.Header().Set(devinstance.Header, a.instance)
				}
				_, _ = w.Write([]byte(a.spec))
			}))
			defer server.Close()

			var generated []string
			stderr := &syncBuffer{}
			err := watchOpenAPI(ctx, Options{
				PollInterval: time.Millisecond,
				Stderr:       stderr,
				Generate: func(_ context.Context, spec []byte) error {
					generated = append(generated, string(spec))
					return nil
				},
				instance: "mine",
			}, server.URL+devinstance.SpecPath)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("watchOpenAPI() error = %v, want context.Canceled", err)
			}
			if strings.Join(generated, ",") != strings.Join(tc.want, ",") {
				t.Errorf("generated from %q, want %q", generated, tc.want)
			}
			if got := strings.Count(stderr.String(), "did not start"); got != tc.warnings {
				t.Errorf("%d warnings, want %d:\n%s", got, tc.warnings, stderr.String())
			}
		})
	}
}
