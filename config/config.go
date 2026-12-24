package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gombit-dev/gombit/internal/storagekey"
	"github.com/gombit-dev/gombit/internal/urlbase"
	"golang.org/x/crypto/bcrypt"
)

const (
	envAppName                 = "GOMBIT_APP_NAME"
	envEnv                     = "GOMBIT_ENV"
	envHTTPAddr                = "GOMBIT_HTTP_ADDR"
	envHTTPTrustedProxies      = "GOMBIT_HTTP_TRUSTED_PROXIES"
	envHTTPRequestTimeout      = "GOMBIT_HTTP_REQUEST_TIMEOUT"
	envShutdownTimeout         = "GOMBIT_SHUTDOWN_TIMEOUT"
	envShutdownDrainDelay      = "GOMBIT_SHUTDOWN_DRAIN_DELAY"
	envAPIPrefix               = "GOMBIT_API_PREFIX"
	envDocsEnabled             = "GOMBIT_DOCS_ENABLED"
	envDatabaseDriver          = "GOMBIT_DATABASE_DRIVER"
	envDatabaseRequired        = "GOMBIT_DATABASE_REQUIRED"
	envDatabaseDSN             = "GOMBIT_DATABASE_DSN"
	envDatabaseMaxOpenConns    = "GOMBIT_DATABASE_MAX_OPEN_CONNS"
	envDatabaseMaxIdleConns    = "GOMBIT_DATABASE_MAX_IDLE_CONNS"
	envDatabaseConnMaxLifetime = "GOMBIT_DATABASE_CONN_MAX_LIFETIME"
	envCacheDriver             = "GOMBIT_CACHE_DRIVER"
	envCacheNamespace          = "GOMBIT_CACHE_NAMESPACE"
	envJobsDriver              = "GOMBIT_JOBS_DRIVER"
	envJobsQueue               = "GOMBIT_JOBS_QUEUE"
	envJobsNamespace           = "GOMBIT_JOBS_NAMESPACE"
	envJobsWorkerQueues        = "GOMBIT_JOBS_WORKER_QUEUES"
	envJobsWorkerConcurrency   = "GOMBIT_JOBS_WORKER_CONCURRENCY"
	envJobsWorkerLease         = "GOMBIT_JOBS_WORKER_LEASE"
	envJobsWorkerShutdown      = "GOMBIT_JOBS_WORKER_SHUTDOWN_TIMEOUT"
	envStorageDriver           = "GOMBIT_STORAGE_DRIVER"
	envStorageLocalRoot        = "GOMBIT_STORAGE_LOCAL_ROOT"
	envStorageS3Endpoint       = "GOMBIT_STORAGE_S3_ENDPOINT"
	envStorageS3Region         = "GOMBIT_STORAGE_S3_REGION"
	envStorageS3Bucket         = "GOMBIT_STORAGE_S3_BUCKET"
	envStorageS3Prefix         = "GOMBIT_STORAGE_S3_PREFIX"
	envStorageS3AccessKeyID    = "GOMBIT_STORAGE_S3_ACCESS_KEY_ID"
	envStorageS3SecretKey      = "GOMBIT_STORAGE_S3_SECRET_ACCESS_KEY" // #nosec G101 -- environment variable name, not a credential.
	envStorageS3PathStyle      = "GOMBIT_STORAGE_S3_FORCE_PATH_STYLE"
	envStorageS3PublicURL      = "GOMBIT_STORAGE_S3_PUBLIC_URL"
	envStoragePublicPrefix     = "GOMBIT_STORAGE_PUBLIC_PREFIX"
	envStorageURLSecret        = "GOMBIT_STORAGE_URL_SECRET" // #nosec G101 -- environment variable name, not a credential.
	envStorageLocalURL         = "GOMBIT_STORAGE_LOCAL_URL"
	envRedisAddr               = "GOMBIT_REDIS_ADDR"
	envRedisUsername           = "GOMBIT_REDIS_USERNAME"
	envRedisPassword           = "GOMBIT_REDIS_PASSWORD" // #nosec G101 -- environment variable name, not a credential.
	envRedisDB                 = "GOMBIT_REDIS_DB"
	envRedisDialTimeout        = "GOMBIT_REDIS_DIAL_TIMEOUT"
	envRedisReadTimeout        = "GOMBIT_REDIS_READ_TIMEOUT"
	envRedisWriteTimeout       = "GOMBIT_REDIS_WRITE_TIMEOUT"
	envRedisTLS                = "GOMBIT_REDIS_TLS"
	envRedisTLSInsecure        = "GOMBIT_REDIS_TLS_INSECURE"
	envLogLevel                = "GOMBIT_LOG_LEVEL"
	envLogSink                 = "GOMBIT_LOG_SINK"
	envJWTSecret               = "GOMBIT_JWT_SECRET" // #nosec G101 -- environment variable name, not a credential.
	envAuthMFAKey              = "GOMBIT_AUTH_MFA_KEY"
	envJWTAccessTTL            = "GOMBIT_JWT_ACCESS_TTL"
	envJWTRefreshTTL           = "GOMBIT_JWT_REFRESH_TTL"
	envAuthMode                = "GOMBIT_AUTH_MODE"
	envEmailVerificationTTL    = "GOMBIT_AUTH_EMAIL_VERIFICATION_TTL"
	envEmailVerificationURL    = "GOMBIT_AUTH_EMAIL_VERIFICATION_URL"
	envEmailChangeURL          = "GOMBIT_AUTH_EMAIL_CHANGE_URL"
	envPasswordResetTTL        = "GOMBIT_AUTH_PASSWORD_RESET_TTL"           // #nosec G101 -- environment variable name, not a credential.
	envPasswordResetURL        = "GOMBIT_AUTH_PASSWORD_RESET_URL"           // #nosec G101 -- environment variable name, not a credential.
	envPasswordResetKeep       = "GOMBIT_AUTH_PASSWORD_RESET_KEEP_SESSIONS" // #nosec G101 -- environment variable name, not a credential.
	envRefreshReuseGrace       = "GOMBIT_AUTH_REFRESH_REUSE_GRACE"
	envSessionClientAddress    = "GOMBIT_AUTH_SESSION_CLIENT_ADDRESS"
	envAuthThrottleDisabled    = "GOMBIT_AUTH_THROTTLE_DISABLED"
	envCookieSecure            = "GOMBIT_COOKIE_SECURE"
	envCookieSameSite          = "GOMBIT_COOKIE_SAMESITE"
	envSecuritySanitizeInput   = "GOMBIT_SECURITY_SANITIZE_INPUT"
)

const (
	// MinProductionJWTSecretLength is the Appendix C floor for production
	// HMAC secrets. Development and test may use a shorter or empty secret
	// (empty disables Bearer auth).
	MinProductionJWTSecretLength = 32

	// DevelopmentJWTPlaceholder is the short value written to generated
	// .env.example files. It enables local Bearer auth but is rejected in
	// production by length and by name. gombit new also writes a gitignored
	// .env with a per-project random secret.
	DevelopmentJWTPlaceholder = "dev-only-not-for-production"

	historicalDevelopmentJWTPlaceholder = "change-me-in-development-use-a-long-random-value"

	// DefaultAccessTokenTTL is the signed access-token lifetime.
	DefaultAccessTokenTTL = 15 * time.Minute

	// DefaultRefreshTokenTTL is the refresh-token lifetime. Refresh tokens
	// rotate on each successful refresh.
	DefaultRefreshTokenTTL = 7 * 24 * time.Hour

	// DefaultEmailVerificationTTL is how long an email verification link
	// stays valid.
	DefaultEmailVerificationTTL = 24 * time.Hour

	// EmailVerificationURLToken is the placeholder an email verification
	// URL carries where the token goes.
	EmailVerificationURLToken = "{token}"

	// EmailChangeURLToken is the placeholder an email change URL carries
	// where the token goes.
	EmailChangeURLToken = "{token}"

	// DefaultPasswordResetTTL is how long a password reset link stays valid.
	DefaultPasswordResetTTL = time.Hour
	// DefaultRefreshReuseGrace is AuthConfig.RefreshReuseGrace's default.
	DefaultRefreshReuseGrace = 30 * time.Second

	// PasswordResetURLToken is the placeholder a password reset URL carries
	// where the token goes.
	PasswordResetURLToken = "{token}"
)

// Environment is the runtime environment name.
type Environment string

const (
	// EnvironmentDevelopment is the default local development environment.
	EnvironmentDevelopment Environment = "development"
	// EnvironmentTest is used by tests and ephemeral verification.
	EnvironmentTest Environment = "test"
	// EnvironmentProduction is used by deployed production applications.
	EnvironmentProduction Environment = "production"
)

// Config is the typed configuration consumed by Gombit runtime packages.
type Config struct {
	AppName     string
	Environment Environment
	HTTP        HTTPConfig
	Shutdown    ShutdownConfig
	API         APIConfig
	Database    DatabaseConfig
	Cache       CacheConfig
	Jobs        JobsConfig
	Storage     StorageConfig
	Logging     LoggingConfig
	Auth        AuthConfig
	Security    SecurityConfig
}

// SecurityConfig contains opt-in application security toggles.
type SecurityConfig struct {
	// SanitizeInput installs the request-input HTML sanitizer (issue #271 /
	// PERF-13). It is off by default: the framework does not rewrite request
	// input. XSS is an output-encoding concern — the generated React frontend
	// escapes text (JSX), the framework admin SPA renders values as React text
	// (not HTML), a JSON API response is not an HTML sink, and the response CSP
	// is a backstop — and stripping markup on ingress corrupts faithful values
	// (a comment of `x < y`, a stored `<b>bold</b>`) as well as costing
	// allocations on every write request.
	// Enable it (GOMBIT_SECURITY_SANITIZE_INPUT=true) to restore the legacy
	// behavior: JSON string values and query values are stripped to plain text
	// before handlers run, with WithRawBodyPaths still exempting webhook paths.
	// For field-level stripping without turning the whole pipeline back on,
	// call framework.SanitizeHTML from a handler instead.
	SanitizeInput bool
}

