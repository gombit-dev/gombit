package framework

import (
	"context"
	"errors"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gombit-dev/gombit/config"
	"github.com/gombit-dev/gombit/jobs"
)

// lifecycleApp is an app with the memory job driver that records its events.
type lifecycleApp struct {
	*App
	mu     sync.Mutex
	events []string
}

func (a *lifecycleApp) record(event string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.events = append(a.events, event)
}

func (a *lifecycleApp) wantEvents(t *testing.T, want ...string) {
	t.Helper()
	a.mu.Lock()
	defer a.mu.Unlock()
	if !slices.Equal(a.events, want) {
		t.Fatalf("events = %q, want %q", a.events, want)
	}
}

func (a *lifecycleApp) waitFor(t *testing.T, event string) {
	t.Helper()
	eventually(t, "the event "+event, func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return slices.Contains(a.events, event)
	})
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("no %s after 5s", what)
		}
	}
}

func newLifecycleApp(t *testing.T, options ...Option) *lifecycleApp {
	t.Helper()
	cfg := config.Default()
	cfg.Environment = config.EnvironmentTest
	cfg.HTTP.Addr = "127.0.0.1:0"
	cfg.Jobs.Driver = config.JobsDriverMemory
	inner, err := New(append([]Option{WithConfig(cfg)}, options...)...)
	if err != nil {
		t.Fatal(err)
	}
	app := &lifecycleApp{App: inner}
	app.OnStart(func(context.Context) error { app.record("start"); return nil })
	app.OnStop(func(context.Context) error { app.record("stop"); return nil })
	return app
}

// handle registers a job that records that it started and, after hold, ended.
func (a *lifecycleApp) handle(hold <-chan struct{}) {
	jobs.MustRegister(a.Jobs().Registry(), func(context.Context, workerJob) error {
		a.record("job")
		<-hold
		a.record("job done")
		return nil
	})
}

func (a *lifecycleApp) dispatch(t *testing.T) {
	t.Helper()
	if _, err := a.Jobs().Dispatch(context.Background(), workerJob{}); err != nil {
		t.Fatalf("Dispatch() = %v", err)
	}
}

func (a *lifecycleApp) web(ctx context.Context) <-chan error {
	done := make(chan error, 1)
	go func() { done <- RunContext(ctx, a.App) }()
	return done
}

func (a *lifecycleApp) worker(ctx context.Context) <-chan error {
	done := make(chan error, 1)
	go func() { done <- RunWorker(ctx, a.App, jobs.WorkerOptions{PollInterval: time.Millisecond}) }()
	return done
}

func (a *lifecycleApp) waitServing(t *testing.T) {
	t.Helper()
	eventually(t, "answer from the web process", func() bool {
		if a.Addr() == "" {
			return false
		}
		resp, err := http.Get("http://" + a.Addr() + "/livez")
		if err != nil {
			return false
		}
		_ = resp.Body.Close()
		return resp.StatusCode == http.StatusOK
	})
}

func returns(t *testing.T, what string, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatalf("%s does not return", what)
		return nil
	}
}

func mustReturn(t *testing.T, what string, done <-chan error) {
	t.Helper()
	if err := returns(t, what, done); err != nil {
		t.Fatalf("%s = %v", what, err)
	}
}

var closedChan = func() chan struct{} { c := make(chan struct{}); close(c); return c }()

