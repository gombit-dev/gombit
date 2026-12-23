package framework

import (
	"context"
	"errors"
	"fmt"
)

// errAppStopping refuses a runner that comes while the app is stopping: what it
// would run on is being closed.
var errAppStopping = errors.New("framework: the app is stopping")

// appRun is one run of an App: from the first RunContext or RunWorker on it to
// the stop hooks. The runners of an app that has several at once share it, so
// that the start hooks run once, and the stop hooks when the app stops. With a
// web process, that is when the web process does, and it stops the workers that
// are left first; else it is when the last worker does (issue #492).
//
// App.runMu guards all of it, but for startErr.
type appRun struct {
	runners map[*appRunner]struct{}
	web     bool // a web process runs, or ran
	// stopping refuses new runners; ended is set by the runner that ends the
	// run, which happens once.
	stopping, ended bool

	// ctx is the start hooks', for the work they leave running: it is done as
	// soon as every owner's is, or an owner that fails ends the run.
	ctx    context.Context
	cancel context.CancelFunc
	// started is closed after the start hooks, which startErr is the error of.
	starting bool
	started  chan struct{}
	startErr error
}

// appRunner is one RunContext or RunWorker call.
type appRunner struct {
	app *App
	run *appRun
	web bool
	// ctx is the caller's, and is also done when the web process stops.
	ctx    context.Context
	cancel context.CancelFunc
	left   chan struct{} // closed by leave
}

// join adds a runner to the app's run, and begins one if there is none. The
// runner has to leave, whatever comes after.
func (a *App) join(ctx context.Context, web bool) (*appRunner, error) {
	if ctx == nil {
		ctx = context.Background() // the caller refuses it, and leaves
	}
	a.runMu.Lock()
	defer a.runMu.Unlock()
	run := a.run
	if run == nil {
		run = &appRun{runners: map[*appRunner]struct{}{}, started: make(chan struct{})}
		if !web {
			// A web process may come, and outlive this worker.
			run.ctx, run.cancel = context.WithCancel(context.WithoutCancel(ctx)) // #nosec G118 -- the runner that ends the run calls it
		} else {
			run.ctx, run.cancel = context.WithCancel(ctx) // #nosec G118 -- the runner that ends the run calls it
		}
		a.run = run
	}
	if run.stopping {
		return nil, errAppStopping
	}
	r := &appRunner{app: a, run: run, web: web, left: make(chan struct{})}
	r.ctx, r.cancel = context.WithCancel(ctx)
	run.web = run.web || web
	run.runners[r] = struct{}{}
	context.AfterFunc(r.ctx, r.canceled)
	return r, nil
}

// owners counts the runners the run lasts for, and those of them not told to
// stop: the web processes, or, without one, the workers.
func (run *appRun) owners() (all, live int) {
	for r := range run.runners {
		if r.web || !run.web {
			all++
			if r.ctx.Err() == nil {
				live++
			}
		}
	}
	return all, live
}

func (r *appRunner) canceled() {
	r.app.runMu.Lock()
	defer r.app.runMu.Unlock()
	if _, live := r.run.owners(); live == 0 {
		r.run.stopping = true
		r.run.cancel()
	}
}

// start runs the start hooks, or waits for the runner that does, and returns
// their error.
func (r *appRunner) start() error {
	r.app.runMu.Lock()
	first := !r.run.starting
	r.run.starting = true
	r.app.runMu.Unlock()
	if first {
		r.run.startErr = r.app.runStartHooks(r.run.ctx)
		close(r.run.started)
		return r.run.startErr
	}
	if r.web {
		// It serves only after them. Its context is theirs, so they know.
		<-r.run.started
		return r.run.startErr
	}
	select {
	case <-r.run.started:
		return r.run.startErr
	case <-r.ctx.Done():
		return nil // the worker returns at once
	}
}

// stopWorkers tells the workers in the web process r, and the start hooks, to
// stop.
func (r *appRunner) stopWorkers() {
	r.app.runMu.Lock()
	defer r.app.runMu.Unlock()
	if all, _ := r.run.owners(); !r.web || all > 1 {
		return
	}
	r.run.stopping = true
	r.run.cancel() // also the start hooks, which a worker can be running
	for other := range r.run.runners {
		if other != r {
			other.cancel()
		}
	}
}

// waitWorkers waits until ctx is done for the workers in the web process r to
// return, once stopWorkers told them to.
func (r *appRunner) waitWorkers(ctx context.Context) error {
	r.app.runMu.Lock()
	var others []*appRunner
	if all, _ := r.run.owners(); r.web && all == 1 {
		for other := range r.run.runners {
			if other != r {
				others = append(others, other)
			}
		}
	}
	r.app.runMu.Unlock()
	for _, other := range others {
		select {
		case <-other.left: // even if ctx is done too
			continue
		default:
		}
		select {
		case <-other.left:
		case <-ctx.Done():
			return fmt.Errorf("framework: shutdown: a jobs worker in this process still runs a job: %w", ctx.Err())
		}
	}
	return nil
}

// leave takes the runner out of the run. If the run was for it, that ends the
// run: leave stops the workers that are left, runs the stop hooks, and closes
// what the app opened.
func (r *appRunner) leave() error {
	r.app.mu.RLock()
	timeout := r.app.shutdownTimeout
	r.app.mu.RUnlock()

	var err error
	if r.web {
		r.stopWorkers()
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		err = r.waitWorkers(ctx)
		cancel()
	}
	return errors.Join(err, r.leaveNow())
}

// leaveNow is leave for a web process that waited for its workers itself.
func (r *appRunner) leaveNow() error {
	a, run := r.app, r.run
	a.runMu.Lock()
	delete(run.runners, r)
	close(r.left)
	all, _ := run.owners()
	last := all == 0 && !run.ended
	if last {
		run.stopping, run.ended = true, true
	}
	a.runMu.Unlock()
	r.cancel()
	if !last {
		return nil
	}
	run.cancel()
	err := a.runStopHooks()
	a.runMu.Lock()
	a.run = nil
	a.runMu.Unlock()
	return err
}
