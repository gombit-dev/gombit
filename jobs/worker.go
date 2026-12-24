package jobs

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"go.uber.org/zap"

	"github.com/gombit-dev/gombit/config"
)

// WorkerOptions configures a Worker. Zero values take the defaults noted.
type WorkerOptions struct {
	// Queues are consumed in priority order: a job waiting on an earlier
	// queue goes first. Required.
	Queues []string
	// Concurrency is how many jobs run at once. Default 1.
	Concurrency int
	// Lease is how long a reserved job is held before another worker may
	// take it; the worker renews it every Lease/3 while the handler runs.
	// Default 5m.
	Lease time.Duration
	// PollInterval is how long an idle worker waits before looking again.
	// Default 1s.
	PollInterval time.Duration
	// ShutdownTimeout bounds shutdown: in-flight jobs get this long to
	// finish once the worker stops reserving, then their context is
	// canceled. Default 30s.
	ShutdownTimeout time.Duration
	// Logger receives one structured entry per job outcome. Default: no
	// logging.
	Logger *zap.Logger
	// Metrics records every outcome, run time, and queue wait. Default: a
	// fresh Metrics (Worker.Metrics).
	Metrics *Metrics
}

// Worker runs the jobs of a Registry from a Queue. At most Concurrency jobs
// run at once; each holds a renewed lease, so a worker that dies leaves its
// jobs to be delivered again when their leases expire, not lost.
type Worker struct {
	registry *Registry
	queue    Queue
	opts     WorkerOptions
	log      *zap.Logger
	metrics  *Metrics
}

// Defaults for WorkerOptions. The lease and the shutdown timeout are the
// jobs worker settings' defaults (config.JobsWorkerConfig).
const (
	DefaultLease           = config.DefaultJobsWorkerLease
	DefaultPollInterval    = time.Second
	DefaultShutdownTimeout = config.DefaultJobsWorkerShutdownTimeout
)

// ErrNoQueue: the sync driver has no queue for a worker to consume.
var ErrNoQueue = errors.New("jobs: no queue to work: the sync driver runs jobs at dispatch; set GOMBIT_JOBS_DRIVER=redis")

// NewWorker validates opts and returns a worker.
func NewWorker(registry *Registry, queue Queue, opts WorkerOptions) (*Worker, error) {
	if registry == nil {
		return nil, errors.New("jobs: worker: nil registry")
	}
	if queue == nil {
		return nil, ErrNoQueue
	}
	if len(opts.Queues) == 0 {
		return nil, errors.New("jobs: worker: no queues to consume")
	}
	for _, q := range opts.Queues {
		if !ValidName(q) {
			return nil, fmt.Errorf("%w: %q", ErrInvalidQueue, q)
		}
	}
	if opts.Concurrency < 0 || opts.Lease < 0 || opts.PollInterval < 0 || opts.ShutdownTimeout < 0 {
		return nil, errors.New("jobs: worker: concurrency and durations must not be negative")
	}
	if opts.Concurrency == 0 {
		opts.Concurrency = 1
	}
	if opts.Lease == 0 {
		opts.Lease = DefaultLease
	}
	if opts.PollInterval == 0 {
		opts.PollInterval = DefaultPollInterval
	}
	if opts.ShutdownTimeout == 0 {
		opts.ShutdownTimeout = DefaultShutdownTimeout
	}
	log := opts.Logger
	if log == nil {
		log = zap.NewNop()
	}
	metrics := opts.Metrics
	if metrics == nil {
		metrics = NewMetrics()
	}
	return &Worker{registry: registry, queue: queue, opts: opts, log: log, metrics: metrics}, nil
}

// queueOpTimeout is the deadline of every queue call the worker makes
// (reserve, extend, ack, release). It is a real bound only on a client that
// enforces context deadlines: MemoryQueue, and a RedisQueue built with
// RedisClientOptions (as Open and OpenWithRedis build it); go-redis's default
// client ignores the caller's context. Ack and release run on their own
// context, not the worker's, so a job that finishes during shutdown is still
// acknowledged.
const queueOpTimeout = QueueCallTimeout

// QueueCallTimeout is the deadline of each queue call the worker makes. A
// stop can find one reserve on the wire, and the release of what it returns,
// before the shutdown timeout even starts: a supervisor's budget counts two.
const QueueCallTimeout = 4 * time.Second