// A worker that stops leaves the app to the web process it is in, whichever of
// them ran the start hooks (issue #492).
func TestWorkerInTheWebProcessLeavesTheAppOpen(t *testing.T) {
	for _, first := range []string{"web", "worker"} {
		t.Run(first+" first", func(t *testing.T) {
			app := newLifecycleApp(t)
			app.handle(closedChan)
			var hookCtx context.Context
			app.OnStart(func(ctx context.Context) error { hookCtx = ctx; return nil })
			webCtx, stopWeb := context.WithCancel(context.Background())
			defer stopWeb()
			workerCtx, stopWorker := context.WithCancel(context.Background())
			defer stopWorker()

			var web, worker <-chan error
			if first == "web" {
				web = app.web(webCtx)
				app.waitServing(t)
				worker = app.worker(workerCtx)
			} else {
				worker = app.worker(workerCtx)
				app.waitFor(t, "start")
				web = app.web(webCtx)
				app.waitServing(t)
			}
			app.dispatch(t)
			app.waitFor(t, "job done")
			stopWorker()
			mustReturn(t, "RunWorker", worker)
			app.wantEvents(t, "start", "job", "job done")
			if hookCtx.Err() != nil {
				t.Error("the start hooks' context is done while the web process serves")
			}

			// It serves, takes jobs, and another worker can run them.
			app.waitServing(t)
			app.dispatch(t)
			secondCtx, stopSecond := context.WithCancel(context.Background())
			defer stopSecond()
			second := app.worker(secondCtx)
			eventually(t, "second job", func() bool {
				app.mu.Lock()
				defer app.mu.Unlock()
				return len(app.events) == 5
			})

			// The web process stops the worker, whose context is not done.
			stopWeb()
			mustReturn(t, "RunContext", web)
			mustReturn(t, "the second RunWorker", second)
			app.wantEvents(t, "start", "job", "job done", "job", "job done", "stop")
			if hookCtx.Err() == nil {
				t.Error("the start hooks' context is not done after the app stopped")
			}
			if _, err := app.Jobs().Dispatch(context.Background(), workerJob{}); !errors.Is(err, jobs.ErrClosed) {
				t.Errorf("Dispatch() after the app stopped = %v, want ErrClosed", err)
			}
		})
	}
}

// The documented way: from a start hook, with its context.
func TestWorkerStartedByAStartHook(t *testing.T) {
	app := newLifecycleApp(t)
	app.handle(closedChan)
	var worker <-chan error
	app.OnStart(func(ctx context.Context) error { worker = app.worker(ctx); return nil })
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	web := app.web(ctx)
	app.waitServing(t)
	app.dispatch(t)
	app.waitFor(t, "job done")
	stop()
	mustReturn(t, "RunContext", web)
	mustReturn(t, "RunWorker", worker)
	app.wantEvents(t, "start", "job", "job done", "stop")
}

func TestStopHooksWaitForTheJobsInTheWebProcess(t *testing.T) {
	app := newLifecycleApp(t)
	hold := make(chan struct{})
	app.handle(hold)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	web := app.web(ctx)
	app.waitServing(t)
	worker := app.worker(context.Background())
	app.dispatch(t)
	app.waitFor(t, "job")
	stop()
	time.Sleep(50 * time.Millisecond)
	app.wantEvents(t, "start", "job")
	if err := RunWorker(context.Background(), app.App, jobs.WorkerOptions{}); !errors.Is(err, errAppStopping) {
		t.Errorf("RunWorker() on a stopping app = %v, want %v", err, errAppStopping)
	}
	if err := RunWorker(ctx, app.App, jobs.WorkerOptions{}); err != nil {
		t.Errorf("RunWorker() on a stopping app, told to stop as well = %v", err)
	}
	close(hold)
	mustReturn(t, "RunContext", web)
	mustReturn(t, "RunWorker", worker)
	app.wantEvents(t, "start", "job", "job done", "stop")
}

// WebKillAfter holds with a worker in the web process: a job gets as long as a
// request, and the stop hooks run in any case.
func TestAJobDoesNotHoldTheWebProcessPastItsShutdownTimeout(t *testing.T) {
	const timeout = 100 * time.Millisecond
	app := newLifecycleApp(t, WithShutdownTimeout(timeout))
	hold := make(chan struct{})
	app.handle(hold)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	web := app.web(ctx)
	app.waitServing(t)
	worker := app.worker(ctx)
	app.dispatch(t)
	app.waitFor(t, "job")
	stop()
	if err := returns(t, "RunContext", web); !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "jobs worker") {
		t.Fatalf("RunContext() = %v, want the worker that is still running", err)
	}
	app.wantEvents(t, "start", "job", "stop")
	close(hold)
	mustReturn(t, "RunWorker", worker)
	app.wantEvents(t, "start", "job", "stop", "job done")
}

