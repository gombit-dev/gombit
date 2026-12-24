package jobs_test

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/gombit-dev/gombit/jobs"
)

// blinkingQueue fails the next calls that end a delivery, as a Redis that
// restarts does. With lost set, the call goes through and only its reply does
// not.
type blinkingQueue struct {
	*jobs.MemoryQueue
	failures atomic.Int32
	lost     bool
	calls    atomic.Int32
}

func (q *blinkingQueue) call(do func() error) error {
	q.calls.Add(1)
	if q.failures.Add(-1) < 0 {
		return do()
	}
	if q.lost {
		_ = do()
	}
	return errRefused
}

func (q *blinkingQueue) Ack(ctx context.Context, d jobs.Delivery) error {
	return q.call(func() error { return q.MemoryQueue.Ack(ctx, d) })
}

func (q *blinkingQueue) Release(ctx context.Context, d jobs.Delivery, at time.Time) error {
	return q.call(func() error { return q.MemoryQueue.Release(ctx, d, at) })
}

func (q *blinkingQueue) Bury(ctx context.Context, d jobs.Delivery, f jobs.Failure) error {
	return q.call(func() error { return q.MemoryQueue.Bury(ctx, d, f) })
}

func newWorker(t *testing.T, reg *jobs.Registry, q jobs.Queue, opts jobs.WorkerOptions) *jobs.Worker {
	t.Helper()
	opts.Queues, opts.PollInterval = []string{"default"}, 5*time.Millisecond
	w, err := jobs.NewWorker(reg, q, opts)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func failedJobs(t *testing.T, q jobs.Queue) []jobs.FailedJob {
	t.Helper()
	failed, err := q.Failed(context.Background(), "default", 0)
	if err != nil {
		t.Fatal(err)
	}
	return failed
}

// TestASucceededJobIsAckedAfterABlip is the first case of issue #701: the ack
// of a job on its last attempt fails a few times. The worker repeats it, so the
// job is done and not given up on when its lease would have expired.
func TestASucceededJobIsAckedAfterABlip(t *testing.T) {
	for name, lost := range map[string]bool{"refused": false, "reply lost": true} {
		t.Run(name, func(t *testing.T) {
			reg := jobs.NewRegistry()
			var runs atomic.Int32
			jobs.MustRegister(reg, func(context.Context, blockJob) error { runs.Add(1); return nil },
				jobs.WithOptions(jobs.Options{MaxAttempts: 1}))
			q := &blinkingQueue{MemoryQueue: jobs.NewMemoryQueue(), lost: lost}
			q.failures.Store(2)
			dispatchN(t, jobs.NewDispatcher(reg, q), 1)
			startWorker(t, newWorker(t, reg, q, jobs.WorkerOptions{Lease: time.Minute}))
			eventually(t, "the job to be acked", func() bool { return q.Len() == 0 })
			if runs.Load() != 1 {
				t.Errorf("the job ran %d times, want once", runs.Load())
			}
		})
	}
}

// TestAFailedJobIsSettledAfterABlip: the release of a failed attempt and the
// bury of the last one are repeated too.
func TestAFailedJobIsSettledAfterABlip(t *testing.T) {
	reg := jobs.NewRegistry()
	jobs.MustRegister(reg, func(context.Context, blockJob) error { return errors.New("smtp down") },
		jobs.WithOptions(jobs.Options{MaxAttempts: 2, Backoff: jobs.Constant(0)}))
	q := &blinkingQueue{MemoryQueue: jobs.NewMemoryQueue()}
	q.failures.Store(1)
	dispatchN(t, jobs.NewDispatcher(reg, q), 1)
	startWorker(t, newWorker(t, reg, q, jobs.WorkerOptions{Lease: time.Minute}))
	eventually(t, "the release repeated", func() bool { return q.calls.Load() >= 2 })
	eventually(t, "the job among the failed", func() bool { return len(failedJobs(t, q)) == 1 })
	if f := failedJobs(t, q)[0]; f.Attempts != 2 || !strings.Contains(f.Failure.Error, "smtp down") {
		t.Errorf("failed job = %+v, want its own failure at attempt 2", f)
	}
}

// TestAnAckThatNeverSucceedsSaysWhatHappens: the window over, the log says that
// a succeeded job on its last attempt will be among the failed ones, and not
// that it runs again.
func TestAnAckThatNeverSucceedsSaysWhatHappens(t *testing.T) {
	defer jobs.SetSettleWindow(100 * time.Millisecond)()
	for attempts, want := range map[int]string{1: "do not retry it", 2: "it may run again"} {
		reg := jobs.NewRegistry()
		jobs.MustRegister(reg, func(context.Context, blockJob) error { return nil }, jobs.WithOptions(jobs.Options{MaxAttempts: attempts}))
		q := &blinkingQueue{MemoryQueue: jobs.NewMemoryQueue()}
		q.failures.Store(1000)
		dispatchN(t, jobs.NewDispatcher(reg, q), 1)
		core, logs := observer.New(zap.WarnLevel)
		stop := startWorker(t, newWorker(t, reg, q, jobs.WorkerOptions{Logger: zap.New(core)}))
		eventually(t, "the warning", func() bool { return logs.Len() == 1 })
		if msg := logs.All()[0].Message; !strings.Contains(msg, want) {
			t.Errorf("MaxAttempts %d: log = %q, want %q in it", attempts, msg, want)
		}
		if err := stop(); err != nil {
			t.Error(err)
		}
	}
}

// TestShutdownDoesNotWaitOutTheSettleWindow: an ack that keeps failing holds a
// stopping worker no longer than its shutdown timeout and one queue call.
func TestShutdownDoesNotWaitOutTheSettleWindow(t *testing.T) {
	reg := jobs.NewRegistry()
	jobs.MustRegister(reg, func(context.Context, blockJob) error { return nil })
	q := &blinkingQueue{MemoryQueue: jobs.NewMemoryQueue()}
	q.failures.Store(1000)
	dispatchN(t, jobs.NewDispatcher(reg, q), 1)
	stop := startWorker(t, newWorker(t, reg, q, jobs.WorkerOptions{ShutdownTimeout: 50 * time.Millisecond}))
	eventually(t, "a failed ack", func() bool { return q.calls.Load() > 0 })
	begin := time.Now()
	if err := stop(); err != nil {
		t.Fatalf("Run() = %v, want nil: the handler had returned", err)
	}
	if took := time.Since(begin); took > jobs.QueueCallTimeout+time.Second {
		t.Errorf("stopping took %s", took)
	}
}

// TestALastAttemptThatIgnoresTheShutdownRunsAgain is the second case of issue
// #701: a handler on its last attempt outlives the shutdown grace. The job is
// handed back, so the next worker runs it instead of giving it up. The lease
// is shorter than the shutdown: it is renewed until the worker stops.
func TestALastAttemptThatIgnoresTheShutdownRunsAgain(t *testing.T) {
	defer jobs.SetShutdownGrace(250 * time.Millisecond)()
	reg := jobs.NewRegistry()
	hang := make(chan struct{})
	var runs atomic.Int32
	jobs.MustRegister(reg, func(context.Context, blockJob) error {
		if runs.Add(1) == 1 {
			<-hang // ignores cancellation
		}
		return nil
	}, jobs.WithOptions(jobs.Options{MaxAttempts: 1}))
	q := jobs.NewMemoryQueue()
	dispatchN(t, jobs.NewDispatcher(reg, q), 1)
	core, logs := observer.New(zap.WarnLevel)
	opts := jobs.WorkerOptions{ShutdownTimeout: 50 * time.Millisecond, Lease: 150 * time.Millisecond, Logger: zap.New(core)}
	stopFirst := startWorker(t, newWorker(t, reg, q, opts))
	eventually(t, "the first run", func() bool { return runs.Load() == 1 })
	startWorker(t, newWorker(t, reg, q, opts)) // the next worker is there already, as in a rolling deploy
	if err := stopFirst(); err == nil {
		t.Error("Run() = nil, want an error about the job that ignored cancellation")
	}
	eventually(t, "the second run", func() bool { return runs.Load() == 2 && q.Len() == 0 })
	if failed := failedJobs(t, q); len(failed) != 0 {
		t.Errorf("failed jobs = %+v, want none", failed)
	}
	// The first handler returns at last: its lease is over, and says so.
	close(hang)
	eventually(t, "the late return logged", func() bool {
		return logs.FilterMessage("job returned after the worker had handed it back at shutdown; it runs again").Len() == 1
	})
	if n := logs.FilterMessageSnippet("lease lost").Len(); n != 0 {
		t.Errorf("%d log lines say the lease was lost to another worker; it was handed back", n)
	}
}

// TestAReturningLastAttemptIsSettledOnce: a handler that returns as the
// shutdown hands its job back is either acked or handed back, never both.
func TestAReturningLastAttemptIsSettledOnce(t *testing.T) {
	const grace, n = 100 * time.Millisecond, 200
	defer jobs.SetShutdownGrace(grace)()
	for range 4 {
		reg := jobs.NewRegistry()
		var running atomic.Int32
		jobs.MustRegister(reg, func(ctx context.Context, job blockJob) error {
			running.Add(1)
			<-ctx.Done()
			// Around the hand-back, a fifth of the grace before its end.
			time.Sleep(grace*4/5 + time.Duration(job.N-n/2)*20*time.Microsecond)
			return nil
		}, jobs.WithOptions(jobs.Options{MaxAttempts: 1}))
		q := jobs.NewMemoryQueue()
		dispatchN(t, jobs.NewDispatcher(reg, q), n)
		core, logs := observer.New(zap.InfoLevel)
		stop := startWorker(t, newWorker(t, reg, q, jobs.WorkerOptions{Concurrency: n, ShutdownTimeout: time.Millisecond, Logger: zap.New(core)}))
		eventually(t, "all jobs running", func() bool { return running.Load() == n })
		_ = stop() // an error if some outlived the grace
		count := func(message string) int { return logs.FilterMessageSnippet(message).Len() }
		eventually(t, "every handler's outcome", func() bool {
			return count("job succeeded")+count("job returned after the worker had handed it back") == n
		})
		if failed, lost := count("handing back a job that ignored cancellation failed"), count("its ack failed")+count("gone at the ack"); failed != 0 || lost != 0 {
			t.Errorf("%d hand-backs refused after the ack and %d acks after the hand-back, want none", failed, lost)
		}
		if acked := count("job succeeded"); acked+q.Len() != n {
			t.Errorf("%d jobs acked and %d queued, want %d in all", acked, q.Len(), n)
		}
	}
}

// TestALostReplySaysSo: the queue applied a release or a bury and only its reply
// was lost. The repeat finds the lease gone, and the log does not claim that the
// job waits for it to expire.
func TestALostReplySaysSo(t *testing.T) {
	for name, err := range map[string]error{"release": errors.New("smtp down"), "bury": jobs.Permanent(errors.New("user gone"))} {
		t.Run(name, func(t *testing.T) {
			reg := jobs.NewRegistry()
			jobs.MustRegister(reg, func(context.Context, blockJob) error { return err },
				jobs.WithOptions(jobs.Options{MaxAttempts: 2, Backoff: jobs.Constant(time.Hour)}))
			q := &blinkingQueue{MemoryQueue: jobs.NewMemoryQueue(), lost: true}
			q.failures.Store(1)
			dispatchN(t, jobs.NewDispatcher(reg, q), 1)
			core, logs := observer.New(zap.ErrorLevel)
			startWorker(t, newWorker(t, reg, q, jobs.WorkerOptions{Logger: zap.New(core)}))
			eventually(t, "the error log", func() bool { return logs.Len() == 1 })
			if msg := logs.All()[0].Message; !strings.Contains(msg, "only the reply was lost") || strings.Contains(msg, "expires") {
				t.Errorf("log = %q, want it to say that only the reply was lost", msg)
			}
		})
	}
}

// TestALastAttemptThatLosesItsLeaseWarns: another worker takes the job while the
// ack fails, and files it as failed although it succeeded. The log says not to
// retry it.
func TestALastAttemptThatLosesItsLeaseWarns(t *testing.T) {
	reg := jobs.NewRegistry()
	jobs.MustRegister(reg, func(context.Context, blockJob) error { return nil }, jobs.WithOptions(jobs.Options{MaxAttempts: 1}))
	mem := jobs.NewMemoryQueue()
	q := &blinkingQueue{MemoryQueue: mem}
	q.failures.Store(4) // repeats after 50, 100, 200 and 400ms
	dispatchN(t, jobs.NewDispatcher(reg, q), 1)
	core, logs := observer.New(zap.WarnLevel)
	startWorker(t, newWorker(t, reg, q, jobs.WorkerOptions{Lease: 200 * time.Millisecond, Logger: zap.New(core)}))
	eventually(t, "a failed ack", func() bool { return q.calls.Load() > 0 })
	startWorker(t, newWorker(t, reg, mem, jobs.WorkerOptions{}))
	eventually(t, "the job among the failed", func() bool { return len(failedJobs(t, mem)) == 1 })
	eventually(t, "the warning", func() bool { return logs.Len() == 1 })
	if msg := logs.All()[0].Message; !strings.Contains(msg, "do not retry it") {
		t.Errorf("log = %q, want a warning not to retry the job", msg)
	}
}
