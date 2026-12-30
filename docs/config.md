# Typed Configuration

Gombit's runtime packages receive typed configuration through
`config.Config`. Environment reads belong at this boundary, not in low-level
runtime packages.

## Defaults

`config.Default()` returns the current development defaults
(`config.DefaultFor(development)`). `config.DefaultFor(env)` applies the same
shape with environment-derived `/docs` and cache namespace. Mutating
`Environment` on `Default()` does not flip those fields.

- app name: `Gombit`
- environment: `development`
- HTTP address: `:8080`
- HTTP request timeout: `0` (per-handler deadline disabled by default; opt-in via `GOMBIT_HTTP_REQUEST_TIMEOUT`)
- shutdown: a `10s` timeout per stage, no drain delay
- API prefix: `/api/v1`
- interactive API docs: enabled (`/docs`)
- database driver: `sqlite`
- database DSN: `file:gombit.db?cache=shared&_fk=1`
- cache driver: `memory`
- cache namespace: `gombit:development`
- Redis address: `127.0.0.1:6379`
- jobs driver: `sync` (default queue `default`, namespace as for the cache)
- jobs worker: the default queue, concurrency `1`, a `5m` lease, a `30s` shutdown timeout
- log level: `info`
- log sink: `stderr`

## Environment

`config.Load()` reads the process environment and validates the resulting
configuration. Before that, it applies a `.env` file from the current working
directory if one exists — `gombit new` writes one with a per-project random
`GOMBIT_JWT_SECRET`, and `.env` values never override a variable the process
environment already sets. A real deployment sets configuration through its
own environment and does not ship a `.env` file (it is gitignored by every
`gombit new` scaffold), so this is a no-op in production. The M1-1 boundary
recognizes:

| Variable | Field | Default |
| --- | --- | --- |
| `GOMBIT_APP_NAME` | `Config.AppName` | `Gombit` |
| `GOMBIT_ENV` | `Config.Environment` | `development` |
| `GOMBIT_HTTP_ADDR` | `Config.HTTP.Addr` | `:8080` |
| `GOMBIT_HTTP_TRUSTED_PROXIES` | `Config.HTTP.TrustedProxies` | unset |
| `GOMBIT_HTTP_REQUEST_TIMEOUT` | `Config.HTTP.RequestTimeout` | `0` (disabled; opt-in) |
| `GOMBIT_SHUTDOWN_TIMEOUT` | `Config.Shutdown.Timeout` | `10s` (`0`: the default) |
| `GOMBIT_SHUTDOWN_DRAIN_DELAY` | `Config.Shutdown.DrainDelay` | `0` (none) |
| `GOMBIT_API_PREFIX` | `Config.API.Prefix` | `/api/v1` |
| `GOMBIT_DOCS_ENABLED` | `Config.API.DocsEnabled` | `true` (off in production when unset) |
| `GOMBIT_DATABASE_DRIVER` | `Config.Database.Driver` | `sqlite` |
| `GOMBIT_DATABASE_REQUIRED` | `Config.Database.Required` | `true` |
| `GOMBIT_DATABASE_DSN` | `Config.Database.DSN` | `file:gombit.db?cache=shared&_fk=1` |
| `GOMBIT_DATABASE_MAX_OPEN_CONNS` | `Config.Database.MaxOpenConns` | `0` |
| `GOMBIT_DATABASE_MAX_IDLE_CONNS` | `Config.Database.MaxIdleConns` | `0` |
| `GOMBIT_DATABASE_CONN_MAX_LIFETIME` | `Config.Database.ConnMaxLifetime` | `0` |
| `GOMBIT_CACHE_DRIVER` | `Config.Cache.Driver` | `memory` |
| `GOMBIT_CACHE_NAMESPACE` | `Config.Cache.Namespace` | derived from app/environment |
| `GOMBIT_JOBS_DRIVER` | `Config.Jobs.Driver` | `sync` |
| `GOMBIT_JOBS_QUEUE` | `Config.Jobs.Queue` | `default` |
| `GOMBIT_JOBS_NAMESPACE` | `Config.Jobs.Namespace` | derived from app/environment |
| `GOMBIT_JOBS_WORKER_QUEUES` | `Config.Jobs.Worker.Queues` | unset (the default queue) |
| `GOMBIT_JOBS_WORKER_CONCURRENCY` | `Config.Jobs.Worker.Concurrency` | `1` (`0`: the default) |
| `GOMBIT_JOBS_WORKER_LEASE` | `Config.Jobs.Worker.Lease` | `5m` (`0`: the default) |
| `GOMBIT_JOBS_WORKER_SHUTDOWN_TIMEOUT` | `Config.Jobs.Worker.ShutdownTimeout` | `30s` (`0`: the default) |
| `GOMBIT_STORAGE_DRIVER` | `Config.Storage.Driver` | `local` |
| `GOMBIT_STORAGE_LOCAL_ROOT` | `Config.Storage.Local.Root` | `storage` |
| `GOMBIT_STORAGE_S3_BUCKET` | `Config.Storage.S3.Bucket` | empty (required with `s3`) |
| `GOMBIT_STORAGE_S3_REGION` | `Config.Storage.S3.Region` | `us-east-1` |
| `GOMBIT_STORAGE_S3_ENDPOINT` | `Config.Storage.S3.Endpoint` | empty (AWS) |
| `GOMBIT_STORAGE_S3_PREFIX` | `Config.Storage.S3.Prefix` | empty |
| `GOMBIT_STORAGE_S3_ACCESS_KEY_ID` | `Config.Storage.S3.AccessKeyID` | empty (default credential chain) |
| `GOMBIT_STORAGE_S3_SECRET_ACCESS_KEY` | `Config.Storage.S3.SecretAccessKey` | empty; redacted |
| `GOMBIT_STORAGE_S3_FORCE_PATH_STYLE` | `Config.Storage.S3.ForcePathStyle` | `false` |
| `GOMBIT_STORAGE_S3_PUBLIC_URL` | `Config.Storage.S3.PublicURL` | empty (public objects have no URL) |
| `GOMBIT_STORAGE_PUBLIC_PREFIX` | `Config.Storage.PublicPrefix` | `public/` (empty: none public) |
| `GOMBIT_STORAGE_LOCAL_URL` | `Config.Storage.Local.URL` | `/_storage` (empty: no URLs) |
| `GOMBIT_STORAGE_URL_SECRET` | `Config.Storage.URLSecret` | empty (derived from `GOMBIT_JWT_SECRET`); redacted |
| `GOMBIT_REDIS_ADDR` | `Config.Cache.Redis.Addr` | `127.0.0.1:6379` |
| `GOMBIT_REDIS_USERNAME` | `Config.Cache.Redis.Username` | empty |
| `GOMBIT_REDIS_PASSWORD` | `Config.Cache.Redis.Password` | empty |
| `GOMBIT_REDIS_DB` | `Config.Cache.Redis.DB` | `0` |
| `GOMBIT_REDIS_DIAL_TIMEOUT` | `Config.Cache.Redis.DialTimeout` | `5s` |
| `GOMBIT_REDIS_READ_TIMEOUT` | `Config.Cache.Redis.ReadTimeout` | `3s` |
| `GOMBIT_REDIS_WRITE_TIMEOUT` | `Config.Cache.Redis.WriteTimeout` | `3s` |
| `GOMBIT_REDIS_TLS` | `Config.Cache.Redis.TLS` | `false` |
| `GOMBIT_REDIS_TLS_INSECURE` | `Config.Cache.Redis.TLSInsecure` | `false` |
| `GOMBIT_LOG_LEVEL` | `Config.Logging.Level` | `info` |
| `GOMBIT_LOG_SINK` | `Config.Logging.Sink` | `stderr` |
| `GOMBIT_JWT_SECRET` | `Config.Auth.JWTSecret` | empty (auth unmounted) |
| `GOMBIT_JWT_ACCESS_TTL` | `Config.Auth.AccessTokenTTL` | `15m`; with auth on, at most `GOMBIT_JWT_REFRESH_TTL` |
| `GOMBIT_JWT_REFRESH_TTL` | `Config.Auth.RefreshTokenTTL` | `168h`; with auth on, at least `GOMBIT_JWT_ACCESS_TTL` (validation fails otherwise) |
| `GOMBIT_AUTH_MODE` | `Config.Auth.Mode` | `jwt` |
| `GOMBIT_COOKIE_SECURE` | `Config.Auth.CookieSecure` | `true` |
| `GOMBIT_COOKIE_SAMESITE` | `Config.Auth.CookieSameSite` | `lax` |
| `GOMBIT_AUTH_EMAIL_VERIFICATION_TTL` | `Config.Auth.EmailVerificationTTL` | `24h` |
| `GOMBIT_AUTH_EMAIL_VERIFICATION_URL` | `Config.Auth.EmailVerificationURL` | empty; when set, must contain `{token}` |
| `GOMBIT_AUTH_EMAIL_CHANGE_URL` | `Config.Auth.EmailChangeURL` | empty; when set, must contain `{token}` |
| `GOMBIT_AUTH_PASSWORD_RESET_TTL` | `Config.Auth.PasswordResetTTL` | `1h` |
| `GOMBIT_AUTH_PASSWORD_RESET_URL` | `Config.Auth.PasswordResetURL` | empty; when set, must contain `{token}` |
| `GOMBIT_AUTH_PASSWORD_RESET_KEEP_SESSIONS` | `Config.Auth.PasswordResetKeepSessions` | `false`: a reset revokes every session of the user |
| `GOMBIT_AUTH_REFRESH_REUSE_GRACE` | `Config.Auth.RefreshReuseGrace` | `30s`: a rotated refresh token presented again within it, its successor still live, is a 401 that revokes nothing; `0` is strict reuse detection; negative is refused |
| `GOMBIT_AUTH_SESSION_CLIENT_ADDRESS` | `Config.Auth.SessionClientAddress` | `coarse`: how much of the sign-in's client address a session keeps and `GET /auth/sessions` shows: `coarse` its network (IPv4 /24, IPv6 /48), `full` all of it, `none` nothing ([sessions](auth.md#sessions)); anything else is refused |
| `GOMBIT_AUTH_THROTTLE_DISABLED` | `Config.Auth.ThrottleDisabled` | `false`: the credential endpoints are throttled ([auth.md](auth.md#abuse-protection)); `true` keeps `MFAPerUser`, which bounds guessing a multi-factor code |
| `GOMBIT_AUTH_MFA_KEY` | `Config.Auth.MFAKey` | empty: the MFA keys derive from `GOMBIT_JWT_SECRET`; at least 32 characters when set ([auth.md](auth.md#multi-factor-authentication)) |
| `GOMBIT_SECURITY_SANITIZE_INPUT` | `Config.Security.SanitizeInput` | `false` (opt-in) |

`.env` is read whole, lines of any length, and a file that exists but cannot be
read fails `Load` rather than applying part of it. A line assigns as written:
`KEY=value`, trimmed, with a UTF-8 byte order mark dropped from the start of the
file (the only place one can be) and `#` lines skipped; one layer of matching
quotes is stripped from the value, and a `#` with whitespace before it — outside
those quotes — starts a comment that is dropped, so `KEY=abc # note` assigns
`abc` while `KEY=#fff` keeps `#fff`, which is what `set -a; . ./.env` gives for
the same two lines. The last line of a key wins, as it does there, so a line you
add at the end overrides one above it. `export KEY=value` assigns `export KEY`,
not `KEY`.
`config.DotEnvKeys` (a file's content) and `config.DotEnvKey` (a line) expose
that traversal and grammar to tooling, without values.

`config.Variables()` lists these variables in code: each one's name,
whether its value is a secret (a credential, or a DSN that may embed one),
and its development, test and production defaults. It is the configuration
surface the upgrade tooling compares across releases. A test holds it to
every variable `LoadFromEnv` reads, and another fails when a variable is
removed or a default changes without the compatibility manifest declaring
it (see [upgrade.md](upgrade.md#configuration-changes)).

`GOMBIT_API_PREFIX` is a live setting (D8). Go routes, Huma, and the admin
SPA honor it. The generated application SPA honors it when the prefix is
injected into `index.html`: `gombit build --embed` (Gin) and `gombit dev`
(Vite). A split/CDN deploy must replace `__GOMBIT_API_PREFIX__` in the
built `index.html` (or set `window.__GOMBIT_API_PREFIX__`) before serving;
the placeholder alone falls back to `/api/v1`. `gombit client generate`
reads this variable too, and normalizes OpenAPI path keys from that prefix to
`/api/v1` so page source does not need regenerating. See [frontend.md](frontend.md#talking-to-the-api).

`Load` puts the prefix in one canonical form before anything reads it, because
generated resources and the OpenAPI document concatenate it with a route while
Gin builds its route with `path.Join`, and the client is generated from that
document: a trailing `/` is dropped, so `GOMBIT_API_PREFIX=/svc/` serves and
advertises `/svc/widgets`. A prefix with no canonical form is a validation error
naming `API.Prefix` — `api` (no leading `/`), `/` alone, an empty segment
(`/svc//api`), a `.` or `..` segment (`/api/../v1`: Gin registers the collapsed
`/v1/widgets` while the document advertises `/api/../v1/widgets`), or a character
that does not survive the two agreeing — `%`, `?` and `#` (the document's path key
is then no URL a client can parse, and a query or fragment never reaches the
path), `{`, `}`, `:` and `*` (Gin's parameter syntax, so the route answers paths
the document never lists; a `*` or `\` mid-path panics at registration), space and
the other US-ASCII characters RFC 3986 keeps out of a URI (`" < > [ ] | ^ \``),
and control characters. Those are refused by policy: RFC 3986 does not admit
non-ASCII either, but the rule takes its accepted set from RFC 3987's IRI path
segment (`ipchar`) and admits it percent-encoded. Bytes that are not valid
UTF-8 are refused too: Gin
registers the prefix's raw bytes, while the document is written by `encoding/json`,
which replaces each undecodable byte with `U+FFFD`, so `/api/<ff>/widgets` answers
while the `/api/<U+FFFD>/widgets` it advertises does not. The accepted form is `/`
followed by one or more segments of the characters an IRI path segment holds — `A-Z`,
`a-z`, `0-9`, `-`, `.`, `_`, `~`, the sub-delimiters `! $ & ' ( ) + , ; =`, `@`, and
any non-ASCII rune of a value that is valid UTF-8, which a client sends
percent-encoded and Gin matches once decoded — separated by a single `/`, none of
them `.` or `..`. Set `Config.API.Prefix` in code to a value that is
not already in that form — `/svc/`, say — and `Validate` rejects it rather than
start an app whose document no route answers.

`GOMBIT_ENV` accepts the exact lowercase values `development`, `test`, and
`production`.
`GOMBIT_DATABASE_DRIVER` accepts `sqlite`, `postgres`, and `mysql`.
`GOMBIT_CACHE_DRIVER` accepts `memory`, `redis`, and `noop`.
`GOMBIT_JOBS_DRIVER` accepts `sync`, `memory`, and `redis`; the `redis` driver
connects with the shared `GOMBIT_REDIS_*` settings, which are then validated
even when the cache does not use Redis. See [jobs.md](jobs.md#drivers).
`GOMBIT_SHUTDOWN_TIMEOUT` bounds each stage of a graceful shutdown: the HTTP
drain of in-flight requests, then the stop hooks, which get a budget of their
own (a worker's stop hooks too). `GOMBIT_SHUTDOWN_DRAIN_DELAY` keeps the web
server serving for that long after `/readyz` turns 503, so a host polling it
stops routing first ([lifecycle.md](lifecycle.md)). `framework.WithShutdownTimeout`
and `WithShutdownDrainDelay` override them in code, but a deployment host sees
only the settings: the [application contract](app-contract.md#processes)
declares the stop timeout they add up to.
`GOMBIT_JOBS_WORKER_*` are the jobs worker's settings, what it runs with for a
flag not given; `GOMBIT_JOBS_WORKER_QUEUES` is comma-separated, highest
priority first ([jobs.md](jobs.md#running-the-worker)). The application
contract is projected from `.env` and the environment alone, so a field the
app changes in the `config.Config` it passes to `framework.WithConfig` is
invisible to a host: declare these, and the jobs and cache drivers, in
configuration.
`GOMBIT_STORAGE_DRIVER` accepts `local`, `memory`, and `s3` (which needs a
bucket; set both S3 keys or neither). The local driver keeps
files under `GOMBIT_STORAGE_LOCAL_ROOT` (relative to the working directory),
which is created on the first write. See [storage.md](storage.md#drivers).
When `GOMBIT_CACHE_NAMESPACE` is unset, the namespace is derived from the
normalized app name and environment, such as `gombit:development`.
`GOMBIT_HTTP_TRUSTED_PROXIES` is a comma-separated list of IPs or CIDRs passed
to Gin's trusted-proxy configuration. When unset, forwarded-client IP headers
are ignored. Production config rejects a single CIDR with a zero-length
prefix (including alternate spellings such as `10.0.0.0/0`) and combinations
of CIDRs that together cover every IPv4 or IPv6 peer. Use only the addresses
of proxies you control; an overly broad range lets clients spoof forwarded IPs.
`GOMBIT_HTTP_REQUEST_TIMEOUT` uses Go duration syntax such as `30s` or `2m`.
It is opt-in (issue #270 / PERF-12): the default `0` imposes no cooperative
per-handler context deadline. The deadline is applied inside the
`request_context` middleware, which always runs; a `0` value only skips the
deadline setup (a no-op — no timer, nothing added on the request path), so
there is no separate timeout layer to install or omit. When set
to a positive value it installs that deadline and also drives the `http.Server`
read/write/idle timeouts. Those connection-level timeouts are a safety net that
stays on regardless — with the per-handler deadline disabled they fall back to
`60s` rather than becoming unbounded. Scaffolded apps set `60s` explicitly, so
`gombit new` projects keep a per-handler deadline out of the box.
`GOMBIT_DATABASE_CONN_MAX_LIFETIME` uses Go duration syntax such as `30m` or
`1h`.
Redis timeout values use the same Go duration syntax.
`GOMBIT_DOCS_ENABLED` accepts boolean values (`true`/`false`, `1`/`0`,
`yes`/`no`, `on`/`off`). When unset, docs stay on in `development` and `test`
and turn off in `production`. `/openapi.json` is always served.
`GOMBIT_SECURITY_SANITIZE_INPUT` accepts boolean values and defaults to
`false`: the framework does not rewrite request input (issue #271 / PERF-13).
XSS is handled on output; set it to `true` to install the legacy ingress HTML
sanitizer, or call `framework.SanitizeHTML` per field. See
[security.md](security.md#input-sanitization-opt-in).
`GOMBIT_LOG_LEVEL` accepts `debug`, `info`, `warn`, and `error`.
`GOMBIT_LOG_SINK` accepts `stderr`, `stdout`, and `mongo`; Mongo logging is an
external module hook, not a runtime dependency.

Validation returns `config.FieldErrors`, which names the typed field, the
environment variable, the invalid value, and the validation message.

`gombit config show` prints this typed result as aligned key/value lines.
DSN passwords (URL form, MySQL `user:pass@tcp`, libpq
`password=`/`pwd=`/`pass=` keywords, and `?password=` query params), found
where the driver finds them, the Redis
password, and the JWT secret are redacted (`*****`); `Config.Redacted()` /
`RedactDSN` / `SanitizeError` are the helpers. Do not log raw DSNs or JWT
secrets.

Appendix C production checks fail loudly for a **non-empty** JWT secret
shorter than 32 characters, for the generated-app development placeholder,
and for cookie-mode auth (`GOMBIT_AUTH_MODE=cookie`) without
`GOMBIT_COOKIE_SECURE=true` (`config.Load` / `Validate` and `gombit
doctor`). The secret is never copied into `FieldError.Value` and is
redacted by `Config.Redacted()`. Production config also rejects
`GOMBIT_REDIS_TLS_INSECURE=true` whenever Redis is in use (the `redis` cache or
jobs driver) and trusted proxies that trust everything (above). In every
environment, validation rejects a negative `GOMBIT_HTTP_REQUEST_TIMEOUT`,
negative `GOMBIT_DATABASE_MAX_OPEN_CONNS` / `MAX_IDLE_CONNS` /
`CONN_MAX_LIFETIME`, a max-idle count above a non-zero max-open count, a
negative shutdown or jobs worker setting, an invalid queue name in
`GOMBIT_JOBS_WORKER_QUEUES`, and,
when Redis is in use, a non-positive Redis timeout. Remaining Appendix C cases (CORS) land with the
features that introduce those fields. Do not put JWT material in `VITE_*`.
See [auth.md](auth.md) (Bearer default) and
[auth-cookie.md](auth-cookie.md) (`--auth cookie`, threat model).

Runtime extraction work should accept `config.Config` values instead of calling
`os.Getenv` or `os.LookupEnv` directly. The CLI (`gombit doctor`,
`gombit config show`) may call `config.Load()`.
