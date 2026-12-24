# Application Lifecycle

The `framework` package owns the application lifecycle introduced in M1-2.
Applications construct an `App`, register optional hooks, and run it through
`framework.Run`.

```go
app, err := framework.New()
if err != nil {
    return err
}

app.OnStart(func(ctx context.Context) error {
    return nil
})

app.OnStop(func(ctx context.Context) error {
    return nil
})

return framework.Run(app)
```

Start hooks run in registration order. Stop hooks run in reverse registration
order so cleanup unwinds deterministically. The shutdown timeout
(`GOMBIT_SHUTDOWN_TIMEOUT`, default 10 seconds; `WithShutdownTimeout` in code)
bounds two phases separately. First the HTTP
drain: if `http.Server.Shutdown` hits the timeout while handlers are still in
flight, Gombit calls `server.Close()` so remaining connections are dropped and
`Run`/`RunContext` can return. Then the stop hooks, which receive a fresh
context bounded by their own timeout, so a drain that used up its budget never
hands them an already-expired one. A full shutdown can therefore take the drain
delay (`GOMBIT_SHUTDOWN_DRAIN_DELAY`; `WithShutdownDrainDelay` in code) plus up
to twice the shutdown timeout; give the process manager at least that, and a
moment for the exit, before it kills the process. `framework.WebKillAfter`
computes it (22s at the defaults), and the [application
contract](app-contract.md#processes) declares it for a host. A host sees only
the settings in `.env` and the environment, not a value set in code, whether
by an `Option` or in the `config.Config` passed to `WithConfig`, so declare in
configuration what a host must wait for.

Every return from `Run`, `RunContext` or `RunWorker` runs the stop hooks once
and then closes the cache and job dispatcher the app opened: after a clean
shutdown, and also when they fail before serving (a start hook fails, the
listener cannot bind, the context is nil, the worker options, flags or driver
are refused) or when worker mode only prints `-h`. Stop hooks must therefore
tolerate partial application startup and be safe to call when the resource
they clean up was never initialized. An `App` runs once: it cannot be run
again after any of them returns, for whatever reason. The exception is a
`RunWorker` that shares the app with others: [in the web
process](jobs.md#in-the-web-process), `RunContext` stops the workers and then
does this once, and without a web process, the last worker does. A
`framework.New` that
fails closes what it had already opened itself before returning the error.

`RunContext` binds the listener before start hooks run, which lets hooks read
`App.Addr()` even when the configured HTTP address uses port `0`. The HTTP
server starts serving only after all start hooks succeed.

`App.Router()` exposes the underlying `*gin.Engine` as the raw Gin escape hatch
required by ADR-011. Public API routes that belong in OpenAPI still need Huma
typed handlers. `framework.WithEmbeddedFrontend` installs Gin `NoRoute` only
when the FS has `index.html`; it does not wrap or replace `*gin.Engine`.

The default router installs a recovery layer (`gin.CustomRecovery`) so panics in
runtime probes or raw Gin escape-hatch handlers do not terminate the process; it
answers a recovered panic with the D10 `internal` envelope (500) and logs the
stack as `gin.Recovery` does. Unmatched paths get a D10 `not_found` (404) from
the default `NoRoute`, which `WithEmbeddedFrontend` replaces with its SPA
fallback. Production config sets
Gin release mode before the default router is constructed.

## Lifecycle Ownership

M1-2 introduces the framework-owned skeleton. Later issues fill in the lifecycle
steps that need their own runtime surfaces.

| Step | Status |
| --- | --- |
| 1. config loading | Owned in M1-1/M1-2 through `config.Config` and `framework.New`. |
| 2. logging initialization | Owned in M1-6 through Zap-backed `logging.New`; Mongo sinks are external modules. |
| 3. database connection | Owned in M1-4 through `database.Open`; applications open/close the handle and attach it with `framework.WithDatabase`. |
| 4. migration state checks | Not checked at startup. Run `gombit db check` (in CI or before a deploy) to catch pending migrations and schema drift — see [`docs/migrations.md`](migrations.md#checking-the-whole-chain). |
| 5. optional Redis/cache connection | Owned in M1-5 through `cache.Open`, the default memory cache, and `app.Redis()` for the Redis escape hatch. |
| 6. auth infrastructure | Owned in M5-2 (Bearer) and M5-3 (cookie/session + CSRF) through `auth` + `framework.New` when `GOMBIT_JWT_SECRET` is set. Cookie-mode `New` also mounts empty admin Huma routes (ADMIN-1) and the `/admin/` SPA (ADMIN-2); models are added with `admin.Register`. JWT-only apps do not get admin routes. |
| 7. tracing and metrics | Basic trace-ID propagation and HTTP request metrics are owned in M1-7; full OpenTelemetry exporter wiring is future runtime work. |
| 8. HTTP server construction | Owned in M1-2 through `framework.Run` and `RunContext`. |
| 9. middleware installation | Recovery is owned in M1-2. Route-registration composition (independently-registered route groups, each with optional group-scoped middleware) is owned in M1-3 — see [`docs/router.md`](router.md). Request ID, trace context, metrics, security headers, request timeout, and trusted-proxy configuration are owned in M1-7. An always-on request body-size limit (JSON, 8MiB, 413) and the M1-8 request-input XSS HTML-tag sanitizer are owned in M1-8 — but PERF-13 (#271, ADR-018) made the sanitizer **opt-in** (`Security.SanitizeInput`), off by default: XSS is enforced on output (React JSX escaping; JSON is not an HTML sink; response CSP), while the body-size bound stays always-on in its own layer. CORS and rate limiting remain separate issues; auth is step 6. |
| 10. module registration | Owned in M1-3 — applications register feature routes directly against `app.Router()`; see [`docs/router.md`](router.md). |
| 11. readiness/liveness endpoints | `GET /livez` (liveness) and `GET /readyz` (readiness) are raw Gin probes owned in M1-2. HOST-2 (ADR-015) makes `/readyz` datastore-aware — `503` while draining or when an attached database is unreachable, `200` otherwise — as the stable host health contract. See [`docs/health.md`](health.md). |
| 12. frontend static asset mounting when embedded | Owned in M5-5 through `framework.WithEmbeddedFrontend` (application SPA) and ADMIN-2 through explicit `/admin` Gin routes over `internal/adminui` embed. Application SPA fallback is installed only when the FS has `index.html`; the `gombit new` placeholder embed (`.keep` only) is a no-op so `go run ./cmd/server` works without a Vite `dist`. Admin `/admin/` is cookie-mode only. See [`docs/build.md`](build.md) and [`docs/admin.md`](admin.md). |
| 13. signal handling | Owned in M1-2 through `framework.Run`. |
| 14. graceful shutdown | Owned in M1-2 through bounded `http.Server.Shutdown`; on timeout, `server.Close()` drops remaining connections so `Run`/`RunContext` can return with `Serve` stopped. |
| 15. dependency cleanup | Owned in M1-2 through `OnStop`. After the stop hooks, the framework closes the job dispatcher and the cache it opened itself (not ones passed in with an option); when it built the logger, a stop hook syncs it. The database handle is the application's to close. |

`framework.New` also opens a background-job dispatcher (`app.Jobs()`) from
`GOMBIT_JOBS_*` unless one is supplied, and `framework.Run` runs the jobs worker
instead of the HTTP server when the process's first argument is `worker`
(`./server worker`). See [`docs/jobs.md`](jobs.md#running-the-worker).

It also opens the object store (`app.Storage()`) that `GOMBIT_STORAGE_*`
configures, unless one is passed with `framework.WithStorage`. A storage
configuration it refuses fails `New`. The local driver creates nothing until
the first write. For the local and memory drivers with URLs, `New` mounts the
storage route that serves them (see [`docs/router.md`](router.md)). A store
has no `Close` (`storage.Storage` holds nothing to release), so shutdown
leaves it alone. `/readyz` does
not probe storage. See [`docs/storage.md`](storage.md).

The probes are raw Gin routes with D10-style bodies and remain outside
generated OpenAPI when Huma is mounted. `/readyz` is datastore-aware
(HOST-2 / ADR-015); the full contract — bodies, status codes, and how a host
consumes them — is in [`docs/health.md`](health.md).