// HTTPConfig contains HTTP server configuration.
type HTTPConfig struct {
	Addr           string
	TrustedProxies []string
	// RequestTimeout is the per-handler deadline propagated into the request
	// context (and thus into DB/cache calls that honor it). It is opt-in: the
	// default is 0, which imposes no deadline (issue #270 / PERF-12). The
	// deadline is applied inside the request_context middleware, which always
	// runs; when this is 0 only the deadline setup is skipped, and that skip is
	// a true no-op (no timer, no extra context) so it costs nothing on the
	// request path. The http.Server read/write/idle timeouts remain the
	// connection-level safety net regardless. Scaffolded apps set
	// GOMBIT_HTTP_REQUEST_TIMEOUT explicitly so new projects keep a per-handler
	// deadline. A negative value is rejected by Validate.
	RequestTimeout time.Duration
}

// ShutdownConfig is how long a stopping app gets to shut down gracefully,
// in its web process (framework.Run) and its jobs worker. A deployment host
// reads what the stages add up to from the application contract (HOST-1),
// and waits that long before it kills a process.
type ShutdownConfig struct {
	// Timeout bounds each stage of a shutdown: the HTTP server's drain of
	// in-flight requests, then the stop hooks (App.OnStop) with the auth
	// service's close, which share one budget of their own. A worker's stop
	// hooks get it too. Zero means DefaultShutdownTimeout.
	// framework.WithShutdownTimeout overrides it in code, where a host
	// cannot see it.
	Timeout time.Duration
	// DrainDelay is how long the web server keeps serving once a shutdown
	// begins and /readyz answers 503, so a host polling it stops routing
	// before the listener closes (HOST-2). Zero, the default, closes it at
	// once. framework.WithShutdownDrainDelay overrides it in code, where a
	// host cannot see it.
	DrainDelay time.Duration
}

// DefaultShutdownTimeout is ShutdownConfig.Timeout's default.
const DefaultShutdownTimeout = 10 * time.Second

// EffectiveTimeout is Timeout, or DefaultShutdownTimeout when it is zero.
func (s ShutdownConfig) EffectiveTimeout() time.Duration {
	if s.Timeout == 0 {
		return DefaultShutdownTimeout
	}
	return s.Timeout
}

// APIConfig contains public API configuration.
type APIConfig struct {
	// Prefix is where the API is served ("/api/v1"). Load puts
	// GOMBIT_API_PREFIX through the rule of internal/urlbase: no trailing
	// '/', one separator between segments, no '.' or '..' segment, and
	// segments built from the characters an IRI path segment holds (RFC 3987's
	// ipchar: letters, digits, - . _ ~, the sub-delimiters ! $ & ' ( ) + , ; =,
	// @, and non-ASCII). Generated resources and the OpenAPI document
	// concatenate it with a route, and the client is built from that document.
	// Set this field in code to a value that is not already in that form —
	// "api", "/svc/", "/a b" — and Validate rejects it rather than start an app
	// whose document no route answers.
	Prefix string
	// DocsEnabled serves the FastAPI-style UI at /docs.
	// Default() (development) leaves this true. Changing Environment on a
	// Default() value does not flip it — use DefaultFor(env) or set this
	// field. LoadFromEnv uses DefaultDocsEnabled when GOMBIT_DOCS_ENABLED
	// is unset.
	DocsEnabled bool
}

// DatabaseDriver names a supported SQL database driver.
type DatabaseDriver string

const (
	// DatabaseDriverSQLite selects the GORM SQLite dialector.
	DatabaseDriverSQLite DatabaseDriver = "sqlite"
	// DatabaseDriverPostgres selects the GORM PostgreSQL dialector.
	DatabaseDriverPostgres DatabaseDriver = "postgres"
	// DatabaseDriverMySQL selects the GORM MySQL dialector.
	DatabaseDriverMySQL DatabaseDriver = "mysql"
)

// DatabaseConfig contains SQL database configuration consumed by database.Open.
type DatabaseConfig struct {
	Driver DatabaseDriver
	// Required declares whether the application needs a database to function —
	// the signal a deployment host uses to decide whether to provision one
	// (surfaced in the HOST-1 application contract). Defaults to true because a
	// Gombit app is database-backed by default; set it false for an app that
	// runs without one. It does not itself force a database at startup.
	Required        bool
	DSN             string
	MaxOpenConns    int
	MaxIdleConns    int
	ConnMaxLifetime time.Duration
}

// CacheDriver names a supported cache driver.
type CacheDriver string

const (
	// CacheDriverMemory stores cache values in process memory.
	CacheDriverMemory CacheDriver = "memory"
	// CacheDriverRedis stores cache values in Redis.
	CacheDriverRedis CacheDriver = "redis"
	// CacheDriverNoop disables persistence while preserving cache call sites.
	CacheDriverNoop CacheDriver = "noop"
)

// CacheConfig contains cache configuration consumed by cache.Open.
type CacheConfig struct {
	Driver    CacheDriver
	Namespace string
	Redis     RedisConfig
}

// JobsDriver names a supported background-job queue driver.
type JobsDriver string

const (
	// JobsDriverSync runs a dispatched job immediately, inside the
	// dispatching call. It needs no infrastructure and no worker.
	JobsDriverSync JobsDriver = "sync"
	// JobsDriverMemory queues jobs in process memory. Queued jobs are lost
	// when the process exits.
	JobsDriverMemory JobsDriver = "memory"
	// JobsDriverRedis queues jobs durably in Redis, using the shared Redis
	// connection settings (GOMBIT_REDIS_*).
	JobsDriverRedis JobsDriver = "redis"
)

// NeedsWorker reports whether the driver's queue is worked by a separate
// worker process (`./server worker`): only redis. The sync driver runs a job
// when it is dispatched, and the memory driver's queue lives inside the
// dispatching process, where no other process can reach it. It is the one
// answer to the question: worker mode refuses a driver it reports false for,
// and the application contract lists a worker for one it reports true for.
func (d JobsDriver) NeedsWorker() bool {
	return d == JobsDriverRedis
}

// DefaultJobsQueue is the queue a job is dispatched to unless it names one.
const DefaultJobsQueue = "default"

// JobsConfig contains background-job configuration consumed by jobs.Open.
// The redis driver connects with Cache.Redis, the shared GOMBIT_REDIS_*
// settings.
type JobsConfig struct {
	Driver JobsDriver
	// Queue is the default queue name.
	Queue string
	// Namespace prefixes every Redis key, so apps and environments sharing a
	// Redis server do not share queues.
	Namespace string
	// Worker is how the app's jobs worker runs: the defaults of its flags.
	Worker JobsWorkerConfig
}

// JobsWorkerConfig is the jobs worker's declared settings. Each is what the
// worker runs with when its flag (framework.ParseWorkerFlags) is not given,
// and a flag overrides it for one run. A deployment host starts the worker with no flags, so
// these are what it runs with, and the application contract (HOST-1)
// declares the stop timeout they need. A zero field means gombit's default.
type JobsWorkerConfig struct {
	// Queues are the queues the worker consumes, highest priority first
	// (--queue). Empty means the default queue, Queue.
	Queues []string
	// Concurrency is how many jobs it runs at once (--concurrency). Zero
	// means DefaultJobsWorkerConcurrency.
	Concurrency int
	// Lease is how long a reserved job is held, renewed while it runs
	// (--lease). Zero means DefaultJobsWorkerLease.
	Lease time.Duration
	// ShutdownTimeout is how long in-flight jobs get to finish once the
	// worker is asked to stop (--shutdown-timeout). Zero means
	// DefaultJobsWorkerShutdownTimeout.
	ShutdownTimeout time.Duration
}

// The jobs worker's defaults (jobs.DefaultLease and
// jobs.DefaultShutdownTimeout are these).
const (
	DefaultJobsWorkerConcurrency     = 1
	DefaultJobsWorkerLease           = 5 * time.Minute
	DefaultJobsWorkerShutdownTimeout = 30 * time.Second
)

// EffectiveConcurrency is Concurrency, or DefaultJobsWorkerConcurrency when
// it is zero.
func (w JobsWorkerConfig) EffectiveConcurrency() int {
	if w.Concurrency == 0 {
		return DefaultJobsWorkerConcurrency
	}
	return w.Concurrency
}

// EffectiveLease is Lease, or DefaultJobsWorkerLease when it is zero.
func (w JobsWorkerConfig) EffectiveLease() time.Duration {
	if w.Lease == 0 {
		return DefaultJobsWorkerLease
	}
	return w.Lease
}

// EffectiveShutdownTimeout is ShutdownTimeout, or
// DefaultJobsWorkerShutdownTimeout when it is zero.
func (w JobsWorkerConfig) EffectiveShutdownTimeout() time.Duration {
	if w.ShutdownTimeout == 0 {
		return DefaultJobsWorkerShutdownTimeout
	}
	return w.ShutdownTimeout
}

// StorageDriver names a supported object storage driver.
type StorageDriver string

const (
	// StorageDriverLocal stores objects as files under
	// Storage.Local.Root, for development and single-host deployments.
	StorageDriverLocal StorageDriver = "local"
	// StorageDriverMemory keeps objects in process memory, for tests.
	// Stored objects are lost when the process exits.
	StorageDriverMemory StorageDriver = "memory"
	// StorageDriverS3 stores objects in an S3-compatible bucket (AWS S3,
	// Cloudflare R2, MinIO, ...), configured by Storage.S3.
	StorageDriverS3 StorageDriver = "s3"
)

// DefaultStorageS3Region is the S3 region unless GOMBIT_STORAGE_S3_REGION
// says otherwise (many S3-compatible services accept any region).
const DefaultStorageS3Region = "us-east-1"

// DefaultStoragePublicPrefix is the key prefix of public objects unless
// GOMBIT_STORAGE_PUBLIC_PREFIX says otherwise.
const DefaultStoragePublicPrefix = "public/"

// DefaultStorageLocalURL is where the application serves the local and
// memory drivers' URLs unless GOMBIT_STORAGE_LOCAL_URL says otherwise.
const DefaultStorageLocalURL = "/_storage"

// MinStorageURLSecretLength is the shortest GOMBIT_STORAGE_URL_SECRET.
const MinStorageURLSecretLength = 32

// DefaultStorageLocalRoot is the local driver's root directory, relative to
// the working directory, unless GOMBIT_STORAGE_LOCAL_ROOT says otherwise.
const DefaultStorageLocalRoot = "storage"

