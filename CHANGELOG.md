# Changelog

All notable changes to this project are documented here.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

Gombit is pre-1.0: minor versions may contain breaking changes. Pin an exact
version.

## [Unreleased]

## [0.12.0] — 2027-01-01

### Added

- `framework.WithSPAFallback` names the paths the client's router owns, such as
  `/login` and `/app`. Any other path the embedded frontend has nothing for is
  then a 404, with the build's `404.html`, instead of `index.html` with a 200
  ([#858](https://github.com/gombit-dev/gombit/pull/858)).
- `framework.WithImmutableAssets` lets browsers and CDNs keep the embedded
  frontend's hashed files, such as Vite's `/assets`, for a year
  ([#858](https://github.com/gombit-dev/gombit/pull/858)).

### Changed

- The embedded frontend serves a directory's `index.html` at the directory's
  path: `/about` is `about/index.html`, where it was the root `index.html`. The
  API prefix is filled in there too
  ([#858](https://github.com/gombit-dev/gombit/pull/858)).
- The embedded frontend's and the admin's static files no longer set the CSRF
  cookie, which kept CDNs from storing them. Pages still set it
  ([#858](https://github.com/gombit-dev/gombit/pull/858)).
- The framework requires newer dependencies; Go's minimal version selection
  moves an app's build to them with the framework upgrade:
  `github.com/gin-gonic/gin` v1.13.0, whose `Any` also registers the HTTP
  `QUERY` method, with `golang.org/x/crypto` v0.60.0 and `golang.org/x/net`
  v0.64.0; `github.com/mattn/go-sqlite3` v1.14.55, which has SQLite 3.55.0; the
  AWS SDK for Go v2 (the S3 storage driver) at `github.com/aws/aws-sdk-go-v2`
  v1.51.2, `/config` v1.34.3, `/credentials` v1.22.3 and
  `github.com/aws/smithy-go` v1.32.1; and `github.com/pb33f/libopenapi`
  v0.46.0, which changes its Go API
  ([#883](https://github.com/gombit-dev/gombit/pull/883),
  [#884](https://github.com/gombit-dev/gombit/pull/884),
  [#885](https://github.com/gombit-dev/gombit/pull/885),
  [#886](https://github.com/gombit-dev/gombit/pull/886),
  [#887](https://github.com/gombit-dev/gombit/pull/887)).

### Fixed

- A user whose email the admin or the app's own GORM code writes in upper or
  mixed case can sign in and reset the password on PostgreSQL and SQLite, and
  nobody can register the lowercase address again: every GORM write of
  `auth.User` stores the email lowercase, without surrounding spaces. Rows
  stored before, and ones written by SQL, need an `UPDATE`: see the upgrade
  notes ([#719](https://github.com/gombit-dev/gombit/issues/719)).
- `gombit upgrade contract` reports the resources of an app as `unchecked`, with
  the reason, when the app does not have the layout that `gombit generate` needs,
  such as `cmd/server/main.go`. It said `absent`, so `--strict` passed with stale
  `*.gen.go` files
  ([#715](https://github.com/gombit-dev/gombit/issues/715)).
- Every 401 of a route behind the Bearer gate has `WWW-Authenticate: Bearer
  realm="api"`, also one that the handler returns. Only the gate itself and the
  routes that end sessions sent it. This covers the routes of the app that use
  `auth.RequireBearer`; a handler that sends its own `WWW-Authenticate` keeps it
  ([#720](https://github.com/gombit-dev/gombit/issues/720)).
- The code `gombit generate` writes for decimals, clocks, durations and UUIDs
  no longer depends on the name it imports their package under. In a package
  named `types`, or next to a field from an app's own `types` package, a
  decimal's `min=` and `max=` were not checked (a create answered 500, not
  422), and a default did not build. An app's own `types.Date`, `types.TimeOfDay`
  or `types.Duration` is no longer documented as Gombit's
  ([#726](https://github.com/gombit-dev/gombit/issues/726)).
- `gombit upgrade --to` leaves an app that builds: it also records the modules
  and sums that the app's packages and tests need with the target. An app on
  v0.8.0 that went to v0.10.0 failed to build with `missing go.sum entry` until
  `go mod tidy`. When the target no longer has a package the app imports, the
  upgrade is still applied, and names it
  ([#713](https://github.com/gombit-dev/gombit/issues/713)).
- `gombit upgrade fix`, `gombit upgrade check` and the `upgrade` functions behind
  them give the same result for an app reached through a symlinked directory. From
  such a directory, the codemods rewrote nothing and left every use as `outside
  the application directory`, and `check` printed absolute paths. With the link as
  `--dir`, the files that build constraints exclude were not listed
  ([#718](https://github.com/gombit-dev/gombit/issues/718)).
- The audit event of an unlinked external identity (`auth.identity.unlinked`)
  records the client's IP and User-Agent, as the other account events do. Both
  were empty ([#723](https://github.com/gombit-dev/gombit/issues/723)).
- `gombit upgrade baseline --write` and `gombit upgrade fix --write` write
  through a symlink: the link stays, and the file it points to changes. They
  replaced the link with a new file, and so did `gombit upgrade --to` for `go.mod`
  and `go.sum` when it restored them. A `gombit.yaml` link that points to nothing
  is an error
  ([#716](https://github.com/gombit-dev/gombit/issues/716)).
- `gombit upgrade check` lists the files that build constraints exclude, such as
  one with `//go:build integration`, when they name a deprecated framework API,
  and exits 1. It said that no deprecated API is used. `upgrade.CheckDeprecated`
  returns those files next to the uses
  ([#712](https://github.com/gombit-dev/gombit/issues/712)).
- The list query of a generated resource names a field as its request and
  response bodies do, not after its column. A model with
  `gorm:"column:legacy_title"` or an `embeddedPrefix` had `?legacy_title=` and
  `?ordering=addr_city`, ignored `?title=`, and refused `?ordering=title`. This
  changes the API of such a resource when it is generated again
  ([#732](https://github.com/gombit-dev/gombit/issues/732)).
- `gombit generate` writes code that builds for a `file` or `image` field that
  only the response has (`gombit:"read"`, `gombit:"read,server"`: a file that a
  hook sets) or only the request has (`gombit:"write"`). Only a field the client
  sets gets an upload endpoint
  ([#727](https://github.com/gombit-dev/gombit/issues/727)).
- When `.env` has a variable twice, its last value counts, as when a shell loads
  the file with `set -a; . ./.env`. The first one did, so a line added at the end
  to override one above it had no effect
  ([#711](https://github.com/gombit-dev/gombit/issues/711)).
- `gombit db verify` and the deployment manifest report `ALTER COLUMN "email"
  DROP NOT NULL` and `DROP DEFAULT` as a change of `email` that loses no data.
  They reported that a column named `NOT` or `DEFAULT` is dropped, and asked to
  confirm the data loss
  ([#736](https://github.com/gombit-dev/gombit/issues/736)).
- On MySQL, `gombit db reset` also drops the stored functions, procedures and
  events of the database. They stayed, so migrating again failed with
  `already exists` when a migration creates one
  ([#710](https://github.com/gombit-dev/gombit/issues/710)).
- A default on a nullable field that is not a plain `int`, `string` or `bool`,
  such as `count:uint:nullable,default=5` or a `*int64` with
  `validate:"default=100"`, compiles. `gombit make resource` failed, and
  `gombit generate` wrote code that did not build
  ([#728](https://github.com/gombit-dev/gombit/issues/728)).
- With `GOMBIT_SECURITY_SANITIZE_INPUT=true`, `current_password` and
  `new_password` reach the auth routes as the user typed them, as `password` did.
  A password with an HTML tag in it was refused as incorrect, and a new one was
  stored without the tag, so the user could not sign in with it
  ([#721](https://github.com/gombit-dev/gombit/issues/721)).
- `gombit db rollback` can undo a migration that does not run in a transaction,
  or that rebuilds a SQLite table. A down file with `-- atlas:txmode none` above
  its first statement now runs outside a transaction, so
  `DROP INDEX CONCURRENTLY` works in one. A `PRAGMA foreign_keys = off` in a down
  file now takes effect, and the foreign keys are checked before the commit.
  SQLite ignored it, so dropping a table that others reference failed, or, where
  the references have `ON DELETE CASCADE`, deleted the rows of those tables while
  the rollback succeeded
  ([#709](https://github.com/gombit-dev/gombit/issues/709)).
- After a password reset, the owner can sign in at once from the address they
  reset it from, also when their failed logins with the old password had
  reached the limit there. The login answered 429 for up to half an hour, with
  the new password too
  ([#722](https://github.com/gombit-dev/gombit/issues/722)).
- `gombit make resource` in a MySQL app refuses `unique` and `index` on `text`
  and `json` fields and on strings of more than 768 characters, which MySQL
  cannot index. It wrote the resource, and then its migration, every later one
  and the server's start failed
  ([#730](https://github.com/gombit-dev/gombit/issues/730)).
- `gombit db migrate`, `status`, `reset` and `check` work with a `postgres://`
  DSN that has several hosts, and with the parameters only the app's driver
  knows, such as `default_query_exec_mode=simple_protocol` for PgBouncer. Atlas
  got them as they were and could not connect
  ([#706](https://github.com/gombit-dev/gombit/issues/706)).
- `gombit make resource` refuses a name whose HTTP path is already served, also
  when the other resource has no frontend pages, or is the `product` package of
  a new app (`gombit make resource Products`). It wrote the resource, and the
  app then panicked at startup with `duplicate operation ID`
  ([#725](https://github.com/gombit-dev/gombit/issues/725)).
- A migration directory that does not exist is an error that names it. With a
  typo in `--dir`, or from the wrong working directory, `gombit db migrate`
  printed `No pending migrations.` and exited 0, and `gombit db verify --strict`
  and `gombit db lint` passed. See the upgrade notes
  ([#705](https://github.com/gombit-dev/gombit/issues/705)).
- Generated form and list pages are typed against the generated client, so a
  renamed field is a TypeScript error in them, as the tutorial says. A form with
  a converted field (`json`, a file, a UUID relation; in the MUI preset also a
  date, a decimal or a nullable field) cast its body, and every list page cast
  its rows, which hid the rename until the create failed
  ([#733](https://github.com/gombit-dev/gombit/issues/733)).
- An optional `decimal` accepts null in the create request, as every other
  optional kind does, and the OpenAPI document says so. The generated form sends
  null for a blank one, and the request was refused with "expected string"
  ([#733](https://github.com/gombit-dev/gombit/issues/733)).
- Only `gombit db migrate` creates tables once a new app has a migration. The
  server and `gombit createsuperuser` created them with GORM first, and the
  migration then failed with "already exists": the bootstrap migration in a
  PostgreSQL or MySQL app, and a resource's when `gombit dev` reloaded the server
  before `gombit make resource` had written it. The server warns if a migration
  is not applied, and `createsuperuser` stops if there is no users table. An
  existing app needs a change in `cmd/server/main.go`: see the upgrade notes
  ([#738](https://github.com/gombit-dev/gombit/issues/738)).
- Several `gombit db migrate` can start at once on an empty PostgreSQL or MySQL
  database, as when a deploy starts two replicas that both migrate. All but one
  failed to create `framework_migrations`, with `duplicate key value violates
  unique constraint "pg_type_typname_nsp_index"` or `Table
  'framework_migrations' already exists`
  ([#703](https://github.com/gombit-dev/gombit/issues/703)).
- `gombit make resource` refuses `min=` / `max=` on every column name that
  SQLite, PostgreSQL or MySQL does not accept in the CHECK constraint (`rank`,
  `rows`, `interval`, `placing` and some 220 more). It wrote the resource, and
  then its migration failed with a syntax error
  ([#731](https://github.com/gombit-dev/gombit/issues/731)).
- `gombit client check` needs `--url` in an application. Without it, it compared
  the app with the framework's sample widget API, always reported drift, and
  with `--write` replaced the app's `openapi.json` and TypeScript client with
  that API's. The drift error now names the `--write` command with the flags
  that were given; it left out `--url`
  ([#737](https://github.com/gombit-dev/gombit/issues/737)). In this repository it
  needs `--spec` and `--out`: with their defaults, `--write` left an
  `openapi.json` and a `frontend/` at the root and never touched the sample client
  ([#740](https://github.com/gombit-dev/gombit/issues/740)).
- `gombit db reset` on PostgreSQL resets the schema the migrations run in. It
  always dropped `public`: with a `search_path` in the DSN, that deleted the
  tables of whatever lives there and left the app's own schema as it was. It now
  also drops the schemas that the applied migrations created, on which the
  migrations failed after a reset, and recreates the schema with the owner and
  grants it had, where it used to let every role create tables in `public`. A
  `search_path` that Atlas cannot use, such as a list, is refused before anything
  is dropped. See the upgrade notes ([#702](https://github.com/gombit-dev/gombit/issues/702)).
- A new app's frontend reads `VITE_API_URL` from the root `.env`, where
  `gombit new` writes it. Vite only read `frontend/.env`, so a split deploy
  configured as the comment says still called its own origin. An existing app
  needs a line in `frontend/vite.config.ts`: see the upgrade notes
  ([#739](https://github.com/gombit-dev/gombit/issues/739)).
- A job on its last attempt is no longer filed as failed when Redis was away for
  a moment as it finished, or when it outlived the worker's shutdown. The worker
  now repeats a failing ack, release or move to the failed jobs for up to 30
  seconds, and a stopping worker hands back a last attempt that ignores the
  cancellation, so it runs again. Both were moved to the failed jobs as
  `attempts exhausted` when their lease expired, even if the job had succeeded.
  A worker that is killed still counts as a failed attempt, and the message now
  says that the job may have finished
  ([#701](https://github.com/gombit-dev/gombit/issues/701)).
- `gombit new` accepts a prompt's answer in any case (`Postgres`, `Cookie`,
  `MUI`), as it does for the flags; it failed after the last question
  ([#744](https://github.com/gombit-dev/gombit/issues/744)).
- In a new app, a session refresh that fails with a 5xx, another answer that
  does not reject the session, or a network error no longer signs the user out.
  The request that needed the refresh fails with that error, and the next one
  tries again. With `--auth cookie`, a page opened while `GET /me` fails like
  that offers to try again instead of sending the user to `/login`. An app
  scaffolded before keeps its own copy of that code: see the upgrade notes
  ([#580](https://github.com/gombit-dev/gombit/issues/580)).
- `gombit upgrade contract --url` and `gombit client check --url` refuse a
  response that is not a valid OpenAPI 3.1 document, as `gombit openapi generate`
  does. With `--write`, they replaced the committed `openapi.json` with any JSON,
  such as the body of a health endpoint
  ([#717](https://github.com/gombit-dev/gombit/issues/717)).
- `gombit make resource` refuses a resource whose table is another model's
  many-to-many join table (`CarTag` next to `Car` with
  `tags:many_to_many:Tag`), and a `many_to_many` field whose join table is
  taken. It wrote the resource, and then its migration and every later one
  failed ([#729](https://github.com/gombit-dev/gombit/issues/729)).
- The commands that `gombit upgrade` prints for the required migration steps, and
  that `gombit upgrade contract` prints to regenerate the artifacts, quote a path
  with a space or another character that a shell acts on. Copied as printed, they
  failed with `unexpected argument`
  ([#714](https://github.com/gombit-dev/gombit/issues/714)).

## [0.11.0] — 2026-12-24

### Changed

- The admin refuses to create a resource whose string primary key it cannot
  address: a key containing `/`, or one that is `.` or `..`, answers a 422
  on the key field instead of storing a row that could be listed but never
  opened, edited or deleted. The key a field default or a model hook writes
  is judged too, and a refused create is rolled back
  ([#695](https://github.com/gombit-dev/gombit/issues/695)).
- The framework requires newer dependencies; Go's minimal version selection
  moves an app's build to them with the framework upgrade:
  `github.com/coreos/go-oidc/v3` v3.22.0 and `github.com/go-jose/go-jose/v4`
  v4.1.8 (the `auth/oidc` provider), which fix security issues in go-jose and
  refuse RSA keys larger than 4096 bits, also in a provider's key set (see the
  upgrade notes); the AWS SDK for Go v2 (the S3 storage driver) at
  `github.com/aws/aws-sdk-go-v2` v1.51.1, `/config` v1.33.30, `/credentials`
  v1.21.11 and `github.com/aws/smithy-go` v1.31.2;
  `github.com/pb33f/libopenapi` v0.45.5, which changes its Go API; and
  `golang.org/x/mod` v0.44.0, `golang.org/x/sys` v0.51.0, `golang.org/x/term`
  v0.49.0 and `golang.org/x/tools` v0.53.0
  ([#785](https://github.com/gombit-dev/gombit/pull/785),
  [#786](https://github.com/gombit-dev/gombit/pull/786),
  [#787](https://github.com/gombit-dev/gombit/pull/787),
  [#788](https://github.com/gombit-dev/gombit/pull/788),
  [#789](https://github.com/gombit-dev/gombit/pull/789),
  [#805](https://github.com/gombit-dev/gombit/pull/805),
  [#807](https://github.com/gombit-dev/gombit/pull/807),
  [#808](https://github.com/gombit-dev/gombit/pull/808),
  [#809](https://github.com/gombit-dev/gombit/pull/809)).

### Fixed

- On PostgreSQL, a list filter with a number that its `int16`, `int32` or
  smaller column has no room for, such as `?qty=40000`, gives an empty list, as
  on SQLite and MySQL. It was a 500. In the admin, so were a filter, a row id,
  a related id and the `version` of an update like that
  ([#707](https://github.com/gombit-dev/gombit/issues/707)).
- `gombit db verify` classifies an `INSERT` that can overwrite a row as data
  loss: `INSERT OR REPLACE`, `ON CONFLICT … DO UPDATE` and `ON DUPLICATE KEY
  UPDATE`. `gombit db lint` already did, but `gombit db verify --strict`
  reported them as safe. See the upgrade notes
  ([#704](https://github.com/gombit-dev/gombit/issues/704)).
- `gombit upgrade contract --write` works with a relative `--dir`. It applied the
  directory twice, so `--dir app` failed with "open app/app/openapi.json: no
  such file or directory". With `--url` it reported the client as written, but
  put an empty one in `app/app` and left the app's own stale. Generating a
  client now also fails when `openapi-typescript` writes no schema
  ([#698](https://github.com/gombit-dev/gombit/issues/698)).
- One `Increment`, `cache.IncrementTTL` or `cache.DecrementExisting` call on the
  Redis cache driver is applied at most once. When the connection was lost after
  Redis ran the command and before its reply, the client sent it again, and the
  call counted twice; the sign-in throttle's counters are among those. The call
  now returns the error
  ([#700](https://github.com/gombit-dev/gombit/issues/700)).
- On the Redis cache driver, `cache.IncrementTTL` and `cache.DecrementExisting`
  return the value the counter holds over the whole `int64` range, as the memory
  driver does. Above 2^53 they returned a rounded one, and a counter at the
  maximum came back as the minimum. The value in Redis was always right
  ([#699](https://github.com/gombit-dev/gombit/issues/699)).
- The admin keeps a JSON string in a `json` field a string. The edit form showed
  it without its quotes, so saving `"hello"` failed with "must be valid JSON",
  and `"42"` became the number 42. The admin API did the same to a
  `json.RawMessage` field, and to other JSON types stored as bytes such as
  `gorm.io/datatypes.JSON`: it stored the string `"{\"a\":1}"` as the object
  `{"a":1}`. A client that sends a document as JSON text in a string has to send
  the document itself. A `[]byte` field is written as base64, as it is read, so
  saving the value back keeps the bytes; plain text is refused. See the upgrade
  notes
  ([#697](https://github.com/gombit-dev/gombit/issues/697)).
- `panic(http.ErrAbortHandler)` in a handler cuts the connection, as with plain
  `net/http`. Gin's recovery swallowed it, so the client got an empty 200, or a
  truncated body it took for complete, for example when the upstream of an
  `httputil.ReverseProxy` failed midway. It is no longer logged as a broken pipe
  either ([#692](https://github.com/gombit-dev/gombit/issues/692)).
- `claims.Sweep(ctx, grace)` keeps a stored file that no record has taken yet for
  `grace` on every driver. On S3 a file from `upload.Save` or `upload.Receive`,
  and on every driver a direct upload that was confirmed, was deleted after
  `Policy.UploadTimeout` (an hour by default), however long `grace` was, and
  the record that then named it was refused
  ([#689](https://github.com/gombit-dev/gombit/issues/689)).
- `GOMBIT_STORAGE_LOCAL_URL` with a `.`, `..` or empty segment in its path, such
  as `/files/../_storage` or `/a//b`, is refused. It was accepted, but every
  storage URL answered 404, and `/x/../api/v1/files` got past the check that
  keeps the storage route off the API and the framework's own routes.
  `presign.New` refuses such a `Base` too
  ([#688](https://github.com/gombit-dev/gombit/issues/688)).
- `upload.Receive` no longer panics when `Policy.MaxBytes` is the largest value
  `Policy.Validate` accepts, `math.MaxInt64 - upload.MaxFormBytes`
  ([#687](https://github.com/gombit-dev/gombit/issues/687)).
- An interrupted `gombit` command fails. `gombit build --embed`, `gombit new` and
  the other commands that end by themselves exited 0 without a message after
  Ctrl+C or a SIGTERM, so `gombit build --embed && ./deploy.sh` deployed after a
  canceled build. They now say that they were interrupted and exit with 130 for
  SIGINT, 143 for SIGTERM and 129 for SIGHUP; in an existing app, the app's own
  `cmd/gombit` exits with 1 until its `main.go` is updated. They also stop
  everything they started: the package manager's child processes were left
  running. `gombit dev` and `gombit worker` still exit 0. An app's own command
  that runs until a signal stops it now has to return `nil` then, and the
  programs a command runs can no longer ask for a password on the terminal: see
  the upgrade notes
  ([#511](https://github.com/gombit-dev/gombit/issues/511)).
- Old `refresh_tokens` rows are deleted. Every sign-in and refresh wrote a row
  that nothing removed, so the table grew without bound and kept the device
  details of sessions long over. A row now goes 7 days after its token expired:
  each sign-in and refresh deletes the old rows of its user, and the new
  `auth.Service.PruneRefreshTokens` those of every user, for an app to run on a
  schedule. A revoked or rotated token's row stays until then, so a reused token
  is still detected. An app that reads old rows, as a login history for example,
  has to copy them before it upgrades: see the upgrade notes
  ([#578](https://github.com/gombit-dev/gombit/issues/578)).
- `gombit dev` no longer replaces the app's TypeScript client with the schema of
  another program. It refuses to start when another program listens on the
  backend's address; it kept running, and generated the client from whatever
  answered there. When another server takes the address later, it prints a
  warning and leaves the client as it is
  ([#510](https://github.com/gombit-dev/gombit/issues/510)).
- `gombit dev` and `gombit build --embed` work in a new app when pnpm 11 is on
  `PATH`. Gombit chose pnpm whenever it was installed, and pnpm 11 fails the
  install with `ERR_PNPM_IGNORED_BUILDS` until esbuild's build script is
  approved. They now run `npm` unless `frontend/pnpm-lock.yaml` exists, and
  `pnpm` without that file only when `npm` is absent. A new app also has a
  `frontend/pnpm-workspace.yaml` that approves the script, so `pnpm install`
  works in it too. An existing app that uses pnpm 11 needs that file, or a fix
  to the one a failed install left there, and an app that uses pnpm without a
  lockfile in `frontend/`, as in a larger pnpm workspace, needs to have one
  there: see the upgrade notes
  ([#509](https://github.com/gombit-dev/gombit/issues/509)).
- The TypeScript client of an app with a custom `GOMBIT_API_PREFIX` has the
  right paths when all routes share a first segment. The prefix was guessed
  from the paths: with only `/svc/auth/...` routes it became `/svc/auth`, and
  the client had `/api/v1/login` for `/svc/auth/login`. `gombit client
  generate`, `gombit client check`, `gombit upgrade contract`, `gombit db check
  --openapi-url` and `gombit dev` now take it from the app's configuration, and
  large integers in the document are no longer rounded
  ([#506](https://github.com/gombit-dev/gombit/issues/506)).
- Production refuses the secrets that this repository's examples publish, as it
  already did the generated-app placeholders. The JWT secret in the examples'
  READMEs is 40 characters long, so an app deployed with it signed its access
  tokens with a key anyone can read, and `gombit doctor` did not report it. The
  published secrets are refused for `GOMBIT_JWT_SECRET`, `GOMBIT_AUTH_MFA_KEY`
  and `GOMBIT_STORAGE_URL_SECRET`
  ([#504](https://github.com/gombit-dev/gombit/issues/504)).
- `HEAD` works on every path that has a `GET` route, with the status and headers
  of the `GET` and no body. It was a 405 on `/livez`, `/readyz`, `/metrics`,
  `/openapi.json`, and every API and app route, so health checks and uptime
  monitors that probe with `HEAD` saw a healthy app as down. The `Allow` header
  of a 405 lists `HEAD` next to `GET`
  ([#502](https://github.com/gombit-dev/gombit/issues/502)).
- The Redis jobs driver takes a `Unique` or `UniqueFor` time, a `LockFor` or a
  `KeepFor` below one millisecond, as the memory driver does. It sent Redis a
  `0`, and the dispatch, or every attempt of the job, failed with
  `ERR invalid expire time`. A part of a millisecond is now rounded up
  ([#498](https://github.com/gombit-dev/gombit/issues/498)).
- A worker that is told to stop while it reserves a job hands it back without
  using one of its attempts. The attempt was counted although the handler never
  ran, so deploys could use up `MaxAttempts` of a waiting job
  ([#495](https://github.com/gombit-dev/gombit/issues/495)).
- A jobs worker inside the web process (`framework.RunWorker` next to
  `RunContext`) no longer takes the app down with it. The start hooks ran twice,
  and when the worker stopped it ran the stop hooks and closed the app's job
  queue and cache while the server was still serving. The hooks now run once,
  and the worker's return leaves the app open. When the web process stops, it
  stops the worker, gives its jobs `GOMBIT_SHUTDOWN_TIMEOUT` to finish, as it
  does requests, and then runs the stop hooks
  ([#492](https://github.com/gombit-dev/gombit/issues/492)).
- `gombit db` commands work when the path of the project or of the SQLite
  database has a space, `#`, `%` or any other character that a URL cannot
  have. Atlas got the path as it was, and failed or used another one: `/apps/c`
  for `/apps/c#-apps`, and a database file named `%C3%A9.db` for `é.db`.
  `gombit new` creates the database in such a directory too, and
  `gombit doctor` reads the path of a `file:` DSN as SQLite does
  ([#490](https://github.com/gombit-dev/gombit/issues/490)).
- On PostgreSQL and SQLite, `gombit db rollback` refuses a down file with
  transaction statements (`BEGIN`, `COMMIT`, `ROLLBACK`, ...) before it runs any
  SQL. The file's `COMMIT` ended the transaction of the whole rollback, so when
  a later down file failed, a part of the rollback was permanent and the error
  said it was aborted. An empty down file is also refused before any SQL runs,
  and the error no longer says that the transaction was aborted when aborting it
  failed ([#489](https://github.com/gombit-dev/gombit/issues/489)).
- Generated `config/README.md` no longer tells apps to copy `.env.example` over
  the per-project `.env` JWT secret
  ([#742](https://github.com/gombit-dev/gombit/issues/742)).
- `gombit db rollback` and `gombit db seed` run files whose SQL has a `;` that
  does not end a statement: in the body of a trigger or a stored program, after
  a backslash-escaped quote or in a `#` comment on MySQL, in a dollar-quoted
  string, an `E'...'` string or a nested comment on PostgreSQL, and in a
  backtick-quoted name. They cut the statement there, and the database refused
  it. A file can also set its delimiter, with `-- atlas:delimiter` or
  `DELIMITER`, as an up migration can. A statement that is only a MySQL
  `/*! ... */` comment, as `mysqldump` writes them, is run and no longer
  skipped
  ([#488](https://github.com/gombit-dev/gombit/issues/488)).
- A model's `Validate` sees the row as an update leaves it.
  `db.Model(&row).Updates(...)` and `.Update(col, val)` used to validate the
  row as loaded, so an invalid value was committed, and
  `db.Model(&Product{}).Where(...).Update(...)` validated the empty model, so a
  valid update was refused. The rows such an update matches are now read, and
  locked on PostgreSQL and MySQL, to validate them
  ([#487](https://github.com/gombit-dev/gombit/issues/487)).
- `Updates` with a struct passed by value no longer panics when the model has
  a nil embedded pointer with a string, time, float or decimal column, and
  writing a model no longer allocates that pointer
  ([#487](https://github.com/gombit-dev/gombit/issues/487)).
- When the build target is Windows, the default `--out` for `gombit build
  --embed` is `bin/server.exe`: the suffix comes from the toolchain's
  `go env GOEXE`, so `GOOS`, `go env -w` and the toolchain default resolve as
  they do for `go build`. An explicit `--out` keeps `go build -o` semantics
  and is never rewritten, so `--out bin/` and `--out dist/app-v1.2` mean what
  they always meant. `go build -o` does not add the suffix when `-o` names a
  file, so the documented `./bin/server` could not be run (`is not recognized
  as an internal or external command`). `gombit new` now writes `.air.toml`
  with `./tmp/server.exe` on every platform, so a scaffold cloned onto Windows
  works ([#741](https://github.com/gombit-dev/gombit/issues/741)).

- Huma-registered root-API operations now use the framework's 8MiB default
  body limit instead of Huma's 1MiB default, and Huma-generated 413 responses
  use `payload_too_large`
  ([#499](https://github.com/gombit-dev/gombit/issues/499)). `Hidden` and
  `huma.NewGroup` operations, and operations that document
  `multipart/form-data`, are left alone and need an explicit `MaxBodyBytes`.
- `gombit make resource` reads the UI preset as YAML, preserving MUI when
  `ui: mui` has an inline comment. Unknown presets and malformed
  `gombit.yaml` files are reported before generation ([#735](https://github.com/gombit-dev/gombit/issues/735)).
- `gombit make resource` refuses a resource whose table the framework owns:
  `User`, `Group`, `Permission` and `RefreshToken`, and any name or
  `many_to_many` field that maps to another auth table, `storage_claims` or
  the migration bookkeeping tables. The app used to build with the
  framework's table replaced by the resource's (`users` without `email` or
  `password_hash`), so register and login answered 500. The check runs while
  the resource is planned, so nothing is written
  ([#468](https://github.com/gombit-dev/gombit/issues/468)).
- `gombit config show`, `gombit doctor`, `config.RedactDSN` and
  `config.SanitizeError` hide the whole database password for every DSN the
  driver accepts. They printed part of a MySQL password with an `@` and of a
  quoted PostgreSQL password with an escaped quote, and all of one written
  with spaces around the `=` (`password = x`). `gombit createsuperuser` hides
  it too when it cannot open the database, and `database.Open` no longer lets
  GORM log the error it returns, which can have a piece of the password
  ([#486](https://github.com/gombit-dev/gombit/issues/486)).
- `gombit generate` refuses a model whose `filterable` field has the name of a
  parameter the list already has: `page` or `per_page`, and `search`,
  `ordering` or `aggregate` where the resource declares one. It used to exit 0
  and write a `handler.gen.go` that did not compile, or, for a field that only
  shares the column name (`gorm:"column:page"`), a list where `?page=2` also
  filtered by it. Nothing is written now
  ([#475](https://github.com/gombit-dev/gombit/issues/475)).
- `gombit db migrate`, `status` and `check` read a MySQL DSN and a PostgreSQL
  `key=value` DSN as the app's driver does. They refused a MySQL password with
  an `@`, a unix socket and the default address, and sent `password='secret'`
  to Atlas with its quotes. A `key=value` DSN without a host, port or database
  now means the ones the app connects to, not `localhost:5432`, and a MySQL
  DSN needs no `parseTime=true` for them. No `gombit db` command prints a DSN
  its driver cannot read: the error had the password. A `postgres://` DSN
  with an unescaped `@` or `/` in the password is refused before it connects,
  since the rest of the password was looked up, and printed, as a host
  ([#485](https://github.com/gombit-dev/gombit/issues/485)).
- With a PostgreSQL DSN or role that sets a `search_path`, `gombit db migrate`
  records what it applies, so `gombit db status` and `gombit db rollback` work
  there. It kept Atlas's table in `public` and looked for it in the app's
  schema, and failed on every run after applying the migration. Each schema now
  has its own migration history
  ([#482](https://github.com/gombit-dev/gombit/issues/482)).
- `gombit make resource` imports each resource's pages into
  `frontend/src/resources.tsx` under the names the pages export. It used to
  guess them from the directory name, so once another resource was generated,
  one such as `APIKey`, `OrderId` or `HTTPLog` was imported as `ApiKey`,
  `OrderID` or `HttpLog` and the frontend no longer built. `UrlId` was also
  imported from a directory that does not exist, and the check for two
  resources on one path missed it, so `UrlIds` could be generated beside it
  ([#473](https://github.com/gombit-dev/gombit/issues/473)).
- `gombit db migrate`, `rollback`, `reset`, `verify` and the other migration
  commands refuse a migration directory with a `*.sql` file that is not named
  `<version>_<name>.sql`. They said they were skipping it, but Atlas ran it, it
  was never recorded, and `gombit db verify --strict` passed without
  mentioning it. `migrations.ListMigrationFiles` returns an
  `*migrations.UnrecognizedFilesError` for such a directory
  ([#483](https://github.com/gombit-dev/gombit/issues/483)).
- `gombit db lint` and `gombit db verify` no longer miss a statement that
  follows a `--` inside a string: `INSERT INTO settings VALUES ('--');` hid the
  `DELETE FROM users;` after it. They read strings and comments as the database
  does, and follow `-- atlas:delimiter`. An `ALTER TABLE` action they do not
  know, such as `TRUNCATE PARTITION`, needs a confirmation, where it passed as
  safe, and so does `DROP key` where that is a column. `manifest.ClassifyFor`
  and `manifest.StatementsFor` read SQL for one driver
  ([#484](https://github.com/gombit-dev/gombit/issues/484)).
- `gombit make resource` writes its migration for the database the app is
  configured for (`GOMBIT_DATABASE_DRIVER`, from the environment or `.env`), as
  `gombit db makemigrations` does. It used the `database:` line of
  `gombit.yaml`, so an app made with SQLite and moved to Postgres got SQLite
  SQL, after which every migration command failed. With the variable set
  nowhere and a `gombit.yaml` that names another database than the default, it
  now refuses, before writing anything
  ([#476](https://github.com/gombit-dev/gombit/issues/476)).
- `gombit db migrate` records the migrations it applied before one that fails,
  as a batch of their own. They were left out of `framework_migrations`, so
  `gombit db status` listed them as pending and `gombit db rollback` rolled
  back an older batch, dropping tables they depend on. `gombit db rollback`
  now also refuses while Atlas has applied a migration that is not recorded,
  or only a part of one, and `gombit db status` warns about it, saying what to
  do. A migration that failed partway can be repaired with more or fewer
  statements than it had, which used to make Atlas crash on the next
  migration, or skip the rest of the repaired one ([#481](https://github.com/gombit-dev/gombit/issues/481)).
- `gombit make resource` and `gombit make command` edit `main.go`,
  `database.go` and `commands.go` without moving your comments: one that ended
  the line of `product.Register(app)` used to land inside the new call, and a
  block comment above `framework.Run` made the command fail. The new call is
  passed the app or root command under the name it has at that place, no longer
  always `app` or `root`, and an unrelated `Register` such as `sql.Register` is
  not taken for a registration point. With no place to register at, or an
  `AutoMigrate(models()...)` call, which used to become invalid Go, nothing is
  written and the error says what to add
  ([#477](https://github.com/gombit-dev/gombit/issues/477)).
- `gombit make resource` leaves hand-written frontend list pages out of the
  generated route registry and HTTP-path check
  ([#734](https://github.com/gombit-dev/gombit/issues/734)).
- The generated create request refuses an unsigned value of 2^63 or more with a
  422. SQLite stored it as a negative number, which made the create, every later
  read of the row, and any list with it a 500. Run `gombit generate` to get the bound: see
  the [upgrade notes](docs/upgrade-notes.md)
  ([#472](https://github.com/gombit-dev/gombit/issues/472)).
- `gombit make resource` uses one name for a field in the form, the list page,
  the `min`/`max` CHECK, the API and the database. The form and the CHECK used
  the name as typed, which for `address_line_1`, `x_y` or `url_id` is not what
  the API called the field: the create form failed, and an app with a CHECK on
  such a field did not start. `url_id` now keeps its name everywhere. A Go name
  can't keep `address_line_1` or `x_y`, so those are `address_line1` and `xy`,
  as the API and the database already had them, and `make resource` prints a note
  saying so. No column name changes, but the API name does, for a new or
  `--force`d resource, wherever it differed from the column: `url_id` was
  `urlid`, `x_id` was `xid`, `webURLs` was `web_ur_ls`. A field whose column
  can't have the API's name is refused, such as `édition` or `café`: GORM reads
  capitals in ASCII letters only. Pages and models generated before are not
  rewritten: see the [upgrade notes](docs/upgrade-notes.md)
  ([#470](https://github.com/gombit-dev/gombit/issues/470)).
- `gombit make resource` and `gombit make command --package` refuse a name
  whose package the files they wire it into cannot import, before anything is
  written: one already imported there (`Log`, `Context`, `Auth`,
  `--package errors`), one a local variable hides (`App`, `Db`), or a
  predeclared Go identifier (`Error`, `Nil`). They used to exit 0 and leave an
  app that did not compile. An app that already has such an import keeps it,
  and an aliased one is now used by its alias instead of being wired in a
  second time ([#469](https://github.com/gombit-dev/gombit/issues/469)).
- `gombit make resource` and `gombit generate` escape a backslash in the struct
  tags they write. A `regex=^\d+$` (or a `default=` with a backslash) made the
  model's whole `validate` tag unreadable, so the API and the admin dropped the
  pattern and the default in it, while the form still enforced the pattern.
  A model generated before has to be corrected by hand: see the
  [upgrade notes](docs/upgrade-notes.md)
  ([#471](https://github.com/gombit-dev/gombit/issues/471)).
- The form `gombit make resource` writes for a decimal field with `min=` or
  `max=` passes the app's own typecheck. Its comparison helper had no parameter
  types, which the scaffold's strict `tsconfig.json` refuses, so
  `npm run build` and `gombit build --embed` failed. A bound with leading zeros
  (`min=007`) also reached the MUI form as an octal literal; the zeros are now
  dropped. A form generated before has to be corrected by hand: see the
  [upgrade notes](docs/upgrade-notes.md)
  ([#474](https://github.com/gombit-dev/gombit/issues/474)).

- The admin keeps large integer primary keys and relation IDs exact when
  opening, editing or deleting records ([#693](https://github.com/gombit-dev/gombit/issues/693)).

## [0.10.1] — 2026-12-16

### Added

- [The app's processes](docs/app-contract.md#processes) in the application
  contract (HOST-4): `gombit contract app` lists `processes`, the `web`
  process always and the jobs `worker` when the jobs driver is `redis`, each
  with its arguments and the `stop_timeout_seconds` it needs, and
  `redis.required` when the cache or the job queue is on `redis`. The fields
  are added to `contract_version` 1, so a host that doesn't read them works as
  before. The stop timeouts are `framework.WebKillAfter` and the new
  `framework.WorkerKillAfterFor`, computed from the settings below. They
  describe one release's runtime, so `processes` and `redis` are listed only
  when the projecting `gombit` is the release the app's `go.mod` requires:
  any other leaves them out, with a note on stderr, and a host projects each
  app with its own release (`go run ./cmd/gombit contract app`). A host
  projects the contract with the environment it runs the app with, and
  nothing the app sets in code is in it
  ([#684](https://github.com/gombit-dev/gombit/issues/684)).

- Shutdown and jobs worker settings, so a host can see them:
  `GOMBIT_SHUTDOWN_TIMEOUT` (10s) and `GOMBIT_SHUTDOWN_DRAIN_DELAY` (none),
  until now set only in code (`framework.WithShutdownTimeout` and
  `WithShutdownDrainDelay`, which still win over them), and
  `GOMBIT_JOBS_WORKER_QUEUES`, `GOMBIT_JOBS_WORKER_CONCURRENCY`,
  `GOMBIT_JOBS_WORKER_LEASE` and `GOMBIT_JOBS_WORKER_SHUTDOWN_TIMEOUT`, what
  the [worker](docs/jobs.md#running-the-worker) runs with for a flag not
  given. `framework.RunWorker` takes them for options left zero, and
  `gombit worker` loads the app's config and waits the stop time they add up
  to. The defaults are unchanged; a new app's `.env.example` lists the six,
  commented out ([#684](https://github.com/gombit-dev/gombit/issues/684)).

### Changed

- `framework.ParseWorkerFlags` leaves a flag not given zero, for
  `framework.RunWorker` to take the app's declared setting
  (`GOMBIT_JOBS_WORKER_*`), instead of filling in gombit's defaults
  (`Concurrency` 1, `Lease` 5m, `ShutdownTimeout` 30s), which ran a worker on
  the defaults whatever the app declared. Passed to `RunWorker` or
  `jobs.NewWorker`, the zero options run as before at the default settings;
  code that reads them sees zero. `--help` names each flag's setting and
  default ([#684](https://github.com/gombit-dev/gombit/issues/684)).
- A worker is given 2 seconds more to stop, as the web process is, for the
  close of what the app opened and the exit, and 5 more with
  `--metrics-addr`: `gombit worker` waits 60s at the defaults instead of 58s
  (`framework.WorkerKillAfterFor`,
  [#684](https://github.com/gombit-dev/gombit/issues/684)).
- The framework requires **Go 1.26.10** (`go 1.26.10` in `go.mod`, up from
  `go 1.26.9`), which `github.com/danielgtaylor/huma/v2` v2.41.0 and
  `ariga.io/atlas` v1.4.0 require, and `gombit new` pins it in a new app's
  `go.mod`. An app that moves to this release gets its `go` line raised by
  `go get` or `go mod tidy`: with the default `GOTOOLCHAIN=auto` the go
  command downloads the toolchain, and with `GOTOOLCHAIN=local` (or in a
  build image) Go 1.26.10 or later must be installed first. The benchmark
  Docker images build with Go 1.26.10
  ([#768](https://github.com/gombit-dev/gombit/pull/768)).
- A JSON request body is refused with a 422 `validation_error`, before the
  handler runs, when it repeats an object key (`{"a":{...},"a":{...}}`), or
  holds a key that matches a property only case-insensitively and fails that
  property's validation (`{"role":"user","Role":"admin"}`). Validation saw
  only the last duplicate while decoding into the input struct merged them,
  so a repeated nested object could hand the handler values that were never
  validated. Both bodies were accepted before. `contract.JSONFormat` now
  decodes with Huma's own unmarshaller, so it gets the duplicate-key check
  huma v2.41.0 added instead of overriding it with `encoding/json`
  ([#768](https://github.com/gombit-dev/gombit/pull/768)).
- The framework requires newer dependencies; Go's minimal version selection
  moves an app's build to them with the framework upgrade:
  `github.com/golang-jwt/jwt/v5` v5.4.0, which rejects a token with a line
  break in any segment, treats `exp: 0` in `MapClaims` as expired and returns
  `ErrInvalidType` for a mistyped `aud`; `github.com/shopspring/decimal`
  v1.6.0 (decimal model fields), which refuses to decode exponents above
  10000, rounds `Pow` and `Ln` correctly and changes other edge behavior (see
  its [changelog](https://github.com/shopspring/decimal/blob/v1.6.0/CHANGELOG.md));
  the AWS SDK for Go v2 (the S3 storage driver) at
  `github.com/aws/aws-sdk-go-v2` v1.48.2, `/service/s3` v1.116.2 and
  `github.com/aws/smithy-go` v1.28.11; `ariga.io/atlas` v1.4.0;
  `github.com/danielgtaylor/huma/v2` v2.41.0;
  `github.com/redis/go-redis/v9` v9.24.1;
  `github.com/pb33f/libopenapi-validator` v0.16.5 and
  `github.com/pb33f/libopenapi` v0.43.2; and `golang.org/x/crypto` v0.59.0,
  `golang.org/x/net` v0.63.0 and `golang.org/x/oauth2` v0.38.0
  ([#757](https://github.com/gombit-dev/gombit/pull/757),
  [#758](https://github.com/gombit-dev/gombit/pull/758),
  [#759](https://github.com/gombit-dev/gombit/pull/759),
  [#760](https://github.com/gombit-dev/gombit/pull/760),
  [#761](https://github.com/gombit-dev/gombit/pull/761),
  [#767](https://github.com/gombit-dev/gombit/pull/767),
  [#768](https://github.com/gombit-dev/gombit/pull/768),
  [#769](https://github.com/gombit-dev/gombit/pull/769),
  [#782](https://github.com/gombit-dev/gombit/pull/782)).


### Deprecated

- `framework.WorkerKillAfter`, which counts gombit's default settings: use
  `framework.WorkerKillAfterFor` with the app's config
  ([#684](https://github.com/gombit-dev/gombit/issues/684)).

### Fixed

- A CHECK constraint violation on create or update (from a custom `check:` tag
  or the bounds `gombit make resource` emits for `min=` / `max=`) now answers
  `422 validation_error` through `database.MapPersistError` instead of `500
  internal`, and is logged at debug rather than as a `database: query failed`
  error, across generated handlers and the admin data plane.
  `database.IsCheckViolation` and `driverConstraint` classify PostgreSQL
  SQLSTATE `23514` (`gorm.ErrCheckConstraintViolated`), MySQL error `3819`,
  and SQLite extended code `275` (`SQLITE_CONSTRAINT_CHECK`), with a wording
  fallback only when no driver error is present
  ([#708](https://github.com/gombit-dev/gombit/issues/708)).
- Admin rows carry the model's optimistic-lock `version` even when
  `Options.Fields` does not list it. `meta` still advertised the guard, but the
  detail row omitted the column, so the SPA's edit body went out version-less,
  the server guarded on the version it had just loaded inside the PATCH, and a
  stale edit overwrote a concurrent one with 200 instead of a 409. The version
  now rides on every row like the primary key, and the SPA keeps the loaded
  value when it builds the edit body, whether or not `Options.Fields` lists the
  column ([#696](https://github.com/gombit-dev/gombit/issues/696)).
- `gombit dev --http` normalises the address it validates, instead of checking
  one value and passing another to the backend. A bare port (`8080`) now reaches
  `GOMBIT_HTTP_ADDR` as `:8080`, and a port outside 1–65535 (`:99999`, `:-1`,
  `:0`) is refused before anything starts. `parseListenAddr` normalised only for
  its own check and `childEnv` forwarded the raw flag value, so the service
  table advertised `http://127.0.0.1:8080` while the backend died on
  `listen tcp: address 8080: missing port in address` and `gombit dev` kept
  running with only Vite up. The canonical form is what is kept, so `+8080`
  cannot reach `net/url` as a port it rejects. A rewrite is reported on stderr:
  dev only fixes the copy it hands the child, so a `.env` value of
  `GOMBIT_HTTP_ADDR=8080` still fails outside dev
  ([#513](https://github.com/gombit-dev/gombit/issues/513)).
- Admin string/text path IDs, admin string filters, and generated list
  string/enum filters (`database.FilterEq` for `FilterString`) bind leading,
  trailing, and whitespace-only values as sent without trimming them: requests
  targeting a string key with surrounding whitespace (`/%20sku`, `?code=%20sku`)
  match the intended row rather than the trimmed row (`sku`), and in generated
  list handlers `?status=%20` filters for `" "` rather than returning all rows
  while `?status=active%20` no longer matches `"active"`. Only an empty value
  is treated as unsupplied; equality itself is up to the column's collation
  (MySQL's default ignores case and accents)
  ([#694](https://github.com/gombit-dev/gombit/issues/694)).

## [0.10.0] — 2026-11-21

### Added

- A [sessions page](docs/frontend.md#sessions-page) in apps `gombit new`
  scaffolds (AUTH-13), in both UI presets and both auth modes:
  `/sessions`, linked from the layout, lists the signed-in user's sessions
  with the current one marked and the device each signed in from, signs
  out one, the others, or all of them, and returns to the login page when
  it ends this browser's own session. An app scaffolded before has none;
  copy `frontend/src/pages/SessionsPage.tsx`, its route and its link from
  a new app to add it
  ([#663](https://github.com/gombit-dev/gombit/issues/663)).

- [Session device metadata](docs/auth.md#sessions) (AUTH-12): `GET
  {prefix}/auth/sessions` shows each session's `user_agent` (the sign-in's
  `User-Agent`, cut to 255 bytes, not parsed), `client_address` (by default
  only its network, an IPv4 /24 or IPv6 /48;
  `GOMBIT_AUTH_SESSION_CLIENT_ADDRESS=full` or `none`) and `location`
  (empty unless the app names one with a `SessionLocator`,
  `framework.WithAuthSessionLocator`; the framework does no geolocation),
  in both auth modes. They are the sign-in's, kept by every refresh, on new
  `refresh_tokens` columns (`user_agent`, `client_address`, `location`):
  migrate before deploying, the same migration as the session id's below
  ([#662](https://github.com/gombit-dev/gombit/issues/662)).

### Changed

- **Breaking (schema):** a session's id is stable for its whole life
  (`refresh_tokens.session_id`, `auth.RefreshToken.SessionID`): drawn at
  login and carried to every rotation, it is the id `GET
  {prefix}/auth/sessions` lists, so `DELETE {prefix}/auth/sessions/{id}`
  with an id listed before a refresh ends the session instead of answering
  404. Every login and refresh writes the new column: migrate before
  deploying (`gombit db makemigrations`, `gombit db migrate`). Existing rows
  need no backfill: a session from before the upgrade keeps its listed id,
  which its next refresh stores. A logout, and the signing out of other
  sessions a password change or MFA enrollment does, find the session's
  current token by that id in one read, so a logout with a token any number
  of rotations behind ends its session; along rows written without the id
  (before the upgrade, or by an older binary during a rolling deploy) they
  follow the chain, and only there the 1000-rotation limit (a 500)
  applies. The audit trail's `session` targets name the stable id
  ([#661](https://github.com/gombit-dev/gombit/issues/661)).

- The framework requires newer dependencies; Go's minimal version selection
  moves an app's build to them with the framework upgrade: the AWS SDK for
  Go v2 (the S3 storage driver) at `github.com/aws/aws-sdk-go-v2` v1.48.0,
  `/credentials` v1.21.0 and `github.com/aws/smithy-go` v1.28.9;
  `github.com/jackc/pgx/v5` v5.13.0 (the PostgreSQL driver);
  `github.com/pb33f/libopenapi-validator` v0.16.3; and `golang.org/x/mod`
  v0.43.0 and `golang.org/x/term` v0.48.0
  ([#669](https://github.com/gombit-dev/gombit/pull/669),
  [#670](https://github.com/gombit-dev/gombit/pull/670),
  [#671](https://github.com/gombit-dev/gombit/pull/671),
  [#672](https://github.com/gombit-dev/gombit/pull/672),
  [#673](https://github.com/gombit-dev/gombit/pull/673)).

### Fixed

- The OpenAPI description of `DELETE {prefix}/auth/sessions/{id}`
  (`auth-revoke-session`) no longer says a listed id goes stale when its
  session refreshes; it has not since stable session ids
  ([#661](https://github.com/gombit-dev/gombit/issues/661)): a 404 means
  the session has ended.

- `gombit generate` (and `--check`, and `gombit upgrade contract`)
  regenerates a resource whose model lost, renamed or retyped a field, whose
  `*.gen.go` were deleted or left with merge-conflict markers, or whose
  `*.gen.go` call a framework API an upgrade changed (as v0.8.0's
  `database.Search`, whose upgrade note says to run `gombit generate`, which
  could not run). The loader compiles the resource package, and the stale
  `*.gen.go` (or a `hooks.go` using their types) no longer built, so it
  failed with a Go compile error, `--check` reported that instead of drift,
  and only hand-editing the generated files got out. When the package does
  not build as it is, the loader now runs again with the model's files and
  the hand-written files they use (an enum type of the package) only, the
  others set aside as `make resource --force` does, and says so: the package
  may still need fixing by hand once the `*.gen.go` are current
  ([#467](https://github.com/gombit-dev/gombit/issues/467)).
- On Windows, the local storage driver's `Open` and `Stat` of an object
  that a concurrent `Delete` is removing report `storage.ErrNotFound`
  instead of an "Access is denied" error. The open could reach the file just
  as its POSIX-semantics delete completed, which Windows reports as
  `ERROR_ACCESS_DENIED` with `STATUS_FILE_DELETED`; only
  `STATUS_DELETE_PENDING` was mapped to not-found
  ([#639](https://github.com/gombit-dev/gombit/pull/639)).
- `gombit new` puts every framework model in the bootstrap migration and
  `database/migrations/models.json`, taking them from the framework's own
  list. v0.9.0 left out the five auth models it added (`auth.OneTimeToken`,
  `AuditEvent`, `TOTPFactor`, `RecoveryCode`, `IdentityLink`), whose tables
  the scaffolded `AutoMigrate` creates at startup, outside Atlas's history.
  A new app then failed `gombit db check`. The tutorial's next step,
  `gombit make resource` and `gombit db migrate`, failed because that
  migration created the tables again (`table auth_one_time_tokens already
  exists` on SQLite). An app created by `gombit new` v0.9.0 needs a one-time
  edit of that migration; the upgrade notes
  (`scaffold-registers-every-framework-model`) give it
  ([#675](https://github.com/gombit-dev/gombit/pull/675)).
- `gombit db check` skips its model-registry layer when
  `internal/platform/database.go` calls no `AutoMigrate` method (as in an
  app whose schema comes from its migrations), instead of failing with "no
  AutoMigrate call"; `gombit db makemigrations --forget-model` no longer
  fails there either. A file that does not parse is still an error
  ([#675](https://github.com/gombit-dev/gombit/pull/675)).

## [0.9.0] — 2026-11-16

### Added

- [External identity providers](docs/auth.md#external-identity-providers)
  (AUTH-10), in both auth modes: sign in with an OpenID Connect or OAuth2
  provider through adapters behind `auth.IdentityProvider`, registered with
  `framework.WithAuthIdentityProviders`. No provider ships in core.
  `auth/oidc` is an optional adapter for any OIDC provider: discovery,
  PKCE, ID token verified. The framework owns the rest:
  - the state, nonce and PKCE verifier, in an encrypted single-flow cookie;
  - the identity links (`auth_identity_links`);
  - signup, linking and the session.

  With a provider, `{prefix}/auth/external/*` is mounted: `/login`,
  `/link`, `/callback`, Bearer mode's `/exchange`, and `/identities`. An
  unlinked identity makes an account only when the provider verified its
  email and no account has it. An existing account's owner links an
  identity explicitly, signed in, with the current password; nothing is
  linked by email. Bearer mode's one-time `gombit_code` exchanges only
  from the browser that ran the flow (a sealed `gombit_external_code`
  cookie), and ending the account's sessions voids codes not yet
  exchanged. A password reset that ends the sessions also removes the
  links. Accounts with MFA, and disabled ones, do not sign in externally. An account a sign-in
  made has no password (`User.HasUsablePassword`) until a reset gives it
  one. Audited (`auth.identity.*`, external `auth.login.*`).
  **Schema:** the table `auth_identity_links`, read only with a provider.
  **Dependencies:** `go-oidc/v3`, `go-jose/v4` and `x/oauth2`, linked only
  by `auth/oidc`.

- [Multi-factor authentication](docs/auth.md#multi-factor-authentication)
  (AUTH-9), in both auth modes. A user enrolls a TOTP authenticator
  (`POST /auth/mfa/totp` with the current password, then
  `/auth/mfa/totp/confirm` with a code; RFC 6238) and gets ten single-use
  recovery codes; from then on `POST /auth/login` needs `mfa_code` (a 422
  on `mfa_code` without it, after the right password only). A code works
  once (no replay, even concurrently); wrong codes are throttled per
  account (`MFAPerUser`) on top of the login throttles. Recovery codes are
  replaced with `/auth/mfa/recovery-codes` and MFA is turned off with
  `/auth/mfa/disable` (both take the password and a code), and reset by an
  operator with `auth.users.manage` (`POST /auth/users/{id}/mfa/reset`,
  which also ends the user's sessions). Confirming an enrollment ends the
  user's other sessions. The admin's and a new app's login pages ask for the
  code. `MFAPerUser` stays on with `GOMBIT_AUTH_THROTTLE_DISABLED`. Secrets
  are encrypted and codes hashed under keys from `GOMBIT_AUTH_MFA_KEY` (or
  the JWT secret). **Breaking (Go API):** `auth.Service.Authenticate` /
  `Login` refuse an MFA account without a code (`ErrMFARequired`, a new
  client error); `AuthenticateMFA` / `LoginMFA` take it. Audited
  (`auth.mfa.*`). **Breaking (schema):** two tables,
  `auth_totp_factors` and `auth_recovery_codes`, which logins read: migrate
  before running this release. **Breaking (api):** the framework registers
  the MFA routes and schema names.

- [Account state](docs/auth.md#account-state) (AUTH-6), in both auth
  modes. An account is active or disabled (`User.DisabledAt`). Disabling it
  (`POST /auth/users/{id}/disable`, or `auth.Service.DisableUser`) revokes
  every session and voids every one-time link of the user in one
  transaction, and every path then refuses it: a login with the right
  password is a 403 (a wrong one is the usual 401), its access and refresh
  tokens fail at once, and no link, message or password change works.
  Enabling it (`/enable`, `EnableUser`) lets the user sign in again; what
  was revoked stays revoked. The routes need the `auth.users.manage`
  permission (`auth.PermissionManageUsers`; superusers bypass); a
  superuser's account is a superuser's to change, and no one disables
  themselves. `auth.HasPermission` grants a disabled account nothing and
  decides on the stored user's row (a stale superuser snapshot, deleted,
  disabled or demoted since, gets nothing; a nil database is an error).
  Audited (`auth.user.disabled` / `enabled`). **Breaking (schema):**
  `users` gains `disabled_at`, which registration and `gombit
  createsuperuser` write: migrate before running this release.
  **Breaking (api):** the framework registers the two routes and the
  `AuthUserState` schema name.

- [Abuse protection](docs/auth.md#abuse-protection) for the credential
  endpoints (AUTH-8), in both auth modes, on by default. Sliding-window
  throttles count failed logins per email and client address (5 / 15 min),
  per address (100 / 15 min, credential stuffing) and per email (100 /
  hour; an address that signed in to the account before is exempt from
  the per-email rule, and a password reset empties it), registrations and
  password reset requests per address, invalid one-time tokens per
  address, wrong current passwords and verification messages per user;
  past a limit the endpoint answers 429 with `Retry-After`, before the
  lookup or bcrypt. Logins are counted by the email as typed, so a 429
  reveals no account, and only the account's exact email signs in or asks
  for a reset (a spelling MySQL's collation folds is not the account); no
  rule bans an address, and IPv6 clients count by their /64. Every rule is
  read before any is counted (a refused request writes nothing), attempts
  reserve their place atomically (concurrent requests cannot exceed a
  limit) and successes are refunded. The client address respects `GOMBIT_HTTP_TRUSTED_PROXIES`. The
  counts live in the app's cache (Redis shares them between instances) via
  the new `cache.Counter` / `cache.IncrementTTL` / `cache.DecrementExisting`
  (counters that expire, and decrements that never create one); a
  failing cache fails open, with a warning. `auth.ThrottlePolicy` /
  `auth.WithThrottlePolicy` / `auth.WithThrottleStore`, `auth.ErrTooManyAttempts`
  / `*auth.ThrottleError`; `GOMBIT_AUTH_THROTTLE_DISABLED=true` turns them
  off. The throttled operations declare their 429 in OpenAPI and in a new
  app's placeholder client. Behind a proxy, set `GOMBIT_HTTP_TRUSTED_PROXIES`,
  or every client counts as the proxy's address.

- [Email change](docs/auth.md#email-change) (AUTH-4), in both auth modes. A
  signed-in user asks for a new address with their current password (`POST
  /auth/email/change`: a 422 on `current_password` for a wrong one, a 409
  for an address another account has, at most one message a minute), and a
  single-use link goes to the new address; posting it (`POST
  /auth/email/change/confirm`, public) makes the new address the account's
  email, verified. Until then nothing changes: the new address is never
  trusted before it is proven. A link works only while the account's email
  is the one it was asked from, the unique email settles racing changes
  (409 for the loser), a request racing a password reset or change is
  refused and a reset or change voids outstanding change links, confirming
  stops every other link of the user for good (an email changed back
  revives none), the service validates the address as the route does, and the
  old address gets a security notification. Audited
  (`auth.email.change_requested` / `changed` / `change_failed`).
  `GOMBIT_AUTH_EMAIL_CHANGE_URL` is the confirmation page.
  `auth.Service.RequestEmailChange` / `ConfirmEmailChange` are the same flow
  from Go.
  - **Breaking (api):** the framework registers the two routes, their
    `auth-request-email-change` / `auth-confirm-email-change` operation IDs
    and the `AuthEmailChangeBody` / `AuthEmailChangeConfirmBody` /
    `AuthEmailChangeRequested` schemas; an app that registers its own panics
    at startup
  ([#334](https://github.com/gombit-dev/gombit/issues/334)).

- [Password change](docs/auth.md#password-change) (AUTH-3), in both auth
  modes. `POST /auth/password/change` sets a signed-in user's password
  given the current one (a wrong one is a 422 on `current_password`),
  under the password policy (at least 8 characters, at most 72 bytes,
  enforced by the service; a refusal is a 422 on `new_password`; a reset
  now enforces the same minimum in `ResetPassword` too); every other session of the user is
  signed out in the same transaction unless `keep_other_sessions`, the
  session that asked stays, and outstanding password reset links stop
  working. Concurrent with a reset or another change, the first to commit
  wins (409 for the other). Audited as `auth.password.changed` /
  `auth.password.change_failed`; no password is ever logged.
  `auth.Service.ChangePassword` is the same flow from Go: it keeps the
  session the request's context carries, and its errors are exported
  (`auth.ErrWrongCurrentPassword`, `ErrPasswordChanged`, `ErrSessionEnded`,
  `ErrUserNotFound`, and `auth.PasswordPolicyError` with
  `ErrPasswordTooShort` / `TooLong` / `Required`).
  - **Breaking (api):** the framework registers `POST
    /auth/password/change`, the `auth-change-password` operation ID and the
    `AuthPasswordChangeBody` / `AuthPasswordChangeResult` schemas; an app
    that registers its own panics at startup
  ([#333](https://github.com/gombit-dev/gombit/issues/333)).

- [Password reset](docs/auth.md#password-reset) (AUTH-2), in both auth
  modes. `POST /auth/password/forgot` mails a single-use reset link and
  answers the same 202 whether or not the email is an account, before that
  is known (the message is sent by the auth Service's bounded, deadlined
  background workers, which `framework.App` drains and cancels when it
  stops; a request they cannot admit is a 503, also before the lookup);
  `POST
  /auth/password/reset` sets the new password (registration's policy) and
  revokes every session and refresh token of the user, unless
  `GOMBIT_AUTH_PASSWORD_RESET_KEEP_SESSIONS=true`; a login that checked the
  old password cannot start a session after the reset (login now starts its
  session under the user's lock, only if the checked password is still
  current: `auth.Service.Login`). The token is a one-time
  token like the verification one (pending until delivered, used once, at
  most one message a minute, superseded by a newer one, bound to the
  address), expiring after `GOMBIT_AUTH_PASSWORD_RESET_TTL` (1h);
  `GOMBIT_AUTH_PASSWORD_RESET_URL` is the link. Both are audited.
  `auth.Service.RequestPasswordReset` / `ResetPassword` are the same flow
  from Go.
  - **Breaking (api):** `auth.Service.IssueTokens` starts a session only if
    the given user's `PasswordHash` is still the stored one (a snapshot from
    before a password change, or a hand-built `User` without it, is refused
    as invalid credentials), so `Authenticate` + `IssueTokens` cannot outlive
    a reset that commits in between; `auth.Service.Login` does both.
  - **Breaking (api):** `auth.Mount` returns the `*auth.Service` it builds
    (`svc, err := auth.Mount(...)`): the caller owns it and calls
    `svc.Close(ctx)` on shutdown, which drains its background work.
    `framework.App` does this itself.
  - **Breaking (api):** the framework now registers the reset routes, the
    `auth-request-password-reset` and `auth-reset-password` operation IDs,
    and the `AuthPasswordForgotBody` / `AuthPasswordResetBody` /
    `AuthPasswordResetRequested` / `AuthPasswordResetResult` schemas; an app
    that registers its own panics at startup
  ([#332](https://github.com/gombit-dev/gombit/issues/332)).
- A [security audit trail](docs/auth.md#audit-trail) (AUTH-7): logins
  (succeeded and failed), logouts, registrations, superuser creation,
  refresh-token reuse, session revocations, email verification, group and
  permission grants, and admin writes each record the actor, the target, the
  time, and the request (request id, client IP, user agent) in a new table,
  `auth_audit_events`; the framework's events never hold a secret. `auth.ListAuditEvents` reads it;
  `framework.WithAuthAuditor` sends the events to the app's own
  `auth.Auditor`; `auth.RecordAuditEvent` and `auth.CaptureRequestInfo`
  record an app's own operations. Migrate the new framework model
  `auth.AuditEvent` (`gombit upgrade --dry-run` lists the steps); until then
  each event is a logged warning and the operations still succeed.
  `admin.Mount` takes auth options
  ([#337](https://github.com/gombit-dev/gombit/issues/337)).
- [Email verification](docs/auth.md#email-verification) (AUTH-1), in both
  auth modes. Registration mails a verification message; `POST
  /auth/verify-email` consumes its token and marks the email verified, and
  `POST /auth/verify-email/resend` mails a new one (at most once a minute,
  429 with `Retry-After`; it supersedes the earlier tokens). A token is 32
  random bytes stored as its SHA-256 in a new table, `auth_one_time_tokens`,
  expires after `GOMBIT_AUTH_EMAIL_VERIFICATION_TTL` (24h), works once, and
  stops working once the user's email is another one.
  `GOMBIT_AUTH_EMAIL_VERIFICATION_URL` is the link the message carries, with
  `{token}` where the token goes. `GET /me` and registration report
  `email_verified`; `auth.RequireVerifiedEmail()` gates an app's own
  operations (403), after `Service.RequireBearer()` (new) or
  `RequireCookieSession()`. Mail goes through `auth.Mailer`, set with
  `framework.WithAuthMailer`: development and test apps log each message
  (`auth.LogMailer`), production apps without one send none (a resend is a
  503), and `authtest.Mailer` records them for tests. `gombit
  createsuperuser` creates verified users.
  - **Breaking (schema):** `users` gains `email_verified_at` and
    `verified_email` (a verification holds only for the address it proved), and
    `auth.OneTimeToken` is a new framework model: add it to the app's
    `AutoMigrate` and migrate before running this release, or registration
    and `gombit createsuperuser` fail. `gombit upgrade --dry-run` lists the
    steps.
  - **Breaking (api):** the framework now registers the verification routes,
    the `auth-verify-email` and `auth-resend-email-verification` operation
    IDs, and the `AuthVerifyEmailBody` / `AuthVerificationResult` schemas;
    an app that registers its own panics at startup.
  - `auth.NewService` and `auth.Mount` take options (`auth.WithMailer`,
    `auth.WithLogger`)
  ([#331](https://github.com/gombit-dev/gombit/issues/331)).

### Fixed

- A logout with a refresh token that has already rotated (a silent refresh
  in flight as the user signs out, or a client still holding the previous
  token) ends the session it rotated into, instead of answering `200` and
  revoking nothing while the session lived on until it expired.
  `auth.Service.RevokeRefresh` follows the token's successors to the
  session's current token, and takes the user's lock as rotation does, so a
  logout that races a refresh of the same token now ends the session either
  way (a limitation `docs/auth.md` listed). The `auth.logout` audit event
  names the session it ended, and records `"via":"rotated"` when an old
  token ended it. A rotated token past its own expiry ends nothing, as it
  refreshes nothing, and answers 200 like an unknown one. A token 1000 or
  more rotations behind its session's current token (a short access TTL
  gets there within the refresh TTL), or whose chain cannot be followed,
  answers 500 and ends nothing; revoke the session instead
  ([#466](https://github.com/gombit-dev/gombit/issues/466)).

- `config.Validate` and `auth.NewService` refuse an `Auth.BcryptCost`
  outside bcrypt's range (`config.CheckBcryptCost`): it must be `0` (bcrypt's default) or between 4
  and 31. A cost of 1 to 3 was accepted and silently hashed at bcrypt's
  default, 10, and a cost of 32 or more was accepted and then failed every
  registration and `createsuperuser` with `500` (and left the unknown-email
  login timing unequalised); now the app does not start until the cost is
  valid
  ([#465](https://github.com/gombit-dev/gombit/issues/465)).

- A Bearer request whose `Authorization` scheme is not spelled exactly
  `Bearer` (`bearer <token>`, `BEARER <token>`, as some clients, proxies and
  gateways send it) is authenticated instead of refused with `401` "missing
  bearer token": the scheme is case-insensitive, as RFC 9110 defines it
  ([#464](https://github.com/gombit-dev/gombit/issues/464)).

- `types.Date` keeps its calendar day whatever time zone the database
  driver converts times to, except, with `parseTime=true`, a day a MySQL
  `loc` skipped whole (below). With a location west of UTC, a date was
  read back (SQLite `_loc`) or already stored (MySQL `loc`) as the day
  before, and every read-modify-write moved it one more day; with a MySQL
  `loc` whose offset from UTC on that date is not zero, an equality or
  `IN` condition comparing a date column with a `types.Date`
  (`Where("day = ?", d)`) found no row, and a range (`BETWEEN`, `>=`, `<`)
  was off by a day at its ends. GORM now binds a date as `YYYY-MM-DD` text
  on MySQL (SQLite and PostgreSQL keep the UTC midnight they have always
  stored), and `Scan` reads the day the driver meant. On MySQL with a
  `loc` whose offset from UTC on the compared date is not zero, a
  `types.Date` compared with a column that is not DATE (DATETIME,
  TIMESTAMP or text) is now the `YYYY-MM-DD` text, midnight, where it was
  UTC midnight converted to `loc`; for TIMESTAMP, MySQL reads it in the
  session's `time_zone`. Pass `d.Time()` to keep the old comparison. The
  admin's reads and edits of a date field had the same shift and are fixed
  with it. With `parseTime=true` (as the DSN `gombit new` writes) and a
  MySQL `loc` that skipped a whole calendar day, such as Pacific/Apia on
  2011-12-30, go-sql-driver/mysql returns that day as the same time as the
  day before, so it reads as the day before, as it did before this
  release, and saving a row read so stores the day before. It is stored
  right when written; with `parseTime=false` the driver returns the text,
  and that day reads back right. Dates already stored a day early stay as
  they are (see the upgrade notes); PostgreSQL was not affected
  ([#478](https://github.com/gombit-dev/gombit/issues/478)).

- `auth.EnsurePermission` and `auth.EnsureGroup` no longer fail with
  "duplicated key not allowed" when several callers ensure the same new
  permission or group at once (replicas booting together, concurrent
  requests): the callers that lose the insert race read the winner's row and
  return it, outside a transaction and inside one at READ COMMITTED or on
  MySQL, and a lost race no longer aborts the caller's transaction on
  PostgreSQL. Inside a PostgreSQL REPEATABLE READ or SERIALIZABLE
  transaction the winner's row is not visible, so a lost race still returns
  the unique violation (or a serialization failure) and the caller retries
  the transaction
  ([#463](https://github.com/gombit-dev/gombit/issues/463)).
- A refresh no longer fails with `500` "auth request failed" because
  another client's request for the same token disconnected. Concurrent
  refreshes of one token share a single rotation, which ran under the first
  request's context: when that client went away, every request waiting on
  the rotation got its `context canceled`. The shared rotation now runs
  detached from every caller's cancellation and deadline (its transaction
  bounded by its own 10-second timeout, and cancelled when the auth service
  closes), and every caller gets its one result. The trade: a rotation
  whose first client has gone still commits, so that client's retry with
  the old token is a plain `401` within `GOMBIT_AUTH_REFRESH_REUSE_GRACE`
  while the new session is live, and reuse after it, which revokes every
  session, and `auth.Service.RotateRefresh` no longer returns early when
  its context is done
  ([#462](https://github.com/gombit-dev/gombit/issues/462)).
- `gombit createsuperuser` (and `auth.Service.CreateSuperuser` /
  `Register`) refuses an email that is not a bare address (`admin`,
  `Root Admin <root@example.com>`, `a b c`): it created an admin that
  `POST /auth/login`, and so `/admin/`, could never sign in. It also
  refuses a password outside the policy a user's own password meets on
  register, change and reset (at least 8 characters, at most 72 bytes),
  a deliberate tightening: such an account could sign in, and a seed
  script that sets a shorter password now fails. The rules are
  `auth.CheckNewAccount` (`auth.ErrInvalidEmail`, an
  `auth.PasswordPolicyError`), which the command checks before it opens
  the database. **Breaking** for a caller relying on short passwords
  ([#461](https://github.com/gombit-dev/gombit/issues/461)).
- A database failure while a login looks the user up, or while the auth gate
  (Bearer or cookie, every protected route and the admin) loads the access
  token's user or session, is a `500` (`internal`), no longer the `401` of
  wrong credentials or a dead token, which told users their password was
  wrong, recorded failed logins, read as a dead session, and stayed out of
  5xx alerting. Only a missing row is a `401`, and the session stays valid
  through the outage (the SPAs this repo ships still drop it on any failed
  refresh or `/me`: the scaffold's refresh is #580; its and the admin's
  `/me` redirect and the admin's refresh are not tracked yet).
  `auth.ErrInvalidCredentials` and `auth.ErrInvalidAccessToken` are
  exported, so an app's own login or gate on `Authenticate` / `ParseAccess`
  can tell them from a server failure
  ([#460](https://github.com/gombit-dev/gombit/issues/460)).
- Two tabs refreshing the same refresh token a network round trip apart no
  longer sign the user out of every session. A refresh with a token rotated
  less than `GOMBIT_AUTH_REFRESH_REUSE_GRACE` (`Config.Auth.RefreshReuseGrace`,
  30 seconds by default; `0` keeps the strict rule) ago, whose successor is
  still live, is a lost race, not reuse: a plain 401 that issues no tokens,
  revokes nothing and, in cookie mode, keeps the session cookies the winning
  tab was just sent; it is audited as `auth.refresh.reuse_within_grace`,
  naming the successor's session. The #127 fix covered only
  refreshes overlapping inside one process. Presenting a rotated token after
  the grace, or one whose successor was rotated again, still revokes all of
  the user's sessions
  ([#459](https://github.com/gombit-dev/gombit/issues/459)).
- The admin finds a `uuid.UUID`-keyed row by a UUID spelled in upper case:
  the detail, update and delete paths and the `uuid` filters
  (`?id=3F2B8C1A-…`) returned 404 or an empty list on SQLite and PostgreSQL,
  whose `char(36)` uuid columns compare text byte for byte. A value for a
  `uuid.UUID` field (key, field, belongs_to or many-to-many key) is now read
  as `uuid.Parse` reads it, braced, `urn:uuid:` and unhyphenated forms
  included, and used in its canonical lower case, as the generated list
  handlers already did. A Go `string` field declared `uuid` keeps the
  spelling sent, as written and as compared, so a PATCH that sends such a key
  in another spelling than the stored one is now refused as a key change
  (422), where it was ignored
  ([#457](https://github.com/gombit-dev/gombit/issues/457)).
- A NOT NULL violation, or any other database error, whose message names a
  column, table or constraint holding `unique` or `duplicate` (`unique_code`,
  `duplicate_of`) is no longer reported as `409 conflict` "resource already
  exists": creating the first row of a table without its `unique_code` is
  the `422` "missing a required value" it is. `database.IsUniqueViolation`,
  `IsForeignKeyViolation` and `IsNotNullViolation` classify a driver error by
  its code (PostgreSQL SQLSTATE, MySQL error number, SQLite extended result
  code) and fall back to the fixed wording of gorm's sentinels and the
  drivers' messages, never a bare word, only for an error that carries no
  driver error. MySQL's 1364 (an INSERT omitting a NOT NULL column with no
  default) is a `422` like 1048, where it was a `500`, and 1761/1762 (an `ON
  UPDATE CASCADE` that would duplicate a child's key) stay a `409`. Untranslated
  constraint codes (MySQL 1586, 1216, 1217, SQLite's `ON DELETE RESTRICT`
  refusal) are no longer logged as query failures
  ([#456](https://github.com/gombit-dev/gombit/issues/456)).
- Every list query has a deterministic order, so paging through a list no
  longer shows a row twice or skips one on PostgreSQL and MySQL, which give
  no order without `ORDER BY` and none among rows with equal sort keys. The
  admin list orders by the primary key by default, where it had no `ORDER
  BY` at all, and the admin and generated list endpoints both end a
  requested `?ordering=` on the primary key, in the requested direction, as
  the tiebreaker (`database.Ordering` appends its `fallback`). Generated list
  handlers name the model's primary-key column rather than a literal `id`,
  so the list of a model whose `gorm:"primaryKey"` field is, say, `Code`
  is no longer a 500; run `gombit generate` to regenerate them
  ([#455](https://github.com/gombit-dev/gombit/issues/455)).
- An inbound `X-Request-Id` longer than 128 bytes
  (`contract.MaxRequestIDLength`), or holding a space or a control
  character, is replaced by a generated ID instead of being echoed, logged
  and stored as sent: every consumer (the response header, the logs, error
  envelopes, the audit trail) carries the same, whole ID
  ([#337](https://github.com/gombit-dev/gombit/issues/337)).
- Bearer-mode session revocation errors now include the
  `WWW-Authenticate: Bearer realm="api"` challenge when the authenticated
  session ends between the request gate and the handler. Cookie-mode 401
  responses remain unchanged ([#604](https://github.com/gombit-dev/gombit/issues/604)).
- The OpenAPI contract for `POST /auth/verify-email/resend` now declares its
  429 response and integer `Retry-After` header, matching the response already
  sent at runtime ([#611](https://github.com/gombit-dev/gombit/issues/611)).
- `gombit make resource` refuses a name whose generated operation IDs the
  framework already registers, instead of scaffolding an app that builds and
  then panics at boot on Huma's duplicate operation ID: `gombit make resource
  Me` generated `get-me`, which auth registers in both modes. The check runs
  while the resource is planned, so nothing is written
  ([#579](https://github.com/gombit-dev/gombit/issues/579)).
- Saving the admin edit form no longer rewrites fields the operator did not
  touch: it sent every field back, so each save truncated a datetime to the
  minute (`12:30:45.123456` became `12:30:00`) and an integer past 2^53 to
  its rounded neighbor. The form now PATCHes only the fields that changed,
  plus the model's optimistic-lock version as loaded (the admin meta names it
  in a new `version` key), so a concurrent edit is still a 409; it sends an
  integer past 2^53 as a string
  ([#454](https://github.com/gombit-dev/gombit/issues/454)).
- Admin writes refuse an integer the field's Go type cannot hold with a 422
  on that field. `300` into an `int8` was stored as `44`, `3000000000` into
  an `int32` wrapped, and `-5` into a `uint` was stored as a value the list
  endpoint could not read back, a `500` for everyone until the row was fixed
  by hand. A JSON number from 2^53 on (or `1e30`), which has lost digits by
  the time it is decoded, is refused too: send a large integer as a string.
  One equal to the stored value rounded the same way (the admin UI sending
  the field back, an integer field or a belongs_to key alike) keeps the
  stored value ([#448](https://github.com/gombit-dev/gombit/issues/448)).
- The generated TypeScript client's `unwrap()` resolves the success value
  `openapi-fetch` parsed instead of throwing `ContractError` with code
  `empty_response` when that value is `undefined`. A Huma handler whose output
  struct has no `Body` answers `204`, and every bodyless success — `204`, a
  `HEAD`, a zero-length `2xx` — reaches the wrapper as `data: undefined`, so a
  delete or an action endpoint looked like a failure to the caller and the UI.
  `unwrap` no longer reads the status to second-guess the client: a 2xx
  resolves its `data`, `undefined` included, and a non-2xx, or a result
  carrying an `error`, still throws the D10 `ContractError`. The generated
  signature moves with the behavior — `unwrap<T>` is now
  `Promise<T | undefined>` — so a caller reads a field of the success value
  only after narrowing the `undefined` a bodyless response resolves, the way
  the scaffolded pages and resource forms do
  ([#505](https://github.com/gombit-dev/gombit/issues/505)).
- An already-rotated refresh token that has expired is now a 401 that leaves
  the user's other sessions alone. Presenting a rotated token again still
  revokes all of them while it is unexpired, so a stolen token is detected
  only within its lifetime
  ([#458](https://github.com/gombit-dev/gombit/issues/458)).
- In cookie mode, a `POST /auth/refresh` rejected with a 401 clears the
  `gombit_access` and `gombit_refresh` cookies, as logout does, instead of
  leaving the browser to send a dead refresh cookie until its Max-Age. A 5xx
  leaves them, and so does a refresh of a token that another rotation already
  replaced (one that lost the race to a rotation of the same token on another
  instance, or whose token expired with a successor), since that rotation's
  response sets the session's new cookies
  ([#458](https://github.com/gombit-dev/gombit/issues/458)).
- In cookie mode, `POST /auth/refresh` loads the session user inside the
  rotation's own transaction instead of in a separate read afterwards. A
  failure loading the user now rolls the rotation back with it, rather than
  surfacing as a 500 after the rotation already committed: the browser's
  refresh cookie stays valid for the retry, which no longer reads as reuse
  and revokes every session of the user
  ([#606](https://github.com/gombit-dev/gombit/issues/606)).
- `gombit jobs inspect` re-encoded the payload it prints through `any`, so every
  number went through `float64` and an id above 2^53 — a snowflake, an int64
  primary key, exactly the value an operator reads out of that block to go and
  find the row — printed as a neighbouring value the job never carried; object
  keys came back sorted rather than in the order the handler wrote them, and a
  number the producer wrote non-canonically (`1e3`) came back as `1000`, while
  `inspect --json` beside it kept the id and the key order. `indentJSON` now
  lays the stored bytes out with `json.Indent`, which moves only the whitespace
  between the JSON tokens. String contents are unchanged either way: `Registry`
  and `Envelope.Marshal` encode with `json.Marshal`, which escapes `<`, `>` and
  `&` as `\u003c`, `\u003e` and `\u0026` before the job reaches the queue, so
  `inspect` shows those escapes as the bytes at rest and did so before this fix
  too
  ([#497](https://github.com/gombit-dev/gombit/issues/497)).
- A 422 keys a missing property by that property's own path instead of by the
  object that lacks it (`address.city`, `lines[1].sku`, `body[1].sku` for a
  top-level array body, `query.filter.kind` for a deepObject query param), the
  shape every other nested error already has. Huma reports the property only in
  the message, so the key was that object and it carried every property the
  object was missing, which a form cannot put on the right input: the
  scaffold's `applyContractErrors` passes these keys straight to React Hook
  Form as field paths. The dependent-required message (`expected property zip
  to be present when city is present`) keys the same way
  ([#503](https://github.com/gombit-dev/gombit/issues/503)).
- **Breaking (.env parsing):** A trailing comment is no longer part of a
  `.env` value. The grammar had no comment rule at all, so
  `GOMBIT_LOG_LEVEL="debug" # local` set the level to `"debug" # local` —
  quotes kept, so an invalid level — and `KEY=abc # note` stored the note
  inside the value. A `#` with whitespace before it now starts a comment
  outside quotes, so those two read as `debug` and `abc`; a `#` with none
  before it stays in the value, so `COLOR=#fff` is still `#fff` and a
  `#`-prefixed `GOMBIT_JWT_SECRET` is not lost. Quote a value that really
  contains ` #`. A UTF-8 byte order mark, which only the start of a file can
  carry, no longer hides the first key (`\ufeffGOMBIT_JWT_SECRET` matches no
  variable). And a `.env` that exists but cannot be read now fails
  `config.Load` and `config.LoadFromDir` instead of silently contributing
  nothing, which could boot an app with auth unmounted. `export KEY=v` still
  assigns a key literally named `export KEY`: that literal grammar is what
  `config.DotEnvKeys` reports to the upgrade analysis, so matching `sh` there
  is a separate decision
  ([#507](https://github.com/gombit-dev/gombit/issues/507)).
- `gombit version` and `gombit new` from a scaffolded app's own `cmd/gombit`
  report the framework it was built against, not the application. The version
  logic read `debug.BuildInfo.Main` unconditionally, which is the framework in
  its own binary but the *app* in a generated one: an app built from a checkout
  printed `dev` while its `go.mod` required
  `github.com/gombit-dev/gombit v0.6.0`, an app tagged `v1.4.5` printed
  `v1.4.5` and `gombit new` from that binary pinned the framework to that
  release — and an app's own pseudo-version pinned it silently, since one is a
  valid module version. A `v2` or later app tag printed the app's version too,
  but never pinned it: `ResolveFrameworkVersion` refuses a major the
  framework's module path could not carry, so `gombit new` warned and wrote
  `v0.0.0`, as it did for a checkout. When the main
  module is not `github.com/gombit-dev/gombit`, the framework's entry in
  `BuildInfo.Deps` is used instead. A replace by a local checkout or by a fork
  names no framework release, so those still report `dev` — the same rule
  `internal/frameworkmod` applies to a `go.mod`, read from build info. An app
  binary also stops printing `commit` and `built`: those settings are recorded
  for the main module, so they would name the app's repository beside a Gombit
  release ([#512](https://github.com/gombit-dev/gombit/issues/512)).
- `GOMBIT_API_PREFIX=/svc/` no longer advertises routes that answer 404.
  `config.Load` now puts the prefix in one canonical form, dropping a trailing
  `/`: generated resources and the OpenAPI document concatenate it with a route
  while Gin builds its route with `path.Join`, so a prefix of `/svc/` served
  `/svc/widgets` but listed `/svc//widgets` in the document, and every client
  built from that document asked for a URL that 404s. `Validate` applies the
  same rule to every prefix, however it was set, and rejects one that is not
  already canonical rather than start an app whose document no route answers:
  one with no canonical form at all (`api`, `/` alone, an empty segment such as
  `/svc//api`, a `.` or `..` segment, which Gin collapses into a prefix no route
  is registered under, or a character the document and the routes cannot agree
  on — `%`, `?`, `#` or a control character, which make the advertised path one
  no client can send as it is written; Gin's `:` and `{name}` parameters and its
  `*` catch-all, which answer paths the document never lists (a `*` or `\` in
  mid-path panics at registration); a space with the other US-ASCII
  characters RFC 3986 keeps out of a URI, refused by policy (RFC 3986 excludes
  non-ASCII too, but that is admitted as an RFC 3987 IRI path character and
  sent percent-encoded); and bytes that are not valid UTF-8,
  which Gin registers as written while `encoding/json` writes the document with
  `U+FFFD` in their place), or one `Load` would have rewritten,
  such as a `/svc/` set on a `Config.API.Prefix` in code. Every prefix a route
  could already be built from still starts an app: the sub-delimiters `! $ & '
  ( ) + , ; =`, `@`, and non-ASCII that decodes as UTF-8, so `/api/v1+beta`,
  `/@acme/api`, `/api;v=1`
  and `/café` are accepted
  ([#501](https://github.com/gombit-dev/gombit/issues/501)).

- `gombit db reset` on SQLite drops every user table and view, including one
  whose name starts with `sqlite` but not `sqlite_` (`sqlitex_cache`,
  `sqlite3_import`): the filter's `_` was a `LIKE` wildcard, so such tables
  survived and the re-applied migrations failed on them. Only SQLite's
  reserved `sqlite_` objects are kept
  ([#491](https://github.com/gombit-dev/gombit/issues/491)).
- `gombit new --module` refuses a module path Go does not accept
  (`golang.org/x/mod/module.CheckPath`) before writing anything, instead of
  scaffolding an app that cannot build
  ([#515](https://github.com/gombit-dev/gombit/issues/515)).
- `gombit new` with stdin from `/dev/null` (or another non-terminal character
  device) is non-interactive: without a project name it fails with the
  documented error instead of prompting
  ([#516](https://github.com/gombit-dev/gombit/issues/516)).

### Changed

- The framework requires **Go 1.26.9** (`go 1.26.9` in `go.mod`, up from
  `go 1.26.0`), and `gombit new` pins it in a new app's `go.mod`. An app that
  moves to this release gets its `go` line raised by `go get` or `go mod
  tidy`: with the default `GOTOOLCHAIN=auto` the go command downloads the
  toolchain, and with `GOTOOLCHAIN=local` (or in a build image) Go 1.26.9 or
  later must be installed first. The benchmark Docker images build with Go
  1.26.9 ([#602](https://github.com/gombit-dev/gombit/pull/602)).

- The framework requires newer dependencies; Go's minimal version selection
  moves an app's build to them with the framework upgrade:
  `github.com/mattn/go-sqlite3` v1.14.53, `github.com/redis/go-redis/v9`
  v9.23.0 and `ariga.io/atlas` v1.3.0 (the migration library, not the `atlas`
  CLI); the AWS SDK for Go v2 (the S3 storage driver) at
  `github.com/aws/aws-sdk-go-v2` v1.47.8, `/credentials` v1.20.16,
  `/service/s3` v1.114.6 and `github.com/aws/smithy-go` v1.28.8;
  `github.com/danielgtaylor/huma/v2` v2.40.0, `github.com/pb33f/libopenapi`
  v0.42.4 and `github.com/pb33f/libopenapi-validator` v0.16.1; OpenTelemetry
  for Go v1.47.0; and `golang.org/x/crypto` v0.58.0, `mod` v0.42.0, `net`
  v0.62.0, `sys` v0.50.0, `term` v0.47.0 and `tools` v0.52.0
  ([#537](https://github.com/gombit-dev/gombit/pull/537),
  [#572](https://github.com/gombit-dev/gombit/pull/572),
  [#573](https://github.com/gombit-dev/gombit/pull/573),
  [#589](https://github.com/gombit-dev/gombit/pull/589),
  [#607](https://github.com/gombit-dev/gombit/pull/607),
  [#621](https://github.com/gombit-dev/gombit/pull/621),
  [#622](https://github.com/gombit-dev/gombit/pull/622),
  [#624](https://github.com/gombit-dev/gombit/pull/624),
  [#625](https://github.com/gombit-dev/gombit/pull/625),
  [#641](https://github.com/gombit-dev/gombit/pull/641),
  [#642](https://github.com/gombit-dev/gombit/pull/642),
  [#643](https://github.com/gombit-dev/gombit/pull/643),
  [#644](https://github.com/gombit-dev/gombit/pull/644),
  [#645](https://github.com/gombit-dev/gombit/pull/645),
  [#649](https://github.com/gombit-dev/gombit/pull/649),
  [#655](https://github.com/gombit-dev/gombit/pull/655),
  [#656](https://github.com/gombit-dev/gombit/pull/656),
  [#657](https://github.com/gombit-dev/gombit/pull/657),
  [#658](https://github.com/gombit-dev/gombit/pull/658)).

## [0.8.0] — 2026-10-18

### Added

- The upgrade baseline (UPGRADE-1). It provides:
  - `upgrade.Detect`, which reads an app's framework version from `go.mod`,
    offline (a `replace` by the framework module is followed; a local
    checkout, a fork, or an applying `go.work`, which is the go command's
    answer, claim no version) and its scaffold version from `gombit.yaml`;
  - a versioned `gombit:` block (`metadata: 1`, `scaffold: 1`) that `gombit
    new` now writes to `gombit.yaml`; a newer metadata format or scaffold
    version is refused;
  - scaffold version 0 for apps generated before the block existed, which
    `gombit upgrade baseline --write` records without touching anything
    else (checked: every other value must decode the same), through a synced
    temp file renamed into place: never seen half-written on Unix and NTFS,
    and on Unix synced to disk, directory included, before it returns (if
    that sync fails, the command prints the recorded baseline and fails);
  - `gombit upgrade baseline [--dir] [--json] [--write]`, and
    [docs/upgrade.md](docs/upgrade.md)
    ([#341](https://github.com/gombit-dev/gombit/issues/341)).
- The compatibility manifest (UPGRADE-2). It provides:
  - `upgrade/manifest.yaml`, built into `gombit`, which lists every release
    from v0.6.1 and its upgrade-relevant changes. Each change is classified
    `manual`, `automatic` (it names an action that carries its
    implementation, `upgrade.LookupAction`) or
    `informational`, can be marked `breaking`, and names its area. The
    manifest is validated strictly.
  - `upgrade.LoadManifest`, `Manifest.Path`, `Manifest.PathFrom` (from an
    app's baseline: refuses a workspace, a local checkout or a fork), and
    `Classify`. A version the manifest does not list fails with
    `ErrNoUpgradePath` and the reason (older than its first release, newer
    than the CLI, a pseudo-version or unlisted pre-release, a release missing
    from it, a downgrade); it never guesses.
  - `gombit upgrade notes [--release | --from [--to]] [--json]`.
  - Upgrade notes rendered from the manifest:
    [docs/upgrade-notes.md](docs/upgrade-notes.md), checked for drift, and
    the top of each GitHub release body. The release workflow fails before
    publishing a stable release the manifest is not closed at (unlisted, not
    its newest release, or changes left under `unreleased`), and a test
    checks every issue the changelog's Unreleased section links against the
    manifest ([docs/releasing.md](docs/releasing.md))
    ([#342](https://github.com/gombit-dev/gombit/issues/342)).
- `gombit upgrade --dry-run [--to vX.Y.Z] [--dir] [--json]` (UPGRADE-3) plans
  upgrading an application to a framework release, from its baseline and the
  compatibility manifest, and writes nothing: the current and target
  versions, every go.mod directive that must change for the upgraded build
  to be the target release (the require, and each replace that would decide
  that build, active today or dormant, resolved at the target), the automatic
  changes the app needs (an action can report it is not needed), every
  manual action with what to do, the breaking changes the app faces and the
  informational ones. A version the manifest does not
  list, a downgrade, or a baseline that names no framework release fails
  with the reason. It never prompts, so it runs in CI. `upgrade.PlanUpgrade`
  is the API; `upgrade.Action` gains a read-only `Check`
  ([#343](https://github.com/gombit-dev/gombit/issues/343)).
- `gombit upgrade --to vX.Y.Z` (UPGRADE-4) applies an upgrade's dependency
  changes with the go command: it edits the framework replaces the plan
  names (`go mod edit -dropreplace` / `-replace`), then runs `go get
  github.com/gombit-dev/gombit@vX.Y.Z`, and prints every command with the
  `go.mod` and `go.sum` lines it changed. A go command that fails is
  reported with its full output, and a result that does not build the
  target is refused; either way `go.mod` and `go.sum` are restored. The
  plan's automatic and manual changes are reported as still to do.
  `--to` is required to apply; `upgrade.ApplyDependencies` is the API
  ([#344](https://github.com/gombit-dev/gombit/issues/344)).
- `gombit upgrade check [--dir] [--json]` (UPGRADE-5) reports every use, in
  the application, of a framework API whose doc comment has a `Deprecated:`
  paragraph (the Go convention), whether a package, a function, a method, a
  type, a constant, a variable, a struct field (named or embedded) or an
  interface method: file, line and column, the symbol, and what to use
  instead. Uses are resolved from type information (`go/packages`,
  `go/types`), every package, test and dependency type-checked from source
  as one graph, so a use and the framework declaration it uses are one
  object; every framework package in the graph is read, also one reached
  only through another dependency, and an import of a deprecated package
  and an element of an unkeyed struct literal count too. A matching name, a
  comment or a string is never reported; an app that does not type-check,
  or a framework object outside the loaded graph, is an error, never a
  clean result. It exits 1
  when there is any use.
  `upgrade.ScanDeprecated` is the API, and a test requires every
  `Deprecated:` paragraph in the framework to name its replacement. The
  framework now requires `golang.org/x/tools` directly
  ([#345](https://github.com/gombit-dev/gombit/issues/345)).
- `gombit upgrade fix` (UPGRADE-6) runs the framework's codemods:
  rewrites of an application's uses of framework APIs, for changes with a
  mechanical replacement (a rename, a move, a reshaped call). Uses are
  found from type information, as `gombit upgrade check` finds them, and
  rewritten in the syntax tree, never as text. Imports are added and
  dropped as needed, and files are printed gofmt-formatted with their line
  endings kept. The codemods run in passes on their own output (one may
  rewrite another's) until a pass changes nothing, and that pass
  type-checks the result, so a proposed rewrite compiles and running it
  twice changes nothing
  ([#346](https://github.com/gombit-dev/gombit/issues/346)).
  - By default it writes nothing: it prints a unified diff for `git apply`.
    `--patch FILE` saves it to a file instead, and `--write` rewrites the
    files atomically. It writes nothing when a file no longer holds the
    exact bytes the codemods parsed.
  - A use it cannot rewrite safely is left unchanged and listed with the
    reason, and the command exits 1.
  - `upgrade.RunCodemods` and `upgrade.Codemod` are the API. An automatic
    manifest change applies a codemod as the action `codemod:<id>`. Its
    check counts build-excluded files that mention the API, and applying
    it fails with `upgrade.ErrCodemodIncomplete` while any use or such
    file remains.
  - No codemods ship yet: the only deprecated API,
    `database.KeepStoredZeros`, has no mechanical replacement.
- `gombit upgrade config [--from] [--to] [--write] [--json]` (UPGRADE-7)
  reports what an upgrade's configuration changes mean for the
  application. It covers each variable the releases on the path rename,
  remove, re-default, newly require, or newly refuse values of, by
  category (renamed, default changed, action required, security review),
  with the environment files that set it and what to do. It exits 1 while
  any needs action or review, and `gombit upgrade --dry-run` shows the
  same section
  ([#347](https://github.com/gombit-dev/gombit/issues/347)).
  - It never prints a value from the app's `.env` files: from a file that
    is not a template, only the names it sets are read.
  - Every rename and removal is reported even when no file sets the
    variable.
  - `--write` upgrades `.env.example` and the other templates (renames,
    removed variables commented out, each with a note). The files are
    written atomically and idempotently, and `.env` is never written.
  - Manual manifest changes list their configuration variables (`config:`
    entries; `added` introduces a new variable a later entry requires). A
    default change counts as overridden only where a file gombit loads
    proves it: `.env`, for local development runs. Templates
    and other `.env.*` files are mentions, and nothing proves test or
    production.
  - `config.Variables()` catalogs every variable with its secrecy and
    defaults. A snapshot of it as of a release fails a test on any
    removal, default move or declassification since then that the
    manifest does not declare, and on any declaration that is no real
    transition.
  - `trusted-proxies-trust-all` (v0.7.0) now declares its
    `GOMBIT_HTTP_TRUSTED_PROXIES` refusal.
- `gombit upgrade contract [--url] [--write] [--json]` (UPGRADE-8) reports
  which generated contract artifacts are stale after an upgrade, each by
  the check the existing drift gates make:
  - the resource `*.gen.go`, as `gombit generate --check` renders them
    with the app's framework version;
  - the committed `openapi.json`, against the running app's (`--url`);
  - the TypeScript client, as `gombit client check` compares it.

  While the resource files are not current, the checks against the running
  app's document are unchecked (rebuild and rerun). `--write` regenerates
  the stale ones with the same generation, writing generator-owned files
  only (never `hooks.go`, nor a client-directory file gombit did not
  generate). It exits 1 while anything is stale; `--strict` also fails on
  an artifact it could not check, for a CI gate. `gombit upgrade --dry-run`
  now points to it after the dependency change. `contractcheck.Check`,
  `generate.Stale`, `generate.Update`, `client.ClientDrift` and
  `client.SpecEqual` are the API
  ([#348](https://github.com/gombit-dev/gombit/issues/348)).
- Framework-schema upgrade planning (UPGRADE-9). `gombit upgrade --dry-run`
  lists the framework-owned tables (the auth tables, `storage_claims`) the
  releases on the path add, alter or remove, and the migration steps the
  app needs for them, from its model registry: add a new framework model,
  review with `gombit db plan`, generate with `gombit db makemigrations`,
  apply with `gombit db migrate`. A table the app does not have, or one an
  optional feature adds, needs nothing. `gombit upgrade --to` never runs a
  migration: it says the upgrade is not complete until the steps are done
  (`migration_required` in `--json`). Manifest changes list the tables
  (`schema:` entries; `object-storage`, v0.7.0, now declares
  `storage_claims`), and a snapshot of the framework's tables as of a
  release fails a test on any table added, changed or removed since then
  that the manifest does not declare. `upgrade.AnalyzeSchema` and
  `upgrade.FrameworkModels` are the API
  ([#349](https://github.com/gombit-dev/gombit/issues/349)).
- The compatibility and deprecation policy (UPGRADE-10,
  [docs/compatibility.md](docs/compatibility.md)). From v0.8.0 the upgrade
  tooling follows it rather than deciding per release:
  - **Bumps:** before 1.0, breaking changes only in minor releases; from
    1.0, only in majors.
  - **Security exception:** a breaking `security` change may ship in any
    release.
  - **Enforcement:** the release gate refuses a release smaller than its
    changes need (`upgrade.RequiredBump`, `Manifest.CheckPolicy`) and names
    the release it needs. A repository test holds every listed release to
    it, with recorded exceptions (v0.7.1), so a published release can be
    corrected truthfully.
  - **Deprecation window:** before 1.0, a deprecated API stays through the
    next minor; from 1.0, until the next major (`upgrade.RemovableFrom`).
    Every `Deprecated:` paragraph names its release ("since vX.Y.Z"), which
    declares the deprecation in the manifest (a change's new `deprecates`
    list), and `gombit upgrade check` shows when each API it reports may be
    removed (`since`, `removable_from` and `removable_from_major` in
    `--json`). The release gate refuses v1.0.0 right after a minor line
    that deprecates anything.
  - **Support:** every release stays in the manifest, and a codemod stays
    as long as the manifest change of its release names it
  ([#350](https://github.com/gombit-dev/gombit/issues/350)).
- [Session management](docs/auth.md#sessions) in both auth modes:
  `GET /auth/sessions` lists the user's active sessions with an opaque id,
  `last_refreshed_at`, `expires_at`, and a `current` flag;
  `DELETE /auth/sessions/{id}` revokes one; and
  `DELETE /auth/sessions?scope=others|all` revokes every other session or
  every session. Cookie mode clears the session cookies when a request ends
  its own session. `auth.Service` gains `ListSessions` (returning
  `[]auth.AuthSession`), `RevokeSession`, `RevokeAllSessions`, and
  `ErrSessionNotFound`. The operation IDs (`auth-list-sessions`, ...) and
  schema names (`AuthSession`, ...) carry an `auth` prefix, which leaves
  `Session` free for an application's own type and for
  `gombit make resource Session` (Huma panics at boot on a duplicate)
  ([#335](https://github.com/gombit-dev/gombit/issues/335)).

### Changed

- On Windows, `gombit make resource` replaces files with a POSIX-semantics
  rename (NTFS, Windows 10 1709 or later), so a file another program holds
  open with delete sharing no longer blocks it. On a volume that refuses that
  rename (FAT or exFAT, a network share or mapped drive, a `\\wsl$` path, or
  an older Windows) it keeps its previous behavior, a plain rename, and its
  rollback. `gombit upgrade baseline --write` is atomic or nothing: on such a
  volume it refuses before changing `gombit.yaml`
  ([#341](https://github.com/gombit-dev/gombit/issues/341)).
- `upgrade` is a framework command now, and `gombit make command` refuses
  it. An app that already registers its own `upgrade` command should rename
  it: the framework's is added first and Cobra resolves to it
  ([#341](https://github.com/gombit-dev/gombit/issues/341)).
- Presenting a refresh token that was revoked by logout or session
  revocation now returns 401 without revoking the user's other sessions.
  Only an already-rotated refresh token counts as reuse and revokes all of
  them, as before ([#335](https://github.com/gombit-dev/gombit/issues/335)).
- **Breaking (config):** with auth enabled, config validation refuses a
  `GOMBIT_JWT_REFRESH_TTL` shorter than `GOMBIT_JWT_ACCESS_TTL` (equal is
  fine), and `auth.NewService` refuses the same pair: an app configured that
  way no longer starts until it raises `GOMBIT_JWT_REFRESH_TTL` to at least
  `GOMBIT_JWT_ACCESS_TTL` or lowers the access TTL. The refresh token's
  lifetime is the session's, so the access token's `exp`, `expires_in` and
  access cookie never outlast the session. An access JWT also stops
  authenticating when its session expires, not only when it is revoked, so a
  token issued before the upgrade does not outlive a session that has dropped
  out of `GET /auth/sessions` and can no longer be revoked
  ([#335](https://github.com/gombit-dev/gombit/issues/335)).
- `make test-faults` gives every `go test` a per-binary `-timeout` that grows
  with `FAULT_COUNT`: 40 seconds a repetition, never under `go test`'s own
  10 minutes. Every repetition of a package runs in one test binary, so the
  weekly x100 soak is not cut off by that default. `FAULT_TIMEOUT`, in whole
  seconds (`5400`), sets it instead
  ([#335](https://github.com/gombit-dev/gombit/issues/335)).
- The framework requires newer AWS SDK for Go v2 modules (the S3 storage
  driver): `github.com/aws/aws-sdk-go-v2` v1.47.3,
  `github.com/aws/aws-sdk-go-v2/service/s3` v1.114.0 and
  `github.com/aws/smithy-go` v1.28.5. Minimal version selection moves an
  app's build to them with the framework upgrade
  ([#570](https://github.com/gombit-dev/gombit/pull/570),
  [#590](https://github.com/gombit-dev/gombit/pull/590)).

### Fixed

- `POST /auth/refresh` answers 500, not 401, when the database fails while
  the rotation locks the user's row (a deadlock, a lock timeout, a lost
  connection). Only a user that no longer exists is a 401, so a client can
  retry instead of treating the failure as a dead credential
  ([#335](https://github.com/gombit-dev/gombit/issues/335)).
- The refresh-token reuse cascade takes the user's row lock, like rotation,
  so it also revokes the token a concurrent rotation of another of the
  user's sessions issues. On PostgreSQL that token could survive the cascade
  ([#335](https://github.com/gombit-dev/gombit/issues/335)).
- `config.Load` and `config.LoadFromDir` read a `.env` file whole. A line
  longer than 64 KiB used to end the read silently, dropping every
  assignment after it; they now apply. The upgrade tooling reads `.env`
  files with the same traversal and grammar (`config.DotEnvKeys`).
- An admin relation field on a string key (a country code, a SKU) stores the
  value sent, byte for byte: anything numeric-looking was parsed as an integer
  and converted back as a rune, so `"123"` was stored as `"{"` and `"007"` as
  `"\a"`, and a filter on `"007"` found nothing. A belongs_to value is now
  coerced as its key column's type, on writes and filters, and the admin SPA
  sends relation ids as given instead of turning `"007"` into `7`, `"1e3"` into
  `1000`, or `"Infinity"` into a cleared key. A JSON number for a string key,
  and a uuid key in a non-canonical form (no hyphens, braces), are now a 422,
  as for a plain string or `uuid` field
  ([#452](https://github.com/gombit-dev/gombit/issues/452)).
- CI rebuilds the embedded admin SPA and fails when the committed
  `internal/adminui/dist` differs from a fresh build of `internal/adminui/src`.
  Nothing enforced the rebuild, so source changes (the #250 CSRF fix among
  them) were missing from released binaries for weeks. `dist/` was brought
  up to date by STORAGE-8 (released in v0.7.0) and matches its source; the
  release workflow refuses to tag a stale one too
  ([#451](https://github.com/gombit-dev/gombit/issues/451)).
- An admin `PATCH` writes only the columns the request (or a model hook)
  changed. It loaded the row and saved the whole snapshot back, so it reverted
  another request's change to a column it never mentioned, re-inserted a row
  deleted meanwhile (now a 404), and re-wrote `has_many` children, pulling a
  moved child back and recreating a deleted one (associations are no longer
  written). The response is the row as stored. `database.ScopeEdit` narrows
  any `Select("*")` update of the scoped row to its changed columns
  ([#450](https://github.com/gombit-dev/gombit/issues/450)).
- A float a write through a model sets to `+Inf`, `-Inf` or `NaN`, or beyond
  a `float32` field's range, is a 422 naming the field on every driver, the
  admin's writes included (`"Inf"`, `"NaN"`, a `float32` overflow). It was stored on PostgreSQL and SQLite and a 500 on
  MySQL, and a stored one broke every response holding the row, the admin's
  list page included, until it was repaired by hand. `database.Open`
  registers a `gombit:float` callback next to the time range check
  ([#449](https://github.com/gombit-dev/gombit/issues/449)).
- `gombit make resource` answers a field written `notes:text,searchable`
  with the spelling the grammar wants (`notes:text:searchable`: modifiers
  follow a second colon) instead of an unknown type `"text,searchable"`;
  commas inside a type's arguments (`enum(a,b)`, `decimal(10,2)`) are
  unaffected ([#446](https://github.com/gombit-dev/gombit/issues/446)).
- `gombit contract app` reports only a framework release, picking the
  `replace` the go command would. A `replace` of a version the app does not
  require no longer counts, and an exact-version `replace` wins over an
  every-version one in either order (a wildcard local replace plus an exact
  one used to fail as unresolved). A fork (`replace` by another module) is
  now unresolved, like a local path: its version used to be reported as the
  framework's, which is not a release a host can find. A `go.mod` the go
  command refuses (the framework required twice, conflicting replaces) is an
  error. It shares this reading of `go.mod` with `gombit upgrade baseline`,
  so for a `go.mod` the two report the same framework version
  ([#341](https://github.com/gombit-dev/gombit/issues/341)).
- Client values the database rejects were a 500 on PostgreSQL and MySQL and
  stored on SQLite: a NUL byte or invalid UTF-8 in a string (PostgreSQL),
  text over 65,535 bytes in a `text` column (MySQL), more characters than a
  `varchar(n)` holds (PostgreSQL and MySQL), and a NUL byte in a list filter
  or search term, or an id over `MaxInt64` on a generated `get` (PostgreSQL,
  from any unauthenticated GET). `database.Open` now registers a
  `gombit:text` callback, next to the time range check, that refuses each
  with a 422 naming the field on every driver, on every write path
  (`database.TextProblem`, `database.TextMaxBytes`); `FilterEq`, `Search`
  and the admin's filters and search refuse such terms with a 422, and a
  generated `get` and a newly scaffolded product handler answer such an id
  with a 404. `MapPersistError` and
  `MapLoadError` answer a remaining driver data exception (PostgreSQL 22001,
  22003, 22007, 22008, 22021, 22P05; MySQL 1264, 1265, 1292, 1366, 1406)
  with a 422 without fields instead of a 500 (`database.IsDataException`),
  and a uint filter over `MaxInt64` is a 422; a decimal over its precision
  is #440's. An edit of a loaded row is judged on what it changes:
  `database.StoredValues` records the row, and `database.ScopeEdit` scopes
  the update so text and a zero instant the row still stores, after the
  model's hooks, are not judged again (`database.KeepStoredZeros` is
  deprecated in its favour). **Behaviour change:** text a column cannot hold on every driver
  is now refused where it was stored: on SQLite; on PostgreSQL a `text`
  value over 65,535 bytes and an unsized primary-key, indexed, unique or
  defaulted string over 191 characters (MySQL's `varchar(191)`); on MySQL
  and SQLite a NUL byte. **Upgrading:** a row that already stores such text
  stays editable through the admin (its form included) and partial updates,
  but a generic
  `Save` of it is a 422 on that field until the value is cleaned up (see
  docs/database.md). `database.Search` takes a context and returns an error,
  like `FilterEq`, so run `gombit generate` to update an app's
  `handler.gen.go`; an app's own scaffolded `internal/product/handler.go`
  needs the 63-bit id parse by hand
  ([#444](https://github.com/gombit-dev/gombit/issues/444)).

## [0.7.1] — 2026-10-06

### Fixed

- Decimals are no longer silently changed on write. On SQLite, which stores a
  `decimal` column through float64, `99999999999999.9999` used to become
  `100000000000000`; PostgreSQL and MySQL rounded a value over the column's
  scale. Every create, upsert, and update now refuses, with a 422 naming the
  field, a value written to a decimal column (in any Go shape: decimal,
  string, number, pointer, named type, `sql.Null*`) that does not fit the
  column's `decimal(p,s)` as GORM emits it (MySQL's `DECIMAL(10,0)` when
  none is declared), that is not a decimal number, or on SQLite that has
  more than 15 digits (`database.SQLiteDecimalDigits`). An update that does
  not write a decimal column is not affected by the row's existing value. A
  decimal whose exponent is beyond ±1000 or that spells more than 1000 digits
  (`types.MaxDecimalDigits`, e.g. `"1e1000000000"` or `"0e1000000000"`) is
  refused when parsed, scanned, and before any write, instead of pinning a CPU
  while it is formatted. **Behavior change:** a decimal field whose column type
  is neither decimal nor text (`type:real`, `type:double precision`,
  `type:money`, `type:bigint`) now fails every write with an error; declare it
  `decimal(p,s)`. A string written to a text decimal column must be the
  canonical spelling (`"1.5"`, not `" 1.5 "` or `"1.50"`). A `types.Decimal`
  now refuses to load a stored value over 1000 digits (possible in an
  unbounded PostgreSQL `numeric`), and a non-finite float. The generated
  create handler now responds with the stored row, so its body is what a get
  returns; run `gombit generate` to pick that up in an existing app
  ([#440](https://github.com/gombit-dev/gombit/issues/440)).

- Unknown paths and recovered handler panics now answer with the D10 error
  envelope like every other framework error. A 404 used to be Gin's
  `text/plain` "404 page not found" (or an empty body under an embedded
  frontend), and a panic an empty 500 with no `Content-Type`, so JSON clients
  such as the generated TypeScript client failed to parse them and got no
  `request_id`. They are now `not_found` (404) and `internal` (500)
  ([#438](https://github.com/gombit-dev/gombit/issues/438)).

- `cache.WithJanitor` with a zero or negative interval no longer crashes the
  process. The value reached `time.NewTicker` inside the janitor goroutine,
  whose panic the caller could not recover; it now means no janitor, as if
  the option were omitted
  ([#436](https://github.com/gombit-dev/gombit/issues/436)).

- A list page so far out that its offset overflows is empty. `contract.PageOffset`
  computed `(page - 1) * per_page` unchecked, so `?page=9223372036854775807`
  wrapped to a negative offset, which GORM ignores, and returned the first
  page's rows under that page number on every generated list endpoint and the
  admin data plane. The offset now saturates at `math.MaxInt`, which selects
  nothing on SQLite, PostgreSQL and MySQL
  ([#441](https://github.com/gombit-dev/gombit/issues/441)).

- Database logging goes through the app's logger instead of GORM's default
  one, which wrote to stdout in its own coloured format, ignored
  `GOMBIT_LOG_SINK` / `GOMBIT_LOG_LEVEL`, logged every failed statement with
  its parameter values inlined (a duplicate registration printed the user's
  bcrypt hash and email), and reported every not-found lookup as an error.
  Statements, not-found lookups and the failures the API answers with a 4xx
  (identified by the driver's error code, never by text) are logged at
  `debug`, slow statements at `warn`, and every other failure at `error`; the
  logged SQL keeps its placeholders and never carries parameter values,
  `Scan` included (`database.Open` sets GORM's process-wide
  `logger.RecorderParamsFilter`). `database.Open` without an app installs a quiet stderr logger with
  the same guarantee; a GORM logger the app sets on its database is kept. New:
  `database.NewLogger`, `database.SlowQueryThreshold` and
  `(*database.DB).ReplaceDefaultLogger`
  ([#439](https://github.com/gombit-dev/gombit/issues/439)).

- The in-memory cache's `Increment` refuses to overflow, as Redis `INCRBY`
  does: incrementing past `math.MaxInt64` (or below `math.MinInt64`) returns
  an "increment or decrement would overflow" error and leaves the value as it
  was. It used to wrap silently, so a counter that reached the top flipped to
  a huge negative number under the memory driver and failed under Redis.
  A stored `nil` is now refused as not an integer too, as Redis refuses it,
  instead of being overwritten with the delta
  ([#437](https://github.com/gombit-dev/gombit/issues/437)).

- Every database write refuses a timestamp or date no supported driver can
  store and return, with a 422 on that field. Any RFC 3339 timestamp was
  accepted: Postgres stored `0000-01-01T00:00:00Z` as 1 BC, after which the
  row's endpoint and every list page holding it could no longer be read, and
  MySQL refused it with a 500. `database.Open` now registers a
  `gombit:timerange` callback, next to the `Validate` hook, that checks every
  `time.Time`, `sql.NullTime` and `types.Date` value a create or update writes
  (`Create`, `Save`, `Updates`, `Update`, `UpdateColumns`, upsert
  `DO UPDATE` literals, honouring `Select`/`Omit`) against
  `1000-01-02T00:00:00Z`..`9999-12-30T23:59:59Z` (a day's margin for the time
  zone a value is read into) and `1000-01-01`..`9999-12-31`
  (`types.TimeBounds`, `types.DateBounds`, `types.TimeWithin`,
  `types.DateWithin`). It covers the generated API, the admin data plane and
  custom code alike, with no regeneration, and adds no allocation to an
  ordinary write. **Behaviour change:** a zero `time.Time` a write sets (a
  non-pointer field left unset on create, a zero in a map, `Update` or a
  `Select` naming the column) is now a 422 on every driver; it was stored on
  SQLite/PostgreSQL and a 500 on MySQL. Use a pointer for an optional time.
  `Save` of a struct with an unset `CreatedAt` or defaulted column leaves
  that column out of its update (the row's value stays; the insert fallback
  fills it). Rows that already store the zero instant stay editable through
  `Update`, a partial `Updates` and the admin, which keeps a stored zero in
  any column a PATCH leaves as stored unless a hook repairs it
  (`database.StoredValues`, `database.ScopeEdit`); a generic
  `Save` of one is a 422 until the column is cleaned up
  (see docs/database.md). A string no Go time parses (`'infinity'`) is refused too
  ([#443](https://github.com/gombit-dev/gombit/issues/443)).

- A response that cannot be encoded as JSON is answered with HTTP 500 and the
  D10 `internal` envelope (with the request ID), and logged through the app's
  logger. Huma decided the status before encoding, so a stored time outside
  years 0..9999 or a float holding NaN/±Inf produced HTTP 200, a JSON content
  type, and the plain-text body "error marshaling response", on the row's own
  endpoint and every list page containing it. `encoding/json` writes nothing
  until it has encoded the whole body, so Gombit's JSON format
  (`contract.JSONFormat`) now answers such a failure itself while Gin still
  holds the status, instead of handing it back to Huma. Outside
  `framework.New`, `contract.HumaConfigFor` logs the failure through `slog`; a
  writer on which the status cannot be confirmed to change gets the error back
  to Huma as before ([#442](https://github.com/gombit-dev/gombit/issues/442)).
## [0.7.0] — 2026-10-04

### Added

- `storage`, the object storage contract (STORAGE-1). It provides:
  - a driver-neutral `storage.Storage` with `Put`, `Open`, `Stat`, `Delete`
    and `URL`, streaming through `io.Reader`/`io.ReadCloser`;
  - atomic writes: a failed or canceled `Put` leaves the key as it was;
  - idempotent deletes;
  - one portable key rule (`ValidateKey`), which rejects `.`/`..` segments,
    segments ending in `.` or a space, a leading `/`, backslashes and
    control characters;
  - an optional exact `Size` (`KnownSize`, `SizeFromContentLength`);
  - `PublicURL` / `SignedURL` (a signed URL needs a positive lifetime);
  - classified errors (`ErrNotFound`, `ErrInvalidKey`, `ErrInvalidOptions`,
    `ErrSizeMismatch`, `ErrUnsupported`, `ErrUnavailable`), which `MapError`
    turns into D10 responses;
  - `storage/storagetest`, the conformance suite every driver must pass.

  ([#323](https://github.com/gombit-dev/gombit/issues/323)).

- Storage drivers and `app.Storage()` (STORAGE-2):
  - `storage/local` streams files to disk under `GOMBIT_STORAGE_LOCAL_ROOT`
    (default `./storage`, created on the first write, gitignored in new
    apps). Objects are stored by the SHA-256 of their key, so every key is
    its own file on any filesystem and none can escape the root. Writes go
    to a temporary file that is renamed into place, so they are atomic,
    and an open reader keeps its version across a replace or delete, on
    Windows too. The root is created on the first write, in a parent
    directory that must exist. Temporary files a crashed process left are
    removed once its lock on them is gone.
  - `storage/memory` is the test driver.
  - `GOMBIT_STORAGE_DRIVER` selects the driver (`local` by default, or
    `memory`), and `framework.WithStorage` attaches your own.
  - `examples/storage` shows upload, download and delete handlers
    ([#324](https://github.com/gombit-dev/gombit/issues/324)).

- The S3-compatible storage driver, `storage/s3` (STORAGE-3), for AWS S3,
  Cloudflare R2, MinIO and others:
  - configured with `GOMBIT_STORAGE_DRIVER=s3` and the
    `GOMBIT_STORAGE_S3_*` settings: bucket, region, endpoint, prefix, keys,
    path style;
  - static keys, or the AWS default credential chain (IAM roles); the secret
    key is redacted;
  - streaming uploads in at most 8 MiB of memory: one `PutObject` sized to
    a small object, or sequential 8 MiB multipart parts, aborted on
    failure (best effort: an abort that failed, or one that ran while a
    part upload was unanswered, is reported as `*s3.AbortError`, and a
    bucket lifecycle rule is what guarantees no parts linger);
  - a `Put` whose publishing request S3 never answered fails with the new
    `storage.ErrUnknownOutcome` (the key holds the old object or the new
    one), rather than claiming the key is unchanged; that request is sent
    once, without the SDK's retries, so its answer is the one classified,
    and a request never written out (no credentials, a refused connection)
    is a definite failure;
  - metadata sent RFC 2047 encoded when not ASCII, so it round-trips;
  - throttling, 5xx and network failures classified as `ErrUnavailable`, and
    a missing bucket reported as a configuration error, not a missing object
    (one `HeadBucket` at a time, its answer kept for a minute);
  - the prefix checked by `storage.ValidatePrefix`, the same rule
    `gombit config` applies.

  Its conformance suite runs against MinIO in CI
  ([#325](https://github.com/gombit-dev/gombit/issues/325)).

- Upload helpers, `storage/upload` (STORAGE-4):
  - `upload.Receive` (multipart forms), `upload.ReceiveBody` (a raw body),
    and `upload.Save` (any reader) stream a file into a store under a
    `Policy`;
  - the policy's `MaxBytes` is enforced before reading when the length is
    declared, and at the byte past it when not;
  - the media type is detected from the file's bytes and checked against
    `Types`, whatever the client's `Content-Type` or file extension;
  - keys are generated by the server, and the client's filename is kept,
    cleaned, as metadata only;
  - a failed upload leaves nothing stored: a `Put` of unknown outcome has
    its generated key deleted, and a delete that fails is reported as
    `*upload.CleanupError` with the key;
  - `MaxFormBytes` bounds a multipart request's non-file bytes on its own,
    and the `Prefix` is checked against the keys actually generated;
  - `upload.MapError` maps the errors to D10 responses;
  - `examples/storage` gains `POST /uploads`
    ([#326](https://github.com/gombit-dev/gombit/issues/326)).

- Object visibility and URLs (STORAGE-5):
  - an object is public when its key is under `GOMBIT_STORAGE_PUBLIC_PREFIX`
    (`public/` by default) and private otherwise;
  - `URL(ctx, key, storage.PublicURL())` gives a permanent URL for a public
    object, and `ErrNotPublic` for a private one;
  - `URL(ctx, key, storage.SignedURL(ttl))` gives a URL to any object that
    expires `ttl` after the start of the second it is signed in, as S3
    counts it: it works for more than `ttl` minus a second and at most
    `ttl`. `ttl` is a whole number of seconds, at most 7 days
    (`storage.MaxURLExpiry`);
  - on S3, signed URLs are presigned `GetObject` requests, and public URLs
    sit under `GOMBIT_STORAGE_S3_PUBLIC_URL` (a CDN, or the bucket, with a
    bucket policy for the public prefix);
  - on the local and memory drivers, the app serves them at
    `GOMBIT_STORAGE_LOCAL_URL` (`/_storage`), with HMAC-signed, expiring URLs
    (`storage/presign`) keyed by `GOMBIT_STORAGE_URL_SECRET` or derived from
    `GOMBIT_JWT_SECRET`;
  - served files are sandboxed so that an uploaded HTML file cannot run in
    the app's origin;
  - authorization stays with the application, before it asks for a URL;
  - `examples/storage` gains `GET /uploads/:id/link`
    ([#327](https://github.com/gombit-dev/gombit/issues/327)).

- Direct uploads (STORAGE-6):
  - `upload.Authorize` grants a client one signed upload: a `PUT` of
    exactly the declared size and type, with the metadata, under a generated
    key, for `Policy.GrantExpiry` (15 minutes), straight to S3, or to the
    app's storage route for the local and memory drivers;
  - `PutOptions.IfAbsent` and `storage.ErrExists` (409): a `Put` that stores
    only where nothing is stored, atomically on every driver (a no-replace
    rename locally, `If-None-Match: *` on S3), which keeps a grant single-use
    across app processes;
  - `upload.Confirm` then checks the stored object's size and its type (as
    detected from its bytes, which must be the declared type), and on S3
    that the client added none of the standard headers S3 keeps unsigned
    (`Cache-Control`, `Content-Disposition`, `Content-Encoding`,
    `Content-Language`, `Expires`; `storage.UploadVerifier`), and deletes
    what fails;
  - the contract is the optional `storage.DirectUploader`, implemented by
    `storage/s3` (a presigned `PutObject` with the length, type and metadata
    signed, at most 5 GiB, whose `Expires` accounts for expiring
    credentials) and by local and memory (signed `PUT`s to the app's
    `/_storage` route, which the framework exempts from cookie-mode CSRF,
    the body limit and sanitization only when it mounted that route);
  - `examples/storage` gains `POST /uploads/direct` and
    `POST /uploads/direct/:id/confirm`
    ([#328](https://github.com/gombit-dev/gombit/issues/328)).

- Object metadata and cleanup semantics (STORAGE-7):
  - `ObjectInfo` documents what each field means (an opaque `ETag`, never a
    checksum to compute; `ModTime`), and gains `StoredFilename()`;
    `upload.File.Filename` is unchanged;
  - `storage.Lister` (local, memory, S3) enumerates objects under a prefix,
    with its own conformance check;
  - `storage/claims` is the ownership protocol for stored files: a
    `storage_claims` table (in new apps' migrations) where each key is
    `pending`, `held` by a record, or `deleting`, moved by conditional
    updates:
    - `upload.Policy.Claims` claims each generated key before anything is
      stored, and deletes a failed upload only while its key is pending (a
      refused `Confirm` never deletes a held file);
    - `CreateWith` holds a record's keys in the transaction that writes it
      and abandons the uploads otherwise, unless a key turns out held (a
      commit whose answer was lost, a retried confirmation);
    - `Update` holds new keys and releases replaced ones in the record's
      transaction, deleting the replaced files once it commits;
    - `DeleteWith` releases the keys with the record's delete, then deletes
      the files (a key with no claim is left alone);
    - `Sweep` abandons stale pending claims and finishes interrupted
      deletes. It reads claims only, so a file without one is never
      deleted;
    - every claim has a lease, the time after which no writer the
      application controls publishes under its key: `upload.Save`/`Receive`
      run their `Put` under it (`Policy.UploadTimeout`, an hour by
      default). A deleting claim stays as a tombstone until its lease has
      ended, and each sweep deletes its file again, so an upload that
      publishes after its claim was abandoned is still deleted;
    - direct uploads under claims are staged: `upload.Authorize` grants a
      `PUT` to `_staging/<key>` (`upload.StagingKey`), and `upload.Confirm`
      promotes the claim (`pending → promoting`, won by one confirmation),
      checks the staged object, and publishes a copy at the key. A client
      never writes a claimed key, so a presigned S3 `PUT` that ends late
      only publishes a staging object. On S3, `Save`/`Receive` under claims
      stage too. The app's storage route also aborts a signed `PUT` at
      `storage.SignedUploadTimeout` (an hour) after its URL expired;
    - promotion is fenced: the copy is prepared (`storage.PreparePublish`:
      on S3 a multipart upload with server-side part copies, publishing
      nothing), its token recorded on the claim (`claims.Publishing`), then
      published (`storage.Publish`). A claim with a recorded copy is never
      forgotten until `storage.Fence` (on S3, aborting the upload) proves
      it can no longer publish, so a copy of unknown outcome cannot
      complete after its claim is gone;
    - `_staging/` is a reserved namespace: `claims.SweepStaging` deletes
      any object there whose key has no live claim, whoever stored it (a
      bucket lifecycle rule on `_staging/` is an optional backstop);
    - `storage.Publisher` (S3: a multipart upload with server-side part
      copies, completed with the ETags S3 returned for them, its token
      bounded by construction, a failure returning a cleanup-only token;
      fenced by aborting, which proves the copy is never published and
      needs only `s3:AbortMultipartUpload`, then, best effort, re-aborting
      while parts are listed; `s3.Config.Warn` reports what it could not
      free) with `storage.PreparePublish` /
      `Publish` / `Fence`, with a conformance check;
    - only an ownable store takes part: a `storage.Publisher` or a
      `storage.BoundedWriter` (local, memory: writes end with their
      calls). Claims, uploads under claims, and the publication helpers
      refuse any other store with `storage.ErrUnsupported`
      (`storage.CheckOwnable`).
  - `examples/storage` records its uploads in SQLite under claims, deletes
    them with their records, and sweeps the rest
    ([#329](https://github.com/gombit-dev/gombit/issues/329)).

- Storage-backed model fields (MODEL-8):
  - `file` and `image` field kinds (`types.File`, `types.Image`) store an
    object key, never bytes. The column has a unique index, so one record
    owns each file.
  - A `storage:"prefix=...;max_bytes=...;types=..."` tag sets the field's
    upload policy.
  - `gombit generate` emits:
    - an upload-grant operation per file field;
    - create checks: the key must be a confirmed upload under the field's
      prefix, passing the policy by its bytes, claimed for that field (each
      policy's `Scope`, `"<package>.<column>"`), and the insert holds its
      claim in the same transaction (`storage/claims`), so another field's
      grant, another record's file or an expired upload is refused and a
      failed insert deletes the uploads;
    - reads that return `{key, filename, size, content_type, url}`.
  - The generated forms upload the chosen file directly to storage on every
    submit (never reusing a key from a failed attempt), and the lists link
    to it.
  - `storage/claims` claims record a scope (`upload.Policy.Scope`);
    `upload.Confirm` accepts only a key claimed for its policy's scope
    (`claims.Promote` matches it, new `claims.Lookup`); a key with no live
    claim (expired, swept, discarded by a failed write, never granted) is
    `upload.ErrExpired`, told apart from another field's key.
  - The runtime is `storage/filefield`.
  - Admin support (file widget, uploads, deletion through the claims)
    comes with STORAGE-8, below.
  - `examples/storage` gains a `Document` resource
    ([#530](https://github.com/gombit-dev/gombit/issues/530)).

- Admin support for storage-backed fields (STORAGE-8):
  - `file` and `image` admin types; the meta carries each field's `accept`
    and `max_bytes`;
  - rows carry file objects with download URLs;
  - an explicit `Options.Fields` entry for a file or image column must be
    declared `file` or `image` (any other type is a registration error, so
    no admin write bypasses the upload protocol);
  - an explicit `Field.Column` alone picks the model field the admin reads
    and writes (it used to race `Name` in schema order), so the file guards
    and the accessors agree on one column;
  - updates and deletes are fenced on the file keys they loaded (empty ones
    included): a concurrent attach, replacement or removal of a file makes
    them a 409 with nothing written (a delete's 409 is no longer a 500), and
    an update leaves unchanged and unmapped file columns out of the write;
  - a blank key (`""`, or a file object whose `key` is `""`) is no file, so
    a required file field refuses it on create and update; a malformed file
    object (no key, a null or non-string one) is a 422, never a removal;
  - an explicit file field must be declared as its column's own kind
    (`image` for an image column), and file fields need the host's storage;
  - a file column the admin does not map (hidden, or left out of explicit
    `Fields`) turns delete off, and create when it is required; asking for
    either is a registration error;
  - an upload a failed save discarded is reported as expired ("choose the
    file again", `upload.ErrExpired`), not as another field's, and the SPA
    drops the uploads of any failed save from the form and asks for them
    again;
  - `POST /admin/resources/{slug}/uploads/{field}` grants a direct upload,
    and needs create or update permission;
  - writes accept a key only for an upload under the field's prefix that
    passes its policy, and hold its claim in the write's transaction
    (`storage/claims`), so another record's file is refused;
  - files replaced, removed, or taken with a deleted record are released in
    that transaction and deleted once it commits; a failed write abandons
    its new uploads;
  - the SPA's file widget uploads, previews images, and removes, and lists
    and detail pages link files;
  - the admin and embedded SPA pages allow the store's origin in their
    Content-Security-Policy;
  - `examples/admin` gains a `Brochure` model
    ([#330](https://github.com/gombit-dev/gombit/issues/330)).

### Changed

- A new app's README lists `storage/` (the local driver's files, created on
  the first write and gitignored) and says `internal/platform` migrates the
  framework's tables (auth, storage claims). The README, the docs index, and
  the user guides (router, security, build, lifecycle, health, frontend,
  contract, CLI, tutorial) now cover the shipped storage feature.

### Fixed

- `admin.Register` refuses a model whose primary key spans several columns
  (`admin: Membership has a composite primary key, which is not supported`).
  Such a model used to register without error, and the data plane then
  addressed rows by the first key column alone: a detail request served the
  first of several matching rows, a `PATCH` that changed a second key column
  inserted a new row, and a `DELETE` removed whichever row the single column
  matched. `gombit make resource` already rejected the shape, so a scaffolded
  app never hit it; an app that registered a hand-written composite-key model
  now fails `Register` at startup instead of writing the wrong row. Give such
  a model a single-column primary key, or keep it out of the admin registry
  ([#453](https://github.com/gombit-dev/gombit/issues/453)).

- With `GOMBIT_HTTP_REQUEST_TIMEOUT` set, the response a handler writes when
  its request deadline fires (a 504 with the D10 envelope) now reaches the
  client. The `http.Server` `WriteTimeout` equalled the request timeout and
  is armed before the handler's context is created, so it always expired
  first and the client saw the connection close (`EOF`). `WriteTimeout` is now
  the request timeout plus 5s; with the timeout unset the server timeouts are
  unchanged ([#430](https://github.com/gombit-dev/gombit/issues/430)).

- `framework.SanitizeHTML` (and `Security.SanitizeInput`) no longer deletes
  plain text after a stray `<` when the value also carries a real tag:
  `<i>note</i>: if a<b then stop` used to become `note: if a`, and a `</3`
  or unclosed `<!--` ate the rest of the value. That tail now comes back
  exactly as `SanitizeHTML` returns it on its own (the existing check for a
  value with no complete tag), so it is kept as raw, undecoded input; it is
  no safer than that check, and complete tags elsewhere are still stripped
  ([#433](https://github.com/gombit-dev/gombit/issues/433)).

- HTML documents in an embedded frontend other than the root `index.html`
  (`/legal.html`, a multi-page build's `/about/index.html`) are served with
  the SPA browser security policy instead of the API one, whose
  `default-src 'none'` blocked the page's scripts, styles and images. The
  policy now follows the served content type, not the file name
  ([#434](https://github.com/gombit-dev/gombit/issues/434)).

- The benchmark report no longer publishes a snapshot from a developer host
  as if it were the canonical run. A clean tree on the canonical protocol used
  to render with no banner whatever machine ran it. Each measured unit now
  records the operator's `BENCHMARK_HOST_CLASS` declaration as `host_class`,
  and `make benchmark-report` stamps the README block "Not measured on
  dedicated hardware" unless every published unit declares `dedicated`. An
  undeclared host counts as not dedicated, so the committed snapshot now
  carries the banner. The declaration must be `dedicated`, `developer` or
  unset; the `make benchmark-*` targets and every producer refuse any other
  value before measuring ([#291](https://github.com/gombit-dev/gombit/issues/291)).

- `OnStop` hooks get their own shutdown-timeout budget instead of what the
  HTTP drain left over. A request that outlived the shutdown timeout used to
  hand every stop hook an already-expired context, so a hook that honors its
  context (flush a buffer, close a pool) failed at once. A full shutdown can
  now take the drain delay plus up to twice the shutdown timeout
  ([#431](https://github.com/gombit-dev/gombit/issues/431)).

- A request whose handler panics is now counted in
  `gombit_http_requests_total` and `gombit_http_request_duration_seconds_sum`
  with `status="500"`. The metrics layer recorded a request only after the
  handler returned, so a panic unwound past it and the request never appeared
  in `/metrics`. A handler that had already sent its status before panicking
  is counted at that status; one that only set it is counted as 500, which is
  what the client receives. A panic that aborts the connection
  (`http.ErrAbortHandler`) before anything is sent is also counted as 500
  ([#432](https://github.com/gombit-dev/gombit/issues/432)).

- A failed `framework.New` closes the cache and job dispatcher it had already
  opened. It returned the error without them, and the caller never received
  the `*App` to close them, so each failure left the in-memory cache's janitor
  goroutine (or a Redis pool) running for the life of the process. A cache or
  dispatcher passed in with `WithCache` / `WithJobs` is still the caller's.
  `RunContext`, `RunWorker` and `Run`'s worker mode now run the stop hooks once
  and close those resources on every return, including the ones before
  serving: a listener that cannot bind, a nil context, refused worker
  options, flags or driver, and worker mode's `-h`. An `App` runs once; it
  cannot be run again after any of them returns
  ([#435](https://github.com/gombit-dev/gombit/issues/435)).
- Production configuration refuses `GOMBIT_HTTP_TRUSTED_PROXIES` values that
  trust every peer in any spelling: a zero-length prefix (`10.0.0.0/0`,
  `::0/0`) or ranges that together cover every IPv4 or IPv6 address
  (`0.0.0.0/1,128.0.0.0/1`). Only the literal `0.0.0.0/0` forms were refused
  before, so a trust-all list could still start and let clients spoof their
  forwarded IP ([#500](https://github.com/gombit-dev/gombit/issues/500)).
- A job whose worker died mid-attempt is no longer redelivered past its
  `MaxAttempts`: the redelivery that would exceed it moves the job to the
  failed jobs as exhausted. An attempt interrupted by `Release` or worker
  shutdown may still run once more, as before
  ([#494](https://github.com/gombit-dev/gombit/issues/494)).
- `gombit jobs retry --all` retries each failed job at most once per
  invocation. A job that a live worker failed again went back to the head of
  the failed set and was retried until the command timed out
  ([#493](https://github.com/gombit-dev/gombit/issues/493)).

## [0.6.1] — 2026-09-29

### Changed

- A new app's `.env.example` lists every `GOMBIT_*` variable the config
  package reads, including `GOMBIT_JOBS_DRIVER`, `GOMBIT_JOBS_QUEUE`,
  `GOMBIT_JOBS_NAMESPACE`, `GOMBIT_HTTP_TRUSTED_PROXIES`, and the database
  pool settings, commented out with their defaults
  ([#447](https://github.com/gombit-dev/gombit/pull/447)).

### Fixed

- `gombit make command` refuses the names `generate` and `contract`, which
  collided with framework commands; every command the root registers is now
  reserved ([#447](https://github.com/gombit-dev/gombit/pull/447)).

- `gombit --help` lists every command family and `db` subcommand,
  `gombit make resource --help` describes the model-first layout and every
  field kind, and `gombit worker --help` shows `--metrics-addr`
  ([#447](https://github.com/gombit-dev/gombit/pull/447)).
## [0.6.0] — 2026-09-28

### Added

- [Fault injection and chaos testing](docs/testing/fault-injection.md):
  Gombit's resilience invariants (INV-1 to INV-8), each linked to the tests
  that enforce it. It separates what Gombit guarantees from what applications
  remain responsible for (no exactly-once semantics, no transaction retry,
  side effects outside the database). It also covers running `make
  test-faults` and `make test-chaos`, reproducing a chaos failure from its
  seed, adding a scenario, and contributor rules. CONTRIBUTING's fault section
  now summarizes it ([#391](https://github.com/gombit-dev/gombit/issues/391)).
- The `Chaos` workflow runs `make test-chaos` nightly and on demand (seed,
  scenario, and iterations as inputs), never as a PR check. Its summary
  gives the seed and replay commands for the whole run and for every
  failure, carrying the run's Postgres DSN and iteration count. A failed
  run uploads the `go test -json` output, `go`'s stderr, the failure
  reports (drawn configuration and expected vs observed included), the
  settings, and the Postgres logs and state
  (`scripts/chaos-run.sh`) ([#390](https://github.com/gombit-dev/gombit/issues/390)).
- `make test-chaos`: the stochastic resilience suite (`internal/chaos`,
  `chaos` build tag, never in PR CI). Scenarios draw their faults at random
  from one printed seed, randomized failure boundaries in multi-step writes,
  concurrent writers with random COMMIT failures, cancellation at a random
  point, Postgres stalls/drops/restarts through the proxy, random HTTP
  dependency faults, in a random order; `CHAOS_SEED` replays a run exactly,
  `CHAOS_SCENARIO`/`CHAOS_ITERATION` pick one, and every failure prints a
  report with what was drawn, expected vs observed, and its replay command,
  which pins whether Postgres was configured (`CHAOS_POSTGRES=0|1`)
  ([#389](https://github.com/gombit-dev/gombit/issues/389)).
- Concurrency + fault tests (`TestFault_Concurrency_*`) on SQLite,
  Postgres, and MySQL: two transactions writing the same row while the
  first's COMMIT fails leave one winner and nothing of the loser;
  concurrent refresh-token rotations behind a failing rotation all return
  the failure, none wedged, the token intact; a context canceled during
  COMMIT gets an answer consistent with what persisted. `faulttest` gains
  `BlockThenFail` and `SequenceThen`
  ([#388](https://github.com/gombit-dev/gombit/issues/388)).
- Retry-policy test infrastructure for contributors (INV-4, bounded retry):
  `faulttest.Sleeper` (with `FakeSleeper` and `RealSleeper`), so backoff is
  tested without sleeping, and `faulttest.CheckRetryPolicy`, the
  conformance check for an in-process retry policy that waits through a
  `Sleeper`. It checks that an always-retryable failure uses
  exactly the `MaxAttempts` budget (never more, never fewer), cancellation
  (an already-ended context starts no attempt; a cancel mid-backoff ends
  it), permanent errors not retried, backoff on schedule and within
  `[0, MaxDelay]` over a sample of attempts (1..128 and 1000) that catches
  a doubling that overflows, success ends it, and an observable final error.
  The jobs retry policy ([#317](https://github.com/gombit-dev/gombit/issues/317))
  backs off through queue availability rather than a `Sleeper`, so it keeps
  its own tests in `jobs/policy_test.go`
  ([#387](https://github.com/gombit-dev/gombit/issues/387)).
- Cancellation and deadline fault tests (`TestFault_Context_*`) through
  Gombit's layers on SQLite, Postgres, and MySQL: a query or `App.Tx` on the
  request context ends at `HTTP.RequestTimeout`; a client that disconnects
  cancels its in-flight query or outbound call; shutdown with requests stuck
  in the database reports draining on `/readyz`, returns within the drain
  delay plus the shutdown timeout, and cancels every stuck query
  ([#386](https://github.com/gombit-dev/gombit/issues/386)).
- Network fault tests (`TestFault_Network_*`) through an in-process TCP
  proxy (`faulttest.NewTCPProxy`) in front of a real Postgres and Redis: a
  refused, stalled, cut, or reset connection ends the call at its deadline
  or promptly, a transaction whose connection drops before COMMIT persists
  nothing, a caller waiting on an exhausted pool honors its deadline,
  `/readyz` reports 503 `not_ready` during the outage (no DSN) and 200 after,
  and every scenario recovers without a restart. `make test-faults` takes
  `FAULT_REDIS_ADDR`
  ([#385](https://github.com/gombit-dev/gombit/issues/385)).
- `make test-faults` runs the deterministic fault-injection suite (every
  `TestFault_*` test and the `faulttest` harness, race detector on;
  `FAULT_POSTGRES_DSN`/`FAULT_MYSQL_DSN` add databases, `FAULT_COUNT`
  repeats, `FAULT_SHARD=i/n` runs a slice, `FAULT_BUDGET_SECONDS` fails a
  run that takes longer). CI runs it against SQLite, Postgres, and MySQL as
  six shards, each compiled first and then run within a 120s budget, behind
  one `Fault injection` check; the `Fault soak` workflow runs it 100x weekly
  or on demand ([#384](https://github.com/gombit-dev/gombit/issues/384)).
- HTTP fault tests (`TestFault_HTTP_*`): `gombit openapi generate` fails
  promptly on a 500, a 429, a hung or reset dependency, a cut body, or a
  malformed document, closing every response body and writing nothing; the
  dev server's spec fetch returns an error, promptly and with the body
  closed, on the same transport and status failures; a handler behind
  `HTTP.RequestTimeout` ends at the deadline and its outbound call is
  abandoned downstream. Contributors
  get `faulttest.NewHTTPDependency` (a scripted loopback dependency) and
  `faulttest.TrackBodies`
  ([#383](https://github.com/gombit-dev/gombit/issues/383)).
- Fault tests for Gombit's transactional writes (`TestFault_Database_*`):
  `App.Tx`, refresh-token rotation, and admin many-to-many writes leave no
  partial state when a statement, the commit, or the context fails mid-way,
  a serialization failure surfaces unretried and classifiable, and a panic
  still rolls back, on SQLite, PostgreSQL, and MySQL. `faulttest` gains
  `Disarm`/`Arm` for setup, a shared database matrix (`ForEachDB`), and
  `Idle`, which catches a transaction left open
  ([#382](https://github.com/gombit-dev/gombit/issues/382)).
- `database.OpenConn(driver, *sql.DB)` opens a GORM database over a
  `database/sql` handle the caller built (a wrapped driver), with the same
  setup as `database.Open`. Contributors get `internal/faulttest`:
  deterministic fault injection (`FailOnce`, `FailNTimes`, `FailOnCall`,
  `Delay`, `BlockUntil`, `Sequence`) and a faulting database driver that can
  fail the Nth statement, a begin, a commit, or a rollback
  ([#381](https://github.com/gombit-dev/gombit/issues/381)).

### Fixed

- The Redis cache client (`cache.NewRedisClient`, `cache.Open`) now honors
  the caller's context deadline (`ContextTimeoutEnabled`): a Redis that
  stopped answering held a request past its deadline until go-redis's own
  read timeout and retries ran out (found by
  `TestFault_Network_RedisLatency`).

## [0.5.0] — 2026-09-27

### Added

- Job observability: Prometheus metrics for job outcomes (counted once the
  queue committed them), run time, queue latency, in-flight jobs, and queue
  depth (`gombit_jobs_*`, the job's name as `job_name`), on the app's
  `/metrics` and on a worker's `--metrics-addr` endpoint; OpenTelemetry trace
  context carried through the envelope (`jobs.OTelPropagator`, on by default)
  with a `job <name>` span per run; a `waited` log field. `Queue.Stats` and
  `Delivery.AvailableAt` back the metrics
  ([#321](https://github.com/gombit-dev/gombit/issues/321)).
- Duplicate handling for at-least-once delivery: `jobs.Unique(key, ttl)` (one
  queued or running job per key, released when it finishes or is given up on,
  and after the TTL) and `jobs.UniqueFor(key, window)` (a deduplication
  window) refuse a duplicate dispatch with `ErrDuplicateDispatch`;
  `jobs.Once(ctx, key, fn)` skips a side effect that already completed under
  a key, so a redelivered job does not repeat it in the common cases; it
  narrows duplicates, it does not guarantee exactly-once (a lost completion
  record, a run outlasting its TTL lock, or a redelivery after the record's
  `KeepFor` expiry can repeat the effect). A job that meets another run's
  lock (`ErrInProgress`) waits it out: `Queue.Postpone` releases it and
  takes back the attempt, so waiting spends none of `MaxAttempts`. docs/jobs.md
  documents when a job runs more than once
  ([#320](https://github.com/gombit-dev/gombit/issues/320)).
- Failed jobs: a job the worker gives up on (a permanent failure, its last
  attempt, or an undecodable envelope) is kept on its queue with the original
  envelope, attempts, and the reason, kind, error, and time, instead of being
  deleted. `gombit jobs failed|inspect|retry|forget|purge` manage them straight
  from Redis, without the app's code; `Queue.Bury`, `Failed`, `FailedJob`,
  `RetryFailed`, `ForgetFailed`, and `PurgeFailed` are the API. Payloads are
  never logged; docs cover payload retention
  ([#319](https://github.com/gombit-dev/gombit/issues/319)).
- Delayed jobs: `jobs.Delay(d)` and `jobs.At(t)` dispatch options and
  `Dispatcher.DispatchAt`. The queue holds the job until its time (Redis keeps
  the schedule across restarts); `jobs.WithDispatcherClock` makes delays
  testable with the queues' injectable clocks
  ([#318](https://github.com/gombit-dev/gombit/issues/318)).
- Job retry policy: `jobs.WithOptions(jobs.Options{MaxAttempts, Timeout,
  Backoff})` per job and `jobs.WithDefaultOptions` per registry, with
  `jobs.Exponential`, `jobs.Constant`, and `jobs.Jittered` backoffs. `Timeout`
  is the handler context's deadline for one attempt (a new `timeout` failure
  kind; `jobs.NoTimeout` opts out of a registry default). An `UpgradeFrom`
  step's error is its own retryable `upgrade` kind. `jobs.Permanent(err)` marks a failure no retry can fix; decode
  failures are permanent too. The worker retries a failed job after its
  backoff until it succeeds, fails permanently, or uses its last attempt, then
  gives up on it with an error log. Attempt counts and retry times persist in
  Redis across worker restarts
  ([#317](https://github.com/gombit-dev/gombit/issues/317)).
- The jobs worker: `./server worker [--queue q1,q2] [--concurrency N]
  [--lease 5m] [--shutdown-timeout 30s]` (`framework.Run` starts it instead of
  the HTTP server) and `gombit worker` for development. It runs up to N jobs
  at once, renews each job's lease while it runs, acks successes, releases
  failures for a retry, logs one structured entry per job, and shuts down
  gracefully: it stops reserving, gives in-flight jobs the shutdown timeout,
  then cancels them and returns them to the queue. A crashed worker's jobs
  come back when their leases expire. `jobs.NewWorker`, `framework.RunWorker`,
  and `Queue.Extend` (lease renewal) are the building blocks
  ([#316](https://github.com/gombit-dev/gombit/issues/316)).
- Job queue drivers, selected by `GOMBIT_JOBS_DRIVER`: `sync` (the default;
  `Dispatch` runs the job inline), `memory`, and a durable `redis` driver
  whose queued, delayed, and leased jobs survive restarts (atomic Lua
  scripts, one Redis Cluster hash slot per queue). `framework.App.Jobs()`
  returns a `*jobs.Dispatcher` opened from `Config.Jobs`; delivery is leased,
  so a crashed worker's job comes back with its attempt count kept. New
  settings: `GOMBIT_JOBS_DRIVER`, `GOMBIT_JOBS_QUEUE`, `GOMBIT_JOBS_NAMESPACE`
  ([#315](https://github.com/gombit-dev/gombit/issues/315)).
- `jobs` package: the background-job contract. A job is a struct with a
  constant `JobName`; `jobs.Register` binds a typed handler to it,
  `Registry.Encode` turns a job into the `Envelope` a queue stores, and
  `Registry.Run` decodes it and runs the handler. Failures are classified
  (`unknown_job`, `decode`, `unsupported_version`, `panic`, `handler`),
  payloads version through `UpgradeFrom` steps, and
  `framework.JobPropagator` carries the dispatching request's request and
  trace IDs into the handler
  ([#314](https://github.com/gombit-dev/gombit/issues/314)).

## [0.4.0] — 2026-09-27

### Added

- `gombit db check` validates the whole schema chain in one non-interactive
  command: generated contract, model registry (`AutoMigrate` ↔
  `models.json`), migration-directory integrity, migration safety, models ↔
  migrations, pending migrations, and the live database schema against what
  its applied migrations build (a column added or an index dropped outside a
  migration), plus the committed TypeScript client with `--openapi-url`. It
  names the inconsistent layer with its fix, exits non-zero on drift, and
  prints a deterministic report (`--json` too). `--no-db` skips the database
  layers ([#313](https://github.com/gombit-dev/gombit/issues/313)).
- `database.Delete(ctx, db, value, conds...)` deletes rows physically, even for
  a model that embeds `gorm.DeletedAt`, so the database's `ON DELETE RESTRICT`
  / `CASCADE` / `SET NULL` is what deletion does. A refused delete wraps
  `database.ErrReferenced`, which `MapDeleteError` maps to `409 conflict`. The
  admin data plane deletes through it. The conformance suite covers each
  policy on SQLite, PostgreSQL, and MySQL
  ([ADR-019](docs/adr/019-hard-delete-semantics.md),
  [#312](https://github.com/gombit-dev/gombit/issues/312)).
- `gombit db lint` checks the migration directory: integrity (atlas.sum and a
  clean replay on the dev database, via Atlas Community Edition
  `migrate validate`), layout (misplaced down files), and the safety of every
  migration, classified like `gombit db plan` from the schema before and after
  each one and from its own statements (`DELETE`, `UPDATE`, `TRUNCATE`, a
  drop-and-recreate the schema does not show). A destructive or unsafe change
  passes only with a `-- gombit:allow <id>` line in the migration, which
  `makemigrations --allow` now writes itself; declared renames are safe. It
  exits non-zero on any problem and prints `--json` for tooling
  ([#311](https://github.com/gombit-dev/gombit/issues/311)).
- `gombit db repair` restores the migration directory after an intentional
  hand edit: rehash, replay check, and stale safety-manifest detection
  (`--write-manifests` rewrites them after review)
  ([#311](https://github.com/gombit-dev/gombit/issues/311)).
- `gombit db makemigrations --rename-table old:new` renames a table with a
  native, data-preserving `ALTER TABLE ... RENAME TO` on SQLite, PostgreSQL,
  and MySQL. With `--forget-model` / `--model` it swaps the renamed model in the
  registry, and `--rename` in the same run names the new table. The plan
  suggests the exact command for a dropped table that looks renamed, and
  `--forget-model` no longer acknowledges that drop. Indexes, foreign keys, and
  checks re-created under GORM's new names with the same definition are safe
  `rename_*` steps, so the follow-up migration needs no `--allow`. Rename
  migrations (table and column) now write their inverse to `downs/`, so
  `gombit db rollback` can undo them. `--rename` also accepts
  `table.old=table.new`
  ([#310](https://github.com/gombit-dev/gombit/issues/310)).
- `gombit db plan` classifies the schema change the models imply before a
  migration is written: `destructive` (dropped table or column, narrowed type),
  `unsafe` (fails on a populated table: a NOT NULL column with no default,
  nullable to NOT NULL, a new unique index, foreign key, or check), `review`
  (delete-rule changes, widened types, SQLite table rebuilds), or `safe`. A
  dropped column next to a same-typed added column comes with the `--rename`
  command that keeps the data. It exits non-zero on an unacknowledged
  destructive or unsafe step, and `--json` prints the steps
  ([#309](https://github.com/gombit-dev/gombit/issues/309)).

### Changed

- **Breaking (generated models):** `gombit make resource`, and the starter
  `Product` that `gombit new` scaffolds, no longer embed `gorm.Model`. New models get an explicit `ID` (auto-increment `uint`, or the
  `--id uuid` key), `CreatedAt`, and `UpdatedAt`, and no soft-delete
  `DeletedAt`: Gombit deletes rows physically (ADR-019). The API contract (DTOs,
  OpenAPI) is unchanged; regenerated mappers read `row.ID` instead of
  `row.Model.ID`. Existing models keep compiling; see
  [docs/database.md § Deleting rows](docs/database.md#deleting-rows) to move one
  to hard delete ([#312](https://github.com/gombit-dev/gombit/issues/312)).
- Atlas errors that `gombit db migrate`, `status`, `makemigrations`, and
  `hash` pass through now name the gombit recovery command
  (`gombit db hash`) instead of the Atlas CLI
  ([#311](https://github.com/gombit-dev/gombit/issues/311)).
- **Breaking (workflow):** `gombit db makemigrations` runs the same plan once a
  migration exists and refuses to write a destructive or unsafe change until
  each step is acknowledged with `--allow <id|code>`. `--forget-model`
  acknowledges the drop of the forgotten model's table (by GORM's default
  name). `gombit make resource` hits the same check
  when an unrelated model has a pending destructive change. The refusal prints
  the `gombit db makemigrations` command that writes the refused migration,
  including the new model and every `--allow`
  ([#309](https://github.com/gombit-dev/gombit/issues/309)).

### Fixed

- The admin derives its fields from the same policy as the generated CRUD
  contract: a column the public contract hides or the server sets is no longer
  writable in the admin, a required server-set column can't be stored as its
  zero value, a write-only field changes only when a new value is sent, and the
  create form shows errors for fields it doesn't render
  ([#399](https://github.com/gombit-dev/gombit/pull/399)).

## [0.3.1] — 2026-09-26

### Changed

- Documentation only: the changelog is split into the release that first
  shipped each entry, and the field grammar, type lists, and list-query
  tables in the tutorial, CLI, and contract docs are brought up to the v0.3
  set ([#401](https://github.com/gombit-dev/gombit/pull/401)).

## [0.3.0] — 2026-09-26

### Added

- One logical field vocabulary (`package field`) shared by `gombit make resource`,
  `gombit generate`, and the admin, so a new kind has one extension path. Existing
  tokens (`int`, `bool`, `time`, …) and admin meta strings stay valid; `time`
  remains a `datetime` alias. See [docs/fields.md](docs/fields.md) ([#392](https://github.com/gombit-dev/gombit/pull/392)).
- `make resource` generates `uuid`, `json`, `date`, `float` / `float64`, and
  `datetime` fields ([#393](https://github.com/gombit-dev/gombit/pull/393)), and `email`, `url`, `slug`, and `ip` fields that
  stay Go `string` with an OpenAPI `format` or pattern the API validates
  ([#395](https://github.com/gombit-dev/gombit/pull/395)).
- `time_of_day` (`types.TimeOfDay`, `HH:MM:SS`) and `duration` (`types.Duration`,
  stored as nanoseconds) fields, and enum labels:
  `enum(draft=Draft,published=Published)` keeps the stored value separate from the
  form and admin label ([#398](https://github.com/gombit-dev/gombit/pull/398)).
- Field constraints `default=`, `min=` / `max=`, `max_length=`, and `regex=`
  ([#394](https://github.com/gombit-dev/gombit/pull/394)). Each lands in a
  different place (see [docs/fields.md](docs/fields.md#constraints)): `min=` /
  `max=` become a SQL `CHECK` plus request and form bounds; `max_length=` sets
  the column size and request `maxLength`; `regex=` is a request `pattern` and a
  form check, not a SQL check; `default=` is applied when a create body omits
  the field or sends null, not as a column `DEFAULT`.
- `one_to_one` relations (a unique foreign key), `nullable` and
  `on_delete=restrict|cascade|set_null` on `belongs_to` / `one_to_one`, and
  self-referential relations when the foreign key is nullable ([#396](https://github.com/gombit-dev/gombit/pull/396)).
- `gombit make resource --id uuid` scaffolds an application-assigned `uuid.UUID`
  primary key instead of embedding `gorm.Model`; the default stays `uint`. A
  `belongs_to` foreign key follows the target model's primary-key type
  ([#397](https://github.com/gombit-dev/gombit/pull/397)).

## [0.2.1] — 2026-09-24

### Added

- `gombit db makemigrations <name> --rename table.old:new` emits a native,
  data-preserving `ALTER TABLE … RENAME COLUMN` instead of a drop + add rebuild
  that lost the renamed column's data ([#379](https://github.com/gombit-dev/gombit/pull/379)).

### Fixed

- `gombit db makemigrations --forget-model` refuses a model still listed in
  `AutoMigrate` (which would re-create it) and errors on an untracked model
  instead of a silent no-op. `gombit make resource` fails closed before writing when Atlas is missing,
  so its output no longer depends on `PATH`; `--skip-migrations` opts out
  ([#378](https://github.com/gombit-dev/gombit/pull/378)).

## [0.2.0] — 2026-09-20

### Changed

- **Breaking (generated resource layout):** `gombit make resource` is now
  model-first (RESGEN-1, ADR-016,
  [#352](https://github.com/gombit-dev/gombit/issues/352)). It scaffolds the
  human-owned model (with `gombit:"..."` field policy) and a `.gombit-resource`
  marker, then runs `gombit generate` to derive the generator-owned
  `dto.gen.go` + `handler.gen.go` (which owns `Register`) and seed a human-owned
  `hooks.go` — instead of a human-owned `handler.go`/`routes.go`. Customization
  moves from editing the handler to the model, its field policy, and hooks;
  editing the `*.gen.go` is unsupported (regeneration overwrites them). Scalar,
  relation, and list-query HTTP contracts (routes, DTO shape, filter/sort/search/
  aggregate surface, validation) are preserved.
  - `enum(...)` values are stored on the model's `validate` tag (the GORM
    schema only keeps a varchar) and `gombit generate` emits them as a Huma
    `enum` on the create body.
  - `make resource` is now **preflighted and atomic**: it plans both phases and
    validates the whole operation (including compiling the pending model in a Go
    build overlay, so the real tree is untouched) before writing anything, then
    applies the scaffold and generated files as one transaction. It refuses to
    re-scaffold over a resource still on the legacy handler layout.
  - Existing apps keep compiling; convert old resources with the
    [migration guide](docs/migration-model-first-resources.md).
- New `gombit generate` command regenerates the model-first `*.gen.go` from the
  app's real models, with `gombit generate --check` as a drift gate.
- **The per-handler request timeout is now opt-in** (PERF-12,
  [#270](https://github.com/gombit-dev/gombit/issues/270); ADR-017).
  `HTTP.RequestTimeout` now defaults to `0`, which imposes no cooperative
  per-handler context deadline. The deadline lives in the `request_context`
  middleware (#268 folded it in — there is no separate timeout layer), which
  always runs; a `0` value only skips the deadline setup, a no-op that adds
  nothing to the request path (≈4 allocs/op saved on every request). **Breaking for apps that
  relied on the implicit 60s default:** without setting
  `GOMBIT_HTTP_REQUEST_TIMEOUT` a long-running DB query is no longer cancelled
  and a slow handler keeps running after the connection's `WriteTimeout`. Set
  `GOMBIT_HTTP_REQUEST_TIMEOUT` to any positive duration to restore it;
  `gombit new` scaffolds `60s` explicitly, so new projects keep the deadline.
  The `http.Server` `ReadTimeout`/`WriteTimeout`/`IdleTimeout` remain a
  connection-level safety net regardless — when the per-handler deadline is
  disabled they fall back to `60s` instead of becoming unbounded, so this is not
  a DoS regression. (A value of `0` no longer zeroes the server timeouts.) See
  [docs/adr/017-request-timeout-opt-in.md](docs/adr/017-request-timeout-opt-in.md).
- **Request-input HTML sanitization is now opt-in** (PERF-13,
  [#271](https://github.com/gombit-dev/gombit/issues/271); ADR-018). The default
  `framework.App` no longer strips HTML from request input — it does not read,
  decode, or rewrite the body/query for sanitization, saving ~4–5 allocs/op on
  every write request. XSS is handled where it belongs, on **output** (React JSX
  text escaping in the generated frontend and the React admin SPA; a JSON
  response is not an HTML sink; the response CSP is a backstop). The default
  middleware no longer mutates request **values**, so `{"description":"x < y"}`
  and `{"note":"<b>bold</b>"}` reach handlers intact (value fidelity, not
  byte-for-byte — the response envelope re-encodes JSON; a handler needing the
  exact bytes reads the raw body via `WithRawBodyPaths`). The 8MiB JSON
  body-size bound the sanitizer used to provide incidentally is preserved as a
  separate, always-on `request_body_limit` layer, so raw Gin routes keep their
  413-before-handler memory bound whether or not sanitization is enabled.
  **Breaking for apps that relied on ingress stripping:** set
  `Security.SanitizeInput` (`GOMBIT_SECURITY_SANITIZE_INPUT=true`) to restore
  the legacy middleware unchanged (including the `password` exemption and
  `WithRawBodyPaths` handling), or call the newly exported
  `framework.SanitizeHTML(s)` to strip a single field from a handler. See
  [docs/security.md](docs/security.md#input-sanitization-opt-in) and
  [docs/adr/018-input-sanitization-opt-in.md](docs/adr/018-input-sanitization-opt-in.md).

### Fixed

- Generated DTOs can no longer drift from the model they map ([#218](https://github.com/gombit-dev/gombit/issues/218)): the
  model-first layout derives them from the model on every `gombit generate`
  ([#372](https://github.com/gombit-dev/gombit/pull/372); regression test in [#376](https://github.com/gombit-dev/gombit/pull/376)).

## [0.1.14] — 2026-09-13

### Added

- `gombit db hash` recomputes `atlas.sum` after a hand-edited migration, so
  recovering from a checksum mismatch no longer needs the raw Atlas CLI
  ([#297](https://github.com/gombit-dev/gombit/pull/297)).

### Changed

- **Security headers are now scoped by response kind** (PERF-9,
  [#267](https://github.com/gombit-dev/gombit/issues/267)). JSON/API responses
  get the strict, minimal policy `Content-Security-Policy: default-src 'none';
  frame-ancestors 'none'` plus `X-Content-Type-Options` (and HSTS in
  production) — no `X-Frame-Options` or `Referrer-Policy`, since
  `frame-ancestors 'none'` already subsumes the former and a `default-src
  'none'` document needs neither. HTML responses (the embedded SPA, the admin
  SPA, and Huma's `/docs`) keep the full browser policy including
  `Referrer-Policy` and `X-Frame-Options: DENY`. This holds the common API
  response under Go's 8-header swiss-map threshold, removing ~5 allocs/op of
  header-map growth from every API response. The dead IE8-only
  `X-Download-Options: noopen` header is no longer set on any response. If you
  relied on `X-Frame-Options`/`Referrer-Policy` or the old `default-src 'self'`
  CSP on JSON responses, note the new API policy. See
  [docs/security.md](docs/security.md).
- **Breaking (minimum Go):** the framework now requires **Go 1.26** (`go.mod`
  `go 1.26.0`), raised by `golang.org/x/crypto` v0.56.0
  ([#294](https://github.com/gombit-dev/gombit/pull/294)). Scaffolded apps
  (`gombit new`) now pin `go 1.26.0`, and the badges/prerequisites in the README,
  installation guide, and tutorial move to Go 1.26+. Migration URL generation
  gained a fix required by the newer toolchain: an in-memory SQLite DSN
  (`:memory:`) now maps to Atlas's canonical `sqlite://file?mode=memory&…` dev
  URL instead of `sqlite://:memory:?…`, whose empty-host `:memory:` authority
  `net/url` (and therefore Atlas) rejects as an invalid port on Go 1.26+.
- The admin data plane now hard-deletes rows so the database's foreign keys
  enforce integrity: a `RESTRICT` reference fails as `409 conflict`, and
  `CASCADE` / `SET NULL` actually run. Admin soft-delete was a side effect of
  `gorm.Model`, with no restore path ([#296](https://github.com/gombit-dev/gombit/pull/296)).

### Fixed

- Cookie-mode CSRF no longer breaks after a second tab opens or the cookie
  expires: `GET /auth/csrf` reuses a valid cookie, and the admin SPA and
  generated clients read the token at request time and recover from a `403`
  ([#295](https://github.com/gombit-dev/gombit/pull/295)).

## [0.1.13] — 2026-09-05

### Added

- Migration safety manifest + verifier (HOST-3,
  [#284](https://github.com/gombit-dev/gombit/issues/284); ADR-015):
  `gombit db verify` classifies each migration's SQL into a closed operation set,
  flags data-loss operations (drop column/table, destructive alter,
  delete/truncate) as `requires_confirmation`, and (`--write`) emits a
  `<version>_<name>.manifest.json` bound to the SQL by `sql_sha256`. Verifying an
  existing manifest fails on a hash mismatch (SQL changed after review) or a
  mis-declared safety — a host re-derives the classification and never trusts the
  declared field (§31). Gombit classifies and verifies; the approval gate is the
  host's policy. New importable `manifest` package. See
  [docs/migration-safety.md](docs/migration-safety.md).
- Application contract (HOST-1,
  [#282](https://github.com/gombit-dev/gombit/issues/282); ADR-015):
  `gombit contract app` emits a stable, versioned, machine-readable description
  of an app — framework version, build command/artifact, runtime port + health
  paths, database driver/requirement, migrations path — for a deployment host to
  consume. Every field is projected from declared config and `go.mod`, never
  inferred from the source tree; a missing or local-path-replaced framework
  version fails loudly (a version-to-version replace resolves to its target).
  Adds a declared `Config.Database.Required` (`GOMBIT_DATABASE_REQUIRED`, default
  `true`) so `database.required` is a real config value, not a proxy for auth.
  See [docs/app-contract.md](docs/app-contract.md).
- Runtime health contract (HOST-2,
  [#283](https://github.com/gombit-dev/gombit/issues/283); ADR-015): `/livez`
  and `/readyz` are now a documented, stable host contract
  ([docs/health.md](docs/health.md)). `framework.WithShutdownDrainDelay` keeps
  the server accepting after `/readyz` starts returning 503 on shutdown, so a
  host can deregister the instance before connections are refused.

### Changed

- **Breaking (probe contract):** `GET /readyz` now reflects real readiness
  (HOST-2, [#283](https://github.com/gombit-dev/gombit/issues/283)). Its success
  body is `{"data":{"status":"ready"}}` — `data.status` changed from `"ok"` to
  `"ready"` — and it now returns `503` with a D10 `not_ready` envelope while
  draining or when an attached datastore is unreachable. Previously it always
  returned `200 {"data":{"status":"ok"}}`. `/livez` is unchanged.
- Faster JSON content-type check in the XSS sanitizer ([#274](https://github.com/gombit-dev/gombit/pull/274)).

## [0.1.12] — 2026-09-03

### Added

- Declared server-side numeric aggregates on generated list handlers: mark an
  `int` / `int64` / `uint` / `decimal` field `aggregatable` and request
  `?aggregate=sum:total,avg:total`; results land in `meta.aggregates`
  ([#273](https://github.com/gombit-dev/gombit/pull/273)).

### Fixed

- The XSS sanitizer keeps the text after an unclosed skip tag ([#261](https://github.com/gombit-dev/gombit/pull/261)).

## [0.1.11] — 2026-09-03

### Added

- Declared server-side list filtering, sorting, and search on generated list
  handlers via the `filterable`, `sortable`, and `searchable` field modifiers,
  queried as `?<field>=`, `?ordering=`, and `?search=` (the admin data plane's
  query spelling). A
  `belongs_to` foreign key is filterable by default ([#263](https://github.com/gombit-dev/gombit/pull/263)).

### Fixed

- `gombit db rollback` runs down files statement by statement ([#257](https://github.com/gombit-dev/gombit/pull/257)).
- `gombit make resource` rejects non-ASCII resource names before writing
  anything ([#262](https://github.com/gombit-dev/gombit/pull/262)).

## [0.1.10] — 2026-09-01

### Fixed

- The memory cache reclaims expired entries that are never read again
  ([#253](https://github.com/gombit-dev/gombit/pull/253)).
- The embedded frontend serves `HEAD` like `GET` on SPA routes and `index.html`,
  so `HEAD`-based health checks pass ([#254](https://github.com/gombit-dev/gombit/pull/254)).
- Admin search is case-insensitive on SQLite, PostgreSQL, and MySQL alike
  ([#252](https://github.com/gombit-dev/gombit/pull/252)).

## [0.1.9] — 2026-08-30

### Changed

- Hot-path performance: lock-free metrics middleware ([#244](https://github.com/gombit-dev/gombit/pull/244)), correlation
  IDs without `crypto/rand` ([#245](https://github.com/gombit-dev/gombit/pull/245)), no XSS decode/re-encode for bodies
  without markup ([#246](https://github.com/gombit-dev/gombit/pull/246)), and no request-timeout re-wrap under a tighter
  deadline ([#247](https://github.com/gombit-dev/gombit/pull/247)).

## [0.1.8] — 2026-08-30

### Added

- `gombit make resource` relation fields
  ([#222](https://github.com/gombit-dev/gombit/issues/222) part b):
  `name:belongs_to:Target`, `name:has_many:Target`, and
  `name:many_to_many:Target` generate the foreign key / association on the model
  (and the `many2many:` join table), importing the target feature-package. The
  thin CRUD handler exposes `belongs_to` as its foreign key (`engine_id`);
  `has_many` / `many_to_many` are model-only — in the admin, `many_to_many` is
  editable and `has_many` is shown read-only. A `has_many` child must carry the
  parent foreign key itself. Self-referential relations (a target equal to the
  resource itself) are rejected for now — they need a nullable foreign key /
  explicit join keys — as is a `belongs_to` whose synthesized `<name>_id` foreign
  key collides with another field.
- Admin read-only `has_many` view
  ([#223](https://github.com/gombit-dev/gombit/issues/223)): a `has_many`
  association now auto-derives to a read-only relation field — list/detail
  preload it and return the related children's primary keys, and the SPA shows
  them as read-only chips (writes are rejected). Previously `has_many` was
  dropped from auto-derivation and returned nothing.
- Admin relation pickers are searchable
  ([#223](https://github.com/gombit-dev/gombit/issues/223)): the `belongs_to` and
  `many_to_many` widgets are now MUI Autocompletes. When the related model
  supports search, typing issues a debounced server-side `search` (so rows beyond
  the first page are reachable) and Autocomplete's local filter is turned off;
  otherwise it filters the loaded page client-side. An already-selected row that
  is off the current page is fetched (`client.detail`) so it shows its label, not
  a raw key. A model registered without a `Search` now defaults it to the model's
  text columns (an explicit empty `Search` opts out), so search — and the picker
  — work out of the box on the documented registration path.
- Admin `belongs_to` picker
  ([#223](https://github.com/gombit-dev/gombit/issues/223)): auto-derivation
  renders a foreign-key column as a relation field (target `slug` = the related
  table; `label_field` = the field name of its `name` column), and the SPA shows
  a single-select picker backed by the related model's list endpoint that stores
  the selected primary key — instead of a bare integer input. Preserves numeric
  vs uuid/string keys; an empty selection clears an optional FK. `has_many` stays
  read-only.

## [0.1.7] — 2026-08-29

### Added

- `framework.WithRawBodyPaths` — mark webhook / server-to-server paths whose
  request body must reach the handler byte-for-byte, for signature verification
  (e.g. GitHub `X-Hub-Signature-256`). The XSS sanitizer, which re-encodes JSON
  bodies, is skipped for these paths, and they are CSRF-exempt too (so a
  signature-verifying webhook needs only this one option). Fixes webhooks that
  failed HMAC checks because the body was re-encoded before the handler saw it
  ([#232](https://github.com/gombit-dev/gombit/issues/232)).
- Admin many-to-many relationships end to end
  ([#223](https://github.com/gombit-dev/gombit/issues/223)): a `many_to_many`
  relation field round-trips as a list of related primary keys — list/detail
  preload and read the ids, create/update sync the join table (with existence
  validation; a missing id is a 422; an empty list clears it), and
  auto-derivation (`FieldsFrom`) emits the relation instead of dropping the
  association. The framework admin SPA renders it as a multi-select backed by
  the related model's list endpoint.
- `gombit make resource` field grammar now supports `decimal`, `decimal(p,s)`,
  `time`, and `enum(a,b,c)` in addition to the existing scalars. `decimal` uses
  the new framework `types.Decimal` (a `shopspring/decimal` wrapper that carries
  an OpenAPI string schema and GORM persistence), `time` maps to `time.Time`,
  and `enum` maps to a validated string column. A single Go type flows through
  the model, handler DTO, OpenAPI/TS contract, and GORM, so these types do not
  reproduce the model/DTO drift of
  [#218](https://github.com/gombit-dev/gombit/issues/218). An optional
  `time`/`decimal` field becomes a pointer so it can be left empty. Relationships
  remain future work ([#222](https://github.com/gombit-dev/gombit/issues/222) part b).
- `types.Decimal` — a fixed-point decimal for money and exact numerics, shared
  by generated models, DTOs, and the admin data plane
  ([#222](https://github.com/gombit-dev/gombit/issues/222)).
- A framework home for domain logic shared by the API and admin write paths
  ([#224](https://github.com/gombit-dev/gombit/issues/224)):
  - `database.Validator` (`Validate(ctx, tx) error`) runs via a GORM callback on
    every create/update, so an invariant enforced once cannot be bypassed by the
    other write surface. A returned `database.ValidationError` maps to a D10 422
    with field detail through `database.MapPersistError`.
  - `framework.App.Tx(ctx, fn)` — a transaction helper for multi-model writes;
    `Validate` hooks run inside it.
  - Optimistic locking on the admin update path: a model with an integer
    `version` column gets a version-guarded update that returns 409 on a stale
    write instead of silently last-write-wins.
  - See [`docs/validation.md`](docs/validation.md).

### Fixed

- An unsupported HTTP method on a known route now returns `405 Method Not
  Allowed` with an `Allow` header (and the D10 envelope, code
  `method_not_allowed`) instead of `404`, so clients can distinguish a missing
  resource from an unsupported method. A genuinely unknown path still returns
  the 404-style fallback ([#225](https://github.com/gombit-dev/gombit/issues/225)).
- Response bodies and generated request types no longer carry Huma's
  off-contract `$schema` key; the D10 envelope is exactly `{data, meta?}` /
  `{error}`. Regenerated `openapi.json` and the sample TS client
  ([#225](https://github.com/gombit-dev/gombit/issues/225)).
- The generated `.env` / `.env.example` now quotes `GOMBIT_DATABASE_DSN`, so a
  DSN containing `&`/`?` survives `set -a; . ./.env` instead of being truncated.
  `config.Load` strips one layer of matching quotes, so the runtime value is
  unchanged ([#225](https://github.com/gombit-dev/gombit/issues/225)).
- `gombit make resource` derives route paths (and TS client method names) with
  GORM's pluralizer (`jinzhu/inflection`), so irregular nouns agree with the
  table name: `Mouse` → `/mice`, `Person` → `/people`, `Analysis` → `/analyses`
  ([#225](https://github.com/gombit-dev/gombit/issues/225)).

## [0.1.6] — 2026-08-29

### Added

- `framework.WithCSRFExemptPaths` — opt specific request paths out of
  cookie-mode CSRF enforcement, for non-browser endpoints (webhooks,
  server-to-server callbacks) that cannot echo a double-submit token and
  authenticate themselves instead (e.g. HMAC signature verification). Safe
  methods still bootstrap the cookie; exempt handlers must verify the caller.
  See [`docs/auth-cookie.md`](docs/auth-cookie.md)
  ([#226](https://github.com/gombit-dev/gombit/issues/226)).

## [0.1.5] — 2026-08-28

### Changed

- Fewer per-request middleware allocations on the runtime stack ([#211](https://github.com/gombit-dev/gombit/pull/211)).

### Fixed

- Admin create, update, and delete report foreign-key and NOT NULL violations as
  client errors instead of `500` ([#216](https://github.com/gombit-dev/gombit/pull/216)).
- Admin create no longer reports a provided but invalid required field as "is
  required" ([#213](https://github.com/gombit-dev/gombit/pull/213)).
- The metrics middleware bounds the HTTP method label, closing an
  unbounded-cardinality memory DoS ([#214](https://github.com/gombit-dev/gombit/pull/214)).

## [0.1.4] — 2026-08-28

### Added

- The BENCH-1 benchmark suite and workflows. No framework changes.

## [0.1.3] — 2026-08-25

### Fixed

- Concurrent `POST /auth/refresh` of the same still-valid token no longer
  family-revokes the winner's new session (two tabs / parallel curls)
  ([#127](https://github.com/gombit-dev/gombit/issues/127)).
- Generated README Run snippet no longer copies `.env.example` over the
  per-project `.env` JWT secret
  ([#126](https://github.com/gombit-dev/gombit/issues/126)).
- `gombit make resource` refuses `Product` / `product`, the scaffold
  feature-package every `gombit new` app already owns
  ([#125](https://github.com/gombit-dev/gombit/issues/125)).
- `gombit make command` refuses `version` and `createsuperuser`, which
  `cli.NewRoot` already registers, so generated stubs cannot shadow the
  framework commands
  ([#124](https://github.com/gombit-dev/gombit/issues/124)).
- `gombit make resource` and `gombit make command` strip trailing `//`
  comments from the `go.mod` module line, so
  `module example.com/demo // app` does not produce invalid imports
  ([#123](https://github.com/gombit-dev/gombit/issues/123)).
- `gombit make resource` refuses a second name whose plural HTTP path
  collides with an existing feature-package (`Bus` and `Buse` both become
  `/buses`) instead of registering two resources on one URL
  ([#122](https://github.com/gombit-dev/gombit/issues/122)).
- `gombit dev` Vite proxy now forwards `/admin` to the Go origin, and
  cookie-mode apps print an Admin row in the service table, so
  `http://127.0.0.1:5173/admin/` reaches the framework admin SPA instead of
  the generated application catch-all
  ([#121](https://github.com/gombit-dev/gombit/issues/121)).
- `gombit new --auth none` is rejected. v0.1 auth is `jwt` or `cookie` (C3);
  `none` was accepted and silently scaffolded a JWT app
  ([#120](https://github.com/gombit-dev/gombit/issues/120)).
- Cookie-mode generated SPAs bootstrap CSRF in `AppProviders` (not only
  on the login page) and await it before unsafe requests, so a reload on
  a gated route does not POST without `X-CSRF-Token`. `clearSession` drops
  the in-memory CSRF token
  ([#119](https://github.com/gombit-dev/gombit/issues/119)).
- XSS request sanitizer no longer truncates JSON/query strings that contain
  `<` without a complete HTML tag (e.g. `a<b` stayed `a`). Complete tags
  are still stripped ([#118](https://github.com/gombit-dev/gombit/issues/118)).
- Cookie-mode session 401s omit `WWW-Authenticate: Bearer`. The D10 body
  stays `authentication`; Bearer mode still sends `Bearer realm="api"`
  ([#117](https://github.com/gombit-dev/gombit/issues/117)).
- Minimal generated number inputs use RHF `setValueAs` so a cleared field
  submits `0` instead of JSON `null` (`valueAsNumber` → `NaN`)
  ([#116](https://github.com/gombit-dev/gombit/issues/116)).
- Admin silent `POST /auth/refresh` on 401 awaits CSRF bootstrap, so a
  reload with an expired access cookie does not 403 CSRF and drop a valid
  refresh session ([#115](https://github.com/gombit-dev/gombit/issues/115)).
- Admin resource lists remount when the model slug changes (`key={slug}`),
  so pagination, search, ordering, and filters do not carry over to the next
  model ([#114](https://github.com/gombit-dev/gombit/issues/114)).
- Unknown-email login timing pad no longer races on `Service.dummyHash`.
  `compareDummy` initializes the dummy bcrypt hash once via `sync.Once` so
  concurrent `Authenticate` misses are race-free
  ([#113](https://github.com/gombit-dev/gombit/issues/113)).
- `gombit make resource` no longer hardcodes a **Products** home link on
  generated list pages. AppLayout already exposes that nav; Books (and any
  other resource) keep a New link only
  ([#112](https://github.com/gombit-dev/gombit/issues/112)).
- Generated get/create handlers map GORM errors to D10 categories instead of
  collapsing every load failure to `not_found` and every persist failure to
  `internal`. Missing rows are 404 `not_found`; unique/duplicate keys are 409
  `conflict`; other driver errors are 500 `internal`. Shared helpers live in
  `database` (`IsUniqueViolation`, `MapLoadError`, `MapPersistError`) and are
  used by generated handlers, admin, and auth
  ([#111](https://github.com/gombit-dev/gombit/issues/111)).
- Generated list handlers honor `page` / `per_page` instead of returning every
  row while advertising `meta.per_page=20`. Scaffolded product handlers,
  `gombit make resource`, and the tutorial Task list clamp like the admin data
  plane (default page 1, per_page 20, max 100), `COUNT` `meta.total`
  separately, and `LIMIT`/`OFFSET` the payload
  ([#110](https://github.com/gombit-dev/gombit/issues/110)).
- Generated application SPA honors `GOMBIT_API_PREFIX` / `config.API.Prefix`
  at runtime (HTML `__GOMBIT_API_PREFIX__` injection + `rewriteAPIRequest`)
  for `gombit dev` and `gombit build --embed`. `gombit client generate`
  rewrites live OpenAPI path keys to `/api/v1` before `openapi-typescript`
  so scaffolded `client.GET("/api/v1/...")` still typechecks after the
  prefix changes. Split/CDN deploys must substitute the same placeholder
  in `dist/index.html` (or set `window.__GOMBIT_API_PREFIX__`); it is not
  injected automatically
  ([#109](https://github.com/gombit-dev/gombit/issues/109)).
- Admin edit forms can clear optional fields. The SPA now sends JSON `null`
  for emptied string/text/date/datetime/json/number inputs instead of
  omitting them, and the data-plane setter writes NULL/empty when a PATCH
  key is present with `null` ([#108](https://github.com/gombit-dev/gombit/issues/108)).
- Generated SPA 401 interceptor no longer clones a consumed `Request` after
  silent refresh. POST/PATCH retries buffer via `clone().arrayBuffer()` gated
  on method (Firefox's `Request.body` getter is undefined) and resend those
  bytes ([#106](https://github.com/gombit-dev/gombit/issues/106)).
- Cookie-mode generated SPAs serialize CSRF bootstrap (`csrfInFlight` plus
  skip-if-token-exists) and `await bootstrapCSRF()` before login/register,
  so React StrictMode remounts no longer mint a second pair that 403s login
  ([#107](https://github.com/gombit-dev/gombit/issues/107)).
- XSS JSON sanitization no longer `io.ReadAll`s request bodies without a
  bound: JSON sanitizer buffering is capped at 8MiB (HTTP 413, D10
  `payload_too_large`), and `http.Server.ReadTimeout` follows
  `GOMBIT_HTTP_REQUEST_TIMEOUT` ([#137](https://github.com/gombit-dev/gombit/issues/137)).
- `AtlasURL` now converts Postgres unix-socket and IPv6 libpq DSNs, and
  SQLite `file:///abs` URIs, into Atlas `--url` values that parse
  ([#135](https://github.com/gombit-dev/gombit/issues/135)).
- `RedactDSN` / `SanitizeError` now redact libpq keyword/value DSN passwords
  (`password=secret dbname=app`) without swallowing the rest of the DSN, and
  strip the password token from driver errors that do not echo the full DSN
  ([#136](https://github.com/gombit-dev/gombit/issues/136)).

## [0.1.2] — 2026-08-20

### Changed

- **Breaking (module path):** the module moved from
  `github.com/LAA-Software-Engineering/gombit` to `github.com/gombit-dev/gombit`.
  Update imports and `go.mod`.

## [0.1.1] — 2026-08-19

### Fixed

- SQLite apps apply a seeded bootstrap migration, so `AutoMigrate` and Atlas
  never diverge ([#101](https://github.com/gombit-dev/gombit/pull/101), [#104](https://github.com/gombit-dev/gombit/pull/104)).
- The migration model registry persists, so adding a model never drops an older
  one ([#99](https://github.com/gombit-dev/gombit/pull/99)).
- The admin data plane's row type has a valid OpenAPI schema name ([#103](https://github.com/gombit-dev/gombit/pull/103)).
- Tutorial fixes: `.env` loads automatically, the generated JWT secret comment
  matches its value, generated forms show a required-field message, and
  `gombit client check` works outside this repository ([#98](https://github.com/gombit-dev/gombit/pull/98)).

## [0.1.0] — 2026-08-18

First tagged release. Milestones M0–M5 plus ADMIN-1 through ADMIN-3.

### Added

- **Runtime (M1).** Typed `config.Config` loaded from the environment;
  `framework.App` lifecycle with `OnStart` / `OnStop` hooks and graceful
  shutdown; application-owned route registration with the raw `*gin.Engine`
  reachable via `app.Router()`; structured logging; a cache runtime with memory,
  Redis, and noop drivers.
- **Databases (M1/M2).** GORM over SQLite, PostgreSQL, and MySQL, CI-gated on
  all three (D12), with a shared conformance suite.
- **Migrations (M2).** Atlas-backed `gombit db makemigrations`, `migrate`,
  `rollback`, `status`, `seed`, and `reset`, wrapping
  `ariga.io/atlas-provider-gorm` in Program Mode ([ADR-012](docs/adr/012-migrations-atlas-gorm-provider.md)).
  Versioned SQL, no hand-rolled DSL.
- **Contract (M3).** Huma-typed handlers over Gin as the source of truth for the
  API contract ([ADR-011](docs/adr/011-contract-layer-huma.md)); OpenAPI 3.1
  emitted from code; the D10 response envelope (`{data, meta?}` /
  `{error: {code, message, fields?, request_id}}`); generated TypeScript client
  with a drift check.
- **CLI (M4).** Cobra command tree ([ADR-014](docs/adr/014-cli-cobra.md)):
  `new`, `dev`, `build --embed`, `make resource`, `make command`, `db`,
  `openapi`, `client`, `routes`, `doctor`, `config show`, `createsuperuser`.
  Generators are idempotent and additive, edit Go source through `go/ast` only,
  and support `--dry-run` / `--force`.
- **Frontend and auth (M5).** Vite + React + TypeScript skeleton with router,
  generated client, and React Hook Form; Bearer JWT login with refresh rotation
  (access token held in memory, never `localStorage`); first-class cookie/session
  auth with CSRF double-submit (`--auth cookie`); the MUI CRUD preset
  (`--ui mui`); optional single-binary builds via `gombit build --embed`.
- **Admin (ADMIN-1..3).** A runtime generic admin over an explicit registry
  ([ADR-013](docs/adr/013-runtime-generic-admin.md)): `admin.Register`,
  `GET /api/v1/admin/meta`, the generic `/api/v1/admin/resources/{slug}` data
  plane, a framework-owned SPA under `/admin/`, and direct/group permission
  enforcement with a superuser bypass.
- `gombit version` (and `--version`), reporting version, commit, build date, Go
  toolchain, and platform. Release binaries are stamped via ldflags; `go install`
  builds fall back to module build info.
- Release pipeline (`.github/workflows/release.yml`): cross-compiled binaries
  for `linux/amd64`, `linux/arm64`, `darwin/amd64`, `darwin/arm64`, and
  `windows/amd64`, published with `SHA256SUMS.txt` on a `v*.*.*` tag or a manual
  bump.
- Documentation: [installation guide](docs/installation.md), an end-to-end
  [tutorial](docs/tutorial.md), and a [docs index](docs/README.md).
- `examples/tutorial/` — the finished tutorial application, compiled in CI.
- Issue templates for bug reports, feature requests, and questions.
- `SECURITY.md` and `CODE_OF_CONDUCT.md`.

### Changed

- README rewritten: badges, positioning, feature list, quickstart, architecture
  diagram, and a comparison table, with the doc link list moved to
  `docs/README.md`.
- CONTRIBUTING expanded with setup, the database test matrix, golden-test
  regeneration, and the contract drift check.
- CI now builds `./examples/...` so committed examples cannot rot.

### Fixed

- **Scaffolded apps now build with no manual steps.** `gombit new` wrote
  `require github.com/gombit-dev/gombit v0.0.0` — a version that
  has never existed on the module proxy — so `go build ./...` in a fresh tree
  failed with *missing go.sum entry*. The generated `go.mod` is now pinned to
  the version of the binary that scaffolded it (release tag or
  pseudo-version), and `go mod tidy` runs to populate `go.sum`. New
  `--framework-version` and `--skip-tidy` flags override each half. A CLI built
  from source still reports `dev`, which is unresolvable by design: the command
  explains that and prints the `replace` recipe instead of emitting a broken
  tree.

### Notes

- SQLite requires cgo (`mattn/go-sqlite3`). Official release binaries are built
  with cgo enabled on native runners; `go install` needs a C compiler if you use
  SQLite. PostgreSQL and MySQL are pure Go. See
  [installation.md](docs/installation.md).
- Post-v0.1 batteries — jobs, events, scheduler, mail, storage, gRPC,
  multi-tenancy, i18n — are **not** included. See
  [the build plan](docs/GOMBIT_BUILD_PLAN.md).

[Unreleased]: https://github.com/gombit-dev/gombit/compare/v0.12.0...HEAD
[0.12.0]: https://github.com/gombit-dev/gombit/compare/v0.11.0...v0.12.0
[0.11.0]: https://github.com/gombit-dev/gombit/compare/v0.10.1...v0.11.0
[0.10.1]: https://github.com/gombit-dev/gombit/compare/v0.10.0...v0.10.1
[0.10.0]: https://github.com/gombit-dev/gombit/compare/v0.9.0...v0.10.0
[0.9.0]: https://github.com/gombit-dev/gombit/compare/v0.8.0...v0.9.0
[0.8.0]: https://github.com/gombit-dev/gombit/compare/v0.7.1...v0.8.0
[0.7.1]: https://github.com/gombit-dev/gombit/compare/v0.7.0...v0.7.1
[0.7.0]: https://github.com/gombit-dev/gombit/compare/v0.6.1...v0.7.0
[0.6.1]: https://github.com/gombit-dev/gombit/compare/v0.6.0...v0.6.1
[0.6.0]: https://github.com/gombit-dev/gombit/compare/v0.5.0...v0.6.0
[0.5.0]: https://github.com/gombit-dev/gombit/compare/v0.4.0...v0.5.0
[0.4.0]: https://github.com/gombit-dev/gombit/compare/v0.3.1...v0.4.0
[0.3.1]: https://github.com/gombit-dev/gombit/compare/v0.3.0...v0.3.1
[0.3.0]: https://github.com/gombit-dev/gombit/compare/v0.2.1...v0.3.0
[0.2.1]: https://github.com/gombit-dev/gombit/compare/v0.2.0...v0.2.1
[0.2.0]: https://github.com/gombit-dev/gombit/compare/v0.1.14...v0.2.0
[0.1.14]: https://github.com/gombit-dev/gombit/compare/v0.1.13...v0.1.14
[0.1.13]: https://github.com/gombit-dev/gombit/compare/v0.1.12...v0.1.13
[0.1.12]: https://github.com/gombit-dev/gombit/compare/v0.1.11...v0.1.12
[0.1.11]: https://github.com/gombit-dev/gombit/compare/v0.1.10...v0.1.11
[0.1.10]: https://github.com/gombit-dev/gombit/compare/v0.1.9...v0.1.10
[0.1.9]: https://github.com/gombit-dev/gombit/compare/v0.1.8...v0.1.9
[0.1.8]: https://github.com/gombit-dev/gombit/compare/v0.1.7...v0.1.8
[0.1.7]: https://github.com/gombit-dev/gombit/compare/v0.1.6...v0.1.7
[0.1.6]: https://github.com/gombit-dev/gombit/compare/v0.1.5...v0.1.6
[0.1.5]: https://github.com/gombit-dev/gombit/compare/v0.1.4...v0.1.5
[0.1.4]: https://github.com/gombit-dev/gombit/compare/v0.1.3...v0.1.4
[0.1.3]: https://github.com/gombit-dev/gombit/compare/v0.1.2...v0.1.3
[0.1.2]: https://github.com/gombit-dev/gombit/compare/v0.1.1...v0.1.2
[0.1.1]: https://github.com/gombit-dev/gombit/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/gombit-dev/gombit/releases/tag/v0.1.0