// ShutdownGrace is how long Run waits, after canceling in-flight jobs at the
// shutdown timeout, for them to settle. It covers the worst case of one lease
// renewal still in flight when a handler returns plus the ack or release
// after it, each bounded by the 4s queue-call deadline. A process supervisor
// should allow ShutdownTimeout + ShutdownGrace and a margin (framework's
// WorkerKillAfter) before it kills a worker.
const ShutdownGrace = 10 * time.Second

// Run works the queues until ctx is canceled, then shuts down gracefully: it
// stops reserving at once, lets in-flight jobs finish for up to
// ShutdownTimeout, then cancels their context and returns. A job still
// running after that keeps no lease renewal, so it is delivered again once
// its lease expires.
func (w *Worker) Run(ctx context.Context) error {
	// Handlers run on a context that outlives ctx: shutdown begins by
	// canceling ctx, but in-flight jobs keep running until the timeout.
	jobCtx, cancelJobs := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelJobs()

	w.log.Info("jobs worker started",
		zap.Strings("queues", w.opts.Queues),
		zap.Int("concurrency", w.opts.Concurrency),
		zap.Duration("lease", w.opts.Lease))

	slots := make(chan struct{}, w.opts.Concurrency)
	var inFlight sync.WaitGroup
	failures := 0
	for {
		select {
		case <-ctx.Done():
			return w.shutdown(&inFlight, cancelJobs)
		case slots <- struct{}{}:
		}
		if ctx.Err() != nil {
			<-slots
			return w.shutdown(&inFlight, cancelJobs)
		}
		// Reserve on the worker's own context: shutdown stops a call that has
		// not started, and a delivery that lands after the stop is handed back,
		// not run, without counting an attempt. (A call already on the wire runs to its deadline; if its
		// reply is lost after the queue leased a job, the lease brings the job
		// back.)
		d, err := w.reserve(ctx)
		if ctx.Err() != nil {
			<-slots
			if err == nil {
				if relErr := w.handBack(d); relErr != nil {
					w.log.Warn("jobs worker: returning a job reserved during shutdown; it returns when its lease expires",
						zap.String("job_id", d.Envelope.ID), zap.Error(relErr))
				}
			}
			return w.shutdown(&inFlight, cancelJobs)
		}
		if errors.Is(err, errSetAside) || errors.Is(err, errNotSetAside) {
			// A delivery that cannot be run was buried (or could not be, and
			// stays leased until it expires, so it is not reserved again
			// meanwhile): look again at once.
			<-slots
			continue
		}
		if err != nil {
			<-slots
			wait := w.opts.PollInterval
			if errors.Is(err, ErrNoJob) {
				failures = 0
			} else {
				// The queue is unreachable: back off, so a Redis outage is not a
				// reconnect and an error line every poll from every worker.
				failures++
				wait = reserveBackoff(w.opts.PollInterval, failures)
				w.log.Error("jobs worker: reserve failed", zap.Error(err), zap.Duration("retry_in", wait))
			}
			select {
			case <-ctx.Done():
			case <-time.After(wait):
			}
			continue
		}
		failures = 0
		inFlight.Add(1)
		go func() {
			defer inFlight.Done()
			defer func() { <-slots }()
			w.process(jobCtx, d)
		}()
	}
}