// StorageConfig contains object storage configuration, opened by
// framework.New into App.Storage().
type StorageConfig struct {
	Driver StorageDriver
	// PublicPrefix makes the objects whose keys start with it public: they
	// have permanent URLs (storage.PublicURL). Empty makes none public.
	// Default "public/".
	PublicPrefix string
	// URLSecret signs the local and memory drivers' URLs (HMAC-SHA256), at
	// least 32 bytes. Empty derives one from Auth.JWTSecret; with neither,
	// those drivers have no URLs.
	URLSecret string
	Local     LocalStorageConfig
	S3        S3StorageConfig
}

// S3StorageConfig configures the S3-compatible driver.
type S3StorageConfig struct {
	// Endpoint is the service's base URL ("https://<account>.r2.cloudflarestorage.com",
	// "http://127.0.0.1:9000" for a local MinIO). Empty means AWS S3.
	Endpoint string
	// Region signs requests. Default us-east-1.
	Region string
	// Bucket holds the objects. Required.
	Bucket string
	// Prefix, when set, is put before every key ("myapp/"), so several apps
	// or environments can share a bucket.
	Prefix string
	// AccessKeyID and SecretAccessKey are static credentials. Leave both
	// empty to use the AWS default credential chain (environment, shared
	// config, an IAM role on EC2/ECS/Fargate).
	AccessKeyID     string
	SecretAccessKey string
	// ForcePathStyle addresses the bucket in the path
	// (endpoint/bucket/key) rather than the host (bucket.endpoint/key), as
	// MinIO and many S3-compatible services need.
	ForcePathStyle bool
	// PublicURL is the base URL public objects are read from, standing for
	// the bucket's root (a CDN, a custom domain, or the bucket's address).
	// Empty: public objects have no URL (signed URLs still work).
	PublicURL string
}

// LocalStorageConfig configures the local filesystem driver.
type LocalStorageConfig struct {
	// Root is the directory objects are stored under; a relative path is
	// resolved against the working directory when the app starts. It is
	// created on the first write.
	Root string
	// URL is where the application serves stored objects' URLs, for the
	// local and memory drivers: a path ("/_storage", the default) or an
	// absolute URL ending in one. Empty: those drivers have no URLs.
	URL string
}

// RedisConfig contains go-redis client configuration.
type RedisConfig struct {
	Addr         string
	Username     string
	Password     string
	DB           int
	DialTimeout  time.Duration
	ReadTimeout  time.Duration
	WriteTimeout time.Duration
	TLS          bool
	TLSInsecure  bool
}

// LogLevel names the configured logging level.
type LogLevel string

const (
	// LogLevelDebug enables debug, info, warn, and error logs.
	LogLevelDebug LogLevel = "debug"
	// LogLevelInfo enables info, warn, and error logs.
	LogLevelInfo LogLevel = "info"
	// LogLevelWarn enables warn and error logs.
	LogLevelWarn LogLevel = "warn"
	// LogLevelError enables error logs.
	LogLevelError LogLevel = "error"
)

// LogSink names the configured logging sink.
type LogSink string

const (
	// LogSinkStderr writes JSON logs to stderr.
	LogSinkStderr LogSink = "stderr"
	// LogSinkStdout writes JSON logs to stdout.
	LogSinkStdout LogSink = "stdout"
	// LogSinkMongo selects an external Mongo logging module.
	LogSinkMongo LogSink = "mongo"
)

// LoggingConfig contains structured logging configuration.
type LoggingConfig struct {
	Level LogLevel
	Sink  LogSink
}

// AuthMode selects the runtime auth surface framework.New mounts (C3).
// AuthModeJWT (the v0.1 API default) mounts Bearer JWT + refresh rotation.
// AuthModeCookie (M5-3) mounts the HttpOnly/Secure/SameSite session + CSRF
// double-submit defense documented in docs/auth-cookie.md.
type AuthMode string

const (
	// AuthModeJWT is the v0.1 API default (C3). Empty Mode behaves as this.
	AuthModeJWT AuthMode = "jwt"
	// AuthModeCookie is the first-class session/CSRF mode (M5-3), a hard
	// prerequisite of the admin milestone.
	AuthModeCookie AuthMode = "cookie"
)

// CookieSameSite is the SameSite attribute for cookie-mode session and CSRF
// cookies (M5-3). SameSite=None is intentionally not offered: cookie mode
// always pairs with the CSRF double-submit defense in docs/auth-cookie.md,
// and None requires cross-site use cases this framework does not target.
type CookieSameSite string

const (
	// CookieSameSiteLax is the default: cookies ride along top-level GET
	// navigations but not cross-site POSTs, pairing with CSRF double-submit.
	CookieSameSiteLax CookieSameSite = "lax"
	// CookieSameSiteStrict never sends cookies on cross-site requests.
	CookieSameSiteStrict CookieSameSite = "strict"
)

// SessionClientAddress is how much of the client's address a session keeps
// from its sign-in, for the sessions API to show (AUTH-12).
type SessionClientAddress string

const (
	// SessionClientAddressCoarse is the default: the address's network, an
	// IPv4 /24 or an IPv6 /48 (203.0.113.0/24), enough to tell a home from
	// an office, not to single out a device.
	SessionClientAddressCoarse SessionClientAddress = "coarse"
	// SessionClientAddressNone keeps no address.
	SessionClientAddressNone SessionClientAddress = "none"
	// SessionClientAddressFull keeps the whole address.
	SessionClientAddressFull SessionClientAddress = "full"
)

// AuthConfig contains Bearer JWT (default) and cookie/session (M5-3) auth
// configuration. Both modes share JWTSecret as the signing/HMAC key.
type AuthConfig struct {
	// JWTSecret is the HMAC key for access tokens and, in cookie mode, the
	// CSRF double-submit token signature. It is never a VITE_* value.
	// Empty disables framework-owned auth routes outside production.
	JWTSecret string
	// AccessTokenTTL is the signed access-token lifetime.
	AccessTokenTTL time.Duration
	// RefreshTokenTTL is the refresh-token lifetime.
	RefreshTokenTTL time.Duration
	// BcryptCost is the bcrypt cost for password hashes: zero (meaning
	// bcrypt.DefaultCost, 10) or bcrypt.MinCost..bcrypt.MaxCost
	// (CheckBcryptCost). Each step doubles the time of every hash and every
	// compare, so of every login, registration and password reset: about
	// 70 ms at 10, a minute at 20, and some 40 hours at 31, which bcrypt
	// accepts but no app can serve. Tests may set a lower cost than the
	// default.
	BcryptCost int
	// Mode selects the mounted auth surface. Empty behaves as AuthModeJWT.
	Mode AuthMode
	// CookieSecure sets the Secure attribute on cookie-mode session and CSRF
	// cookies. Production requires true (Appendix C); development may set
	// false only for plain-HTTP localhost testing.
	CookieSecure bool
	// CookieSameSite sets the SameSite attribute on cookie-mode session and
	// CSRF cookies. Empty behaves as CookieSameSiteLax.
	CookieSameSite CookieSameSite
	// EmailVerificationTTL is how long an email verification token stays
	// valid (AUTH-1).
	EmailVerificationTTL time.Duration
	// EmailVerificationURL is the link a verification message carries, with
	// EmailVerificationURLToken where the token goes
	// ("https://app.example.com/verify-email?token={token}"): the page that
	// posts it to POST /auth/verify-email. Empty sends the token alone.
	EmailVerificationURL string
	// EmailChangeURL is the link an email change confirmation carries, to
	// the new address, with EmailChangeURLToken where the token goes
	// ("https://app.example.com/confirm-email?token={token}"): the page that
	// posts it to POST /auth/email/change/confirm (AUTH-4). Empty sends the
	// token alone. The link works as long as a verification link
	// (EmailVerificationTTL).
	EmailChangeURL string
	// PasswordResetTTL is how long a password reset token stays valid
	// (AUTH-2).
	PasswordResetTTL time.Duration
	// PasswordResetURL is the link a password reset message carries, with
	// PasswordResetURLToken where the token goes
	// ("https://app.example.com/reset-password?token={token}"): the page that
	// posts it, with the new password, to POST /auth/password/reset. Empty
	// sends the token alone.
	PasswordResetURL string
	// PasswordResetKeepSessions keeps the user's sessions when they reset
	// their password. By default (false) a reset revokes every session and
	// refresh token of the user: whoever knew the old password is signed out.
	PasswordResetKeepSessions bool
	// RefreshReuseGrace is how long after a rotation the rotated refresh
	// token, presented again while its successor is still live, is a lost
	// race (another tab of the same browser sent it a round trip late) and
	// not reuse: a 401 that issues and revokes nothing (#459). DefaultFor
	// and Load set DefaultRefreshReuseGrace (GOMBIT_AUTH_REFRESH_REUSE_GRACE
	// overrides it); negative is refused.
	//
	// Zero is strict, any rotated token presented again before it expires
	// revoking every session of the user: the opt-out for an app with no
	// clients sharing a refresh token across tabs. Unlike the TTLs beside it,
	// whose zero means their default, zero here is a policy, not "unset":
	// never default it.
	RefreshReuseGrace time.Duration
	// SessionClientAddress is how much of the client's address a session
	// stores when it starts, shown by GET /auth/sessions: coarse (the
	// default, also for empty), none or full
	// (GOMBIT_AUTH_SESSION_CLIENT_ADDRESS).
	SessionClientAddress SessionClientAddress
	// ThrottleDisabled turns off the credential endpoints' abuse protection
	// (AUTH-8): the login, password reset, one-time token, current-password
	// and verification throttles. On by default; turn it off only when
	// something in front of the app (a gateway, a WAF) limits these routes.
	// The multi-factor code limit per account (MFAPerUser) stays on: a
	// per-address limit in front of the app does not bound guessing a code.
	ThrottleDisabled bool
	// MFAKey is the key the TOTP secrets of multi-factor authentication
	// (AUTH-9) are encrypted with and the recovery codes hashed with, at
	// least MinMFAKeyLength characters. Empty derives them from JWTSecret:
	// then rotating the JWT secret makes every enrolled authenticator and
	// recovery code unusable (each user enrolls again). Set it to rotate
	// the two apart.
	MFAKey string
}

