# Application-Owned Route Registration

M1-3 de-domains the router introduced in M1-2: `framework.New` builds a
`*gin.Engine` with zero knowledge of any application domain and mounts only
its own endpoints. Today that means `/livez`, `/readyz`, `/metrics`, the Huma
OpenAPI routes (`/openapi.json` and siblings), `/docs` when
`API.DocsEnabled` is true, and — when `GOMBIT_JWT_SECRET` is set and a
database is attached — the auth routes (`<prefix>/auth/*`, `<prefix>/me`, where
`<prefix>` is `API.Prefix`, `/api/v1` by default; cookie mode also mounts the
admin API and `/admin/`). For the local and memory storage drivers it also
mounts the storage route `GOMBIT_STORAGE_LOCAL_URL/*key` (`/_storage` by
default) when the drivers have URLs: a non-empty `GOMBIT_STORAGE_LOCAL_URL`
and a secret to sign them with (`GOMBIT_STORAGE_URL_SECRET`, or one derived
from `GOMBIT_JWT_SECRET`). There, `GET`/`HEAD` serve signed and public file
URLs, and `PUT` takes direct uploads (see
[storage.md § Visibility and URLs](storage.md#visibility-and-urls)).
Public API handlers register on `app.API()` (see [`docs/contract.md`](contract.md));
raw Gin routes continue to use `app.Router()`.

Applications register their own routes against the appropriate surface:

```go
app, err := framework.New()
if err != nil {
    return err
}

registerProductRoutes(app.API(), app.Config().API.Prefix) // contract / OpenAPI
registerWebhookRoutes(app.Router())                         // escape hatch

return framework.Run(app)
```

Each `registerXRoutes` function is the runtime equivalent of a feature
package's `routes.go` (build plan §3.2 /
`.cursor/skills/create-feature/references/layout.md`): registration is
**explicit**, called from `main`, and never discovered through reflection
(principle 6.2). `examples/router` demonstrates raw Gin groups; `examples/contract`
demonstrates Huma-typed registration with D10 validation errors.

## No module/registry abstraction

Gombit does not provide a `Module` type, a route registry, or any
composition layer beyond `*gin.Engine` itself. `app.Router()` already is the
idiomatic mechanism: `router.Group(prefix)` gives a feature its own route
group and its own group-scoped middleware, and two features registered this
way cannot interfere with each other. Adding a bespoke abstraction on top
would duplicate what Gin already does well and cut against the "no reflection
discovery" principle — see `framework/router_test.go`'s
`TestApplicationOwnedRouteRegistrationComposesIndependently`, which proves
two independently-registered groups compose without cross-module leakage.

## HEAD requests

On the router `framework.New` builds, `HEAD` works on every path that has a
`GET` route: the probes, the API and the app's own Gin routes. The response has
the status and headers of the `GET`, without the body, and the `Allow` header of
a 405 lists `HEAD` next to `GET`.

The `GET` route runs in full, with its middleware (each one once), and its
middleware and handler see `HEAD` as the request method, as under
`http.ServeMux`. So:

- A handler registered for both `GET` and `POST` has to test for `POST`, not for
  "anything but `GET`". Otherwise a `HEAD` runs the write, and in cookie mode
  without a CSRF token, because `HEAD` is a safe method.
- A handler that streams (server-sent events, a large export) runs for a `HEAD`
  too. Return after the headers, or register a `HEAD` route for the path: a
  `HEAD` route of the app's own is used as it is.

The metrics count these requests with `method="HEAD"` and the route of the
`GET`. OpenAPI documents only the `GET`. An app that brings its own router with
`WithRouter` gets Gin's behavior: `HEAD` needs its own route.

## Middleware ordering

Framework middleware installed before `New` returns wraps every route
registered afterward, including application route groups and their own
group-scoped middleware. Order is:

```text
Recovery (a panic is a D10 500; `http.ErrAbortHandler` cuts the connection)
  -> request context (request ID + W3C trace context, and — when
     GOMBIT_HTTP_REQUEST_TIMEOUT > 0 — the per-handler deadline; #268)
  -> request metrics
  -> security headers
  -> request body size limit (JSON POST/PUT/PATCH; 413 over 8MiB; default router)
  -> XSS HTML-tag sanitization (request input; only when GOMBIT_SECURITY_SANITIZE_INPUT=true)
  -> CSRF double-submit check (unsafe methods; only in cookie auth mode)
  -> Bearer JWT middleware on protected Huma operations (`GET /me`)
  -> feature group middleware (if any)
    -> feature handler
```

A direct upload to the storage route (a `PUT` under the path `New` mounted it
at) skips three layers. It skips the body size limit, since its signed URL
bounds the length, and sanitization, since the file is stored byte for byte.
It also skips CSRF, because the signed URL alone authorizes it, as a
presigned S3 URL does. Nothing else under that path is exempt. With
`WithStorage`, `New` mounts no storage route. With `WithRouter`, it still
mounts the route on the app's router, but the middleware is the app's own,
so the app exempts those uploads from its own CSRF check and body limit.

The **request timeout is opt-in** (issue #270 / PERF-12). The framework default
is `0`, which disables the per-handler deadline. The deadline lives inside the
`request_context` middleware (#268 folded it in — there is no separate timeout
layer), and that middleware does no timeout work when the value is `0`: no
timer, nothing added on the request path. Set
`GOMBIT_HTTP_REQUEST_TIMEOUT` (scaffolded apps set `60s`) to install it; the
deadline then propagates into the request context and any DB/cache call that
honors it. The `http.Server` `ReadHeaderTimeout`/`ReadTimeout`/`WriteTimeout`/
`IdleTimeout` remain the connection-level safety net either way. With the
deadline set, `WriteTimeout` is the request timeout plus 5s, so a handler that
returns at its deadline can still write its timeout response (a 504 with the
D10 envelope) before the connection's write deadline closes it. Trade-off: with
the per-handler deadline off, a slow handler keeps running after `WriteTimeout`
closes the connection, and a long-running DB query is not cancelled unless the
app enables the timeout or sets its own deadline. See
`docs/adr/017-request-timeout-opt-in.md`.

**Input sanitization is opt-in** (issue
[#271](https://github.com/gombit-dev/gombit/issues/271) / PERF-13). By default a
Gombit app **does not** rewrite request input, so the values in
`{"description":"x < y"}` or a literal `<b>bold</b>` reach handlers intact. XSS
is an output-encoding concern, and the controls Gombit ships are on output — the
React frontend escapes text (JSX), the framework admin is a React SPA that
renders values as text (there is no server-rendered `html/template` admin path),
a JSON response is not an HTML sink, and the response CSP is a backstop.
Stripping markup on ingress instead corrupts those values, besides costing
allocations on every write request. See
[security.md § Input sanitization](security.md#input-sanitization-opt-in) for
the posture and [ADR-018](adr/018-input-sanitization-opt-in.md).

Set `Security.SanitizeInput` (`GOMBIT_SECURITY_SANITIZE_INPUT=true`) to install
the sanitizer. It strips HTML tags from JSON string fields (POST/PUT/PATCH) and
GET query values using a first-party sanitizer built on `golang.org/x/net/html`.
For a single field, call `framework.SanitizeHTML(s)` from a handler instead of
turning the whole pipeline back on. The rest of this section describes the
behavior of that opt-in layer.

**Why first-party (not the template wrapper):** the template's
`pkg/middleware/xss.go` is a thin wrapper around `gin-gonic-xss-middleware`
(Bluemonday). The framework keeps the *behavior* (strip HTML tags from request
input) but does not take that Gin wrapper or Bluemonday as a dependency — both
were rejected for hygiene (stale/unmaintained surface). The framework owns a
small sanitizer on `golang.org/x/net/html`, which was already in the module
graph. This is an intentional, documented divergence from extract-preserve for
that one package.

Other behavior notes (they describe the opt-in layer):

- Passwords are never rewritten. The exempt keys are those of the framework's
  auth routes: `password`, `current_password` and `new_password`. It is an
  **exact, case-sensitive** JSON/query key match, so `Password` is still
  sanitized, and so is a password field of your own with another name.
- Invalid JSON is passed through so Gin/Huma can return normal validation
  errors.
- Non-JSON bodies (form/multipart) are not sanitized in v0.1; the public API
  path is JSON/Huma. Form/multipart coverage can land before browser/admin
  session work if needed.
- Sanitization re-marshals JSON, so key order and whitespace may change.
  Callers that hash the raw body must hash the bytes handlers actually see —
  which a webhook can't, since it verifies a signature over the *original*
  bytes. Mark such paths with
  [`framework.WithRawBodyPaths`](auth-cookie.md#exempting-non-browser-endpoints-webhooks):
  they skip sanitization entirely, so the body reaches the handler
  byte-for-byte, and they are CSRF-exempt too. (They are **not** exempt from the
  8MiB body-size limit below — bounding the read does not alter the bytes, so a
  signature still verifies.)
- Unclosed dangerous elements (for example a truncated `<script>…`) strip the
  tag itself but keep the text that follows; only the content of a *properly
  closed* dangerous element is discarded. That recovered text is re-parsed, so
  tags smuggled inside the unclosed element are stripped too and never reach
  handlers.
- Incomplete angle brackets that are not a complete HTML tag (no closing `>`,
  e.g. a product name `a<b`) are left unchanged — the HTML tokenizer would
  otherwise treat `"<"+letter` as a start tag and silently shorten the string.
  That holds even when the value also carries a real tag: in
  `<i>note</i>: if a<b then stop` the `<i>` tags are stripped and
  `if a<b then stop` is kept, and so is a trailing `</3`, an unclosed `<!--`
  or `<!DOCTYPE`. That tail, from the stray `<` to the end of the value, comes
  back exactly as `SanitizeHTML` returns it on its own: verbatim when the
  `completeHTMLTag` pattern finds no tag in it, dropped otherwise. It is the
  same check as above, not a browser-level guarantee: an unterminated tag in
  the tail keeps its attributes (`a<b onclick=f() c` is returned as is), and
  becomes live markup if the value is later spliced into HTML before a `>`.
  The tail is also raw input, so its entities stay encoded while the text
  before it is decoded (`<b>A&amp;B</b> x<y &amp; z` gives `A&B x<y &amp; z`).
  Escape on output; sanitization is a backstop.
  This applies to the submitted value itself, not to text recovered from
  inside an unclosed dangerous element. That text is unparsed markup rather
  than something the user typed, so it is re-parsed in full: every `"<"` +
  letter through the next `>` is treated as a tag and removed, which can drop
  more than a stray bracket — `<script>if (a<b && c>d) return` yields
  `if (ad) return`. Complete tags (`<b>hi</b>`, `<script>…</script>`) are
  always stripped.
- JSON request bodies are capped at 8MiB by the **request body size limit**
  layer (`request_body_limit`), part of the default runtime stack (a
  custom-router app via `WithRouter` owns its own — see below), independent of
  whether sanitization is enabled. A larger JSON `POST`/`PUT`/`PATCH` body
  aborts with HTTP 413 and a
  D10 error envelope (`payload_too_large`) **before any handler runs** — on
  every route, including a raw `app.Router()` handler that calls
  `ShouldBindJSON`. A declared over-cap `Content-Length` is refused without a
  read; a chunked body (unknown length) is read up to the cap + 1 to decide
  before dispatch and, if within the cap, restored byte-for-byte. It never
  decodes or re-encodes the body, so `WithRawBodyPaths` webhooks get the bound
  too and still verify a signature over their exact bytes. **Scope: JSON bodies
  only.** A non-JSON body (a multipart upload, `text/plain`, or a request with
  no `Content-Type`) is not size-limited by this layer — a raw handler that
  reads such a body owns its own bound; bounding every content type by default
  would break legitimate large uploads. The general per-route body-size
  middleware is deferred (see below). The `http.Server`
  read/write/idle timeouts are a separate, time-based safety net (they take
  `GOMBIT_HTTP_REQUEST_TIMEOUT` when set and fall back to 60s otherwise);
  a context deadline does not abort `Body.Read`, so the size cap and the
  connection read deadline are the brakes on a slow or never-ending JSON
  body (#137).

Huma-registered routes also have Huma's per-operation `MaxBodyBytes` limit.
`contract.HumaConfigFor` raises Huma's default from 1MiB to 8MiB
(`contract.MaxRequestBodyBytes`) so typed routes share the framework cap.
Huma applies this per-operation limit to non-multipart bodies of any content
type; the Gin middleware above remains JSON-only. A Huma-generated 413 uses
the same `payload_too_large` envelope. Because Huma normalizes an unset limit
and an explicit `1 << 20` to the same value before the config hook sees it,
that exact explicit value is raised too, except for operations whose
documented request body includes `multipart/form-data`: those are left alone
whatever their Go input type, because Huma applies no default to a real
multipart `RawBody` and an explicit 1MiB upload cap must be preserved. Other
explicit limits are also preserved; use a different value (for example,
`1<<20 - 1` for just under 1MiB) to configure one. Real multipart operations
remain unlimited by Huma unless a limit is set explicitly.

The hook only sees operations that Huma adds to the root API and that are not
`Hidden`. A `Hidden` operation keeps Huma's 1MiB default. An operation
registered through `huma.NewGroup` is documented from a copy: its OpenAPI
record is raised to 8MiB, but its handler keeps the 1MiB default. An
operation that documents `multipart/form-data` but takes a non-multipart
`RawBody` is also left alone by the hook and keeps Huma's 1MiB default. Do not
rely on the record for those routes; set `MaxBodyBytes` explicitly to get the
8MiB cap in the handler.

Canonical design order (draft §13.3) also includes CORS, rate limiting, and
auth context; those remain deferred. The request body size limit above is the
fixed 8MiB default cap — a first-class, per-route configurable body-size
middleware is still future work, and would slot in at the same position.

Request IDs use the `X-Request-Id` header. If the caller provides one of at
most `contract.MaxRequestIDLength` (128) bytes of visible ASCII, the runtime
preserves it exactly; otherwise (none, longer, a space or a control
character) it generates one. Either way the one ID is what the response
header, the logs, error envelopes and the audit trail carry, and it is
stored on both Gin's context and `c.Request.Context()` for downstream code:

```go
requestID := framework.GetRequestID(c)
requestIDFromContext := framework.GetRequestIDFromContext(c.Request.Context())
```

Trace context currently preserves the W3C `Traceparent` trace ID when present
and exposes the active trace ID through `X-Trace-Id`,
`framework.GetTraceID(c)`, and `framework.GetTraceIDFromContext(ctx)`. Full
OpenTelemetry exporter wiring remains future runtime work; M1-7 preserves the
runtime seam and parity tests.

`/metrics` exposes Prometheus text-format request counters, active request
gauge, and request-duration sums for the runtime router, labelled by `method`,
`route`, and `status`. All three labels are bounded so a remote caller cannot
inflate series cardinality: `route` is the matched route pattern (or
`unmatched`), and `method` is limited to the standard HTTP methods with any
other token bucketed as `other` (the raw request method is otherwise an
unbounded client-supplied value). The text renderer is intentionally minimal
for M1 runtime parity; a later observability issue can swap in
`prometheus/client_golang` or full OpenTelemetry exporter wiring without
changing the route contract. Trusted proxies are configured through
`config.Config.HTTP.TrustedProxies` or
`GOMBIT_HTTP_TRUSTED_PROXIES`; when unset, Gin ignores forwarded-client IP
headers and uses the direct TCP peer.

`framework.WithRouter` is the custom-router escape hatch. When an application
passes its own `*gin.Engine`, Gombit applies trusted-proxy configuration only:
the entire default runtime stack above is **not** installed. The application
owns recovery, the request context (request ID + trace context + the optional
per-handler timeout), metrics, security headers, **the request body size
limit**, and the optional input sanitizer for that router. In particular, the
8MiB JSON body-size bound is a property of the default runtime stack, not of
every Gombit app — a custom-router app that wants it must install its own
equivalent. `framework/router_test.go`'s
`TestCustomRouterOmitsRuntimeBodyLimit` locks that boundary so the security
documentation cannot drift.

`framework/router_test.go`'s `TestDefaultRouterMountsOnlyFrameworkEndpoints`
and `TestApplicationOwnedRouteRegistrationComposesIndependently` cover this;
`framework/app_test.go`'s `TestDefaultRouterRecoversFromPanics` covers
Recovery still applying to an application-registered route.

## What is not here yet

Contract DTOs, validation → D10 field errors, and `app.API()` are documented in
[`docs/contract.md`](contract.md). This router surface still does not include
CORS, rate limiting, or an authentication middleware for raw Gin routes. The
auth package checks the Bearer token or session on its own protected Huma
operations (`<prefix>/me`), and cookie mode's CSRF check is global — see [`docs/auth.md`](auth.md) and
[`docs/auth-cookie.md`](auth-cookie.md).

OpenAPI emission, `/docs`, and `gombit openapi generate` are documented in
[`docs/openapi.md`](openapi.md).

Until then, an application that needs middleware can add it directly via
`app.Router().Use(...)` or on its own route groups; the framework will not
silently reorder or override it.

`examples/router` posts JSON to `/echo` and returns the comment the handler
saw — unchanged by default, or with HTML tags stripped when
`GOMBIT_SECURITY_SANITIZE_INPUT=true`.