// reserve takes the next job. It sets aside deliveries that cannot be run:
// undecodable envelopes, and expired-lease redeliveries whose next attempt
// would exceed MaxAttempts.
func (w *Worker) reserve(ctx context.Context) (Delivery, error) {
	opCtx, cancel := context.WithTimeout(ctx, queueOpTimeout)
	defer cancel()
	d, err := w.queue.Reserve(opCtx, w.opts.Queues, w.opts.Lease)
	if err != nil {
		return d, err
	}
	if d.Err == nil {
		if !d.LeaseExpired {
			return d, nil
		}
		policy := w.registry.Options(d.Envelope.Name)
		if d.Envelope.Attempt <= policy.MaxAttempts {
			return d, nil
		}
		started := time.Now()
		var waited time.Duration
		if !d.AvailableAt.IsZero() && started.After(d.AvailableAt) {
			waited = started.Sub(d.AvailableAt)
		}
		exhaustErr := errors.New("previous worker did not settle the job before its lease expired")
		fields := []zap.Field{
			zap.String("job_id", d.Envelope.ID),
			zap.String("job", d.Envelope.Name),
			zap.String("queue", d.Queue),
			zap.Int("attempt", d.Envelope.Attempt),
			zap.Duration("duration", 0),
			zap.Duration("waited", waited),
			zap.String("kind", string(KindHandler)),
			zap.Error(exhaustErr),
		}
		if len(d.Envelope.Metadata) > 0 {
			fields = append(fields, zap.Any("metadata", d.Envelope.Metadata))
		}
		buryErr := w.giveUp(d, exhaustErr, policy, fields)
		w.metrics.record(w.jobLabel(d.Envelope.Name), d.Queue, settled(ResultFailed, buryErr), 0, waited)
		if buryErr != nil {
			return Delivery{}, errNotSetAside
		}
		return Delivery{}, errSetAside
	}
	failure := Failure{Reason: ReasonUndecodable, Kind: KindDecode, Error: d.Err.Error(), At: time.Now()}
	buryErr := w.bury(d, failure)
	w.metrics.record(unknownJobLabel, d.Queue, settled(ResultUndecodable, buryErr), 0, 0)
	if buryErr != nil {
		w.log.Error("jobs worker: a job whose envelope does not decode could not be set aside; it returns when its lease expires",
			zap.String("job_id", d.Envelope.ID), zap.String("queue", d.Queue), zap.Error(d.Err), zap.NamedError("bury_error", buryErr))
		return Delivery{}, errNotSetAside
	}
	w.log.Error("job failed for good: its envelope does not decode",
		zap.String("job_id", d.Envelope.ID), zap.String("queue", d.Queue), zap.String("reason", ReasonUndecodable),
		zap.Error(d.Err), zap.String("inspect", "gombit jobs inspect "+d.Envelope.ID+" --queue "+d.Queue))
	return Delivery{}, errSetAside
}

var (
	// errSetAside: reserve buried a delivery that cannot be run with the
	// failed jobs.
	errSetAside = errors.New("jobs: delivery set aside")
	// errNotSetAside: reserve could not bury a delivery that cannot be run;
	// it stays leased until its lease expires.
	errNotSetAside = errors.New("jobs: delivery could not be set aside")
)

// maxReserveBackoff caps the wait between failing Reserve calls.
const maxReserveBackoff = 30 * time.Second

// reserveBackoff doubles the poll interval per consecutive Reserve failure,
// up to maxReserveBackoff.
func reserveBackoff(poll time.Duration, failures int) time.Duration {
	wait := poll
	for i := 1; i < failures && wait < maxReserveBackoff; i++ {
		wait *= 2
	}
	if wait > maxReserveBackoff {
		wait = maxReserveBackoff
	}
	return wait
}