// MinMFAKeyLength is the shortest Auth.MFAKey accepted.
const MinMFAKeyLength = 32

// Enabled reports whether auth routes should be mounted (JWT secret is set).
func (c AuthConfig) Enabled() bool {
	return strings.TrimSpace(c.JWTSecret) != ""
}

// CheckBcryptCost reports whether cost is a bcrypt cost AuthConfig.BcryptCost
// accepts: nil for 0 (bcrypt.DefaultCost) or bcrypt.MinCost..bcrypt.MaxCost,
// otherwise an error saying so. bcrypt itself hashes a cost below its range
// at its default, silently, and fails every hash above it (#465). Validate
// and auth.NewService both apply it, so the two cannot disagree.
func CheckBcryptCost(cost int) error {
	if cost == 0 || (cost >= bcrypt.MinCost && cost <= bcrypt.MaxCost) {
		return nil
	}
	return fmt.Errorf("must be 0 (bcrypt's default) or between %d and %d", bcrypt.MinCost, bcrypt.MaxCost)
}

// EffectiveMode returns c.Mode, defaulting empty to AuthModeJWT.
func (c AuthConfig) EffectiveMode() AuthMode {
	if c.Mode == "" {
		return AuthModeJWT
	}
	return c.Mode
}

// EffectiveSessionClientAddress returns c.SessionClientAddress, defaulting
// empty to SessionClientAddressCoarse.
func (c AuthConfig) EffectiveSessionClientAddress() SessionClientAddress {
	if c.SessionClientAddress == "" {
		return SessionClientAddressCoarse
	}
	return c.SessionClientAddress
}

// EffectiveCookieSameSite returns c.CookieSameSite, defaulting empty to
// CookieSameSiteLax.
func (c AuthConfig) EffectiveCookieSameSite() CookieSameSite {
	if c.CookieSameSite == "" {
		return CookieSameSiteLax
	}
	return c.CookieSameSite
}

// publishedSecrets are the values that this repository's docs, examples and
// templates have for a secret, now or in an earlier release. Everyone can read
// them, so none can protect a production app (issue #504).
// TestProductionRefusesEveryPublishedSecret finds one that is missing here.
var publishedSecrets = []string{
	DevelopmentJWTPlaceholder,
	historicalDevelopmentJWTPlaceholder,
	"dev-only-example-jwt-secret-not-for-prod",    // the auth, auth-cookie, admin and tutorial examples
	"dev-only-storage-example-url-signing-secret", // the storage example
}

// publishedSecretMessage is the validation error for one of publishedSecrets.
const publishedSecretMessage = "must not be a development placeholder or example secret in production: Gombit's repository publishes it" // #nosec G101 -- an error message, not a credential.

// IsInsecureJWTSecret reports whether secret is a development placeholder or an
// example secret that Gombit's repository publishes, which must never be used
// in production.
func IsInsecureJWTSecret(secret string) bool {
	return slices.Contains(publishedSecrets, strings.TrimSpace(secret))
}

// EnvLookup reads an environment variable by name.
type EnvLookup func(key string) (value string, ok bool)

// Default returns the default development configuration, including /docs on.
// It does not follow Environment: mutating Environment on the result leaves
// DocsEnabled and the cache namespace at development values. Use DefaultFor
// when constructing a non-development config for framework.WithConfig.
func Default() Config {
	return DefaultFor(EnvironmentDevelopment)
}

// DefaultFor returns Default-shaped configuration for env, including
// environment-derived DocsEnabled and cache namespace.
func DefaultFor(env Environment) Config {
	if env == "" {
		env = EnvironmentDevelopment
	}
	return Config{
		AppName:     "Gombit",
		Environment: env,
		HTTP: HTTPConfig{
			Addr: ":8080",
			// Opt-in per-handler deadline (issue #270 / PERF-12): 0 imposes no
			// deadline. The request_context middleware still runs; it just skips
			// deadline setup, a no-op. Scaffolded apps set
			// GOMBIT_HTTP_REQUEST_TIMEOUT explicitly to keep today's behavior.
			RequestTimeout: 0,
		},
		Shutdown: ShutdownConfig{Timeout: DefaultShutdownTimeout},
		API: APIConfig{
			Prefix:      "/api/v1",
			DocsEnabled: DefaultDocsEnabled(env),
		},
		Database: DatabaseConfig{
			Driver:   DatabaseDriverSQLite,
			Required: true,
			DSN:      "file:gombit.db?cache=shared&_fk=1",
		},
		Cache: CacheConfig{
			Driver:    CacheDriverMemory,
			Namespace: DefaultCacheNamespace("Gombit", env),
			Redis: RedisConfig{
				Addr:         "127.0.0.1:6379",
				DialTimeout:  5 * time.Second,
				ReadTimeout:  3 * time.Second,
				WriteTimeout: 3 * time.Second,
			},
		},
		Jobs: JobsConfig{
			Driver:    JobsDriverSync,
			Queue:     DefaultJobsQueue,
			Namespace: DefaultCacheNamespace("Gombit", env),
			Worker: JobsWorkerConfig{
				Concurrency:     DefaultJobsWorkerConcurrency,
				Lease:           DefaultJobsWorkerLease,
				ShutdownTimeout: DefaultJobsWorkerShutdownTimeout,
			},
		},
		Storage: StorageConfig{
			Driver:       StorageDriverLocal,
			PublicPrefix: DefaultStoragePublicPrefix,
			Local:        LocalStorageConfig{Root: DefaultStorageLocalRoot, URL: DefaultStorageLocalURL},
			S3:           S3StorageConfig{Region: DefaultStorageS3Region},
		},
		Logging: LoggingConfig{
			Level: LogLevelInfo,
			Sink:  LogSinkStderr,
		},
		Auth: defaultAuthConfig(),
		// Input sanitization is opt-in (issue #271 / PERF-13); the default App
		// does not rewrite request input. Zero value documented for clarity.
		Security: SecurityConfig{SanitizeInput: false},
	}
}

func defaultAuthConfig() AuthConfig {
	return AuthConfig{
		AccessTokenTTL:  DefaultAccessTokenTTL,
		RefreshTokenTTL: DefaultRefreshTokenTTL,
		Mode:            AuthModeJWT,
		CookieSecure:    true,
		CookieSameSite:  CookieSameSiteLax,

		EmailVerificationTTL: DefaultEmailVerificationTTL,
		PasswordResetTTL:     DefaultPasswordResetTTL,
		RefreshReuseGrace:    DefaultRefreshReuseGrace,
		SessionClientAddress: SessionClientAddressCoarse,
	}
}

// DefaultDocsEnabled reports whether /docs is on when GOMBIT_DOCS_ENABLED is
// unset. Production is off; development and test are on.
func DefaultDocsEnabled(env Environment) bool {
	return env != EnvironmentProduction
}

// ApplyEnvironmentDefaults sets fields that follow Environment when the
// caller did not set them explicitly. LoadFromEnv uses this when
// GOMBIT_DOCS_ENABLED is unset. WithConfig callers that only change
// Environment on Default() should use DefaultFor instead.
func ApplyEnvironmentDefaults(cfg Config) Config {
	cfg.API.DocsEnabled = DefaultDocsEnabled(cfg.Environment)
	return cfg
}

// Load reads configuration from the process environment and validates it.
// It first applies .env from the current working directory, if one exists,
// without overwriting variables the process environment already sets — see
// loadDotEnv, which fails the load rather than applying half a file.
func Load() (Config, error) {
	if err := loadDotEnv(); err != nil {
		return Config{}, err
	}
	return LoadFromEnv(os.LookupEnv)
}