func TestAFailedRunnerNextToAnother(t *testing.T) {
	t.Run("a refused worker leaves the web process alone", func(t *testing.T) {
		app := newLifecycleApp(t)
		ctx, stop := context.WithCancel(context.Background())
		defer stop()
		web := app.web(ctx)
		app.waitServing(t)
		if err := RunWorker(ctx, app.App, jobs.WorkerOptions{Concurrency: -1}); err == nil {
			t.Fatal("RunWorker() = nil, want its options refused")
		}
		if err := RunWorker(nil, app.App, jobs.WorkerOptions{}); err == nil { //nolint:staticcheck // the nil context is the case under test
			t.Fatal("RunWorker(nil) = nil, want an error")
		}
		app.waitServing(t)
		app.wantEvents(t, "start")
		stop()
		mustReturn(t, "RunContext", web)
		app.wantEvents(t, "start", "stop")
	})
	t.Run("a web process that cannot listen stops the worker", func(t *testing.T) {
		busy, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = busy.Close() }()
		app := newLifecycleApp(t)
		app.cfg.HTTP.Addr = busy.Addr().String()
		worker := app.worker(context.Background())
		app.waitFor(t, "start")
		if err := returns(t, "RunContext", app.web(context.Background())); err == nil {
			t.Fatal("RunContext() = nil, want the listen error")
		}
		mustReturn(t, "RunWorker", worker)
		app.wantEvents(t, "start", "stop")
	})
	t.Run("a web process that cannot listen stops the start hooks a worker runs", func(t *testing.T) {
		busy, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = busy.Close() }()
		app := newLifecycleApp(t)
		app.cfg.HTTP.Addr = busy.Addr().String()
		app.OnStart(func(ctx context.Context) error {
			app.record("slow hook")
			<-ctx.Done()
			time.Sleep(20 * time.Millisecond)
			app.record("slow hook done")
			return ctx.Err()
		})
		worker := app.worker(context.Background())
		app.waitFor(t, "slow hook")
		// Sooner than the shutdown timeout, which is 10s.
		if err := returns(t, "RunContext", app.web(context.Background())); err == nil || errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("RunContext() = %v, want only the listen error", err)
		}
		if err := returns(t, "RunWorker", worker); !errors.Is(err, context.Canceled) {
			t.Fatalf("RunWorker() = %v, want the hook's error", err)
		}
		app.wantEvents(t, "start", "slow hook", "slow hook done", "stop")
	})
	t.Run("a failed start hook fails both", func(t *testing.T) {
		app := newLifecycleApp(t)
		failed := errors.New("no")
		joined := make(chan struct{})
		app.OnStart(func(context.Context) error { <-joined; return failed })
		web := app.web(context.Background())
		app.waitFor(t, "start")
		worker := app.worker(context.Background())
		eventually(t, "second runner", func() bool {
			app.runMu.Lock()
			defer app.runMu.Unlock()
			return len(app.run.runners) == 2
		})
		close(joined)
		if err := returns(t, "RunContext", web); !errors.Is(err, failed) {
			t.Errorf("RunContext() = %v, want the hook's error", err)
		}
		// The web process may have told it to stop first.
		if err := returns(t, "RunWorker", worker); err != nil && !errors.Is(err, failed) {
			t.Errorf("RunWorker() = %v, want the hook's error", err)
		}
		app.wantEvents(t, "start", "stop")
	})
}

func TestTheLastOfSeveralWorkersStopsTheApp(t *testing.T) {
	app := newLifecycleApp(t)
	app.handle(closedChan)
	ctx1, stop1 := context.WithCancel(context.Background())
	defer stop1()
	ctx2, stop2 := context.WithCancel(context.Background())
	defer stop2()
	one, two := app.worker(ctx1), app.worker(ctx2)
	eventually(t, "second worker", func() bool {
		app.runMu.Lock()
		defer app.runMu.Unlock()
		return app.run != nil && len(app.run.runners) == 2
	})
	stop1()
	mustReturn(t, "the first RunWorker", one)
	app.dispatch(t)
	app.waitFor(t, "job done")
	stop2()
	mustReturn(t, "the second RunWorker", two)
	app.wantEvents(t, "start", "job", "job done", "stop")
}

// A start hook that waits is told when the process is to stop.
func TestStopDuringTheStartHooks(t *testing.T) {
	for name, run := range map[string]func(context.Context, *App) error{
		"web":    RunContext,
		"worker": func(ctx context.Context, app *App) error { return RunWorker(ctx, app, jobs.WorkerOptions{}) },
	} {
		t.Run(name, func(t *testing.T) {
			app := newLifecycleApp(t)
			app.OnStart(func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() })
			ctx, stop := context.WithCancel(context.Background())
			defer stop()
			done := make(chan error, 1)
			go func() { done <- run(ctx, app.App) }()
			app.waitFor(t, "start")
			stop()
			if err := returns(t, name, done); !errors.Is(err, context.Canceled) {
				t.Fatalf("%s = %v, want context.Canceled", name, err)
			}
			app.wantEvents(t, "start", "stop")
		})
	}
}