// process runs one delivery: renew its lease while the handler runs, then
// ack it or release it for a retry.
func (w *Worker) process(jobCtx context.Context, d Delivery) {
	runCtx, cancelRun := context.WithCancel(jobCtx)
	if store, ok := w.queue.(OnceStore); ok {
		runCtx = withOnceStore(runCtx, store)
	}
	defer cancelRun()
	stopRenewing := w.renewLease(runCtx, cancelRun, d)

	started := time.Now()
	var waited time.Duration
	if !d.AvailableAt.IsZero() && started.After(d.AvailableAt) {
		waited = started.Sub(d.AvailableAt)
	}
	w.metrics.started(d.Queue)
	// Every outcome below sets result once the queue has committed it (or
	// refused: settled).
	var result string
	var ran time.Duration
	defer func() {
		w.metrics.finished(d.Queue)
		w.metrics.record(w.jobLabel(d.Envelope.Name), d.Queue, result, ran, waited)
	}()

	err := w.registry.Run(runCtx, d.Envelope)
	ran = time.Since(started)
	lost := stopRenewing()
	fields := []zap.Field{
		zap.String("job_id", d.Envelope.ID),
		zap.String("job", d.Envelope.Name),
		zap.String("queue", d.Queue),
		zap.Int("attempt", d.Envelope.Attempt),
		zap.Duration("duration", ran),
		zap.Duration("waited", waited),
	}
	if len(d.Envelope.Metadata) > 0 {
		// Under their own key, so a propagated name cannot shadow a field above.
		fields = append(fields, zap.Any("metadata", d.Envelope.Metadata))
	}
	if lost {
		// Another worker holds the job now; its outcome is that worker's to
		// record, and this lease can neither ack nor release it.
		result = ResultAbandoned
		w.log.Warn("job abandoned after its lease was lost", fields...)
		return
	}

	if err == nil {
		ackErr := w.ack(d)
		result = settled(ResultSucceeded, ackErr)
		if ackErr != nil {
			w.log.Warn("jobs worker: job succeeded but its ack failed; it may run again",
				append(fields, zap.Error(ackErr))...)
			return
		}
		w.log.Info("job succeeded", fields...)
		return
	}

	policy := w.registry.Options(d.Envelope.Name)
	fields = append(fields, zap.String("kind", string(Classify(err))), zap.Error(err))
	if runCtx.Err() != nil {
		// The worker canceled this attempt (the shutdown timeout ran out): it
		// was interrupted, not failed, whatever error the handler made of
		// the cancellation. Back to the queue at once, never given up, so a
		// deploy cannot delete a job on its last attempt. (A lost lease
		// returned above; a job's own Timeout cancels a context inside Run,
		// not runCtx.)
		result = settled(ResultInterrupted, w.retry(d, 0, fields))
		return
	}
	if errors.Is(err, ErrInProgress) && !IsPermanent(err) {
		// Another run holds the effect's Once lock. Waiting is not failing:
		// the job is postponed, its attempt taken back, until the other run
		// finishes or its lock expires, so a job whose other run crashed
		// keeps its whole MaxAttempts for when it can run.
		result = settled(ResultPostponed, w.postpone(d, policy.Backoff(d.Envelope.Attempt), fields))
		return
	}
	if IsPermanent(err) || d.Envelope.Attempt >= policy.MaxAttempts {
		result = settled(ResultFailed, w.giveUp(d, err, policy, fields))
		return
	}
	result = settled(ResultRetried, w.retry(d, policy.Backoff(d.Envelope.Attempt), fields))
}

// settled is the result to record for an outcome whose queue call (ack,
// release, bury) returned err: the outcome itself once the queue committed
// it; abandoned when the lease was lost meanwhile; unsettled otherwise.
func settled(result string, err error) string {
	switch {
	case err == nil:
		return result
	case errors.Is(err, ErrLeaseLost):
		return ResultAbandoned
	default:
		return ResultUnsettled
	}
}

// retry releases d to run again after delay.
func (w *Worker) retry(d Delivery, delay time.Duration, fields []zap.Field) error {
	fields = append(fields, zap.Duration("retry_in", delay))
	if relErr := w.release(d, time.Now().Add(delay)); relErr != nil {
		w.log.Error("jobs worker: job failed and its release failed; it returns when its lease expires",
			append(fields, zap.NamedError("release_error", relErr))...)
		return relErr
	}
	w.log.Warn("job failed", fields...)
	return nil
}

// postpone releases d to try again after delay without counting this
// delivery as an attempt.
func (w *Worker) postpone(d Delivery, delay time.Duration, fields []zap.Field) error {
	fields = append(fields, zap.Duration("retry_in", delay))
	ctx, cancel := context.WithTimeout(context.Background(), queueOpTimeout)
	defer cancel()
	if err := w.queue.Postpone(ctx, d, time.Now().Add(delay)); err != nil {
		w.log.Error("jobs worker: postponing a job waiting on another run failed; it returns when its lease expires",
			append(fields, zap.NamedError("release_error", err))...)
		return err
	}
	w.log.Info("job postponed: another run holds its effect", fields...)
	return nil
}

// giveUp stops retrying d: a permanent failure or the last allowed attempt.
// It moves to the queue's failed jobs, payload and reason kept for `gombit
// jobs inspect` and `retry`, and is logged as an error without its payload,
// which may hold personal data.
func (w *Worker) giveUp(d Delivery, err error, policy Options, fields []zap.Field) error {
	reason := ReasonExhausted
	if IsPermanent(err) {
		reason = ReasonPermanent
	}
	fields = append(fields, zap.String("reason", reason), zap.Int("max_attempts", policy.MaxAttempts))
	failure := Failure{Reason: reason, Kind: Classify(err), Error: err.Error(), At: time.Now()}
	if buryErr := w.bury(d, failure); buryErr != nil {
		w.log.Error("jobs worker: giving up on a job, but setting it aside failed; it returns when its lease expires",
			append(fields, zap.NamedError("bury_error", buryErr))...)
		return buryErr
	}
	w.log.Error("job failed for good", append(fields,
		zap.String("inspect", "gombit jobs inspect "+d.Envelope.ID+" --queue "+d.Queue))...)
	return nil
}