// LoadFromEnv reads configuration through lookup and validates it.
func LoadFromEnv(lookup EnvLookup) (Config, error) {
	if lookup == nil {
		return Config{}, errors.New("config: nil environment lookup")
	}

	cfg := Default()
	applyString(lookup, envAppName, &cfg.AppName)
	applyEnvironment(lookup, envEnv, &cfg.Environment)
	applyString(lookup, envHTTPAddr, &cfg.HTTP.Addr)
	applyStringList(lookup, envHTTPTrustedProxies, &cfg.HTTP.TrustedProxies)
	applyString(lookup, envAPIPrefix, &cfg.API.Prefix)
	// A prefix ending in '/' is dropped here rather than left for each
	// consumer to trim, because generated resources and the OpenAPI document
	// concatenate it with a route while Gin serves the cleaned one, so
	// "/svc/" would advertise a path that answers 404. A value with no
	// canonical form is left as read so Validate reports it.
	if canonical := urlbase.CanonicalAPIPrefix(cfg.API.Prefix); canonical != "" {
		cfg.API.Prefix = canonical
	}
	_, docsEnabledSet := lookup(envDocsEnabled)

	var errs FieldErrors
	applyDuration(
		lookup,
		envHTTPRequestTimeout,
		"HTTP.RequestTimeout",
		&cfg.HTTP.RequestTimeout,
		&errs,
	)
	applyDuration(lookup, envShutdownTimeout, "Shutdown.Timeout", &cfg.Shutdown.Timeout, &errs)
	applyDuration(lookup, envShutdownDrainDelay, "Shutdown.DrainDelay", &cfg.Shutdown.DrainDelay, &errs)
	applyDatabaseDriver(lookup, envDatabaseDriver, &cfg.Database.Driver)
	applyBool(lookup, envDatabaseRequired, "Database.Required", &cfg.Database.Required, &errs)
	applyString(lookup, envDatabaseDSN, &cfg.Database.DSN)
	applyInt(lookup, envDatabaseMaxOpenConns, "Database.MaxOpenConns", &cfg.Database.MaxOpenConns, &errs)
	applyInt(lookup, envDatabaseMaxIdleConns, "Database.MaxIdleConns", &cfg.Database.MaxIdleConns, &errs)
	applyDuration(
		lookup,
		envDatabaseConnMaxLifetime,
		"Database.ConnMaxLifetime",
		&cfg.Database.ConnMaxLifetime,
		&errs,
	)
	applyCacheDriver(lookup, envCacheDriver, &cfg.Cache.Driver)
	_, cacheNamespaceSet := lookup(envCacheNamespace)
	applyString(lookup, envCacheNamespace, &cfg.Cache.Namespace)
	applyString(lookup, envRedisAddr, &cfg.Cache.Redis.Addr)
	applyString(lookup, envRedisUsername, &cfg.Cache.Redis.Username)
	applyString(lookup, envRedisPassword, &cfg.Cache.Redis.Password)
	applyInt(lookup, envRedisDB, "Cache.Redis.DB", &cfg.Cache.Redis.DB, &errs)
	applyDuration(lookup, envRedisDialTimeout, "Cache.Redis.DialTimeout", &cfg.Cache.Redis.DialTimeout, &errs)
	applyDuration(lookup, envRedisReadTimeout, "Cache.Redis.ReadTimeout", &cfg.Cache.Redis.ReadTimeout, &errs)
	applyDuration(lookup, envRedisWriteTimeout, "Cache.Redis.WriteTimeout", &cfg.Cache.Redis.WriteTimeout, &errs)
	applyBool(lookup, envRedisTLS, "Cache.Redis.TLS", &cfg.Cache.Redis.TLS, &errs)
	applyBool(lookup, envRedisTLSInsecure, "Cache.Redis.TLSInsecure", &cfg.Cache.Redis.TLSInsecure, &errs)
	if !cacheNamespaceSet {
		cfg.Cache.Namespace = DefaultCacheNamespace(cfg.AppName, cfg.Environment)
	}
	applyJobsDriver(lookup, envJobsDriver, &cfg.Jobs.Driver)
	applyString(lookup, envJobsQueue, &cfg.Jobs.Queue)
	if _, set := lookup(envJobsNamespace); set {
		applyString(lookup, envJobsNamespace, &cfg.Jobs.Namespace)
	} else {
		cfg.Jobs.Namespace = DefaultCacheNamespace(cfg.AppName, cfg.Environment)
	}
	applyStringList(lookup, envJobsWorkerQueues, &cfg.Jobs.Worker.Queues)
	applyInt(lookup, envJobsWorkerConcurrency, "Jobs.Worker.Concurrency", &cfg.Jobs.Worker.Concurrency, &errs)
	applyDuration(lookup, envJobsWorkerLease, "Jobs.Worker.Lease", &cfg.Jobs.Worker.Lease, &errs)
	applyDuration(lookup, envJobsWorkerShutdown, "Jobs.Worker.ShutdownTimeout", &cfg.Jobs.Worker.ShutdownTimeout, &errs)
	applyStorageDriver(lookup, envStorageDriver, &cfg.Storage.Driver)
	applyString(lookup, envStorageLocalRoot, &cfg.Storage.Local.Root)
	applyString(lookup, envStorageS3Endpoint, &cfg.Storage.S3.Endpoint)
	applyString(lookup, envStorageS3Region, &cfg.Storage.S3.Region)
	applyString(lookup, envStorageS3Bucket, &cfg.Storage.S3.Bucket)
	applyString(lookup, envStorageS3Prefix, &cfg.Storage.S3.Prefix)
	applyString(lookup, envStorageS3AccessKeyID, &cfg.Storage.S3.AccessKeyID)
	applyString(lookup, envStorageS3SecretKey, &cfg.Storage.S3.SecretAccessKey)
	applyBool(lookup, envStorageS3PathStyle, "Storage.S3.ForcePathStyle", &cfg.Storage.S3.ForcePathStyle, &errs)
	applyString(lookup, envStorageS3PublicURL, &cfg.Storage.S3.PublicURL)
	applyString(lookup, envStoragePublicPrefix, &cfg.Storage.PublicPrefix)
	applyString(lookup, envStorageURLSecret, &cfg.Storage.URLSecret)
	applyString(lookup, envStorageLocalURL, &cfg.Storage.Local.URL)
	applyLogLevel(lookup, envLogLevel, &cfg.Logging.Level)
	applyLogSink(lookup, envLogSink, &cfg.Logging.Sink)
	applyString(lookup, envJWTSecret, &cfg.Auth.JWTSecret)
	applyString(lookup, envAuthMFAKey, &cfg.Auth.MFAKey)
	applyDuration(lookup, envJWTAccessTTL, "Auth.AccessTokenTTL", &cfg.Auth.AccessTokenTTL, &errs)
	applyDuration(lookup, envJWTRefreshTTL, "Auth.RefreshTokenTTL", &cfg.Auth.RefreshTokenTTL, &errs)
	applyAuthMode(lookup, envAuthMode, &cfg.Auth.Mode)
	applyBool(lookup, envCookieSecure, "Auth.CookieSecure", &cfg.Auth.CookieSecure, &errs)
	applyCookieSameSite(lookup, envCookieSameSite, &cfg.Auth.CookieSameSite)
	applyDuration(lookup, envEmailVerificationTTL, "Auth.EmailVerificationTTL", &cfg.Auth.EmailVerificationTTL, &errs)
	applyString(lookup, envEmailVerificationURL, &cfg.Auth.EmailVerificationURL)
	applyDuration(lookup, envPasswordResetTTL, "Auth.PasswordResetTTL", &cfg.Auth.PasswordResetTTL, &errs)
	applyString(lookup, envPasswordResetURL, &cfg.Auth.PasswordResetURL)
	applyString(lookup, envEmailChangeURL, &cfg.Auth.EmailChangeURL)
	applyBool(lookup, envPasswordResetKeep, "Auth.PasswordResetKeepSessions", &cfg.Auth.PasswordResetKeepSessions, &errs)
	applyDuration(lookup, envRefreshReuseGrace, "Auth.RefreshReuseGrace", &cfg.Auth.RefreshReuseGrace, &errs)
	applySessionClientAddress(lookup, envSessionClientAddress, &cfg.Auth.SessionClientAddress)
	applyBool(lookup, envAuthThrottleDisabled, "Auth.ThrottleDisabled", &cfg.Auth.ThrottleDisabled, &errs)
	applyBool(lookup, envSecuritySanitizeInput, "Security.SanitizeInput", &cfg.Security.SanitizeInput, &errs)
	if docsEnabledSet {
		applyBool(lookup, envDocsEnabled, "API.DocsEnabled", &cfg.API.DocsEnabled, &errs)
	} else {
		cfg = ApplyEnvironmentDefaults(cfg)
	}

	if err := cfg.Validate(); err != nil {
		var fieldErrors FieldErrors
		if !errors.As(err, &fieldErrors) {
			return Config{}, err
		}
		errs = append(errs, fieldErrors...)
	}
	if len(errs) > 0 {
		return Config{}, errs
	}

	return cfg, nil
}

// Validate returns explicit field errors for invalid configuration values.
func (c Config) Validate() error {
	var errs FieldErrors

	if strings.TrimSpace(c.AppName) == "" {
		errs = append(errs, FieldError{
			Field:   "AppName",
			Env:     envAppName,
			Value:   c.AppName,
			Message: "must not be empty",
		})
	}

	switch c.Environment {
	case EnvironmentDevelopment, EnvironmentTest, EnvironmentProduction:
	default:
		errs = append(errs, FieldError{
			Field:   "Environment",
			Env:     envEnv,
			Value:   string(c.Environment),
			Message: "must be one of development, test, production",
		})
	}

	if strings.TrimSpace(c.HTTP.Addr) == "" {
		errs = append(errs, FieldError{
			Field:   "HTTP.Addr",
			Env:     envHTTPAddr,
			Value:   c.HTTP.Addr,
			Message: "must not be empty",
		})
	}

	if c.HTTP.RequestTimeout < 0 {
		errs = append(errs, FieldError{
			Field:   "HTTP.RequestTimeout",
			Env:     envHTTPRequestTimeout,
			Value:   c.HTTP.RequestTimeout.String(),
			Message: "must be greater than or equal to zero",
		})
	}

	validateShutdownConfig(&errs, c.Shutdown)

	unsafeProxy := false
	for _, proxy := range c.HTTP.TrustedProxies {
		if strings.TrimSpace(proxy) == "" {
			errs = append(errs, FieldError{
				Field:   "HTTP.TrustedProxies",
				Env:     envHTTPTrustedProxies,
				Value:   proxy,
				Message: "must not contain empty entries",
			})
		}
		if c.Environment == EnvironmentProduction && isUnsafeTrustedProxy(proxy) {
			unsafeProxy = true
			errs = append(errs, FieldError{
				Field:   "HTTP.TrustedProxies",
				Env:     envHTTPTrustedProxies,
				Value:   proxy,
				Message: "must not trust all proxies in production",
			})
		}
	}
	if c.Environment == EnvironmentProduction && !unsafeProxy && trustedProxyRangesCoverAll(c.HTTP.TrustedProxies) {
		errs = append(errs, FieldError{
			Field:   "HTTP.TrustedProxies",
			Env:     envHTTPTrustedProxies,
			Value:   strings.Join(c.HTTP.TrustedProxies, ","),
			Message: "must not trust all proxies in production",
		})
	}

	// The same rule Load normalises by (internal/urlbase), so a prefix that
	// validates is already in the form the routes and the OpenAPI document
	// are built from. A Config assembled in code reaches no loader, which is
	// why a value with a canonical form but not in it, "/svc/" say, is an
	// error here instead of a quiet fix.
	if problem := urlbase.APIPrefixProblem(c.API.Prefix); problem != "" {
		errs = append(errs, FieldError{
			Field:   "API.Prefix",
			Env:     envAPIPrefix,
			Value:   c.API.Prefix,
			Message: problem,
		})
	}

	validateDatabaseConfig(&errs, c.Database)
	validateCacheConfig(&errs, c.Environment, c.Cache)
	validateJobsConfig(&errs, c.Jobs)
	// The redis jobs driver shares the cache's Redis connection settings;
	// validate them when only the jobs driver uses them.
	// (validateCacheConfig checks them for every cache driver but memory and
	// noop, including an unknown one).
	if c.Jobs.Driver == JobsDriverRedis && (c.Cache.Driver == CacheDriverMemory || c.Cache.Driver == CacheDriverNoop) {
		validateRedisConfig(&errs, c.Environment, c.Cache.Redis)
	}
	validateStorageConfig(&errs, c.Storage)
	if c.Environment == EnvironmentProduction && IsInsecureJWTSecret(c.Storage.URLSecret) {
		errs = append(errs, FieldError{Field: "Storage.URLSecret", Env: envStorageURLSecret, Message: publishedSecretMessage})
	}
	validateLoggingConfig(&errs, c.Logging)
	validateAuthConfig(&errs, c.Environment, c.Auth)

	if len(errs) > 0 {
		return errs
	}

	return nil
}

// RequiresRedis reports whether the app needs a Redis server: its cache or
// its job queue is on the redis driver.
func (c Config) RequiresRedis() bool {
	return c.Cache.Driver == CacheDriverRedis || c.Jobs.Driver == JobsDriverRedis
}

// ValidateDatabase returns explicit field errors for invalid database settings.
func ValidateDatabase(cfg DatabaseConfig) error {
	var errs FieldErrors
	validateDatabaseConfig(&errs, cfg)
	if len(errs) > 0 {
		return errs
	}
	return nil
}

// ValidateCache returns explicit field errors for invalid cache settings.
func ValidateCache(cfg CacheConfig) error {
	var errs FieldErrors
	validateCacheConfig(&errs, "", cfg)
	if len(errs) > 0 {
		return errs
	}
	return nil
}

// ValidateLogging returns explicit field errors for invalid logging settings.
func ValidateLogging(cfg LoggingConfig) error {
	var errs FieldErrors
	validateLoggingConfig(&errs, cfg)
	if len(errs) > 0 {
		return errs
	}
	return nil
}

// DefaultCacheNamespace returns the conventional cache namespace for app/env.
func DefaultCacheNamespace(appName string, env Environment) string {
	name := strings.ToLower(strings.TrimSpace(appName))
	var b strings.Builder
	lastDash := false
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z':
			b.WriteRune(r)
			lastDash = false
		case r >= '0' && r <= '9':
			b.WriteRune(r)
			lastDash = false
		case !lastDash:
			b.WriteByte('-')
			lastDash = true
		}
	}
	normalized := strings.Trim(b.String(), "-")
	if normalized == "" {
		normalized = "gombit"
	}
	return normalized + ":" + string(env)
}

func validateAuthConfig(errs *FieldErrors, env Environment, cfg AuthConfig) {
	if cfg.AccessTokenTTL < 0 {
		*errs = append(*errs, FieldError{
			Field:   "Auth.AccessTokenTTL",
			Env:     envJWTAccessTTL,
			Value:   cfg.AccessTokenTTL.String(),
			Message: "must be greater than or equal to zero",
		})
	}
	if cfg.RefreshTokenTTL < 0 {
		*errs = append(*errs, FieldError{
			Field:   "Auth.RefreshTokenTTL",
			Env:     envJWTRefreshTTL,
			Value:   cfg.RefreshTokenTTL.String(),
			Message: "must be greater than or equal to zero",
		})
	}
	if err := CheckBcryptCost(cfg.BcryptCost); err != nil {
		*errs = append(*errs, FieldError{
			Field:   "Auth.BcryptCost",
			Value:   strconv.Itoa(cfg.BcryptCost),
			Message: err.Error(),
		})
	}
	if cfg.EmailVerificationTTL < 0 {
		*errs = append(*errs, FieldError{
			Field:   "Auth.EmailVerificationTTL",
			Env:     envEmailVerificationTTL,
			Value:   cfg.EmailVerificationTTL.String(),
			Message: "must be greater than or equal to zero",
		})
	}
	if u := strings.TrimSpace(cfg.EmailVerificationURL); u != "" && !strings.Contains(u, EmailVerificationURLToken) {
		*errs = append(*errs, FieldError{
			Field:   "Auth.EmailVerificationURL",
			Env:     envEmailVerificationURL,
			Value:   u,
			Message: "must contain " + EmailVerificationURLToken + " where the verification token goes",
		})
	}
	if u := strings.TrimSpace(cfg.EmailChangeURL); u != "" && !strings.Contains(u, EmailChangeURLToken) {
		*errs = append(*errs, FieldError{
			Field:   "Auth.EmailChangeURL",
			Env:     envEmailChangeURL,
			Value:   u,
			Message: "must contain " + EmailChangeURLToken + " where the confirmation token goes",
		})
	}
	if cfg.PasswordResetTTL < 0 {
		*errs = append(*errs, FieldError{
			Field:   "Auth.PasswordResetTTL",
			Env:     envPasswordResetTTL,
			Value:   cfg.PasswordResetTTL.String(),
			Message: "must be greater than or equal to zero",
		})
	}
	switch cfg.EffectiveSessionClientAddress() {
	case SessionClientAddressCoarse, SessionClientAddressNone, SessionClientAddressFull:
	default:
		*errs = append(*errs, FieldError{
			Field:   "Auth.SessionClientAddress",
			Env:     envSessionClientAddress,
			Value:   string(cfg.SessionClientAddress),
			Message: "must be one of coarse, none, full",
		})
	}
	if cfg.RefreshReuseGrace < 0 {
		*errs = append(*errs, FieldError{
			Field:   "Auth.RefreshReuseGrace",
			Env:     envRefreshReuseGrace,
			Value:   cfg.RefreshReuseGrace.String(),
			Message: "must be greater than or equal to zero (zero is the strict reuse rule)",
		})
	}
	if u := strings.TrimSpace(cfg.PasswordResetURL); u != "" && !strings.Contains(u, PasswordResetURLToken) {
		*errs = append(*errs, FieldError{
			Field:   "Auth.PasswordResetURL",
			Env:     envPasswordResetURL,
			Value:   u,
			Message: "must contain " + PasswordResetURLToken + " where the reset token goes",
		})
	}
	if cfg.MFAKey != "" && len(cfg.MFAKey) < MinMFAKeyLength {
		*errs = append(*errs, FieldError{
			Field:   "Auth.MFAKey",
			Env:     envAuthMFAKey,
			Message: fmt.Sprintf("must be at least %d characters", MinMFAKeyLength),
		})
	}
	if env == EnvironmentProduction && IsInsecureJWTSecret(cfg.MFAKey) {
		*errs = append(*errs, FieldError{Field: "Auth.MFAKey", Env: envAuthMFAKey, Message: publishedSecretMessage})
	}
	if env == EnvironmentProduction && cfg.JWTSecret != "" {
		switch {
		case IsInsecureJWTSecret(cfg.JWTSecret):
			*errs = append(*errs, FieldError{
				Field:   "Auth.JWTSecret",
				Env:     envJWTSecret,
				Message: publishedSecretMessage,
			})
		case len(cfg.JWTSecret) < MinProductionJWTSecretLength:
			*errs = append(*errs, FieldError{
				Field: "Auth.JWTSecret",
				Env:   envJWTSecret,
				Message: fmt.Sprintf(
					"must be at least %d characters in production",
					MinProductionJWTSecretLength,
				),
			})
		}
	}
	if cfg.Enabled() {
		if cfg.AccessTokenTTL <= 0 {
			*errs = append(*errs, FieldError{
				Field:   "Auth.AccessTokenTTL",
				Env:     envJWTAccessTTL,
				Value:   cfg.AccessTokenTTL.String(),
				Message: "must be greater than zero when a JWT secret is set",
			})
		}
		if cfg.RefreshTokenTTL <= 0 {
			*errs = append(*errs, FieldError{
				Field:   "Auth.RefreshTokenTTL",
				Env:     envJWTRefreshTTL,
				Value:   cfg.RefreshTokenTTL.String(),
				Message: "must be greater than zero when a JWT secret is set",
			})
		}
		// The refresh token's lifetime is the session's. An access token
		// that outlived it would be refused once its session ended, while
		// its exp, expires_in and the access cookie still promised it.
		if cfg.AccessTokenTTL > 0 && cfg.RefreshTokenTTL > 0 && cfg.RefreshTokenTTL < cfg.AccessTokenTTL {
			*errs = append(*errs, FieldError{
				Field: "Auth.RefreshTokenTTL",
				Env:   envJWTRefreshTTL,
				Value: cfg.RefreshTokenTTL.String(),
				Message: fmt.Sprintf(
					"must be at least %s (%s), so that an access token never outlives the session it belongs to",
					envJWTAccessTTL, cfg.AccessTokenTTL,
				),
			})
		}

		switch cfg.EffectiveMode() {
		case AuthModeJWT, AuthModeCookie:
		default:
			*errs = append(*errs, FieldError{
				Field:   "Auth.Mode",
				Env:     envAuthMode,
				Value:   string(cfg.Mode),
				Message: "must be one of jwt, cookie",
			})
		}

		if cfg.EffectiveMode() == AuthModeCookie {
			switch cfg.EffectiveCookieSameSite() {
			case CookieSameSiteLax, CookieSameSiteStrict:
			default:
				*errs = append(*errs, FieldError{
					Field:   "Auth.CookieSameSite",
					Env:     envCookieSameSite,
					Value:   string(cfg.CookieSameSite),
					Message: "must be one of lax, strict",
				})
			}
			// Appendix C: cookie auth without Secure under a production
			// HTTPS deployment must fail loud. This framework does not
			// track a public URL/scheme, so any production environment
			// with cookie auth enabled must set CookieSecure.
			if env == EnvironmentProduction && !cfg.CookieSecure {
				*errs = append(*errs, FieldError{
					Field:   "Auth.CookieSecure",
					Env:     envCookieSecure,
					Value:   "false",
					Message: "must be true in production for cookie auth (Appendix C)",
				})
			}
		}
	}
}

func validateLoggingConfig(errs *FieldErrors, cfg LoggingConfig) {
	switch cfg.Level {
	case LogLevelDebug, LogLevelInfo, LogLevelWarn, LogLevelError:
	default:
		*errs = append(*errs, FieldError{
			Field:   "Logging.Level",
			Env:     envLogLevel,
			Value:   string(cfg.Level),
			Message: "must be one of debug, info, warn, error",
		})
	}

	switch cfg.Sink {
	case LogSinkStderr, LogSinkStdout, LogSinkMongo:
	default:
		*errs = append(*errs, FieldError{
			Field:   "Logging.Sink",
			Env:     envLogSink,
			Value:   string(cfg.Sink),
			Message: "must be one of stderr, stdout, mongo",
		})
	}
}