// jobLabel is the metrics label of a job name: the name when a handler is
// registered for it, else "unknown", so envelopes cannot mint series.
func (w *Worker) jobLabel(name string) string {
	if w.registry.Has(name) {
		return name
	}
	return unknownJobLabel
}

// Metrics returns what the worker records.
func (w *Worker) Metrics() *Metrics { return w.metrics }

func (w *Worker) bury(d Delivery, f Failure) error {
	ctx, cancel := context.WithTimeout(context.Background(), queueOpTimeout)
	defer cancel()
	return w.queue.Bury(ctx, d, f)
}

// renewLease extends d's lease every Lease/3 until the returned stop is
// called. Losing the lease (another worker took the job) cancels the
// handler: its result would be discarded anyway.
func (w *Worker) renewLease(ctx context.Context, cancelRun context.CancelFunc, d Delivery) (stop func() (lost bool)) {
	done := make(chan struct{})
	// Renewal calls run on their own context, canceled by stop, so a handler
	// that returned never waits out an Extend in flight before its ack.
	renewCtx, cancelRenew := context.WithCancel(context.WithoutCancel(ctx))
	var leaseLost atomic.Bool
	var once sync.Once
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		interval := w.opts.Lease / 3
		if interval < time.Millisecond {
			interval = time.Millisecond
		}
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				opCtx, cancel := context.WithTimeout(renewCtx, queueOpTimeout)
				err := w.queue.Extend(opCtx, d, w.opts.Lease)
				cancel()
				if errors.Is(err, ErrLeaseLost) {
					w.log.Warn("jobs worker: lease lost to another worker; canceling this run",
						zap.String("job_id", d.Envelope.ID), zap.String("job", d.Envelope.Name))
					leaseLost.Store(true)
					cancelRun()
					return
				}
				if errors.Is(err, ErrClosed) || renewCtx.Err() != nil {
					return // stopped, or shutting down; the lease runs out on its own
				}
				if err != nil {
					w.log.Error("jobs worker: renew lease", zap.String("job_id", d.Envelope.ID), zap.Error(err))
				}
			}
		}
	}()
	return func() bool {
		once.Do(func() {
			close(done)
			cancelRenew()
		})
		wg.Wait()
		return leaseLost.Load()
	}
}

func (w *Worker) ack(d Delivery) error {
	ctx, cancel := context.WithTimeout(context.Background(), queueOpTimeout)
	defer cancel()
	return w.queue.Ack(ctx, d)
}

func (w *Worker) release(d Delivery, at time.Time) error {
	ctx, cancel := context.WithTimeout(context.Background(), queueOpTimeout)
	defer cancel()
	return w.queue.Release(ctx, d, at)
}

// handBack returns a delivery that did not start to its queue, available now.
// The attempt that Reserve counted is taken back.
func (w *Worker) handBack(d Delivery) error {
	ctx, cancel := context.WithTimeout(context.Background(), queueOpTimeout)
	defer cancel()
	return w.queue.Postpone(ctx, d, time.Now())
}

// shutdown waits for in-flight jobs up to ShutdownTimeout, then cancels them
// and waits a short grace for their handlers to return.
func (w *Worker) shutdown(inFlight *sync.WaitGroup, cancelJobs context.CancelFunc) error {
	w.log.Info("jobs worker stopping; waiting for in-flight jobs", zap.Duration("timeout", w.opts.ShutdownTimeout))
	done := make(chan struct{})
	go func() {
		inFlight.Wait()
		close(done)
	}()
	select {
	case <-done:
		w.log.Info("jobs worker stopped")
		return nil
	case <-time.After(w.opts.ShutdownTimeout):
	}
	cancelJobs()
	select {
	case <-done:
		w.log.Warn("jobs worker stopped; in-flight jobs were canceled at the shutdown timeout and released")
		return nil
	case <-time.After(shutdownGrace):
		return fmt.Errorf("jobs: worker: in-flight jobs ignored cancellation for %s after the %s shutdown timeout; their leases will expire and they will be delivered again",
			shutdownGrace, w.opts.ShutdownTimeout)
	}
}

// shutdownGrace is ShutdownGrace, variable for tests.
var shutdownGrace = ShutdownGrace