func validateCacheConfig(errs *FieldErrors, env Environment, cfg CacheConfig) {
	validateRedis := false
	switch cfg.Driver {
	case CacheDriverMemory, CacheDriverNoop:
	case CacheDriverRedis:
		validateRedis = true
	default:
		validateRedis = true
		*errs = append(*errs, FieldError{
			Field:   "Cache.Driver",
			Env:     envCacheDriver,
			Value:   string(cfg.Driver),
			Message: "must be one of memory, redis, noop",
		})
	}

	if strings.TrimSpace(cfg.Namespace) == "" {
		*errs = append(*errs, FieldError{
			Field:   "Cache.Namespace",
			Env:     envCacheNamespace,
			Value:   cfg.Namespace,
			Message: "must not be empty",
		})
	}

	if !validateRedis {
		return
	}
	validateRedisConfig(errs, env, cfg.Redis)
}

// validateRedisConfig checks the shared Redis connection settings (reported
// under Cache.Redis, where they live).
func validateRedisConfig(errs *FieldErrors, env Environment, redis RedisConfig) {
	if strings.TrimSpace(redis.Addr) == "" {
		*errs = append(*errs, FieldError{
			Field:   "Cache.Redis.Addr",
			Env:     envRedisAddr,
			Value:   redis.Addr,
			Message: "must not be empty",
		})
	}

	if redis.DB < 0 {
		*errs = append(*errs, FieldError{
			Field:   "Cache.Redis.DB",
			Env:     envRedisDB,
			Value:   strconv.Itoa(redis.DB),
			Message: "must be greater than or equal to zero",
		})
	}

	if redis.DialTimeout <= 0 {
		*errs = append(*errs, FieldError{
			Field:   "Cache.Redis.DialTimeout",
			Env:     envRedisDialTimeout,
			Value:   redis.DialTimeout.String(),
			Message: "must be greater than zero",
		})
	}
	if redis.ReadTimeout <= 0 {
		*errs = append(*errs, FieldError{
			Field:   "Cache.Redis.ReadTimeout",
			Env:     envRedisReadTimeout,
			Value:   redis.ReadTimeout.String(),
			Message: "must be greater than zero",
		})
	}
	if redis.WriteTimeout <= 0 {
		*errs = append(*errs, FieldError{
			Field:   "Cache.Redis.WriteTimeout",
			Env:     envRedisWriteTimeout,
			Value:   redis.WriteTimeout.String(),
			Message: "must be greater than zero",
		})
	}

	if env == EnvironmentProduction && redis.TLSInsecure {
		*errs = append(*errs, FieldError{
			Field:   "Cache.Redis.TLSInsecure",
			Env:     envRedisTLSInsecure,
			Value:   strconv.FormatBool(redis.TLSInsecure),
			Message: "must be false in production",
		})
	}
}

// ValidateJobs returns explicit field errors for invalid job settings. It
// does not check the shared Redis connection; Config.Validate does.
func ValidateJobs(cfg JobsConfig) error {
	var errs FieldErrors
	validateJobsConfig(&errs, cfg)
	if len(errs) > 0 {
		return errs
	}
	return nil
}

// ValidateStorage returns explicit field errors for invalid storage
// settings.
func ValidateStorage(cfg StorageConfig) error {
	var errs FieldErrors
	validateStorageConfig(&errs, cfg)
	if len(errs) > 0 {
		return errs
	}
	return nil
}

func validateStorageConfig(errs *FieldErrors, cfg StorageConfig) {
	// The key rules of package storage (storage.ValidatePublicPrefix), which
	// the drivers apply too: one rule, so the two cannot disagree.
	if reason := storagekey.PrefixProblem(cfg.PublicPrefix); reason != "" {
		*errs = append(*errs, FieldError{Field: "Storage.PublicPrefix", Env: envStoragePublicPrefix, Value: cfg.PublicPrefix, Message: "must be empty (no public objects) or a valid storage key followed by '/' (" + reason + ")"})
	}
	if cfg.URLSecret != "" && len(cfg.URLSecret) < MinStorageURLSecretLength {
		// Never echo the value: it is a secret.
		*errs = append(*errs, FieldError{Field: "Storage.URLSecret", Env: envStorageURLSecret, Message: fmt.Sprintf("must be at least %d bytes", MinStorageURLSecretLength)})
	}
	switch cfg.Driver {
	case StorageDriverLocal:
		validateStorageLocalURL(errs, cfg.Local.URL)
		if strings.TrimSpace(cfg.Local.Root) == "" {
			*errs = append(*errs, FieldError{
				Field:   "Storage.Local.Root",
				Env:     envStorageLocalRoot,
				Value:   cfg.Local.Root,
				Message: "must not be empty with the local storage driver",
			})
		}
	case StorageDriverMemory:
		validateStorageLocalURL(errs, cfg.Local.URL)
	case StorageDriverS3:
		validateS3StorageConfig(errs, cfg.S3)
	default:
		*errs = append(*errs, FieldError{
			Field:   "Storage.Driver",
			Env:     envStorageDriver,
			Value:   string(cfg.Driver),
			Message: "must be one of local, memory, s3",
		})
	}
}

// validateStorageLocalURL checks where the local and memory drivers' URLs
// are served: empty (none), a path, or an http(s) URL with one.
func validateStorageLocalURL(errs *FieldErrors, raw string) {
	if raw == "" {
		return // no URLs
	}
	// The rule presign.New applies (internal/urlbase): one rule, so a URL
	// that validates here is one the local and memory drivers can serve.
	if _, problem := urlbase.Base(raw); problem != "" {
		*errs = append(*errs, FieldError{Field: "Storage.Local.URL", Env: envStorageLocalURL, Value: raw, Message: "must be a path such as /_storage, or an http(s) URL ending in one, without a trailing '/', query, or fragment (" + problem + ")"})
	}
}

func validateS3StorageConfig(errs *FieldErrors, cfg S3StorageConfig) {
	if strings.TrimSpace(cfg.Bucket) == "" {
		*errs = append(*errs, FieldError{Field: "Storage.S3.Bucket", Env: envStorageS3Bucket, Message: "must not be empty with the s3 storage driver"})
	}
	if strings.TrimSpace(cfg.Region) == "" {
		*errs = append(*errs, FieldError{Field: "Storage.S3.Region", Env: envStorageS3Region, Message: "must not be empty with the s3 storage driver"})
	}
	if cfg.Endpoint != "" {
		u, err := url.Parse(cfg.Endpoint)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			*errs = append(*errs, FieldError{Field: "Storage.S3.Endpoint", Env: envStorageS3Endpoint, Value: cfg.Endpoint, Message: "must be an http or https URL"})
		}
	}
	if (cfg.AccessKeyID == "") != (cfg.SecretAccessKey == "") {
		// Never echo either value: one of them is a secret.
		*errs = append(*errs, FieldError{Field: "Storage.S3.AccessKeyID", Env: envStorageS3AccessKeyID, Message: "set both GOMBIT_STORAGE_S3_ACCESS_KEY_ID and GOMBIT_STORAGE_S3_SECRET_ACCESS_KEY, or neither (the default AWS credential chain)"})
	}
	if cfg.PublicURL != "" {
		if problem := urlbase.Root(cfg.PublicURL); problem != "" { // the rule s3.New applies
			*errs = append(*errs, FieldError{Field: "Storage.S3.PublicURL", Env: envStorageS3PublicURL, Value: cfg.PublicURL, Message: "must be an http or https URL without a trailing '/', query, or fragment"})
		}
	}
	// The key rules of package storage (storage.ValidatePrefix), which the
	// driver applies too: one rule, so the two cannot disagree.
	if reason := storagekey.PrefixProblem(cfg.Prefix); reason != "" {
		*errs = append(*errs, FieldError{Field: "Storage.S3.Prefix", Env: envStorageS3Prefix, Value: cfg.Prefix, Message: "must be a valid storage key followed by '/' (" + reason + ")"})
	}
}

func validateJobsConfig(errs *FieldErrors, cfg JobsConfig) {
	switch cfg.Driver {
	case JobsDriverSync, JobsDriverMemory, JobsDriverRedis:
	default:
		*errs = append(*errs, FieldError{
			Field:   "Jobs.Driver",
			Env:     envJobsDriver,
			Value:   string(cfg.Driver),
			Message: "must be one of sync, memory, redis",
		})
	}
	if !ValidJobName(cfg.Queue) {
		*errs = append(*errs, FieldError{
			Field:   "Jobs.Queue",
			Env:     envJobsQueue,
			Value:   cfg.Queue,
			Message: "must be 1-128 characters of a-z, 0-9, _ . : -, starting with a letter or digit",
		})
	}
	if strings.TrimSpace(cfg.Namespace) == "" {
		*errs = append(*errs, FieldError{
			Field:   "Jobs.Namespace",
			Env:     envJobsNamespace,
			Value:   cfg.Namespace,
			Message: "must not be empty",
		})
	}
	validateJobsWorkerConfig(errs, cfg.Worker)
}

func validateJobsWorkerConfig(errs *FieldErrors, cfg JobsWorkerConfig) {
	for _, queue := range cfg.Queues {
		if !ValidJobName(queue) {
			*errs = append(*errs, FieldError{
				Field:   "Jobs.Worker.Queues",
				Env:     envJobsWorkerQueues,
				Value:   queue,
				Message: "must be 1-128 characters of a-z, 0-9, _ . : -, starting with a letter or digit",
			})
		}
	}
	if cfg.Concurrency < 0 {
		*errs = append(*errs, FieldError{
			Field:   "Jobs.Worker.Concurrency",
			Env:     envJobsWorkerConcurrency,
			Value:   strconv.Itoa(cfg.Concurrency),
			Message: "must be greater than or equal to zero",
		})
	}
	if cfg.Lease < 0 {
		*errs = append(*errs, FieldError{
			Field:   "Jobs.Worker.Lease",
			Env:     envJobsWorkerLease,
			Value:   cfg.Lease.String(),
			Message: "must be greater than or equal to zero",
		})
	}
	if cfg.ShutdownTimeout < 0 {
		*errs = append(*errs, FieldError{
			Field:   "Jobs.Worker.ShutdownTimeout",
			Env:     envJobsWorkerShutdown,
			Value:   cfg.ShutdownTimeout.String(),
			Message: "must be greater than or equal to zero",
		})
	}
}

func validateShutdownConfig(errs *FieldErrors, cfg ShutdownConfig) {
	if cfg.Timeout < 0 {
		*errs = append(*errs, FieldError{
			Field:   "Shutdown.Timeout",
			Env:     envShutdownTimeout,
			Value:   cfg.Timeout.String(),
			Message: "must be greater than or equal to zero",
		})
	}
	if cfg.DrainDelay < 0 {
		*errs = append(*errs, FieldError{
			Field:   "Shutdown.DrainDelay",
			Env:     envShutdownDrainDelay,
			Value:   cfg.DrainDelay.String(),
			Message: "must be greater than or equal to zero",
		})
	}
}

// ValidJobName reports whether name can identify a job or a queue: 1-128
// characters of a-z, 0-9, and _ . : -, starting with a letter or digit.
// jobs.ValidName is this rule; it lives here because config validates
// GOMBIT_JOBS_QUEUE and cannot import jobs.
func ValidJobName(name string) bool {
	if name == "" || len(name) > 128 {
		return false
	}
	for i, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
		case i > 0 && (r == '_' || r == '.' || r == ':' || r == '-'):
		default:
			return false
		}
	}
	return true
}

func validateDatabaseConfig(errs *FieldErrors, cfg DatabaseConfig) {
	switch cfg.Driver {
	case DatabaseDriverSQLite, DatabaseDriverPostgres, DatabaseDriverMySQL:
	default:
		*errs = append(*errs, FieldError{
			Field:   "Database.Driver",
			Env:     envDatabaseDriver,
			Value:   string(cfg.Driver),
			Message: "must be one of sqlite, postgres, mysql",
		})
	}

	if strings.TrimSpace(cfg.DSN) == "" {
		*errs = append(*errs, FieldError{
			Field:   "Database.DSN",
			Env:     envDatabaseDSN,
			Message: "must not be empty",
		})
	}

	if cfg.MaxOpenConns < 0 {
		*errs = append(*errs, FieldError{
			Field:   "Database.MaxOpenConns",
			Env:     envDatabaseMaxOpenConns,
			Value:   strconv.Itoa(cfg.MaxOpenConns),
			Message: "must be greater than or equal to zero",
		})
	}

	if cfg.MaxIdleConns < 0 {
		*errs = append(*errs, FieldError{
			Field:   "Database.MaxIdleConns",
			Env:     envDatabaseMaxIdleConns,
			Value:   strconv.Itoa(cfg.MaxIdleConns),
			Message: "must be greater than or equal to zero",
		})
	}

	if cfg.MaxOpenConns != 0 && cfg.MaxIdleConns > cfg.MaxOpenConns {
		*errs = append(*errs, FieldError{
			Field:   "Database.MaxIdleConns",
			Env:     envDatabaseMaxIdleConns,
			Value:   strconv.Itoa(cfg.MaxIdleConns),
			Message: "must be less than or equal to Database.MaxOpenConns",
		})
	}

	if cfg.ConnMaxLifetime < 0 {
		*errs = append(*errs, FieldError{
			Field:   "Database.ConnMaxLifetime",
			Env:     envDatabaseConnMaxLifetime,
			Value:   cfg.ConnMaxLifetime.String(),
			Message: "must be greater than or equal to zero",
		})
	}
}

func applyString(lookup EnvLookup, key string, dest *string) {
	if value, ok := lookup(key); ok {
		*dest = strings.TrimSpace(value)
	}
}

func applyStringList(lookup EnvLookup, key string, dest *[]string) {
	value, ok := lookup(key)
	if !ok {
		return
	}

	var parsed []string
	for _, part := range strings.Split(value, ",") {
		if item := strings.TrimSpace(part); item != "" {
			parsed = append(parsed, item)
		}
	}
	*dest = parsed
}

func applyEnvironment(lookup EnvLookup, key string, dest *Environment) {
	if value, ok := lookup(key); ok {
		*dest = Environment(strings.TrimSpace(value))
	}
}

func applyDatabaseDriver(lookup EnvLookup, key string, dest *DatabaseDriver) {
	if value, ok := lookup(key); ok {
		*dest = DatabaseDriver(strings.TrimSpace(value))
	}
}

func applyCacheDriver(lookup EnvLookup, key string, dest *CacheDriver) {
	if value, ok := lookup(key); ok {
		*dest = CacheDriver(strings.TrimSpace(value))
	}
}

func applyJobsDriver(lookup EnvLookup, key string, dest *JobsDriver) {
	if value, ok := lookup(key); ok {
		*dest = JobsDriver(strings.TrimSpace(value))
	}
}

func applyStorageDriver(lookup EnvLookup, key string, dest *StorageDriver) {
	if value, ok := lookup(key); ok {
		*dest = StorageDriver(strings.ToLower(strings.TrimSpace(value)))
	}
}

func applyLogLevel(lookup EnvLookup, key string, dest *LogLevel) {
	if value, ok := lookup(key); ok {
		*dest = LogLevel(strings.TrimSpace(value))
	}
}

func applyLogSink(lookup EnvLookup, key string, dest *LogSink) {
	if value, ok := lookup(key); ok {
		*dest = LogSink(strings.TrimSpace(value))
	}
}

func applyAuthMode(lookup EnvLookup, key string, dest *AuthMode) {
	if value, ok := lookup(key); ok {
		*dest = AuthMode(strings.ToLower(strings.TrimSpace(value)))
	}
}

func applySessionClientAddress(lookup EnvLookup, key string, dest *SessionClientAddress) {
	if value, ok := lookup(key); ok {
		*dest = SessionClientAddress(strings.ToLower(strings.TrimSpace(value)))
	}
}

func applyCookieSameSite(lookup EnvLookup, key string, dest *CookieSameSite) {
	if value, ok := lookup(key); ok {
		*dest = CookieSameSite(strings.ToLower(strings.TrimSpace(value)))
	}
}

func applyInt(lookup EnvLookup, key string, field string, dest *int, errs *FieldErrors) {
	value, ok := lookup(key)
	if !ok {
		return
	}
	parsed, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		*errs = append(*errs, FieldError{
			Field:   field,
			Env:     key,
			Value:   value,
			Message: "must be an integer",
		})
		return
	}
	*dest = parsed
}

func applyBool(lookup EnvLookup, key string, field string, dest *bool, errs *FieldErrors) {
	value, ok := lookup(key)
	if !ok {
		return
	}
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "yes", "on":
		*dest = true
	case "0", "false", "no", "off":
		*dest = false
	default:
		*errs = append(*errs, FieldError{
			Field:   field,
			Env:     key,
			Value:   value,
			Message: "must be a boolean",
		})
	}
}

func isUnsafeTrustedProxy(proxy string) bool {
	proxy = strings.TrimSpace(proxy)
	if proxy == "*" {
		return true
	}
	_, network, err := net.ParseCIDR(proxy)
	if err != nil {
		return false
	}
	ones, _ := network.Mask.Size()
	if network.IP.To4() != nil && len(network.Mask) == net.IPv6len {
		ones -= 96
	}
	return ones == 0
}

// trustedProxyRangesCoverAll detects a set of CIDRs that jointly trusts every
// IPv4 or IPv6 peer. Each family has its own prefix tree, so a partial range
// in one family cannot make a partial range in the other appear complete.
func trustedProxyRangesCoverAll(proxies []string) bool {
	var ipv4, ipv6 trustedProxyRangeNode
	for _, proxy := range proxies {
		_, network, err := net.ParseCIDR(strings.TrimSpace(proxy))
		if err != nil {
			continue // Gin reports invalid addresses when configuring its router.
		}
		bits, _ := network.Mask.Size()
		if address := network.IP.To4(); address != nil {
			if len(network.Mask) == net.IPv6len {
				bits -= 96
			}
			insertTrustedProxyRange(&ipv4, address, bits, 0)
		} else {
			insertTrustedProxyRange(&ipv6, network.IP.To16(), bits, 0)
		}
		if ipv4.covered || ipv6.covered {
			return true
		}
	}
	return false
}

type trustedProxyRangeNode struct {
	covered  bool
	children [2]*trustedProxyRangeNode
}

func insertTrustedProxyRange(node *trustedProxyRangeNode, address net.IP, bits, depth int) {
	if node.covered {
		return
	}
	if depth == bits {
		node.covered = true
		node.children = [2]*trustedProxyRangeNode{}
		return
	}
	bit := (address[depth/8] >> (7 - depth%8)) & 1
	if node.children[bit] == nil {
		node.children[bit] = &trustedProxyRangeNode{}
	}
	insertTrustedProxyRange(node.children[bit], address, bits, depth+1)
	if node.children[0] != nil && node.children[0].covered && node.children[1] != nil && node.children[1].covered {
		node.covered = true
		node.children = [2]*trustedProxyRangeNode{}
	}
}

func applyDuration(lookup EnvLookup, key string, field string, dest *time.Duration, errs *FieldErrors) {
	value, ok := lookup(key)
	if !ok {
		return
	}
	parsed, err := time.ParseDuration(strings.TrimSpace(value))
	if err != nil {
		*errs = append(*errs, FieldError{
			Field:   field,
			Env:     key,
			Value:   value,
			Message: "must be a duration such as 30m or 1h",
		})
		return
	}
	*dest = parsed
}

// FieldError is one explicit configuration validation failure.
type FieldError struct {
	Field   string
	Env     string
	Value   string
	Message string
}

// Error returns a human-readable validation message.
func (e FieldError) Error() string {
	if e.Env == "" {
		return fmt.Sprintf("%s: %s", e.Field, e.Message)
	}

	return fmt.Sprintf("%s (%s): %s", e.Field, e.Env, e.Message)
}

// FieldErrors is a set of configuration validation failures.
type FieldErrors []FieldError

// Error returns a human-readable validation summary.
func (e FieldErrors) Error() string {
	switch len(e) {
	case 0:
		return "config: no validation errors"
	case 1:
		return "config: " + e[0].Error()
	default:
		var b strings.Builder
		fmt.Fprintf(&b, "config: %d validation errors:", len(e))
		for _, err := range e {
			fmt.Fprintf(&b, " %s", err.Error())
		}
		return b.String()
	}
}
