# Upgrade notes

<!-- Generated from upgrade/manifest.yaml by
     go test ./upgrade -run TestUpgradeNotesDoc -update
     Do not edit by hand: change the manifest. -->

What each release asks of an application moving to it, newest first. This
page, the release notes, and the upgrade tooling all come from the same
compatibility manifest (see [upgrade.md](upgrade.md)).

## v0.12.0

### Manual: action required

- **Breaking.** Every GORM write of `auth.User` stores the email lowercase, without surrounding spaces, as registration does. Users stored in another form before still cannot sign in on PostgreSQL and SQLite until you update them. (`user-email-normalized`, behavior, [#719](https://github.com/gombit-dev/gombit/issues/719))

  Only for an app that writes users itself, with an import, the admin or
  its own code. Registration, `gombit createsuperuser` and the external
  providers always stored the email in this form.

  - On PostgreSQL and SQLite, look for users stored in another form:
    `SELECT id, email FROM users WHERE email <> LOWER(TRIM(email));`.
    They cannot sign in or reset their password. First look for
    addresses that two accounts share, and decide which one stays:
    `SELECT LOWER(TRIM(email)), COUNT(*) FROM users GROUP BY 1 HAVING COUNT(*) > 1;`.
    Then update the rest:
    `UPDATE users SET email = LOWER(TRIM(email)) WHERE email <> LOWER(TRIM(email));`.
    SQLite's `LOWER` changes only ASCII letters.
  - Code that writes `Ada@Example.com` and later looks for exactly that,
    such as a seed with `FirstOrCreate(&user, auth.User{Email: "Ada@Example.com"})`,
    no longer finds the row on PostgreSQL and SQLite. Use the lowercase
    address in the lookup.
  - Writes that skip GORM's hooks are stored as they are: SQL,
    `UpdateColumn`, `UpdateColumns` and `Create` from a map. Normalize
    the email there.

- `gombit upgrade contract --url` and `gombit client check --url` fail on a response that is not a valid OpenAPI 3.1 document. (`contract-url-validated`, cli, [#717](https://github.com/gombit-dev/gombit/issues/717))

  They took any JSON, and `--write` replaced the committed document with
  it. If a CI job fails with `missing openapi 3.1 version`, point `--url`
  at the app's `/openapi.json`. If it fails with `invalid OpenAPI 3.1
  document`, fix what the error names: `gombit openapi generate` already
  refuses that document.

- The generated create request checks a decimal's `min=` and `max=`, and has the right defaults and formats, also when Gombit's `types` package is imported under another name. (`generated-code-import-alias`, scaffold, [#726](https://github.com/gombit-dev/gombit/issues/726))

  Only for a resource whose `dto.gen.go` imports
  `github.com/gombit-dev/gombit/types` as `types1`, or that has a field
  of an app's own `types.Date`, `types.TimeOfDay` or `types.Duration`, or
  of a UUID type whose import path does not end in `uuid`, such as
  `github.com/gofrs/uuid/v5` (it gets `format: uuid`): run `gombit generate`, then regenerate the OpenAPI document and the
  TypeScript client. A create with a decimal out of its bounds then
  answers 422; it was a 500 from the database's check.

- `gombit upgrade contract` reports resources it cannot check because of the app's layout as `unchecked`, not `absent`. (`upgrade-contract-other-layout`, cli, [#715](https://github.com/gombit-dev/gombit/issues/715))

  This is for an app with resources from `gombit make resource` that
  moved or renamed `cmd/server/main.go` or
  `internal/platform/database.go`. There, a CI job that runs the command
  with `--strict` now fails, as `gombit generate --check` does, and the
  document and the client are not compared with the `--url` one. Move the
  file back, or run the command without `--strict`.

- **Breaking.** The list query of a generated resource (filters, `ordering`, `aggregate`) names a field as its request and response bodies do; it used the column's name, which `gorm:"column:..."` or an `embeddedPrefix` makes another one. (`list-query-wire-names`, api, [#732](https://github.com/gombit-dev/gombit/issues/732))

  Only a resource with a `filterable`, `sortable` or `aggregatable`
  field whose column is not named like its JSON field is affected. For
  `Title` with `gorm:"column:legacy_title"`, `?legacy_title=` becomes
  `?title=` and `?ordering=legacy_title` becomes `?ordering=title`.

  A Go name with an initialism can be one too, whether you wrote it or
  `make resource` did before v0.11.0: `URLID` is `urlid` in the
  body and `url_id` in the database. The foreign key of
  `plan_b:belongs_to:Plan`, which is filterable by default, is
  `plan_bid` and `plan_b_id`.

  Run `gombit upgrade contract --write`, which regenerates the handlers,
  the OpenAPI document and the TypeScript client. If a `handler.gen.go` changed, change the clients
  that send the old names: an old filter name is ignored, so the list
  comes back unfiltered, and an old ordering is a 422.

- `gombit upgrade check` also exits 1 for a file that build constraints exclude and that names a deprecated framework API. (`upgrade-check-excluded-files`, cli, [#712](https://github.com/gombit-dev/gombit/issues/712))

  A CI job that runs it can fail where it passed. Run it with the tags,
  `GOOS` or `GOARCH` of the files it lists, for example
  `GOFLAGS=-tags=integration gombit upgrade check`, and replace the uses
  it then reports. For a file with `//go:build ignore`, replace the APIs
  that the list names, without a rerun: Go's standard library has files
  with that tag too, so a build with it fails.

- `gombit db verify` and the deployment manifest classify `ALTER COLUMN ... DROP NOT NULL` and `DROP DEFAULT` as a non-destructive `alter_column`; they reported a dropped column named `NOT` or `DEFAULT`, and asked for a confirmation. (`manifest-drop-not-null`, cli, [#736](https://github.com/gombit-dev/gombit/issues/736))

  Only for an app with such a statement in a migration that has a
  committed `.manifest.json`: `gombit db verify` fails with `declared
  operations do not match the SQL` until you write the manifest again
  with `gombit db verify --write`.

- When `.env` has a variable twice, its last value counts, not its first. (`dotenv-last-value`, config, [#711](https://github.com/gombit-dev/gombit/issues/711))

  Look for variables that a `.env` file of yours has more than once:

  ```sh
  sed -nE 's/^[[:space:]]*([^#=[:space:]]+)[[:space:]]*=.*/\1/p' .env | sort | uniq -d
  ```

  The app used the first value of each, and now uses the last. Keep the
  line with the value you want, and remove the others.

- **Breaking.** An optional `decimal` (`*types.Decimal`, or one with a default) accepts null in the create request, and the OpenAPI document and the TypeScript client say that it can be null; the request was refused. (`optional-decimal-nullable`, api, [#733](https://github.com/gombit-dev/gombit/issues/733))

  Run `gombit upgrade contract --write`: `gombit generate --check`
  reports the `dto.gen.go` of a resource with such a field as stale
  until then.

  In the TypeScript client the field is then `string | null`, in the
  response too when the model's field is a pointer. Code of yours that
  reads it as a `string` has to handle null, which the API already sent.

- **Breaking.** Once an app has a migration in `database/migrations`, `gombit createsuperuser` no longer creates or changes the auth tables, and a new app's server no longer runs AutoMigrate: a migration that ran after them failed with `already exists`. (`automigrate-leaves-tables-to-migrations`, cli, [#738](https://github.com/gombit-dev/gombit/issues/738))

  A script that runs `gombit createsuperuser` on a new database now
  has to run `gombit db migrate` before it. If no migration creates the
  auth tables, add them with `gombit db makemigrations`, with a
  `--model` for each auth model in the app's `AutoMigrate`.

  `cmd/server/main.go` is yours, so an existing server still creates
  tables ahead of their migration. To leave them to `gombit db
  migrate`, import `github.com/gombit-dev/gombit/migrations` and, in
  the `app.OnStart` hook, replace `return platform.AutoMigrate(db)`
  with:

  ```go
  return migrations.AutoMigrate(ctx, db, migrations.DefaultDir, app.Logger(), platform.AutoMigrate)
  ```

  From then on a new model or field has no table or column until its
  migration is applied, so run `gombit db check` first: it lists what
  no migration has.

- **Breaking.** The `gombit db` commands fail when the migration directory does not exist, instead of treating it as an empty one. (`missing-migration-directory`, cli, [#705](https://github.com/gombit-dev/gombit/issues/705))

  `migrate`, `rollback`, `reset`, `lint`, `repair`, `verify` and `check`
  used to pass. If a deploy or a CI job now fails with `the migration
  directory ... does not exist`, it did not apply or check anything
  before: correct its `--dir` or its working directory, or copy
  `database/migrations` into the image it runs in. An app that has no
  migration yet needs the directory in the repository, for example with
  a `.gitkeep` file in it. `makemigrations` still creates it.

  Code that calls `migrations.ListMigrationFiles` or
  `migrations.ListMigrationFilesWithSkipped` gets an error that wraps
  `os.ErrNotExist`, where it got an empty list.

- A new app's `frontend/vite.config.ts` reads `VITE_API_URL` and any other `VITE_*` variable from the app's root `.env`, where `gombit new` writes them; an app generated before ignores them there. (`vite-reads-root-env`, scaffold, [#739](https://github.com/gombit-dev/gombit/issues/739))

  Only an app that sets a `VITE_*` variable in its root `.env` has to
  act. Either add `envDir: "..",` to `defineConfig` in
  `frontend/vite.config.ts`, and move what is in `frontend/.env*` to
  the root, since Vite then stops reading it, or move the variable to
  `frontend/.env`.

  With `envDir`, `gombit build --embed` reads the root `.env` too:
  leave `VITE_API_URL` empty there for a single binary.

- `gombit db reset` on PostgreSQL drops the schema the migrations run in, and the ones they created, instead of always `public`, and keeps the schema's owner and grants. (`db-reset-postgres-current-schema`, cli, [#702](https://github.com/gombit-dev/gombit/issues/702))

  Nothing changes for an app that uses `public`, has no `CREATE SCHEMA`
  in its migrations, and connects with one role.

  - If the DSN or the role sets a `search_path`, reset now drops that
    schema, and `public` stays.
  - A `search_path` in the DSN that Atlas cannot use is refused before
    anything is dropped: a list, such as `tenant_1,public`, or a name
    that needs quotes. Set it to the schema of the app alone.
  - If another role creates tables in `public`, give it that right
    yourself: `GRANT CREATE ON SCHEMA public TO <role>`. Reset used to
    grant everything on `public` to everybody. A database that an
    earlier reset left that way keeps those grants.
  - If a reset failed because a schema of your migrations already
    exists, drop that schema once and reset again.

- The frontend of a new app signs the user out only when the session refresh is rejected, no longer when it fails with a 5xx or a network error; an app scaffolded before keeps the old behavior until its copy is changed. (`scaffold-refresh-failure-keeps-session`, scaffold, [#580](https://github.com/gombit-dev/gombit/issues/580))

  Only a 401 ends the session, or, in cookie mode, a 403 that comes
  back after the CSRF token was renewed. After any other failure the
  tokens stay, the request that needed the refresh fails with that
  error, and the next one tries again. In cookie mode, `RequireAuth`
  also sends the user to `/login` only when `GET /me` is a 401, and
  otherwise offers to try again.

  The upgrade does not touch `frontend/src/api/client.ts` and, in
  cookie mode, `frontend/src/auth/RequireAuth.tsx`. To change them,
  scaffold an app with the same `--auth` and `--ui` in another
  directory (`gombit new`) and copy them over yours, or only the parts that
  differ if you have edited yours: `refreshSession`, the code after
  each call of it, and in `RequireAuth.tsx` the `failed` state.

  A refresh whose answer was lost may have succeeded on the server, so
  the next one can present a refresh token that has already rotated.
  That is a 401, which signs this browser out; once
  `GOMBIT_AUTH_REFRESH_REUSE_GRACE` has passed it also counts as reuse
  and ends every session of the user.

- A job on its last attempt is no longer filed as failed because its ack was lost, or because it outlived the worker's shutdown. (`jobs-unsettled-last-attempt`, behavior, [#701](https://github.com/gombit-dev/gombit/issues/701))

  The worker repeats a failing ack, release or move to the failed jobs
  for up to 30 seconds, and the job keeps its concurrency slot
  meanwhile. A last attempt that ignores the cancellation at shutdown
  runs again.

  A failed job from before the upgrade with the error "previous worker
  did not settle the job before its lease expired" may have succeeded:
  check that before you run `gombit jobs retry` on it.

- An app that embeds its frontend serves `about/index.html` at `/about`, where it served the root `index.html`; check it if the build has an `index.html` in a subdirectory. (`embedded-frontend-directory-index`, behavior, [#858](https://github.com/gombit-dev/gombit/issues/858))

  `gombit build --embed` copies `frontend/dist` into the binary. A plain
  Vite build has one `index.html`, at its root, and nothing changes. If
  yours has others (from `frontend/public`, or a multi-page build),
  their directories' paths now serve them. Where the client's router
  owns such a path, move or remove the file.

### Informational

- A handler's 401 behind the Bearer gate has `WWW-Authenticate: Bearer realm="api"`. (`bearer-challenge-every-401`, behavior, [#720](https://github.com/gombit-dev/gombit/issues/720))

  This covers the auth routes, such as a password change whose session
  ended meanwhile, and the routes of the app that use
  `auth.RequireBearer`. A `WWW-Authenticate` that a handler sends itself
  stays as it is. The generated client does not read the header, and
  cookie mode is not affected.

- `gombit upgrade fix` and `gombit upgrade check` work through a symlinked application directory. (`upgrade-through-symlinked-dir`, cli, [#718](https://github.com/gombit-dev/gombit/issues/718))

  From a working directory that is a symlink, `fix` rewrote nothing and
  `check` printed absolute paths. With a symlink as `--dir`, `fix` did
  not list the files that build constraints exclude.

- `gombit upgrade` writes a symlinked `gombit.yaml`, `go.mod`, `go.sum` or Go file through its link. (`upgrade-writes-through-symlinks`, cli, [#716](https://github.com/gombit-dev/gombit/issues/716))

  `baseline --write`, `fix --write` and the restore after a failed
  `--to` replaced the link with a new file, and left the file it points
  to as it was. The link now stays, and that file changes.

- The `auth.identity.unlinked` audit event records the client's IP and User-Agent. Both were empty. (`unlink-audit-origin`, security, [#723](https://github.com/gombit-dev/gombit/issues/723))

- `gombit upgrade --to` also records the modules and sums the app's packages and tests need with the target. (`upgrade-leaves-app-building`, cli, [#713](https://github.com/gombit-dev/gombit/issues/713))

  The upgraded app could fail to build with `missing go.sum entry` until
  `go mod tidy`. The command now runs a second `go get`, for the app's
  own packages. When the target no longer has a package the app imports,
  the upgrade is still applied, and its output names the package.

- The input sanitizer no longer rewrites `current_password` and `new_password`. (`sanitizer-password-fields`, security, [#721](https://github.com/gombit-dev/gombit/issues/721))

  This is for an app with `GOMBIT_SECURITY_SANITIZE_INPUT=true`, and
  covers its own fields with these names too. A user who changed to a
  password with an HTML tag in it has the text without the tag as their
  password, and can reset it.

- `gombit generate` writes code that builds for a `file` or `image` field with a read-only (`read`, `read,server`) or write-only (`write`) policy. (`file-field-policies-compile`, scaffold, [#727](https://github.com/gombit-dev/gombit/issues/727))

- On MySQL, `gombit db reset` also drops the stored functions, procedures and events of the database; they stayed. (`reset-mysql-routines`, cli, [#710](https://github.com/gombit-dev/gombit/issues/710))

- A password reset also clears the failed logins that the address it was made from has for the account, so the owner signs in with the new password at once instead of getting a 429. (`reset-clears-address-lockout`, security, [#722](https://github.com/gombit-dev/gombit/issues/722))

- `gombit generate` writes code that builds for a default on a nullable `uint`, `int64`, float or named-type field. (`pointer-defaults-compile`, scaffold, [#728](https://github.com/gombit-dev/gombit/issues/728))

- `gombit db rollback` runs a down file with `-- atlas:txmode none` outside a transaction, and `PRAGMA foreign_keys = off` in a SQLite down file takes effect: rebuilding a table no longer deletes the rows that reference it with `ON DELETE CASCADE`. (`rollback-without-transaction`, cli, [#709](https://github.com/gombit-dev/gombit/issues/709))

- `gombit make resource` refuses a name whose HTTP path another resource already serves, also one without frontend pages and the scaffolded `product`. The app panicked at startup before. (`make-resource-path-conflict`, cli, [#725](https://github.com/gombit-dev/gombit/issues/725))

- `gombit make resource` in a MySQL app refuses `unique` or `index` on a `text` or `json` field, or on a string of more than 768 characters, which MySQL cannot index, before it writes anything. (`make-resource-mysql-indexes`, cli, [#730](https://github.com/gombit-dev/gombit/issues/730))

- The `gombit db` commands that run Atlas work with a `postgres://` DSN that has several hosts or a parameter only the app's driver knows, such as `default_query_exec_mode`. (`atlas-with-pgx-dsns`, cli, [#706](https://github.com/gombit-dev/gombit/issues/706))

- `gombit make resource` refuses `min=` / `max=` on every column name that SQLite, PostgreSQL or MySQL reserves (`rank`, `rows`, `interval`, `placing`, ...), as it already did for `order`; models that exist are unchanged. (`make-resource-check-reserved-names`, cli, [#731](https://github.com/gombit-dev/gombit/issues/731))

- The form and list pages of `gombit make resource` are typed against the generated client, so a field renamed on the backend is a TypeScript error in them; pages that exist are unchanged. (`generated-pages-typed`, client, [#733](https://github.com/gombit-dev/gombit/issues/733))

- Several `gombit db migrate` can start at once on an empty PostgreSQL or MySQL database; all but one failed to create `framework_migrations`. (`concurrent-migrate-on-an-empty-database`, cli, [#703](https://github.com/gombit-dev/gombit/issues/703))

- `gombit make resource` refuses a resource or a `many_to_many` field whose table is already a join table of another model, or the other way round, before it writes anything. (`make-resource-join-table-conflict`, cli, [#729](https://github.com/gombit-dev/gombit/issues/729))

- `gombit client check` refuses to run without `--url` in an application; it compared the app with the framework's sample API, and `--write` replaced the app's `openapi.json` and client with that API's. (`client-check-needs-url`, cli, [#737](https://github.com/gombit-dev/gombit/issues/737), [#740](https://github.com/gombit-dev/gombit/issues/740))

- The commands `gombit upgrade` and `gombit upgrade contract` print quote a path that a shell would split. (`upgrade-steps-quote-paths`, cli, [#714](https://github.com/gombit-dev/gombit/issues/714))

  With `--migrations "db migs"`, the steps read
  `gombit db plan --dir "db migs"`. Without the quotes, they failed when
  copied into a shell. Commands with a plain path are as before.

- `framework.WithSPAFallback` answers unknown frontend paths with a 404, and `framework.WithImmutableAssets` lets caches keep hashed files. Static files no longer set the CSRF cookie. (`embedded-frontend-fallback-and-caching`, behavior, [#858](https://github.com/gombit-dev/gombit/issues/858))

- `gombit new` accepts a prompt's answer in any case, as it does for the flags. (`new-prompt-answers-any-case`, cli, [#744](https://github.com/gombit-dev/gombit/issues/744))

- The framework requires `github.com/gin-gonic/gin` v1.13.0, and with it `golang.org/x/crypto` v0.60.0 and `golang.org/x/net` v0.64.0. (`gin-v1-13-0`, dependency, [#884](https://github.com/gombit-dev/gombit/issues/884))

  Go's minimal version selection moves an app's build to them with the
  framework upgrade. In an app's own Gin code:

  - `Any` also registers the HTTP `QUERY` method, so an app that
    registers `QUERY` for the same path itself panics at startup.
  - An IPv4 address written as IPv6 in `GOMBIT_HTTP_TRUSTED_PROXIES`,
    such as `::ffff:10.0.0.1`, now trusts that proxy. It trusted
    `::/32` instead, which does not contain it.

  Gin's [release notes](https://github.com/gin-gonic/gin/releases/tag/v1.13.0)
  have the rest. The read-header timeout they describe is for
  `Engine.Run`; a Gombit app's server sets its own, as before.

- The framework requires `github.com/mattn/go-sqlite3` v1.14.55, which has SQLite 3.55.0. (`go-sqlite3-v1-14-55`, dependency, [#887](https://github.com/gombit-dev/gombit/issues/887))

  Go's minimal version selection moves an app's build to it with the
  framework upgrade. The driver now reads a column declared as
  `timestamp with time zone` as a `time.Time`, as it does `timestamp`
  and `datetime` ones; it returned the stored text.

- The framework requires newer AWS SDK for Go v2 modules (the S3 storage driver): `github.com/aws/aws-sdk-go-v2` v1.51.2, `/config` v1.34.3, `/credentials` v1.22.3 and `github.com/aws/smithy-go` v1.32.1. (`aws-sdk-v1-51-2`, dependency, [#883](https://github.com/gombit-dev/gombit/issues/883), [#886](https://github.com/gombit-dev/gombit/issues/886))

  Go's minimal version selection moves an app's build to them with the
  framework upgrade.

- The framework requires `github.com/pb33f/libopenapi` v0.46.0, which changes its Go API. (`libopenapi-v0-46-0`, dependency, [#885](https://github.com/gombit-dev/gombit/issues/885))

  Only an app that imports libopenapi itself to compare documents can
  notice: some `what-changed` structs have new fields, and which enum
  changes count as breaking is different. See its
  [migration guide](https://github.com/pb33f/libopenapi/blob/v0.46.0/MIGRATING.md).
  Go's minimal version selection moves an app's build to it with the
  framework upgrade.

## v0.11.0

### Manual: action required

- **Breaking.** The commands that generate the TypeScript client take the API prefix from `GOMBIT_API_PREFIX`; set it in CI too if the app has a custom one. (`client-prefix-from-config`, cli, [#506](https://github.com/gombit-dev/gombit/issues/506))

  This is about `gombit client generate`, `gombit client check`,
  `gombit upgrade contract` and `gombit db check --openapi-url`. They
  read the variable from the environment or the app's `.env`, and used
  to guess the prefix from the paths of the OpenAPI document. An app
  with the default prefix, `/api/v1`, has nothing to do.

  With a custom prefix, a CI job that runs one of them without `.env`
  reports the client as stale until the job sets the variable.
  Regenerate the client once: an app whose routes all shared a first
  segment, or that has routes outside the prefix, gets other path keys.

  Go code that calls `client.Generate` or `client.CheckDrift` passes the
  prefix in the new `APIPrefix` field.

- **Breaking.** An app with `GOMBIT_ENV=production` does not start with a secret copied from Gombit's examples; generate a new one. (`published-secrets-in-production`, security, [#504](https://github.com/gombit-dev/gombit/issues/504))

  - Configuration: `GOMBIT_JWT_SECRET`: some values are now refused in production.
  - Configuration: `GOMBIT_AUTH_MFA_KEY`: some values are now refused in production.
  - Configuration: `GOMBIT_STORAGE_URL_SECRET`: some values are now refused in production.

  This is about `dev-only-example-jwt-secret-not-for-prod` and
  `dev-only-storage-example-url-signing-secret`, as
  `GOMBIT_JWT_SECRET`, `GOMBIT_AUTH_MFA_KEY` or
  `GOMBIT_STORAGE_URL_SECRET`. Anyone can read them, so anyone could
  sign an access token for any user of such an app. Set a random value
  (`openssl rand -hex 32`) before you upgrade.

  With a new JWT secret, access tokens and storage URLs signed before
  are refused. Enrolled authenticators and recovery codes stop working
  too when `GOMBIT_AUTH_MFA_KEY` was one of these values, or is not set
  (its keys then come from the JWT secret): reset the MFA of those users
  so that they enroll again.

- `HEAD` on a path with a `GET` route answers with the status and headers of the `GET`, not a 405. (`head-on-get-routes`, behavior, [#502](https://github.com/gombit-dev/gombit/issues/502))

  The `GET` route's middleware and handler run for the `HEAD`, and see
  `HEAD` as the request method. Look for raw Gin handlers registered for
  both `GET` and another method that treat everything that is not a
  `GET` as the write, and make them test for the write's method
  (`POST`). Otherwise a `HEAD` runs the write, and in cookie mode it
  does so without a CSRF token, because `HEAD` is a safe method.

  Nothing else has to change. A route the app registered for `HEAD`
  works as before, and so does an app with its own router
  (`framework.WithRouter`).

- On PostgreSQL and SQLite, `gombit db rollback` refuses a down file with `BEGIN`, `COMMIT`, `ROLLBACK` or another transaction statement; remove them. (`down-files-without-transactions`, cli, [#489](https://github.com/gombit-dev/gombit/issues/489))

  The rollback runs the whole batch in one transaction, and a `COMMIT`
  in a down file made a part of it permanent. Look for these statements
  in `database/migrations/downs` and delete them: the file is atomic
  without them. Savepoints can stay.

  A down file that used `COMMIT` to run something outside a transaction,
  such as PostgreSQL's `DROP INDEX CONCURRENTLY`, no longer works. Use
  the form that can run in a transaction (`DROP INDEX`), or run the
  statement by hand.

- A model's `Validate` sees the row as `Updates` and `Update` leave it, so an update that used to commit an invalid value is refused; an update through `db.Model(&T{}).Where(...)` now reads the rows it matches. (`validate-sees-the-update`, behavior, [#487](https://github.com/gombit-dev/gombit/issues/487))

  `db.Model(&row).Updates(...)` and `.Update(col, val)` ran `Validate`
  on the row as loaded, and an update through an empty model ran it on
  that empty model. Both now run it on the row with the new values, so
  expect a `*database.ValidationError` (a 422 through
  `MapPersistError`) from code that wrote values `Validate` refuses,
  and from an update of a stored row that is already invalid in
  another column. Find and repair such rows before upgrading.

  For a model with `Validate`, `db.Model(&T{}).Where(...).Update(...)`
  first reads the rows it matches, with `FOR UPDATE` on PostgreSQL and
  MySQL. If a bulk update of many rows can't afford it, run it as SQL
  with `db.Exec`, which has no hooks. A model passed with its key and
  only some of its other fields is validated as it is: pass the whole
  row or only the key.

  A column set to an SQL expression (`gorm.Expr`) still shows its old
  value to `Validate`.

- When the build target is Windows, the default `--out` gains the target's executable suffix (`bin/server.exe`); an explicit `--out` is still taken literally, and `gombit new` writes a host-independent `.air.toml`. (`build-embed-windows-exe`, cli, [#741](https://github.com/gombit-dev/gombit/issues/741))

  `go build -o` does not append `.exe` when `-o` names a file, so the
  documented `./bin/server` could not be run on Windows. The default
  `--out` now takes its suffix from the Go toolchain's `GOEXE`, so
  `GOOS`, a `go env -w` setting and the toolchain default all resolve
  the way they do for `go build`. An explicit `--out` is unchanged:
  `--out bin/` and `--out dist/app-v1.2` keep the meaning `go build -o`
  gives them.

- `gombit new` writes `.air.toml` with `./tmp/server.exe` on every platform; existing apps keep their old `.air.toml` until a Windows developer edits it. (`scaffold-air-windows-exe`, scaffold, [#741](https://github.com/gombit-dev/gombit/issues/741))

  A file named `server.exe` runs on Linux and macOS too, so the
  scaffold no longer depends on the host that generated it: an app
  generated on one host and cloned onto Windows works with `gombit dev`
  unchanged, and the README keeps `./bin/server` (PowerShell resolves
  it through `PATHEXT`).

  Applications scaffolded before this release are not rewritten. A
  Windows developer on an existing app changes `bin` and `cmd` in
  `.air.toml` from `./tmp/server` to `./tmp/server.exe`.

- `gombit make resource` refuses a resource whose table the framework owns, such as `User` (auth's `users`), or whose `many_to_many` field makes such a join table. (`resource-framework-table-collision`, cli, [#468](https://github.com/gombit-dev/gombit/issues/468))

  An app with such a resource used to build with the framework's
  table defined by the resource's columns, and register and login
  then failed with 500. If the app has one, move it to another name
  and table, and check that its migrations still define the
  framework's columns.
  An app without one has nothing to do: a refused `gombit make
  resource`, `--force` included, writes nothing, so run it under
  another name.

- `gombit config show`, `gombit doctor` and `config.RedactDSN` hide the whole database password. If the DSN is one they printed part of, and that output was shared, change the password. (`redact-dsn-as-the-driver-reads-it`, security, [#486](https://github.com/gombit-dev/gombit/issues/486))

  Only for a MySQL password with an `@`, or a PostgreSQL `key=value`
  DSN with spaces around the `=` of the password (`password = x`) or
  an escaped quote in it (`password='it\'s'`). There, the output had
  all or the end of the password. If it is in a log or a ticket that
  others can read, change the password. Otherwise there is nothing to
  do.

- The admin refuses to create a resource whose string primary key contains `/`, or is `.` or `..`; a field default or a model hook that builds such keys must change, and rows already stored need cleanup, not an upgrade step. (`admin-slash-in-string-key`, behavior, [#695](https://github.com/gombit-dev/gombit/issues/695))

  The admin addresses a row by the `{id}` path segment, and the router
  matches on the decoded path. A key such as `foo/bar` therefore reached
  the server as two segments, matched no detail, update or delete route,
  and left a row that could be created and listed but never opened,
  edited or deleted ([#695](https://github.com/gombit-dev/gombit/issues/695)).
  `POST /api/v1/admin/resources/{slug}` now answers 422 with a field
  error on the primary key instead of storing a row it could never
  address again. The refusal covers `.` and `..` as well: a URL parser
  removes a dot segment before sending, so the browser cannot name such
  a row either. It judges the key the INSERT writes, so a key a field
  default or a model hook supplies is refused too, and the create is
  rolled back. Nothing else in the admin or the generated API changes,
  and apps that never create such keys need no work.

  Rows written outside the admin (app code, seeds, the generated API)
  can still carry a `/` in a string primary key; the create-only check
  does not find them, and they stay unaddressable in the admin exactly
  as before. That makes this cleanup, not an upgrade step: renaming
  first, later or never changes nothing for the upgrade itself. List
  them with `SELECT * FROM tags WHERE code LIKE '%/%' OR code IN ('.', '..')`
  and rename or delete them outside the admin, together with whatever
  references them — a belongs_to column or a join table pointing at the
  old key has to move in the same change, or the references are left
  dangling.
  A `+` in a key needs no special handling.

- `gombit generate` refuses a model whose `filterable` field has the name of a parameter the list already has, such as `page` or `per_page`. (`generate-filter-name-clash`, scaffold, [#475](https://github.com/gombit-dev/gombit/issues/475))

  `search`, `ordering` and `aggregate` are refused only where the
  resource has that parameter: a `searchable`, `sortable` or
  `aggregatable` field.

  Most of these models generated a handler that did not compile. One
  kind did compile: a field with another Go name and the parameter's
  column name, such as `Number` with `gorm:"column:page"`. There,
  `?page=2` picked the second page and also filtered by 2. Remove
  `filterable` from the field, or rename its column, and run
  `gombit generate`.

- `gombit make resource` writes its migration for `GOMBIT_DATABASE_DRIVER` instead of the `database:` line of `gombit.yaml`; a script or CI job that runs it in a Postgres or MySQL app without a `.env` has to set the variable. (`make-resource-runtime-driver`, cli, [#476](https://github.com/gombit-dev/gombit/issues/476))

  `gombit db makemigrations` and the app already read the driver from
  the environment and `.env`. Where the variable is set nowhere and
  `gombit.yaml` names another database than the default, `sqlite`,
  `make resource` stops before it writes anything. It also stops on a
  configuration the app would not start with. `--skip-migrations`
  needs neither.

  If the app was moved from SQLite to another database, look in
  `database/migrations` for SQLite SQL that `make resource` wrote
  since: `AUTOINCREMENT`, or backticks in a Postgres app (MySQL's own
  migrations have backticks too). If `gombit db status` lists the file as
  pending, delete it, run `gombit db hash`, and write it again with
  `gombit db makemigrations`.

- `gombit db migrate` records what it applied before a migration that fails; a database where one failed before may have applied migrations that `gombit db status` lists as pending, and `gombit db rollback` refuses there until they are recorded. (`failed-migrate-is-recorded`, cli, [#481](https://github.com/gombit-dev/gombit/issues/481))

  `gombit db rollback` rolled back an older batch in that state,
  which could drop tables the unrecorded migrations depend on. If
  `gombit db status` warns `applied but not recorded`, run
  `gombit db migrate`: it records them, even when a later migration
  fails again. They get a batch of their own. If it warns that a
  migration `failed after` some of its statements, which can happen on
  MySQL and with `-- atlas:txmode none`, fix the rest of that
  migration and run `gombit db migrate`; until then
  `gombit db rollback` refuses too. The repair may add or remove
  statements after the ones that ran. If Atlas panics with `index out
  of range` since such a repair, `gombit db migrate` corrects that.

- The create request `gombit generate` writes refuses a `uint` or `uint64` value of 2^63 or more with a 422; run `gombit generate` to get the bound, and on SQLite look for a row that already holds one. (`generated-uint-upper-bound`, behavior, [#472](https://github.com/gombit-dev/gombit/issues/472))

  `dto.gen.go` bounded an unsigned field below and not above. SQLite
  stored 18446744073709551615 as -1, which does not scan back into the
  field: the create answered 500 with the row stored, and so did every
  later read of it or of a list with it. A resource
  keeps accepting such a value until its `dto.gen.go` is regenerated:
  run `gombit generate` and `gombit client generate`. The request
  publishes the bound as `exclusiveMaximum`, and refuses the last 512
  values below 2^63 too, because it compares integers as floating-point
  numbers. A field with a smaller `max=` is unchanged.

  On SQLite, a negative value in an unsigned column is such a row:
  `SELECT id FROM items WHERE n < 0`. Correct or delete it. MySQL's
  column is unsigned and holds these values: existing rows still read,
  and new ones are refused.

- `gombit make resource` uses one name for a field in the form, the list page, the `min`/`max` CHECK, the API and the database; a page or CHECK it generated before for a field such as `address_line_1`, `x_y` or `url_id` may use a name the API or the database doesn't, and a few names are refused or change in the API. (`make-resource-one-field-name`, scaffold, [#470](https://github.com/gombit-dev/gombit/issues/470))

  The pages and the CHECK used the name as typed. The API and the
  column are named after the model's Go field, which can differ: before
  a digit (`address_line_1` is `address_line1`), between single letters
  (`x_y` is `xy`) and where an initialism or a single letter is next to
  an initialism (in the API, `url_id` was `urlid`, `x_id` was `xid`, and
  the foreign key of `plan_b:belongs_to:Plan` was `plan_bid`). The
  create form of such a field fails with `unexpected
  property`, and an app with a CHECK on one stops at startup with `no
  such column`. Nothing already generated is rewritten: in the
  resource's `form.tsx` and `list.tsx`, use the name `dto.gen.go` has
  in its `json` tag, and in the model's `check:` tag, the column's name.

  Column names do not change. When the resource is scaffolded again
  with `--force`, the API name changes to the column's wherever the two
  differed, and the Go field with it, so API clients and Go code that
  use them have to follow:

  - an initialism next to another: `url_id` was `urlid`
    (`URLID` is now `UrlID`);
  - a single letter next to an initialism: `x_id` was `xid`, `url_x`
    was `urlx`;
  - the foreign key of a relation whose name ends in either:
    `plan_b:belongs_to:Plan` is `plan_b_id`, was `plan_bid`;
  - a plural initialism typed in camelCase: `webURLs` is `web_urls`, was
    `web_ur_ls`, and `userIDs` is `user_ids`, was `user_i_ds`. The form
    and the API agreed on these, so such a resource works today.

  `make resource` now refuses a field whose column can't have the API's
  name because GORM reads capitals in ASCII letters only: one with a
  word that starts or ends with an accented letter (`édition`,
  `date_édition`, `café`, `écrivain:belongs_to:Author`). The API had
  `édition` and the database `Édition`. A resource that has such a
  field keeps working, and `gombit generate` still accepts it, but
  running `make resource` with that field again fails.

- The migration commands accept the MySQL and PostgreSQL `key=value` DSNs the app's driver accepts, and no longer print one they cannot read. If one was printed, change its password. (`migration-dsn-as-the-driver-reads-it`, cli, [#485](https://github.com/gombit-dev/gombit/issues/485))

  `gombit db migrate`, `status` and `check` used to fail with
  `migrations: unsupported mysql DSN "..."` for a MySQL password with
  an `@`, a unix socket or the default address, and with `invalid
  postgres DSN fragment "..."` for a quoted password with a space.
  Those errors had the password, or part of it. If one is in a log
  that others can read, such as a CI job's, change the password. The
  same goes for the error of a `postgres://` DSN with an unescaped `@`
  or `/` in the password, which is now refused: write `%40` or `%2F`.
  A `key=value` DSN without a `host`, `port` or `dbname` now means
  the ones the app connects to (`PGHOST`, or the local socket), not
  `localhost:5432`. Otherwise there is nothing to do.

- `gombit db migrate` works with a PostgreSQL `search_path`: `atlas_schema_revisions` is in the app's schema, not always in `public`. A database where it failed before needs that table moved once. (`migrate-with-search-path`, cli, [#482](https://github.com/gombit-dev/gombit/issues/482))

  Only for an app whose DSN or role sets a `search_path` to another
  schema than `public`. There, `gombit db migrate` applied the
  migrations and then failed on every run, and left
  `public.atlas_schema_revisions` behind. It now stops before
  applying anything and prints the statement that moves the table to
  the schema of the app: run it if that is where the migrations ran,
  then run `gombit db migrate` again to record them. Where several
  schemas shared the table, move it to the one that has the tables
  of the migrations. The others start with a history of their own.

- `gombit make resource` and `gombit generate` escape backslashes in struct tags; a model generated before with a backslash in `regex=` or `default=` has a `validate` tag Go can't read, so the API and the admin ignore its pattern and default. (`make-resource-escapes-tag-backslashes`, scaffold, [#471](https://github.com/gombit-dev/gombit/issues/471))

  `regex=^\d+$` was written as `validate:"pattern=^\d+$"`. A tag value
  is a Go string literal and `\d` is not an escape in one, so Go reads
  the whole tag as empty: the API and the admin accept values the
  pattern should refuse, which only the form enforces, and don't apply
  a `default` in the same tag.

  Run `go vet ./...`: it reports each such field as `struct field tag
  ... not compatible with reflect.StructTag.Get`. It does not report a
  tag whose escapes Go also has, which it reads as something else:
  `\\` as one backslash, and the `\t` of `default=C:\temp` as a tab.
  Look for those yourself. In the model, write every backslash of the
  value twice (`validate:"pattern=^\\d+$"`), then
  run `gombit generate` with this release, which also escapes the
  pattern in `dto.gen.go`, and `gombit client generate`. The API then
  refuses values it accepted before. Rows already stored are not
  checked, so look for ones the constraint would refuse.

- The `gombit db` commands refuse a migration directory with a `*.sql` file that is not named `<version>_<name>.sql`: Atlas ran such files while gombit said it skipped them. (`migration-files-not-named-like-one`, cli, [#483](https://github.com/gombit-dev/gombit/issues/483))

  `gombit db lint` lists them as misplaced. Typical ones are
  `20260102000000.sql`, a name with a dot in it, and a down file
  outside `downs/`. Rename each to `<version>_<name>.sql` (digits, then
  letters, digits, `_` and `-`) and run `gombit db hash`. If the file is
  already applied, keep its version: the next `gombit db migrate`
  records it without running it again. A file whose version is not only
  digits, such as `notes.sql`, needs a new one, and where it is already
  applied, the same change in the `version` column of
  `atlas_schema_revisions`. Delete a file that should not run at all.

  Code that calls `migrations.ListMigrationFiles` gets an
  `*migrations.UnrecognizedFilesError` for such a directory, where it
  got a list without those files.

- `gombit db lint` and `gombit db verify` find destructive statements they missed, after a `--` in a string or with `-- atlas:delimiter`, and flag `ALTER TABLE` actions they do not know. (`migration-safety-reads-quotes`, cli, [#484](https://github.com/gombit-dev/gombit/issues/484))

  Run `gombit db lint` and `gombit db verify --strict`. A migration that
  passed may now need a confirmation: review it, then add the
  `-- gombit:allow` line `gombit db lint` prints and run
  `gombit db repair`.

  The operations of a migration can differ from the ones in its
  committed `.manifest.json`, mostly where it has block comments, and
  `gombit db verify` then fails with `declared operations do not match
  the SQL`. Review the migration and write the manifest again with
  `gombit db verify --write`. On PostgreSQL, `gombit db lint` reads a
  `$$` body as a part of its statement, so a later statement in the same
  file has a lower number, and a `gombit:allow ...statement_<n>` line
  for it has to be changed.

- `gombit make resource` writes a decimal field's `min=`/`max=` into a form that typechecks; a form generated before with such a bound fails `npm run build` and `gombit build --embed`. (`decimal-bound-form-types`, scaffold, [#474](https://github.com/gombit-dev/gombit/issues/474))

  The form's `cmpDecimal` helper had no types, which the app's strict
  `tsconfig.json` refuses with `Parameter 'a' implicitly has an 'any'
  type`. `make resource` does not rewrite a form that is already there
  unless it runs with `--force`, so add the types in `form.tsx`:

  - `function cmpDecimal(a: string, b: string): number {`
  - `const norm = (raw: string) => {`

  In a `ui: mui` app, a bound given with leading zeros (`min=007`) is
  also an octal literal in the field's `htmlInput`: write it without
  them (`min: 7`). The bound in the model and the database is right
  as it is.

- **Breaking.** A `gombit` command that a signal stops before it has finished fails, where it exited 0; an app's own command that runs until a signal stops it has to return `nil` then. (`interrupted-commands-fail`, cli, [#511](https://github.com/gombit-dev/gombit/issues/511))

  `cli.ExecuteRoot` returns an error when the context was canceled and
  the command returned an error. It is not `context.Canceled`, which
  `cmd/gombit/main.go` takes for success. `gombit dev` and
  `gombit worker` still exit 0.

  Look at the commands the app registers with `cli.AddCommand`. One
  that runs until it is stopped, such as a poller under systemd, and
  returns `cmd.Context().Err()` now exits with a failure: return `nil`
  from it.

  SIGHUP now cancels `cmd.Context()` too, for every command. One that
  catches SIGHUP itself, to reload for example, stops at the signal
  where it kept running. Take the context it runs with from the signals
  that should stop it:

  ```go
  ctx, stop := signal.NotifyContext(context.WithoutCancel(cmd.Context()),
      os.Interrupt, syscall.SIGTERM)
  defer stop()
  ```

  An interrupted command of the app's own `cmd/gombit` exits with 1. To
  get the signal's status (130 for SIGINT, 143 for SIGTERM), change
  `cmd/gombit/main.go`: make the context with
  `cli.SignalContext(context.Background())` in place of
  `signal.NotifyContext`, delete the
  `errors.Is(err, context.Canceled)` branch, and exit with
  `os.Exit(cli.ExitCode(err))`.

  The programs the commands run (npm, npx, Atlas, the go command) no
  longer have the terminal, as in `gombit dev`. Where git or ssh asked
  for a password there, for a private dependency, it now fails with
  `could not read Username` or the like: give it credentials that work
  without a prompt, such as an SSH agent, a git credential helper or a
  token in `.npmrc`.

- **Breaking.** `gombit dev` and `gombit build --embed` run `npm` unless `frontend/pnpm-lock.yaml` exists; an app that uses pnpm without that lockfile is now run with `npm`. (`frontend-npm-without-pnpm-lockfile`, cli, [#509](https://github.com/gombit-dev/gombit/issues/509))

  They ran `pnpm` whenever it was on `PATH`. To keep pnpm, run
  `pnpm install` in `frontend/` and commit the `pnpm-lock.yaml` it
  writes there.

  Where `frontend/` is a package of a larger pnpm workspace, pnpm writes
  one lockfile at the workspace root and none in `frontend/`. Set
  `sharedWorkspaceLockfile: false` in the root `pnpm-workspace.yaml`
  (with pnpm 9, `shared-workspace-lockfile=false` in the root `.npmrc`)
  first: the same `pnpm install` then writes
  `frontend/pnpm-lock.yaml`, and one for each other package.

  An app whose `package.json` has something only pnpm reads,
  such as a `workspace:` or `catalog:` version or `pnpm.overrides`,
  fails to install with npm or gets other versions until then. An app
  with the lockfile still runs `pnpm`, and `pnpm` still runs without it
  where `npm` is absent.

- A new app approves esbuild's build script for pnpm in `frontend/pnpm-workspace.yaml`; in an app scaffolded before, `pnpm install` fails with pnpm 11 until it does too. (`frontend-pnpm-esbuild-approval`, scaffold, [#509](https://github.com/gombit-dev/gombit/issues/509))

  Only an app that uses pnpm has to act. pnpm 11 fails with
  `ERR_PNPM_IGNORED_BUILDS` until the script is approved. Where
  `frontend/` is a package of a larger pnpm workspace, add `allowBuilds`
  as below to the `pnpm-workspace.yaml` at its root, and do not create
  one in `frontend/`: it would cut `frontend/` off from the other
  packages. Otherwise, if `frontend/pnpm-workspace.yaml` is not there,
  create it:

  ```yaml
  packages:
    - .

  allowBuilds:
    esbuild: true
  ```

  If a failed install already wrote the file, with
  `esbuild: set this to true or false`, change that value to `true`,
  and add `packages` as above if anyone uses pnpm 9, which refuses the
  file without it. That failed install also wrote a
  `frontend/pnpm-lock.yaml`, so Gombit keeps running `pnpm` in the app.
  To use npm instead, delete both files and `frontend/node_modules`.

- `gombit upgrade contract --write` works with a relative `--dir`; it failed, or reported a client as written that it had put, empty, in a directory of that name inside the app. (`upgrade-contract-relative-dir`, cli, [#698](https://github.com/gombit-dev/gombit/issues/698))

  If you ran it with `--dir app --write --url ...`, run it again: the
  app's client may still be stale. Then delete the `app/app` directory
  it left, after checking that it has nothing of yours.

- **Breaking.** The admin API stores a string sent for a `json.RawMessage` field, or another JSON type stored as bytes such as `gorm.io/datatypes.JSON`, as a JSON string, where it stored valid JSON text as the document, and reads a string sent for a `[]byte` field as base64, where it stored the characters. (`admin-json-string-stays-string`, behavior, [#697](https://github.com/gombit-dev/gombit/issues/697))

  Only a script or client of your own that writes such a field through
  the admin API has to change; the admin UI needs nothing.

  For a `json.RawMessage`, or another JSON type stored as bytes such as
  `gorm.io/datatypes.JSON`, change it if it sends the document as text in
  a string, as in `{"payload": "{\"a\":1}"}`. Send the document itself:
  `{"payload": {"a":1}}`.

  For a `[]byte`, change it if it sends plain text, as in
  `{"data": "hello"}`. Send the bytes as base64, as the API returns
  them: `{"data": "aGVsbG8="}`. Text that is not base64 gets a 422, but
  text that happens to be base64, such as `"abcd"`, is decoded.

- **Breaking.** `GOMBIT_STORAGE_LOCAL_URL` must not have a `.`, `..` or empty segment in its path (`/files/../_storage`, `/a//b`); the app does not start with one. (`storage-local-url-segments`, config, [#688](https://github.com/gombit-dev/gombit/issues/688))

  - Configuration: `GOMBIT_STORAGE_LOCAL_URL`: some values are now refused.

  This is about the `local` and `memory` drivers. The app started, but
  every storage URL answered 404. Write the path without those
  segments, for example `/_storage`. `presign.New` refuses such a `Base`
  too.

- **Breaking.** A `refresh_tokens` row is deleted 7 days after its token expired; they were kept for good. (`refresh-token-retention`, behavior, [#578](https://github.com/gombit-dev/gombit/issues/578))

  An app that reads old rows, for example as a history of sign-ins and
  their devices, has to copy them to a table of its own before it
  upgrades: from then on each sign-in and refresh deletes the old rows
  of its user. The audit trail (`auth_audit_events`) keeps the sign-ins,
  and is not affected.

  Any other app works as before. The last rows of users who do not come
  back stay: to delete them too, call
  `auth.Service.PruneRefreshTokens` once a day, for example. The first
  call deletes what the table gathered so far, in short transactions.
  With SQLite, call it inside the app's process: from a second one it
  fails with `database is locked`, and so do the refreshes of the
  running app.

- `gombit db verify` classifies an `INSERT` that can overwrite a row as data loss, as `gombit db lint` does: `INSERT OR REPLACE`, `ON CONFLICT ... DO UPDATE` and `ON DUPLICATE KEY UPDATE`. (`verify-flags-upserts`, cli, [#704](https://github.com/gombit-dev/gombit/issues/704))

  Only for an app that has such an `INSERT` in a migration:

  - `gombit db verify --strict`, and a host that reads
    `requires_confirmation`, now ask for a confirmation of that
    migration. Review it.
  - `gombit db lint` flags it as before, and now also an `INSERT OR
    IGNORE ... DO UPDATE` and a MySQL one without `INTO` or with a
    modifier such as `LOW_PRIORITY`. It no longer flags an `INSERT` that
    has such a clause only in a string.
  - If the migration has a committed `.manifest.json`, `gombit db verify`
    fails until you write the manifest again with
    `gombit db verify --write`.

- **Breaking.** The framework requires `github.com/coreos/go-oidc/v3` v3.22.0 and `github.com/go-jose/go-jose/v4` v4.1.8 (the `auth/oidc` provider), which fix security issues in go-jose; sign-in fails with a provider that publishes an RSA key larger than 4096 bits, until the app raises the limit. (`go-oidc-v3-22-go-jose-v4-1-8`, dependency, [#785](https://github.com/gombit-dev/gombit/issues/785))

  Only for an app whose OIDC provider publishes an RSA key larger than
  4096 bits: go-jose refuses such a key, and one in the provider's key
  set fails the whole set, so nobody can sign in through that provider.
  The keys are at the `jwks_uri` of the provider's
  `/.well-known/openid-configuration`. Raise the limit to the size of
  the largest one, first in the app's `main`:

  ```go
  import "github.com/go-jose/go-jose/v4"

  jose.MaxRSAModulusBits = 8192
  ```

  go-jose v4.1.4 to v4.1.7 fix security issues in how it reads keys,
  tokens and certificates; see its
  [releases](https://github.com/go-jose/go-jose/releases). go-oidc now
  ignores a key in the provider's key set whose algorithm or type it
  does not support, where one such key failed the whole set.

  Go's minimal version selection moves an app's build to them with the
  framework upgrade.

### Informational

- The Redis jobs driver rounds `Unique`, `UniqueFor`, `LockFor` and `KeepFor` up to a whole millisecond, so a time below one no longer fails. (`redis-claims-under-a-millisecond`, behavior, [#498](https://github.com/gombit-dev/gombit/issues/498))

- A job that a stopping worker reserved but did not start goes back to its queue without using one of its attempts. (`handed-back-job-keeps-its-attempts`, behavior, [#495](https://github.com/gombit-dev/gombit/issues/495))

- A worker that `framework.RunWorker` runs next to `RunContext` shares the app with it: the start and stop hooks run once, and the app stays open when the worker returns. (`worker-in-the-web-process`, behavior, [#492](https://github.com/gombit-dev/gombit/issues/492))

  The worker used to run the start hooks again, and to run the stop
  hooks and close the job queue and the cache when it stopped, with the
  server still serving. When the web process stops, `RunContext` now
  stops the worker too, even if the worker's own context is not done,
  and waits for its jobs, up to `GOMBIT_SHUTDOWN_TIMEOUT`, before the
  stop hooks. An app that waited for its worker in a stop hook, or
  guarded its hooks against running twice, still works.

- `gombit db` commands work when the path of the project or of the SQLite database has a space, `#`, `%` or another character that a URL cannot have. (`special-characters-in-paths`, cli, [#490](https://github.com/gombit-dev/gombit/issues/490))

- Generated docs tell apps to edit `.env` and not to copy `.env.example` over the per-project JWT secret. (`config-readme-no-env-example-copy`, scaffold, [#742](https://github.com/gombit-dev/gombit/issues/742))

  The root README already warned against that copy after #126; the
  scaffolded `config/README.md` and the generated `.env.example`
  header still told apps to copy `../.env.example` onto `.env`, which
  replaced the random secret with the public development placeholder
  production rejects. `config/README.md` and `.env.example` are
  app-owned, so nothing regenerates them — not `gombit generate`, not
  an upgrade action. In an existing app, replace the copy instruction
  in `config/README.md` and the header of `.env.example` (and of any
  `.env` created from it) by hand. New scaffolds get the corrected
  wording.

- `gombit db rollback` and `gombit db seed` split a file by the quoting rules of its database and keep the bodies of triggers and stored programs whole; a file can set another delimiter with `-- atlas:delimiter` or `DELIMITER`. MySQL's `/*! ... */` statements, as `mysqldump` writes them, are no longer skipped. (`seed-and-rollback-compound-sql`, cli, [#488](https://github.com/gombit-dev/gombit/issues/488))

- `gombit make resource` reads the UI preset as YAML. Unknown presets or malformed `gombit.yaml` stop the command before it writes files. (`resource-ui-preset-yaml`, cli, [#735](https://github.com/gombit-dev/gombit/issues/735))

- `gombit make resource` imports each resource's pages into `frontend/src/resources.tsx` under the names they export; a registry that imports `APIKey`'s pages as `ApiKey` is corrected the next time it runs. (`resource-registry-page-names`, scaffold, [#473](https://github.com/gombit-dev/gombit/issues/473))

- `gombit make resource` leaves hand-written frontend list pages out of the generated route registry and HTTP-path check. (`make-resource-ignores-handwritten-list-pages`, scaffold, [#734](https://github.com/gombit-dev/gombit/issues/734))

- Huma-registered root-API operations use the framework's 8MiB default body limit, and Huma-generated 413 responses use `payload_too_large`; Hidden, huma.NewGroup and documented-multipart operations are exceptions. (`huma-body-limit-default`, behavior, [#499](https://github.com/gombit-dev/gombit/issues/499))

  `contract.HumaConfigFor` raises Huma's default 1MiB per-operation
  `MaxBodyBytes` to 8MiB (`contract.MaxRequestBodyBytes`) for root-API
  operations that are not Hidden, so typed routes match the Gin JSON
  body-limit middleware. For non-multipart operations an explicitly
  configured 1MiB limit is indistinguishable from that default and is
  raised as well; an operation whose documented request body includes
  `multipart/form-data` is left alone, preserving a real multipart
  1MiB upload cap and also leaving a non-multipart RawBody documented
  as multipart on Huma's 1MiB default. Other explicit limits remain. A
  hidden operation keeps Huma's 1MiB default. For an operation
  registered through `huma.NewGroup`, the OpenAPI record is raised to
  8MiB but the handler keeps 1MiB; set `MaxBodyBytes` explicitly there
  and on documented-multipart operations with a non-multipart RawBody.
  Huma applies this per-operation limit to non-multipart body types. A
  Huma 413 now carries `error.code` `payload_too_large` instead of
  `request_entity_too_large`.

- `gombit make resource` and `gombit make command` keep your comments in place in the files they edit, and pass the new call the app or root command under the name it has there. (`generators-keep-comments`, cli, [#477](https://github.com/gombit-dev/gombit/issues/477))

  They refuse, before writing anything, a `cmd/server/main.go` with
  no feature registration and no `framework.Run` call that has the
  app in a variable, and an `AutoMigrate` call that is passed a slice
  (`models()...`). The error says what to add yourself.

- `gombit make resource` and `gombit make command --package` refuse a name whose package the app's files cannot import, such as `Log`, `App`, `Error` or `--package errors`. (`generator-package-name-collision`, cli, [#469](https://github.com/gombit-dev/gombit/issues/469))

  The name is refused when a file the package is wired into already
  imports another package under it, when a local variable hides it
  there, or when it is a predeclared Go identifier. The first two, and
  the predeclared names those files use, left an app that did not
  compile. A predeclared name they don't use (`Copy`) did compile, and
  is refused for new resources only: a resource the app already
  imports keeps working, and can be re-run.

- The admin preserves large integer primary keys and relation IDs when addressing records. (`admin-large-integer-identifiers`, behavior, [#693](https://github.com/gombit-dev/gombit/issues/693))

- `gombit dev` refuses to start when another program listens on the backend's address, and generates the TypeScript client only from the backend it started. (`dev-refuses-address-in-use`, cli, [#510](https://github.com/gombit-dev/gombit/issues/510))

  It kept running with its backend stopped, used the other program's
  `/openapi.json` for the client and sent the frontend's requests to
  it. To run two apps at a time, give one another address with `--http`
  and another `--frontend-port`. If the client of an app was replaced
  before, `gombit client generate` against the right server writes it
  again.

- On the Redis cache driver, `Increment`, `cache.IncrementTTL` and `cache.DecrementExisting` return an error when the connection is lost before the reply; the client sent the command again, which could count twice. (`redis-counter-sent-once`, behavior, [#700](https://github.com/gombit-dev/gombit/issues/700))

  The counter may or may not have the change when a call returns such an
  error. `Get`, `Set` and `Delete` are still retried.

- On the Redis cache driver, `cache.IncrementTTL` and `cache.DecrementExisting` return the exact value of a counter above 2^53; they returned a rounded one. (`redis-counter-exact-value`, behavior, [#699](https://github.com/gombit-dev/gombit/issues/699))

- `panic(http.ErrAbortHandler)` in a handler cuts the connection, as with plain `net/http`; it ended the response normally, with an empty 200 or a truncated body. (`abort-handler-cuts-connection`, behavior, [#692](https://github.com/gombit-dev/gombit/issues/692))

  A test that calls `app.Router().ServeHTTP` itself, without a server,
  now sees the panic.

- `claims.Sweep(ctx, grace)` keeps a stored file that no record has taken for `grace` on S3 too, and keeps a confirmed direct upload as long; both were deleted after `Policy.UploadTimeout` (an hour by default). (`sweep-grace-for-promoted-uploads`, behavior, [#689](https://github.com/gombit-dev/gombit/issues/689))

- `upload.Receive` works with the largest `Policy.MaxBytes` that `Policy.Validate` accepts; it panicked. (`upload-largest-max-bytes`, behavior, [#687](https://github.com/gombit-dev/gombit/issues/687))

- On PostgreSQL, a filter with a number that does not fit its integer column gives an empty list instead of a 500, in the API and in the admin. (`filter-beyond-the-column`, behavior, [#707](https://github.com/gombit-dev/gombit/issues/707))

- The framework requires newer AWS SDK for Go v2 modules (the S3 storage driver): `github.com/aws/aws-sdk-go-v2` v1.51.1, `/config` v1.33.30, `/credentials` v1.21.11 and `github.com/aws/smithy-go` v1.31.2. (`aws-sdk-v1-51-1`, dependency, [#788](https://github.com/gombit-dev/gombit/issues/788), [#789](https://github.com/gombit-dev/gombit/issues/789), [#805](https://github.com/gombit-dev/gombit/issues/805))

  Go's minimal version selection moves an app's build to them with the
  framework upgrade.

- The framework requires `github.com/pb33f/libopenapi` v0.45.5, up from v0.43.2, which changes its Go API. (`libopenapi-v0-45-5`, dependency, [#786](https://github.com/gombit-dev/gombit/issues/786), [#808](https://github.com/gombit-dev/gombit/issues/808))

  `MediaType.ItemEncoding` in its high-level model is a single
  `*Encoding`, no longer a map, since v0.44.0. Only an app that
  imports libopenapi itself can notice; see its
  [migration guide](https://github.com/pb33f/libopenapi/blob/v0.44.0/MIGRATING.md).
  Go's minimal version selection moves an app's build to it with the
  framework upgrade.

- The framework requires newer `golang.org/x` modules: `mod` v0.44.0, `sys` v0.51.0, `term` v0.49.0 and `tools` v0.53.0. (`golang-x-mod-sys-term-tools-updates`, dependency, [#787](https://github.com/gombit-dev/gombit/issues/787), [#807](https://github.com/gombit-dev/gombit/issues/807), [#809](https://github.com/gombit-dev/gombit/issues/809))

  Go's minimal version selection moves an app's build to them with the
  framework upgrade.

## v0.10.1

### Informational

- Admin rows carry the model's optimistic-lock `version` even when `Options.Fields` does not list it, so an edit sends it as loaded and a stale edit is a 409. (`admin-row-carries-version`, behavior, [#696](https://github.com/gombit-dev/gombit/issues/696))

- `gombit dev --http` validates the address it hands the backend: a bare port (`8080`) reaches `GOMBIT_HTTP_ADDR` as `:8080`, and a port outside 1–65535 is refused before anything starts. (`dev-http-addr-normalised`, cli, [#513](https://github.com/gombit-dev/gombit/issues/513))

  The check normalised only for itself and the child environment got
  the raw flag, so the service table advertised
  `http://127.0.0.1:8080` while the backend died on `listen tcp:
  address 8080: missing port in address`, and `gombit dev` kept
  running with only Vite up. `:0`, `:-1` and `:99999` are refused now
  instead of failing the same way mid-run. An address already in
  `host:port` form is untouched. A value dev had to rewrite is printed
  on stderr with both forms, naming no file: it reports the rewrite,
  not where the value came from, and `--http 8080` is the documented
  shorthand that needs no change. What the notice does say is that only
  the child sees the rewrite, so a bare port written in the config is
  still read verbatim by `go run ./cmd/server`. An address that cannot
  be listened on is refused before anything starts, named by where it
  was read: `--http` when the flag is set, `GOMBIT_HTTP_ADDR` when
  configuration supplied it.

- The application contract declares the app's processes (`web`, and the jobs `worker` on the `redis` driver) with the stop timeout each needs, and `redis.required`, within `contract_version` 1. (`app-contract-processes`, api, [#684](https://github.com/gombit-dev/gombit/issues/684))

  `gombit contract app` adds `processes` and `redis` to its output. A
  host that doesn't read them works as before; one that does finds them
  absent in a contract from an older gombit. Each process's
  `stop_timeout_seconds` is `framework.WebKillAfter` or
  `framework.WorkerKillAfterFor` of the declared shutdown and worker
  settings. They describe one release's runtime, so `processes` and
  `redis` are listed only when the projecting `gombit` is the release
  the app's `go.mod` requires; any other leaves them out with a note
  on stderr. Project each app with its own release:
  `go run ./cmd/gombit contract app`. A host that injects
  configuration projects the contract with the environment it will
  start the processes with; nothing the app sets in code is in it.

- New settings: `GOMBIT_SHUTDOWN_TIMEOUT` and `GOMBIT_SHUTDOWN_DRAIN_DELAY`, and the jobs worker's `GOMBIT_JOBS_WORKER_QUEUES`, `GOMBIT_JOBS_WORKER_CONCURRENCY`, `GOMBIT_JOBS_WORKER_LEASE` and `GOMBIT_JOBS_WORKER_SHUTDOWN_TIMEOUT`, the defaults of its flags. (`shutdown-and-worker-settings`, config, [#684](https://github.com/gombit-dev/gombit/issues/684))

  - Configuration: `GOMBIT_SHUTDOWN_TIMEOUT` is new.
  - Configuration: `GOMBIT_SHUTDOWN_DRAIN_DELAY` is new.
  - Configuration: `GOMBIT_JOBS_WORKER_QUEUES` is new.
  - Configuration: `GOMBIT_JOBS_WORKER_CONCURRENCY` is new.
  - Configuration: `GOMBIT_JOBS_WORKER_LEASE` is new.
  - Configuration: `GOMBIT_JOBS_WORKER_SHUTDOWN_TIMEOUT` is new.

  Their defaults are what the code used before (a 10s shutdown
  timeout, no drain delay, the default queue, concurrency 1, a 5m
  lease, a 30s worker shutdown timeout), so an app that sets none
  behaves as it did. `framework.WithShutdownTimeout` and
  `WithShutdownDrainDelay` still win over the shutdown settings, but a
  host reading the application contract sees only the settings: move
  a value a host must wait for into configuration. A worker flag still
  wins over its setting for that run. `gombit worker` now loads the
  app's config before it builds, so a config that fails to load stops
  it there.

- `framework.ParseWorkerFlags` leaves a flag not given zero, for `framework.RunWorker` to take the app's declared worker setting, instead of filling in gombit's defaults. (`parse-worker-flags-leaves-zero`, api, [#684](https://github.com/gombit-dev/gombit/issues/684))

  It filled `Concurrency` 1, `Lease` 5m and `ShutdownTimeout` 30s, so
  a worker started from its result ran on the defaults whatever the
  app declared in `GOMBIT_JOBS_WORKER_*`. Passed to `RunWorker` or
  `jobs.NewWorker`, the zero options run as before at the default
  settings. Code that reads them sees zero for a flag not given: take
  the declared value from `Config.Jobs.Worker` (its `Effective*`
  methods apply gombit's defaults).

- A worker is given 2s more to stop, as the web process is, and 5s more with `--metrics-addr`: `gombit worker` waits 60s at the defaults instead of 58s. (`worker-stop-exit-allowance`, behavior, [#684](https://github.com/gombit-dev/gombit/issues/684))

  The worker runs the same tail as the web process after its stop
  hooks: the close of the job queue and cache the app opened, then the
  exit, and with `--metrics-addr` the stop of that endpoint (up to
  5s). `framework.WorkerKillAfterFor` counts them now. A process
  manager configured from the old figure kills a worker that uses
  every budget during that tail: raise it by 2s (7s with
  `--metrics-addr`).

- `framework.WorkerKillAfter` is deprecated: use `framework.WorkerKillAfterFor` with the app's config. (`worker-kill-after-deprecated`, api, [#684](https://github.com/gombit-dev/gombit/issues/684))

  `WorkerKillAfter` counts gombit's default worker and shutdown
  settings, so it understates the stop time of an app that declares
  longer ones. It keeps working.

- Admin string path IDs, admin string filters, and generated list string/enum filters (database.FilterEq) bind leading and trailing whitespace as sent instead of trimming it. (`admin-string-key-whitespace`, behavior, [#694](https://github.com/gombit-dev/gombit/issues/694))

  A string or text primary key preserves leading and trailing
  whitespace when created, but `coercePathID`, `applyFilters`, and
  `database.FilterEq` previously trimmed the input before query lookup.
  Targeting a string key with surrounding whitespace (e.g. `' sku'`)
  matched the trimmed row (`'sku'`) instead of the intended row.
  String/text path IDs, admin string filters, and generated list
  handlers' `database.FilterEq` (`FilterString`, used for string and
  enum filters) now bind values as sent, preserving whitespace, with
  only an empty raw value treated as "not supplied" (equality itself is
  up to the column's collation; MySQL's default ignores case and
  accents). On upgrade, generated list handlers change without
  regenerating: `?status=%20` filters for `" "` instead of returning
  all rows, and `?status=active%20` no longer matches `"active"`.

- A CHECK constraint violation on create or update returns `422 validation_error` through `database.MapPersistError` instead of `500 internal`, and is logged at debug. (`check-constraint-violations-are-422`, behavior, [#708](https://github.com/gombit-dev/gombit/issues/708))

  `database.IsCheckViolation` and `database.MapPersistError` classify
  PostgreSQL SQLSTATE `23514` (`gorm.ErrCheckConstraintViolated`),
  MySQL error `3819`, and SQLite extended code `275`, and the database
  logger demotes those structured client errors from error to debug.
  Code matching the old 500 `internal` response or counting CHECK
  violations as logged query failures sees a 422 `validation_error` now.

- The framework requires Go 1.26.10 (`go 1.26.10` in go.mod), and `gombit new` pins it. (`go-1-26-10`, dependency, [#768](https://github.com/gombit-dev/gombit/issues/768))

  huma v2.41.0 and atlas v1.4.0 require it. An app's `go` line is
  raised to 1.26.10 by `go get` or `go mod tidy` when it moves to
  this release. With the default `GOTOOLCHAIN=auto` the go command
  downloads that toolchain; with `GOTOOLCHAIN=local`, or in a build
  image, install Go 1.26.10 or later first.

- A JSON request body that repeats an object key, or has a key matching a property only case-insensitively that fails its validation, is refused with a 422 `validation_error` before the handler runs. (`json-body-duplicate-keys-refused`, security, [#768](https://github.com/gombit-dev/gombit/issues/768))

  Validation saw only the last of a repeated key while decoding into
  the input struct merged them, so a repeated nested object could hand
  the handler values that were never validated. `contract.JSONFormat`
  decodes with Huma's own unmarshaller now, which refuses duplicate
  keys, and huma v2.41.0 validates every key that matches a property
  case-insensitively. A client that sent either kind of body, which
  was accepted before, gets a 422 now.

- The framework requires `github.com/golang-jwt/jwt/v5` v5.4.0, which rejects some tokens earlier versions accepted. (`golang-jwt-v5-4-0`, dependency, [#782](https://github.com/gombit-dev/gombit/issues/782))

  jwt v5.4.0 rejects a token with a line break (CR or LF) in any
  segment as malformed, treats `exp: 0` in `MapClaims` as expired
  instead of absent, and returns `ErrInvalidType` for an `aud` claim
  of the wrong type in `MapClaims`. Go's minimal version selection
  moves an app's build to it with the framework upgrade.

- The framework requires `github.com/shopspring/decimal` v1.6.0 (decimal model fields), up from v1.4.0, which changes some decimal behavior. (`shopspring-decimal-v1-6-0`, dependency, [#758](https://github.com/gombit-dev/gombit/issues/758))

  Decoding (JSON, text, SQL) refuses exponents above
  `decimal.MaxDecodeExponent` (10000). `Pow` and `Ln` round correctly,
  so some results differ from v1.4.0, and `Truncate` accepts negative
  precision. `RoundUp`, `RoundDown`, `RoundCeil` and `RoundFloor`
  always return exponent `-places`. `%#v` and verbs such as `%d`
  format a `Decimal` differently. An app that computes with decimals
  should read the
  [decimal changelog](https://github.com/shopspring/decimal/blob/v1.6.0/CHANGELOG.md).

- The framework requires newer AWS SDK for Go v2 modules (the S3 storage driver): `github.com/aws/aws-sdk-go-v2` v1.48.2, `/service/s3` v1.116.2 and `github.com/aws/smithy-go` v1.28.11. (`aws-sdk-v1-48-2`, dependency, [#769](https://github.com/gombit-dev/gombit/issues/769))

  Go's minimal version selection moves an app's build to them with the
  framework upgrade.

- The framework requires `ariga.io/atlas` v1.4.0, `github.com/danielgtaylor/huma/v2` v2.41.0 and `github.com/redis/go-redis/v9` v9.24.1. (`atlas-huma-go-redis-updates`, dependency, [#757](https://github.com/gombit-dev/gombit/issues/757), [#767](https://github.com/gombit-dev/gombit/issues/767), [#768](https://github.com/gombit-dev/gombit/issues/768))

  Go's minimal version selection moves an app's build to them with the
  framework upgrade.

- The framework requires `github.com/pb33f/libopenapi-validator` v0.16.5 and `github.com/pb33f/libopenapi` v0.43.2. (`libopenapi-validator-v0-16-5`, dependency, [#760](https://github.com/gombit-dev/gombit/issues/760))

  Go's minimal version selection moves an app's build to them with the
  framework upgrade.

- The framework requires newer `golang.org/x` modules: `crypto` v0.59.0, `net` v0.63.0 and `oauth2` v0.38.0. (`golang-x-net-crypto-oauth2-updates`, dependency, [#759](https://github.com/gombit-dev/gombit/issues/759), [#761](https://github.com/gombit-dev/gombit/issues/761))

  Go's minimal version selection moves an app's build to them with the
  framework upgrade.

## v0.10.0

### Manual: action required

- **Breaking.** Stable session ids add `refresh_tokens.session_id`, which every login and refresh writes: an app migrates before it runs this release. (`session-id-schema`, schema, [#661](https://github.com/gombit-dev/gombit/issues/661))

  - Framework schema: `auth.RefreshToken` (`refresh_tokens`): altered.

  `auth.RefreshToken` gains `SessionID` (indexed). Until the column
  exists, every login and every token refresh fails (the insert names
  every column of the model). Generate and apply the migration
  (`gombit db makemigrations`, `gombit db migrate`) before deploying;
  `gombit upgrade --dry-run` lists the steps. Existing rows keep a
  NULL `session_id` and nothing has to be backfilled: such a session
  keeps the id it was listed under, which its next refresh stores.
  A refresh by an older binary on the migrated schema (a rolling
  deploy, a rollback that kept the column) writes a NULL
  `session_id` too; the session is then listed under that row's id,
  and logout still finds its current token along `replaced_by`.

- **Breaking.** Session device metadata adds `refresh_tokens.user_agent`, `client_address` and `location`, which every login and refresh writes: an app migrates before it runs this release. (`session-device-schema`, schema, [#662](https://github.com/gombit-dev/gombit/issues/662))

  - Framework schema: `auth.RefreshToken` (`refresh_tokens`): altered.

  `auth.RefreshToken` gains `UserAgent`, `ClientAddress` and
  `Location`. Until the columns exist, every login and every token
  refresh fails (the insert names every column of the model). The
  same migration as `session-id-schema` adds them: generate and apply
  it (`gombit db makemigrations`, `gombit db migrate`) before
  deploying. Existing rows keep NULLs, listed as empty: a session
  from before the upgrade shows no device, and nothing has to be
  backfilled.

- `gombit new` puts every framework model in the bootstrap migration and `models.json`; an app created by `gombit new` v0.9.0 lacks five auth models there, so its next migration fails with `table ... already exists`. (`scaffold-registers-every-framework-model`, scaffold, [#675](https://github.com/gombit-dev/gombit/issues/675))

  `gombit new` v0.9.0 left `auth.OneTimeToken`, `auth.AuditEvent`,
  `auth.TOTPFactor`, `auth.RecoveryCode` and `auth.IdentityLink` out of
  the bootstrap migration and `database/migrations/models.json`, while
  the `AutoMigrate` it writes creates their tables at startup. `gombit
  db check` reports them as auto-migrated with no migration, and the
  next migration generated (by `gombit make resource`, or `gombit db
  makemigrations --model` for them) creates those tables, so applying
  it to a database the app has started against fails because they
  already exist (on SQLite, `table auth_one_time_tokens already
  exists`). Only apps created by `gombit new` v0.9.0 are
  affected: an app upgraded to v0.9.0 generated these models'
  migration, as its upgrade notes ask.

  In an affected app, take the migration that creates those five
  tables, or generate it with `gombit db makemigrations auth_tables`
  and a `--model github.com/gombit-dev/gombit/auth.<Name>` for each.
  Add `IF NOT EXISTS` to each of its statements that creates one of
  them and, on SQLite and PostgreSQL, to each that creates one of
  their indexes (MySQL declares them inside `CREATE TABLE`); leave
  its other statements as they are. Run `gombit db repair` to update
  `atlas.sum`, then `gombit db migrate` in each environment: a
  database that has the tables keeps them and their rows, and one
  that does not gets them. `gombit db check` then reports the schema
  chain consistent.

### Informational

- A session's id in `GET {prefix}/auth/sessions` stays the same for the session's whole life, so `DELETE {prefix}/auth/sessions/{id}` with an id listed before a refresh ends the session instead of answering 404. (`stable-session-ids`, api, [#661](https://github.com/gombit-dev/gombit/issues/661))

  The id was derived from the session's current refresh token row and
  changed on every refresh; it is now drawn at login and carried to
  every rotation (32 lowercase hex characters, as before). A client
  that listed again after a 404 keeps working. The audit trail's
  `session` targets (logout, refresh reuse within grace) name the same
  stable id, so one session's events share it.

- A logout with a token any number of rotations behind its session's current one ends the session; the 1000-rotation limit (a 500) applies only along rows written without a session id. (`logout-follows-session-id`, behavior, [#661](https://github.com/gombit-dev/gombit/issues/661))

  The logout, and the signing out of other sessions that a password
  change or MFA enrollment does, find the session's current token by
  its id in one read instead of following the rotation chain one row
  at a time. Rows written without the id (before the upgrade, or by
  an older binary during a rolling deploy) are still followed along
  the chain, which ends with their expiry.

- A new app has a sessions page (`/sessions`, `frontend/src/pages/SessionsPage.tsx`) listing the signed-in user's sessions and signing them out; an app scaffolded before has none. (`scaffold-sessions-page`, scaffold, [#663](https://github.com/gombit-dev/gombit/issues/663))

  The page is app-owned, so nothing adds it to an existing app. To
  add it, copy `frontend/src/pages/SessionsPage.tsx` from an app
  `gombit new` writes with the same `--ui` and `--auth`, add its
  route (`<Route path="sessions" element={<SessionsPage />} />`
  beside the others in `src/app/router.tsx`) and a link to
  `/sessions` in `src/layouts/AppLayout.tsx`. It uses
  `GET`/`DELETE {prefix}/auth/sessions` and the device fields
  `user_agent`, `client_address` and `location`, so it needs this
  release's server and client.

- `GET {prefix}/auth/sessions` shows the device each session signed in from: `user_agent`, `client_address` (its network by default, `GOMBIT_AUTH_SESSION_CLIENT_ADDRESS`) and `location` (from an app's `SessionLocator`). (`session-device-metadata`, config, [#662](https://github.com/gombit-dev/gombit/issues/662))

  - Configuration: `GOMBIT_AUTH_SESSION_CLIENT_ADDRESS` is new.

  `AuthSession` gains three string fields, always present, empty when
  unknown. They are the sign-in request's and refreshes keep them.
  The client address is coarsened to an IPv4 /24 or IPv6 /48 unless
  `GOMBIT_AUTH_SESSION_CLIENT_ADDRESS` is `full` (or `none`, no
  address); the framework does no geolocation, and
  `framework.WithAuthSessionLocator` is how an app names locations.
  Regenerate the TypeScript client (`gombit client generate`) to
  see the fields.

- `gombit generate` regenerates a resource whose model lost, renamed or retyped a field, whose `*.gen.go` were deleted or conflicted, or whose `*.gen.go` call a framework API an upgrade changed, instead of failing with a Go compile error from the stale generated files. (`generate-after-field-removal`, cli, [#467](https://github.com/gombit-dev/gombit/issues/467))

  The loader compiles each resource package, and after a field was
  removed, renamed or retyped the committed `*.gen.go` (or, once those
  were deleted, a `hooks.go` using their types) no longer built against
  the model: `gombit generate`, `--check` and `gombit upgrade contract`
  failed with a compile error, and `--check` reported no drift. The
  same held after an upgrade changed a framework API the old
  `*.gen.go` call: v0.8.0's `database-search-takes-context` note says
  to run `gombit generate`, which could not run. When the package
  does not build as it is, the loader now runs once more with the
  files declaring the model and the hand-written files declaring a
  name it uses (an enum type of the package) only, the rest stubbed (a
  file that does not parse, such as a `*.gen.go` with merge-conflict
  markers, included), and prints a notice that the package did not
  build. A model needing more than that still needs the package to
  build. Nothing to change; a `hooks.go` that uses a removed field
  must be updated by hand after regenerating, as before (run `go
  build`).

- On Windows, `storage/local` reports an object a concurrent `Delete` is removing as `storage.ErrNotFound` from `Open` and `Stat`, not as an "Access is denied" error. (`local-storage-windows-file-deleted-not-found`, behavior, [#639](https://github.com/gombit-dev/gombit/issues/639))

  An open racing a POSIX-semantics delete of the same file can fail
  with `ERROR_ACCESS_DENIED` and NTSTATUS `STATUS_FILE_DELETED`; the
  driver mapped only `STATUS_DELETE_PENDING` to not-found, so a read
  racing a delete could fail with a permission error. Nothing to
  change.

- `gombit db check` skips its model-registry layer when `internal/platform/database.go` has no `AutoMigrate` call, instead of failing with "no AutoMigrate call", and `gombit db makemigrations --forget-model` no longer fails there. (`db-check-without-automigrate`, cli, [#675](https://github.com/gombit-dev/gombit/issues/675))

  An app whose schema comes from its migrations may keep
  `internal/platform/database.go` to open the database and call no
  `AutoMigrate` method there. The file then lists no models to hold
  `models.json` to, so the layer is skipped, as for an app without the
  file; a model the app migrates some other way (`auth.Migrate`, or a
  helper in another file) is not seen. `gombit make resource` still
  needs the call, and so does `gombit generate` (and `db check`'s
  generated-contract layer) once the app has a model-first resource.
  Nothing to change.

- The framework requires newer AWS SDK for Go v2 modules (the S3 storage driver): `github.com/aws/aws-sdk-go-v2` v1.48.0, `/credentials` v1.21.0 and `github.com/aws/smithy-go` v1.28.9. (`aws-sdk-v1-48-0`, dependency, [#670](https://github.com/gombit-dev/gombit/issues/670))

  Go's minimal version selection moves an app's build to them with the
  framework upgrade.

- The framework requires `github.com/jackc/pgx/v5` v5.13.0 (the PostgreSQL driver). (`pgx-v5-13-0`, dependency, [#672](https://github.com/gombit-dev/gombit/issues/672))

  Go's minimal version selection moves an app's build to it with the
  framework upgrade.

- The framework requires `github.com/pb33f/libopenapi-validator` v0.16.3. (`libopenapi-validator-v0-16-3`, dependency, [#671](https://github.com/gombit-dev/gombit/issues/671))

  Go's minimal version selection moves an app's build to it with the
  framework upgrade. The framework's OpenAPI document and contract
  checks are unchanged by it (the contract drift gates pass).

- The framework requires newer `golang.org/x` modules: `mod` v0.43.0 and `term` v0.48.0. (`golang-x-mod-term-updates`, dependency, [#669](https://github.com/gombit-dev/gombit/issues/669), [#673](https://github.com/gombit-dev/gombit/issues/673))

  Go's minimal version selection moves an app's build to them with the
  framework upgrade.

## v0.9.0

### Manual: action required

- `types.Date` keeps its calendar day whatever the driver's time zone, except, with `parseTime=true`, a day a MySQL `loc` skipped whole; dates a location west of UTC already moved stay moved. (`date-driver-location`, behavior, [#478](https://github.com/gombit-dev/gombit/issues/478))

  Only an app whose DSN sets a location other than UTC is affected:
  SQLite `_loc` (or `_loc=auto` on such a machine) or MySQL `loc`. The
  default DSNs set none, and PostgreSQL was not affected. West of UTC,
  every date written through MySQL was stored a day early; on SQLite a
  date was stored right but read a day early, so code that wrote back a
  row it had read (`Save`, or `Updates` of the loaded struct) stored
  that earlier day; the admin writes only the fields an edit changes.
  Each later save moved it one more day, so no single `UPDATE` repairs a
  table: check those columns against another source before correcting
  them. From this release they read back as stored, which on SQLite is
  one day later than they read before, with one exception. With
  `parseTime=true` (as the DSN `gombit new` writes) and a MySQL `loc`
  that skipped a whole calendar day, such as Pacific/Apia on 2011-12-30,
  go-sql-driver/mysql returns that day as the same time as the day
  before, so it reads as the day before, as it did before this release,
  and saving a row read so stores the day before. It is stored right
  when written; with `parseTime=false` the driver returns the text, and
  that day reads back right. With a MySQL `loc` whose offset from UTC on
  the compared date is not zero, a `types.Date` compared with a column
  that is not DATE (DATETIME, TIMESTAMP or text) now means the
  `YYYY-MM-DD` text, midnight, where it meant UTC midnight converted to
  `loc` (for TIMESTAMP, MySQL reads it in the session's `time_zone`):
  check such conditions, or pass `d.Time()` to keep the old comparison.
  A `types.Date` passed to `database/sql` directly, not through GORM, is
  still sent in MySQL's `loc`: pass `d.String()` instead.

- **Breaking.** `gombit createsuperuser`, `auth.Service.CreateSuperuser` and `Register` refuse an email that is not a bare address and a password shorter than 8 characters (or over 72 bytes). (`createsuperuser-login-rules`, api, [#461](https://github.com/gombit-dev/gombit/issues/461))

  Two rules, for two reasons. The email must be what `POST
  /auth/login` accepts: an account with `admin` could never sign in.
  The password must meet the policy a user's own password meets on
  register, change and reset: an account with a shorter one could
  sign in, so this is a tightening. A seed script or app code that
  creates an account with `--email admin`, or a password under 8
  characters, fails after the upgrade: give it a real address and a
  password of at least 8 characters. `auth.CheckNewAccount` reports
  both without a database (`auth.ErrInvalidEmail`, an
  `auth.PasswordPolicyError`). Existing accounts are not touched:
  one whose email is not an address still cannot sign in (delete
  it and create it again); one with a short password keeps working
  until the password is changed.

- A refresh with a token rotated less than `GOMBIT_AUTH_REFRESH_REUSE_GRACE` (30 seconds by default) ago, whose successor is still live, is a plain 401, audited as `auth.refresh.reuse_within_grace`, no longer reuse that revokes every session of the user. (`refresh-reuse-grace`, security, [#459](https://github.com/gombit-dev/gombit/issues/459))

  - Configuration: `GOMBIT_AUTH_REFRESH_REUSE_GRACE` is new.

  Two tabs sharing one refresh token no longer sign each other out
  when their refreshes arrive a round trip apart. The reuse cascade
  still runs for a rotated token presented after the grace, or whose
  successor was rotated again, before it expires; within it nothing is
  issued for the old token. Set `GOMBIT_AUTH_REFRESH_REUSE_GRACE=0`
  to keep the strict rule (an app with no clients sharing a refresh
  token across tabs). An audit consumer sees the new
  `auth.refresh.reuse_within_grace` action, whose target is the
  successor's session and whose details say whether it was live. The
  cost: if a thief rotates a stolen token first and the legitimate
  client's refresh lands within the grace, the client gets a 401 and
  the thief's session is not revoked; that event names it, by the
  session id of the moment (it changes when the session next
  refreshes, so act on it promptly).

- **Breaking.** Email verification adds `users.email_verified_at` and `users.verified_email`, and a table, `auth_one_time_tokens`, which registration and `gombit createsuperuser` write: an app migrates before it runs this release. (`email-verification-schema`, schema, [#331](https://github.com/gombit-dev/gombit/issues/331))

  - Framework schema: `auth.User` (`users`): altered.
  - Framework schema: `auth.OneTimeToken` (`auth_one_time_tokens`): added.

  `auth.User` gains `EmailVerifiedAt` and `VerifiedEmail` (the
  address the verification is for), and the new framework model
  `auth.OneTimeToken` holds the hashed, single-use tokens the account
  lifecycle mails. Until the database has both, registering a user and
  `gombit createsuperuser` fail. Add `&auth.OneTimeToken{}` to the
  app's `AutoMigrate` (`internal/platform/database.go`), then generate
  and apply the migration (`gombit db makemigrations --model
  github.com/gombit-dev/gombit/auth.OneTimeToken`, `gombit db
  migrate`); `gombit upgrade --dry-run` lists the steps. Existing users
  start unverified; mark the ones you trust by setting
  `email_verified_at` and `verified_email` (to the user's `email`)
  yourself.

- **Breaking.** With auth enabled, an app that registers the email verification routes, their `auth-*` operation IDs or the `AuthVerifyEmailBody` / `AuthVerificationResult` schema names fails at startup: the framework registers them. (`email-verification-names-reserved`, api, [#331](https://github.com/gombit-dev/gombit/issues/331))

  With `GOMBIT_JWT_SECRET` set, registering `POST
  {prefix}/auth/verify-email` or `POST {prefix}/auth/verify-email/resend`,
  an operation `auth-verify-email` or `auth-resend-email-verification`,
  or a type Huma names `AuthVerifyEmailBody`, `AuthVerificationResult`
  or `DataAuthVerificationResult` now panics when the app starts. Drop
  the app's own verification routes, which the framework's replace, or
  rename them.

- **Breaking.** The generated client's `unwrap` resolves the success `openapi-fetch` reports, including a response with no body, instead of throwing `empty_response`; its result is now `T | undefined`, so a caller that reads a field off it has to narrow first. (`client-unwrap-no-content`, client, [#505](https://github.com/gombit-dev/gombit/issues/505))

  A handler whose output struct has no `Body` answers 204, and every
  bodyless success — 204, a HEAD, a zero-length 2xx — reaches the
  wrapper as `data: undefined`, which it used to reject. `unwrap` now
  resolves that value and reads the status only to decide success: a
  non-2xx, or a result carrying an `error`, still throws the D10
  `ContractError`.

  The signature moves with it: `unwrap<T>(...)` is
  `Promise<T | undefined>`, because `undefined` is a value it resolves
  and a declaration that hid it told the caller to read a field of a
  response that had none. An app picks this up with
  `gombit client generate` (or `gombit client check --write`), then
  narrows wherever it consumes the result: a list page reads
  `listed && Array.isArray(listed.data) ? listed.data : []` rather
  than `listed.data`, and code that promises a body — a token pair
  from a login, an upload grant — throws or bails on `undefined`
  before using it. A `catch` added to swallow `empty_response` around
  a no-content call can go; code that relied on that throw to notice
  a missing body has to check the field it expects instead.

- The security audit trail adds a table, `auth_audit_events`: migrate it, or the events are not recorded (each failure is logged, and the operation still succeeds). (`audit-trail-schema`, schema, [#337](https://github.com/gombit-dev/gombit/issues/337))

  - Framework schema: `auth.AuditEvent` (`auth_audit_events`): added.

  The new framework model `auth.AuditEvent` holds one row per
  security-sensitive operation. Add `&auth.AuditEvent{}` to the app's
  `AutoMigrate` (`internal/platform/database.go`), then generate and
  apply the migration (`gombit db makemigrations --model
  github.com/gombit-dev/gombit/auth.AuditEvent`, `gombit db
  migrate`); `gombit upgrade --dry-run` lists the steps. Until then,
  logins, registrations and the other recorded operations still work,
  and log a warning for each event they could not write.

- **Breaking.** With auth enabled, an app that registers the password reset routes, their `auth-*` operation IDs or the `AuthPasswordForgotBody` / `AuthPasswordResetBody` / `AuthPasswordResetRequested` / `AuthPasswordResetResult` schema names fails at startup: the framework registers them. (`password-reset-names-reserved`, api, [#332](https://github.com/gombit-dev/gombit/issues/332))

  With `GOMBIT_JWT_SECRET` set, registering `POST
  {prefix}/auth/password/forgot` or `POST {prefix}/auth/password/reset`,
  an operation `auth-request-password-reset` or `auth-reset-password`,
  or a type Huma names `AuthPasswordForgotBody`,
  `AuthPasswordResetBody`, `AuthPasswordResetRequested`,
  `AuthPasswordResetResult`, `DataAuthPasswordResetRequested` or
  `DataAuthPasswordResetResult` now panics when the app starts. Drop
  the app's own reset routes, which the framework's replace, or rename
  them.

- **Breaking.** `auth.Service.IssueTokens(ctx, user)` refuses (invalid credentials) a `user` whose `PasswordHash` is not the stored one: a snapshot from before a password change, or a `User` built by hand without it. (`issue-tokens-checks-password-snapshot`, api, [#332](https://github.com/gombit-dev/gombit/issues/332))

  Pass the `User` that `Authenticate` returned, or one loaded from the
  database with its `PasswordHash`. A session then starts only if that
  password is still the user's, so a password reset committing between
  `Authenticate` and `IssueTokens` leaves the old password unable to
  start one. `auth.Service.Login` does both steps. A `User{ID: id}` built
  by hand, which used to start a session, now fails: load the user.

- **Breaking.** `auth.Mount` returns the `*auth.Service` it builds; an app that calls it directly keeps it and closes it on shutdown. (`auth-mount-returns-service`, api, [#332](https://github.com/gombit-dev/gombit/issues/332))

  `err := auth.Mount(api, db, cfg)` no longer compiles: write `svc,
  err := auth.Mount(api, db, cfg)`, and call `svc.Close(ctx)` when the
  app stops, before it closes the database. The Service runs
  background work (password reset messages) that Close drains, then
  cancels; a Service nobody closes leaves that work running against a
  closed database. With auth disabled, Mount returns a nil Service.
  An app on `framework.App` does not call `auth.Mount` and changes
  nothing.

- **Breaking.** With auth enabled, an app that registers `POST {prefix}/auth/password/change`, an `auth-change-password` operation, or the `AuthPasswordChangeBody` / `AuthPasswordChangeResult` schema names fails at startup: the framework registers them. (`password-change-names-reserved`, api, [#333](https://github.com/gombit-dev/gombit/issues/333))

  Drop the app's own password-change route, which the framework's
  replaces, or rename it; the same goes for a type Huma names
  `AuthPasswordChangeBody`, `AuthPasswordChangeResult` or
  `DataAuthPasswordChangeResult`.

- **Breaking.** With auth enabled, an app that registers `POST {prefix}/auth/email/change` or `/auth/email/change/confirm`, the `auth-request-email-change` / `auth-confirm-email-change` operations, or the `AuthEmailChangeBody` / `AuthEmailChangeConfirmBody` / `AuthEmailChangeRequested` schema names fails at startup: the framework registers them. (`email-change-names-reserved`, api, [#334](https://github.com/gombit-dev/gombit/issues/334))

  Drop the app's own email-change routes, which the framework's
  replace, or rename them; the same goes for a type Huma names
  `AuthEmailChangeBody`, `AuthEmailChangeConfirmBody`,
  `AuthEmailChangeRequested` or `DataAuthEmailChangeRequested`.

- The credential endpoints are throttled by default: registrations, logins, password reset requests, one-time tokens, current-password checks and verification messages answer 429 with `Retry-After` past their limits. (`credential-throttles`, security, [#338](https://github.com/gombit-dev/gombit/issues/338))

  Each rule counts one subject in a sliding window (docs/auth.md,
  "Abuse protection"): failed logins per email and client address
  (5 / 15 min), per address (100 / 15 min) and per email (100 / hour;
  an address that signed in to the account before is exempt),
  registrations and reset requests per address, invalid tokens per
  address, wrong
  current passwords and verification messages per user. Behind a
  proxy or load balancer, list it in `GOMBIT_HTTP_TRUSTED_PROXIES`:
  otherwise every client counts as the proxy's address. A client
  should honor `Retry-After`. A login or reset request now needs the
  account's exact email: on MySQL, a spelling the column's collation
  folds (a zero-width character, an accent) no longer signs in to
  the account. The counts live in the app's cache
  (`GOMBIT_CACHE_DRIVER=redis` shares them between instances).
  `auth.WithThrottlePolicy` changes the limits;
  `GOMBIT_AUTH_THROTTLE_DISABLED=true` turns them off.

- **Breaking.** Account state adds `users.disabled_at`, which registration and `gombit createsuperuser` write: an app migrates before it runs this release. (`account-state-schema`, schema, [#336](https://github.com/gombit-dev/gombit/issues/336))

  - Framework schema: `auth.User` (`users`): altered.

  `auth.User` gains `DisabledAt` (nil while the account is active).
  Until the column exists, registering a user and `gombit
  createsuperuser` fail (the insert names every column of the
  model), and so do disabling and enabling an account; reading a
  user works (a row read without the column is active). Generate and
  apply the migration (`gombit db makemigrations`, `gombit db
  migrate`) before deploying; `gombit upgrade --dry-run` lists the
  steps. Existing users start active.

- **Breaking.** With auth enabled, an app that registers `POST {prefix}/auth/users/{id}/disable` or `/enable`, the `auth-disable-user` / `auth-enable-user` operations, or the `AuthUserState` schema name fails at startup: the framework registers them. (`account-state-names-reserved`, api, [#336](https://github.com/gombit-dev/gombit/issues/336))

  Drop the app's own routes, which the framework's replace, or
  rename them; the same goes for a type Huma names `AuthUserState`
  or `DataAuthUserState`.

- **Breaking.** Multi-factor authentication adds two tables, `auth_totp_factors` and `auth_recovery_codes`, which every login of the framework's routes reads: an app migrates before it runs this release. (`mfa-schema`, schema, [#339](https://github.com/gombit-dev/gombit/issues/339))

  - Framework schema: `auth.TOTPFactor` (`auth_totp_factors`): added.
  - Framework schema: `auth.RecoveryCode` (`auth_recovery_codes`): added.

  The new framework models `auth.TOTPFactor` (a user's TOTP
  authenticator, its secret encrypted) and `auth.RecoveryCode` (the
  single-use recovery codes, hashed). A login checks whether the
  account has MFA, so until the tables exist logins fail. Add
  `&auth.TOTPFactor{}` and `&auth.RecoveryCode{}` to the app's
  `AutoMigrate` (`internal/platform/database.go`), then generate and
  apply the migration (`gombit db makemigrations --model
  github.com/gombit-dev/gombit/auth.TOTPFactor --model
  github.com/gombit-dev/gombit/auth.RecoveryCode`, `gombit db
  migrate`); `gombit upgrade --dry-run` lists the steps.

- **Breaking.** With auth enabled, an app that registers `{prefix}/auth/mfa`, `/auth/mfa/totp`, `/auth/mfa/totp/confirm`, `/auth/mfa/recovery-codes`, `/auth/mfa/disable` or `/auth/users/{id}/mfa/reset`, their `auth-mfa-*` operations, or the `AuthMFAStatus` / `AuthTOTPEnrollBody` / `AuthTOTPEnrollment` / `AuthTOTPConfirmBody` / `AuthRecoveryCodes` / `AuthMFAProofBody` schema names fails at startup: the framework registers them. (`mfa-names-reserved`, api, [#339](https://github.com/gombit-dev/gombit/issues/339))

  Drop the app's own MFA routes, which the framework's replace, or
  rename them; the same goes for a type Huma names after one of those
  schemas (or their `Data…` envelopes).

- **Breaking.** Multi-factor authentication: a user enrolls a TOTP authenticator (with recovery codes), and from then on a login needs `mfa_code` besides the password; an operator with `auth.users.manage` resets a user's MFA. (`mfa-totp`, security, [#339](https://github.com/gombit-dev/gombit/issues/339))

  - Configuration: `GOMBIT_AUTH_MFA_KEY` is new.

  `POST {prefix}/auth/login` (both modes) takes an optional
  `mfa_code`: for an account with MFA, a login without it is a 422 on
  `mfa_code` ("required"), after the right password only, and a wrong
  one a 422 ("invalid"); the client asks for the code and logs in again
  with it (the admin's and a new app's login pages do; an app's own
  login page needs the same, or MFA users cannot sign in through it).
  Breaking for Go callers: `auth.Service.Authenticate` / `Login` now
  answer such an account `ErrMFARequired` (a client error, not a
  server one), and `ErrTooManyAttempts` can come from `MFAPerUser`;
  `AuthenticateMFA` / `LoginMFA` take the code. Any user can enroll:
  the routes are mounted with auth. Confirming an enrollment ends the
  user's other sessions. The TOTP secrets are encrypted and the recovery
  codes hashed under keys derived from `GOMBIT_AUTH_MFA_KEY`, or from
  `GOMBIT_JWT_SECRET` when it is unset: then rotating the JWT secret
  makes every enrolled authenticator unusable (logins of those
  accounts fail until an operator resets their MFA). Set
  `GOMBIT_AUTH_MFA_KEY` (at least 32 characters) to rotate them apart;
  setting it on an app whose users already enrolled has the same
  effect once.

- External identity adds the table `auth_identity_links`, which an app that registers an identity provider needs before it serves the external sign-in routes. (`external-identity-schema`, schema, [#340](https://github.com/gombit-dev/gombit/issues/340))

  - Framework schema: `auth.IdentityLink` (`auth_identity_links`): added.

  The new framework model `auth.IdentityLink` maps an identity at an
  external provider (provider, subject) to a local user. Only the
  external identity routes read it, and they are mounted only with a
  provider (`framework.WithAuthIdentityProviders`), so an app without
  one can leave it for later. Add `&auth.IdentityLink{}` to the app's
  `AutoMigrate` (`internal/platform/database.go`), then generate and
  apply the migration (`gombit db makemigrations --model
  github.com/gombit-dev/gombit/auth.IdentityLink`, `gombit db
  migrate`); `gombit upgrade --dry-run` lists the steps.

- **Breaking.** A `.env` value no longer swallows a trailing comment, a byte order mark no longer hides the first key, and a `.env` that cannot be read fails the load. (`dotenv-comments-and-byte-order-mark`, behavior, [#507](https://github.com/gombit-dev/gombit/issues/507))

  Check a `.env` you already run with. A `#` with whitespace before it
  now starts a comment outside quotes, so `KEY=abc # note` reads as
  `abc` and `GOMBIT_LOG_LEVEL="debug" # local` as `debug`; a value that
  really contains ` #` needs double or single quotes, and a `#` with no
  whitespace before it is still part of the value (`COLOR=#fff`, and a
  `#`-prefixed `GOMBIT_JWT_SECRET`). These matched `set -a; . ./.env`,
  which the scaffold's own `.env` documents as an alternative way to
  start the app. A UTF-8 byte order mark is dropped from the start of
  the file, where alone it can be; there it made the first key match no
  variable. And a `.env` that exists but cannot be read now fails
  `config.Load` and `config.LoadFromDir` instead of contributing
  nothing silently, which could boot an app with no JWT secret and so
  with auth unmounted. `export KEY=v` is unchanged: it assigns a key
  literally named `export KEY`, because that literal grammar is the one
  `config.DotEnvKeys` reports to this tooling's own configuration
  analysis.

- **Breaking.** `Auth.BcryptCost` must be 0 (bcrypt's default) or between 4 and 31: `config.Validate` and `auth.NewService` refuse any other value, so an app configured outside that range no longer starts. (`bcrypt-cost-range-checked`, api, [#465](https://github.com/gombit-dev/gombit/issues/465))

  `config.Validate` refused only a negative cost. A cost of 1 to 3
  passed and bcrypt silently hashed at its default, 10, and a cost of
  32 or more passed and then failed every new hash: registration and
  `createsuperuser` answered `500` while existing users could still
  sign in. Both are refused at startup now, with
  `config: Auth.BcryptCost`. An app that sets `Config.Auth.BcryptCost`
  in code sets it to 0 or to a value from 4 to 31: the cost its stored
  hashes carry (the `$2a$NN$` prefix, or `bcrypt.Cost` of a stored
  hash), so the unknown-email timing hash matches them. For 1 to 3
  that is 0 (or 10), the cost bcrypt made them at; for 32 or more,
  which made no hashes, the cost the app ran with before, usually 0.
  Hashes already stored keep working at whatever cost they were made
  at.

- **Breaking.** `GOMBIT_API_PREFIX` and `Config.API.Prefix` have one canonical form: `Load` drops a trailing `/` from the environment value, and `Validate` refuses a prefix that is not already canonical — one `Load` would have rewritten, or one whose OpenAPI document its own routes cannot answer. (`api-prefix-canonical-form`, config, [#501](https://github.com/gombit-dev/gombit/issues/501))

  - Configuration: `GOMBIT_API_PREFIX`: some values are now refused.

  A prefix of `/svc/` served `/svc/widgets` but listed
  `/svc//widgets` in the OpenAPI document, so every client generated
  from it asked for a URL that 404s. `Load` normalises a trailing
  slash away, so `GOMBIT_API_PREFIX=/svc/` still starts the app and
  serves what it always served. Trailing slashes are the only thing
  `Load` rewrites: `main` checked a prefix for no more than a
  leading `/`, so a value the rules below refuse started an app and
  now fails `Load` from the environment — `GOMBIT_API_PREFIX=/api/v 1`
  is one. A prefix set in code is never rewritten, so
  `Config.API.Prefix = "/svc/"` now fails `Validate` with a field error
  naming `API.Prefix`; write it without the trailing slash.
  What still works is what an IRI path segment holds: letters, digits,
  `- . _ ~`, the sub-delimiters `! $ & ' ( ) + , ; =`, `@`, and
  non-ASCII in valid UTF-8 — `/api/v1+beta`, `/@acme/api`, `/api;v=1`
  and `/café` each register, advertise and answer the same path key.
  `Validate` refuses each prefix below; for all but the last, the
  document and the routes measurably disagree. `%`, `?`, `#` and
  control characters, which make the advertised path one no client
  can send as it is written; Gin's `:` and `{name}` parameters and
  its `*` catch-all, whose routes answer paths the document never
  lists (a `*` or `\` mid-path panics at registration); a `.` or
  `..` segment, which Gin's `path.Join`
  collapses, so the app registers the collapsed route — `/api/../v1`
  plus `/widgets` answers `/v1/widgets` — while the document
  advertises the uncollapsed path it was given, and that advertised
  path is the one with no route; an empty segment (`/svc//api`), the
  double slash being what makes a prefix non-canonical; and bytes that
  are not valid UTF-8 (`/api/\xff`), which encoding/json replaces with
  U+FFFD while writing the document, so the advertised key 404s while
  the route answers 200. Space and the other US-ASCII characters RFC
  3986 keeps out of a URI (`" < > [ ] | ^ \``) are refused on purpose,
  not because anything was measured failing with them. RFC 3986
  excludes non-ASCII too, but the accepted set is RFC 3987's IRI path
  segment (`ipchar`), which admits it; a client sends it percent-encoded
  and Gin matches the route once it is decoded.

### Informational

- A refresh that joins another request's rotation of the same token no longer fails with that request's `context canceled` (a 500) when its client disconnects: the shared rotation runs detached from every caller's cancellation and deadline, its transaction bounded by a 10-second timeout. (`refresh-follower-not-cancelled-by-leader`, behavior, [#462](https://github.com/gombit-dev/gombit/issues/462))

  A rotation whose first caller disconnects or passes its request
  deadline now finishes (or times out) for every caller that joined
  it, the first included, instead of being cancelled with that
  caller's request. The trade: the rotation commits although that
  first client is gone and never receives the new pair, so its retry
  with the old token is a plain 401 within
  `GOMBIT_AUTH_REFRESH_REUSE_GRACE` while the new session is live,
  and reuse (every session revoked) after it; and a timeout
  or an `auth.Service.Close` that lands after COMMIT was sent can
  still report failure for an applied rotation. After `Close`, a
  rotation in flight is cancelled and later ones fail at once.
  A Go caller of `auth.Service.RotateRefresh` waits for the shared
  rotation instead of returning when its context is done.

- A database failure during login, or while the auth gate loads the access token's user or session, is a 500 (`internal`), no longer a 401. (`auth-database-failure-is-500`, api, [#460](https://github.com/gombit-dev/gombit/issues/460))

  Only a missing user or session row is a 401; the session stays valid
  through the outage, and no failed login is audited for it. A client
  signs out only if it treats a 5xx as one, and the SPAs this repo
  ships still do: the scaffold's failed refresh (#580), and the
  scaffold's and the admin's `RequireAuth` on a failed `/me` and the
  admin's failed refresh, which #580 does not cover yet.
  `auth.ErrInvalidCredentials` and `auth.ErrInvalidAccessToken` are
  now exported: an app's own login or gate built on `Authenticate` /
  `ParseAccess` answers 401 only for them.

- The admin reads a value for a `uuid.UUID` field (a path id, a filter, a belongs_to or many-to-many key, a written value) as `uuid.Parse` does and uses its canonical lower case, so an upper-case UUID finds its row on every driver. (`admin-uuid-case-insensitive`, behavior, [#457](https://github.com/gombit-dev/gombit/issues/457))

  Braced, `urn:uuid:` and unhyphenated spellings are accepted for such
  a field too, where they were a 422. A Go `string` field declared
  `Type: admin.TypeUUID` keeps the hyphenated form only and the
  spelling sent, written and compared, so rows it holds are found as
  before. One difference: a PATCH that sends such a key in a spelling
  other than the stored one is now refused as a key change (422 `id:
  cannot be changed`), where it was ignored, since on SQLite and in a
  PostgreSQL text column that spelling names no row; on MySQL and a
  native PostgreSQL `uuid` column, send the key as it was read, or
  leave it out.

- `database.IsUniqueViolation`, `IsForeignKeyViolation` and `IsNotNullViolation` classify a driver error by its code, not by words in its message, so an error naming a `unique_code` column is no longer a 409 conflict. (`constraint-errors-by-driver-code`, behavior, [#456](https://github.com/gombit-dev/gombit/issues/456))

  A NOT NULL violation on a column named `unique_code` was a `409
  conflict`; it is the `422` "missing a required value" now. An error
  that carries no PostgreSQL, MySQL or SQLite driver error is matched
  by the fixed wording of gorm's sentinels and the drivers' messages
  (`duplicated key not allowed`, `UNIQUE constraint failed`,
  `violates unique constraint`, `Duplicate entry`), no longer by the
  bare words `unique` or `duplicate`. MySQL 1364 (`Field ... doesn't
  have a default value`) is a `422` now, where it was a `500`.

- Bearer-mode session revocation errors include the `WWW-Authenticate: Bearer realm="api"` challenge when the handler returns 401. (`bearer-handler-401-challenge`, api, [#604](https://github.com/gombit-dev/gombit/issues/604))

  Cookie-mode 401 responses still omit a Bearer challenge.

- The email-verification resend operation's OpenAPI contract declares its 429 response and integer `Retry-After` header. (`verification-resend-rate-limit-contract`, api, [#611](https://github.com/gombit-dev/gombit/issues/611))

- `gombit make resource` refuses a name whose generated operation IDs the framework already registers, such as `Me`, whose `get-me` collides with auth's. (`resource-operation-id-collision`, cli, [#579](https://github.com/gombit-dev/gombit/issues/579))

  The scaffolded app used to build and then panic at boot on Huma's
  `duplicate operation ID`. Run `gombit make resource` under a
  different name; nothing is written when the name is refused.

- The framework requires Go 1.26.9 (`go 1.26.9` in go.mod), and `gombit new` pins it. (`go-1-26-9`, dependency, [#602](https://github.com/gombit-dev/gombit/issues/602))

  An app's `go` line is raised to 1.26.9 by `go get` or `go mod tidy`
  when it moves to this release. With the default `GOTOOLCHAIN=auto`
  the go command downloads that toolchain; with `GOTOOLCHAIN=local`,
  or in a build image, install Go 1.26.9 or later first.

- Admin writes refuse an integer the field's Go type cannot hold, and a JSON number from 2^53 on, with a 422 on that field. (`admin-integers-must-fit`, behavior, [#448](https://github.com/gombit-dev/gombit/issues/448))

  They were stored wrapped (`300` into an `int8` became `44`; `-5` into
  a `uint` made the list endpoint a 500). A client that sends a large
  integer sends it as a string (`"9007199254740993"`), which is read
  exactly.

- List endpoints end on the primary key: the admin list orders by it by default, and admin and generated lists break `?ordering=` ties with it, in the requested direction (`database.Ordering` appends its `fallback`). (`list-order-primary-key-tiebreaker`, behavior, [#455](https://github.com/gombit-dev/gombit/issues/455))

  Pages of a list without a requested ordering, or with ties in the
  requested column, had no defined order on PostgreSQL and MySQL, so a
  row could appear on two pages or on none. A client that relied on
  the admin list's unordered (on SQLite, insertion) order sees the
  same rows in primary-key order. Generated list handlers now name
  the model's primary-key column instead of a literal `id`: `gombit
  generate` (or `gombit upgrade contract --write`) regenerates them,
  and a model keyed by another column gets a working list.

- Email verification: registration mails a single-use, expiring link (through `framework.WithAuthMailer`), `POST {prefix}/auth/verify-email` consumes it, `POST {prefix}/auth/verify-email/resend` sends a new one, and `auth.RequireVerifiedEmail` gates an app's own operations. (`email-verification`, api, [#331](https://github.com/gombit-dev/gombit/issues/331))

  A production app with no mailer sends no message (registration still
  succeeds; a resend is a 503); development and test apps log each
  message instead. `GET /me` and registration report `email_verified`.
  `GOMBIT_AUTH_EMAIL_VERIFICATION_TTL` (24h) and
  `GOMBIT_AUTH_EMAIL_VERIFICATION_URL` configure the link.

- A new app's placeholder `schema.ts` includes the verification operations and `PublicUser.email_verified`; an existing app's generated client gets them from `gombit client generate`. (`client-schema-email-verified`, client, [#331](https://github.com/gombit-dev/gombit/issues/331))

- A security audit trail: logins (succeeded and failed), logouts, registrations, superuser creation, refresh-token reuse, session revocations, email verification, group and permission grants, and admin writes each record who, what, when and which request, never a secret. (`audit-trail`, api, [#337](https://github.com/gombit-dev/gombit/issues/337))

  Events go to `auth_audit_events` (`auth.ListAuditEvents` reads
  them), or to the app's own `auth.Auditor`
  (`framework.WithAuthAuditor`), for the auth routes and the admin.
  `auth.CaptureRequestInfo` and `auth.RecordAuditEvent` record an
  app's own sensitive operations; `admin.Mount` takes auth options.

- An inbound `X-Request-Id` longer than 128 bytes, or holding a space or a control character, is replaced by a generated ID instead of being echoed, logged and stored as sent. (`request-id-bounded`, behavior, [#337](https://github.com/gombit-dev/gombit/issues/337))

  A caller that sends a valid ID (at most `contract.MaxRequestIDLength`
  bytes of visible ASCII: a UUID, a trace-style hex ID) sees it back
  unchanged, as before. Every consumer (response header, logs, error
  envelopes, the audit trail) carries the one accepted ID.

- Password reset: `POST {prefix}/auth/password/forgot` mails a single-use, expiring link and answers the same 202 whether or not the email is an account; `POST {prefix}/auth/password/reset` sets the new password and revokes every session of the user. (`password-reset`, api, [#332](https://github.com/gombit-dev/gombit/issues/332))

  `GOMBIT_AUTH_PASSWORD_RESET_TTL` (1h) and
  `GOMBIT_AUTH_PASSWORD_RESET_URL` configure the link;
  `GOMBIT_AUTH_PASSWORD_RESET_KEEP_SESSIONS=true` keeps the sessions.
  `auth.Service.RequestPasswordReset` and `ResetPassword` are the same
  flow for an app's own code; `ResetPassword` enforces the password
  policy itself (at least 8 characters, at most 72 bytes, a
  `auth.PasswordPolicyError` on `password`), whatever its caller
  validated. A production app with no mailer sends
  no message. The messages are sent by the auth Service's bounded
  background workers (a request they cannot admit is a 503);
  `framework.App` closes the Service when it stops. A login now starts
  its session under the user's row lock (`auth.Service.Login`).

- A new app's placeholder `schema.ts` includes the password reset operations (and the forgot route's 503 with `Retry-After`); an existing app's generated client gets them from `gombit client generate`. (`client-schema-password-reset`, client, [#332](https://github.com/gombit-dev/gombit/issues/332))

- Password change: `POST {prefix}/auth/password/change` sets a signed-in user's password given the current one, signs out their other sessions (unless `keep_other_sessions`), voids outstanding reset links, and is audited. (`password-change`, api, [#333](https://github.com/gombit-dev/gombit/issues/333))

  A wrong current password is a 422 on `current_password` and an
  `auth.password.change_failed` audit event; a change is
  `auth.password.changed`. `auth.Service.ChangePassword` is the same
  flow for an app's own code.

- A new app's placeholder `schema.ts` includes the password change operation; an existing app's generated client gets it from `gombit client generate`. (`client-schema-password-change`, client, [#333](https://github.com/gombit-dev/gombit/issues/333))

- Email change: a signed-in user asks for a new address with their current password (`POST {prefix}/auth/email/change`), and it becomes the account's email, verified, only once the link mailed to it is confirmed (`POST {prefix}/auth/email/change/confirm`); the old address is notified. (`email-change`, api, [#334](https://github.com/gombit-dev/gombit/issues/334))

  Until the confirmation the account's email, and every link bound to
  it, is the old one; a link stops working once the account's email
  is no longer the one it was asked from, and an address another
  account took meanwhile is a 409. `GOMBIT_AUTH_EMAIL_CHANGE_URL` is
  the confirmation page (`{token}`); the link works as long as a
  verification link. `auth.Service.RequestEmailChange` and
  `ConfirmEmailChange` are the same flow for an app's own code.

- A new app's placeholder `schema.ts` includes the email change operations (and declares the forgot route's 422 and 500 responses); an existing app's generated client gets them from `gombit client generate`. (`client-schema-email-change`, client, [#334](https://github.com/gombit-dev/gombit/issues/334))

- `cache.Counter`, `cache.IncrementTTL` and `cache.DecrementExisting`: an increment that gives a new counter an expiry, and a decrement only of a counter that exists, atomically (memory, Redis, noop and namespaced caches implement them; other caches get non-atomic fallbacks: an increment then a set, a decrement then a delete of a key it created). (`cache-counter`, api, [#338](https://github.com/gombit-dev/gombit/issues/338))

- A new app's placeholder `schema.ts` declares the 429 (with `Retry-After`), 422 and 500 responses of the throttled auth operations; an existing app's generated client gets them from `gombit client generate`. (`client-schema-throttle`, client, [#338](https://github.com/gombit-dev/gombit/issues/338))

- Accounts can be disabled: a disabled user cannot sign in, and no credential issued to it works (its sessions are revoked, its links voided, and every check refuses it). (`account-state`, security, [#336](https://github.com/gombit-dev/gombit/issues/336))

  `POST {prefix}/auth/users/{id}/disable` and `/enable` require the
  `auth.users.manage` permission (`auth.PermissionManageUsers`; a
  superuser has it), and a superuser to change a superuser; no one
  disables their own account. `auth.Service.DisableUser` /
  `EnableUser` are the same for an app's own code. A login with the
  right password of a disabled account is a 403; a wrong password
  answers as before. `auth.HasPermission` / `HasPermissions` grant a
  disabled account nothing, a superuser's included, and decide on
  the stored user's row, reloaded, not on the `User` passed in: a
  superuser snapshot whose row was deleted, disabled or demoted
  since now gets nothing, and a stored superuser with a nil
  database is an error (`auth: nil database`) rather than every
  permission.

- A new app's placeholder `schema.ts` includes the account state operations; an existing app's generated client gets them from `gombit client generate`. (`client-schema-account-state`, client, [#336](https://github.com/gombit-dev/gombit/issues/336))

- A new app's placeholder `schema.ts` includes the MFA operations and the login's `mfa_code`; an existing app's generated client gets them from `gombit client generate`. (`client-schema-mfa`, client, [#339](https://github.com/gombit-dev/gombit/issues/339))

- External identity providers (OIDC / OAuth2): `framework.WithAuthIdentityProviders` registers adapters behind `auth.IdentityProvider` (an OpenID Connect one ships as the optional `auth/oidc`), and the auth routes mount sign-in, linking and unlinking under `{prefix}/auth/external`. (`external-identity`, security, [#340](https://github.com/gombit-dev/gombit/issues/340))

  Nothing changes for an app that registers no provider. With one,
  the framework owns the state, nonce and PKCE pair (in an
  encrypted, single-flow `gombit_external` cookie), the mapping of
  identities to users, signup and the session: an identity no user
  linked makes an account only when the provider verified its email
  and no account has it (an account's owner links it, signed in), and
  an account with multi-factor authentication signs in with its
  password only. Linking needs the current password (an account
  without one links nothing until a reset); in Bearer mode the
  callback's `gombit_code` exchanges only from the browser that ran
  the flow (with its `gombit_external_code` cookie: the SPA's
  `fetch` of `/exchange` sends credentials). A password reset that
  ends the sessions also removes the user's links. It then registers
  `{prefix}/auth/external`,
  `/auth/external/{provider}/login`, `/link`, `/callback`,
  `/auth/external/exchange` (Bearer mode), `/auth/external/identities`
  and `/identities/{id}`, their `auth-external-*` operations, and the
  `AuthExternalProvider` / `AuthExternalStartBody` /
  `AuthExternalLinkBody` / `AuthExternalAuthorization` /
  `AuthExternalExchangeBody` / `AuthIdentityLink` schema names: an app
  with its own routes or types of those names renames them. An
  account an external sign-in made has no password
  (`User.HasUsablePassword`); a password reset gives it one. See
  docs/auth.md § External identity providers.

- The framework newly requires `github.com/coreos/go-oidc/v3` v3.15.0, `github.com/go-jose/go-jose/v4` v4.1.2 and `golang.org/x/oauth2` v0.30.0 (the optional `auth/oidc` adapter). (`oidc-dependencies`, dependency, [#340](https://github.com/gombit-dev/gombit/issues/340))

  Go's minimal version selection moves an app's build to them with the
  framework upgrade; an app that does not import `auth/oidc` links
  none of them into its binary.

- An already-rotated refresh token that has expired is a 401 and no longer revokes the user's sessions. (`expired-rotated-refresh-token-no-cascade`, security, [#458](https://github.com/gombit-dev/gombit/issues/458))

- In cookie mode, a refresh rejected with a 401 clears the `gombit_access` and `gombit_refresh` cookies. (`cookie-refresh-401-clears-session-cookies`, behavior, [#458](https://github.com/gombit-dev/gombit/issues/458))

  The OpenAPI document declares that 401 on the cookie-mode `refresh`
  operation, with its `Set-Cookie` header and the D10 error envelope.

- A new cookie-mode app's placeholder `schema.ts` includes the refresh's 401 response; an existing app's generated client gets it from `gombit client generate`. (`client-schema-cookie-refresh-401`, client, [#458](https://github.com/gombit-dev/gombit/issues/458))

- In cookie mode, a `POST /auth/refresh` that fails loading the session user rolls the token rotation back with it, instead of answering 500 after the rotation already committed. (`cookie-refresh-loads-user-before-commit`, behavior, [#606](https://github.com/gombit-dev/gombit/issues/606))

- `gombit jobs inspect` prints a job's payload as the queue holds it: an int64 above 2^53 keeps its digits and object keys keep the order the handler wrote them. (`jobs-inspect-keeps-payload-bytes`, cli, [#497](https://github.com/gombit-dev/gombit/issues/497))

  The human-readable block was re-encoded through `any`, so a snowflake
  id or an int64 primary key showed a neighbouring value the job never
  carried, keys came back sorted, and a number the producer wrote
  non-canonically (`1e3`) was rewritten as `1000`. `inspect --json` was
  already faithful. Nothing to change: the printed value is now the
  stored one, and `json.Indent` moves only whitespace. Markup is not
  part of that change, and cannot be: `Registry` and `Envelope.Marshal`
  encode with `json.Marshal`, which escapes `<`, `>` and `&` as
  `\u003c`, `\u003e` and `\u0026` on the way into the queue, so
  `inspect` prints those escapes as stored before and after.

- A 422 keys a missing property by that property's own path at every location Huma reports it (`address.city`, `body[1].sku`, `query.filter.kind`), including a `dependentRequired` property, instead of by the object. (`nested-required-property-keyed-by-its-path`, behavior, [#503](https://github.com/gombit-dev/gombit/issues/503))

  Huma reports a missing property — required, or pulled in by
  `dependentRequired` — against the object that lacks it, whether that
  is a nested body object, a top-level array-body item (`body[1]`), a
  deepObject query param or a form object, so the parent key carried
  every property the object was missing. A form that passes
  `error.fields` to React Hook Form field paths needs no change — that
  is the key it always wanted; code that read the parent key reads the
  property path now.

- An app's own `cmd/gombit` reports the framework it was built against, not the application: `gombit version` prints that release and `gombit new` pins it, instead of the app's version. (`app-binary-reports-framework-version`, cli, [#512](https://github.com/gombit-dev/gombit/issues/512))

  It read `debug.BuildInfo.Main`, the framework in the framework's
  binary but the app in a generated one, so an app tagged `v1.4.5`
  printed `v1.4.5` and `gombit new` from it pinned the framework to
  that release; an app's own pseudo-version pinned one the proxy
  resolves to unrelated commits, silently, because a pseudo-version is
  a valid module version. A `v2` or later app tag printed too but never
  pinned the app's version: `ResolveFrameworkVersion` refuses a major
  the framework's module path could not carry, so `gombit new` warned
  and wrote `v0.0.0`, as it did for a source build. The framework's
  `BuildInfo.Deps` entry is used when the main module is not
  `github.com/gombit-dev/gombit`; a replace by a local checkout or a
  fork names no release, so those report `dev`, as a `go.mod` read the
  same way does. An app binary also stops printing `commit` and
  `built`, which describe the main module. A script that parsed the
  old app-version output reads a different string now.

- Logout with a refresh token that has already rotated ends the session it rotated into; it answered 200 and revoked nothing. (`logout-follows-rotated-token`, security, [#466](https://github.com/gombit-dev/gombit/issues/466))

  `POST {prefix}/auth/logout` (both auth modes) and
  `auth.Service.RevokeRefresh` revoked only the token they were given,
  and only while it was unrevoked. A token a refresh had rotated (a
  silent refresh in flight when the user clicked "Log out") matched
  nothing, so the user believed they were signed out while the
  session lived on, refreshable, until it expired. The logout now
  follows the token's successors to the session's current token and
  revokes that, under the user's lock that rotation takes, so a logout
  racing a refresh of the same token ends the session either way. Any
  unexpired token the session has had, fewer than 1000 rotations behind
  its current token, ends it. The `auth.logout` audit
  event now names the session it ended (`target_type` session) and
  carries `"via":"rotated"` when an old token ended it. A rotated
  token past its own expiry, or the token of a session already ended,
  still ends nothing and succeeds. A token 1000 or more rotations behind
  its session's current token (a 10-minute access TTL with the default
  7-day refresh TTL makes 1008 rotations), or one whose chain cannot be
  followed (a successor row gone), answers 500 and ends nothing; revoke
  the session instead (`DELETE {prefix}/auth/sessions/{id}`, or
  `?scope=all`). Nothing to
  change.

- The `Authorization` header's `Bearer` scheme is matched case-insensitively: `bearer <token>` and `BEARER <token>` authenticate instead of answering 401. (`bearer-scheme-case-insensitive`, behavior, [#464](https://github.com/gombit-dev/gombit/issues/464))

  RFC 9110 defines the authentication scheme as case-insensitive, and
  some HTTP clients, proxies and API gateways send `bearer`. The Bearer
  gate (`auth.Service.RequireBearer`, `GET {prefix}/me` and the other
  framework operations behind it) matched the exact prefix `Bearer `,
  so those requests got `401` "missing bearer token". Only previously
  refused requests change; nothing to do.

- `auth.EnsurePermission` and `auth.EnsureGroup` return the one row to every concurrent first caller instead of failing the race's losers with a duplicate-key error. (`ensure-permission-group-concurrent-first-use`, behavior, [#463](https://github.com/gombit-dev/gombit/issues/463))

  Each checked for the row and inserted it when missing, so callers
  ensuring the same new key at once all inserted, and every one but
  the first got `duplicated key not allowed`: an app seeding its
  permissions at boot could fail to start on all but one replica. The
  insert now runs under a savepoint and a unique violation re-reads
  the winner's row (with a shared lock, so a caller inside a MySQL
  REPEATABLE READ transaction sees it); inside a transaction the lost
  race no longer aborts it on PostgreSQL. This holds outside a
  transaction and inside one at READ COMMITTED or on MySQL. A caller
  inside a PostgreSQL REPEATABLE READ or SERIALIZABLE transaction
  cannot see the winner's row, so it still gets the unique violation
  (or a serialization failure) and must retry the whole transaction;
  keep a retry an app has there. A unique violation on another
  constraint (the primary key, its sequence behind the table) is
  returned as itself. Nothing to change.

- `gombit db reset` on SQLite drops every user table and view, including one whose name starts with `sqlite` but not `sqlite_` (`sqlitex_cache`, `sqlite3_import`); only SQLite's reserved `sqlite_` objects are kept. (`sqlite-reset-drops-sqlite-named-tables`, cli, [#491](https://github.com/gombit-dev/gombit/issues/491))

  The filter's `_` was a `LIKE` wildcard, so such tables survived the
  reset and the re-applied migrations then failed on them.

- `gombit new --module` refuses a module path Go does not accept (`golang.org/x/mod/module.CheckPath`), before writing anything, instead of scaffolding an app that cannot build. (`new-validates-module-path`, cli, [#515](https://github.com/gombit-dev/gombit/issues/515))

- `gombit new` with stdin from `/dev/null` (or another non-terminal character device) is non-interactive: without a project name it fails with the documented error instead of prompting. (`new-dev-null-stdin-non-interactive`, cli, [#516](https://github.com/gombit-dev/gombit/issues/516))

- The framework requires newer drivers: `github.com/mattn/go-sqlite3` v1.14.53, `github.com/redis/go-redis/v9` v9.23.0 and `ariga.io/atlas` v1.3.0 (the migration library, not the `atlas` CLI). (`database-and-cache-driver-updates`, dependency, [#537](https://github.com/gombit-dev/gombit/issues/537), [#644](https://github.com/gombit-dev/gombit/issues/644), [#657](https://github.com/gombit-dev/gombit/issues/657))

  Go's minimal version selection moves an app's build to them with the
  framework upgrade.

- The framework requires newer AWS SDK for Go v2 modules (the S3 storage driver): `github.com/aws/aws-sdk-go-v2` v1.47.8, `/credentials` v1.20.16, `/service/s3` v1.114.6 and `github.com/aws/smithy-go` v1.28.8. (`aws-sdk-v1-47-8`, dependency, [#625](https://github.com/gombit-dev/gombit/issues/625), [#645](https://github.com/gombit-dev/gombit/issues/645), [#649](https://github.com/gombit-dev/gombit/issues/649), [#658](https://github.com/gombit-dev/gombit/issues/658))

  Go's minimal version selection moves an app's build to them with the
  framework upgrade.

- The framework requires `github.com/danielgtaylor/huma/v2` v2.40.0, `github.com/pb33f/libopenapi` v0.42.4 and `github.com/pb33f/libopenapi-validator` v0.16.1. (`contract-dependency-updates`, dependency, [#589](https://github.com/gombit-dev/gombit/issues/589), [#607](https://github.com/gombit-dev/gombit/issues/607), [#641](https://github.com/gombit-dev/gombit/issues/641), [#643](https://github.com/gombit-dev/gombit/issues/643), [#655](https://github.com/gombit-dev/gombit/issues/655))

  Go's minimal version selection moves an app's build to them with the
  framework upgrade. The framework's OpenAPI document and contract
  checks are unchanged by them (the contract drift gates pass).

- The framework requires OpenTelemetry for Go v1.47.0 (`go.opentelemetry.io/otel`, `/sdk`, `/trace`) and newer `golang.org/x` modules: `crypto` v0.58.0, `mod` v0.42.0, `net` v0.62.0, `sys` v0.50.0, `term` v0.47.0 and `tools` v0.52.0. (`otel-and-golang-x-updates`, dependency, [#572](https://github.com/gombit-dev/gombit/issues/572), [#573](https://github.com/gombit-dev/gombit/issues/573), [#621](https://github.com/gombit-dev/gombit/issues/621), [#622](https://github.com/gombit-dev/gombit/issues/622), [#624](https://github.com/gombit-dev/gombit/issues/624), [#642](https://github.com/gombit-dev/gombit/issues/642), [#656](https://github.com/gombit-dev/gombit/issues/656))

  Go's minimal version selection moves an app's build to them with the
  framework upgrade.

## v0.8.0

### Manual: action required

- **Breaking.** Every write refuses a float that is not finite (`+Inf`, `-Inf`, `NaN`), or beyond a `float32` field's range, with a 422 on that field. (`floats-must-be-finite`, behavior, [#449](https://github.com/gombit-dev/gombit/issues/449))

  It was stored on PostgreSQL and SQLite (and a 500 on MySQL). Code
  that stored a non-finite float on purpose in a column it never
  returns as JSON now gets a `*database.ValidationError`: store NULL
  (a pointer or `sql.NullFloat64`) instead. A row that already stores
  one keeps working for partial updates of other columns and for an
  admin edit that leaves the column alone, but a generic `Save` of it
  is a 422 on that field until the column is set to a finite value or
  NULL (docs/database.md § Floats).

- **Breaking.** `upgrade` is a framework command, and a reserved management-command name. (`reserved-upgrade-command`, cli, [#341](https://github.com/gombit-dev/gombit/issues/341))

  An app that registers its own `upgrade` command loses it: the
  framework's is added first, and Cobra resolves to it. Rename the
  app's command (and its `internal/<pkg>/commands.go` registration).

- **Breaking.** `gombit contract app` refuses a framework replaced by a fork, and a `go.mod` the go command refuses. (`contract-app-fork-unresolved`, cli, [#341](https://github.com/gombit-dev/gombit/issues/341))

  A `replace` of `github.com/gombit-dev/gombit` by another module used
  to report the fork's version as the framework's; it is now
  unresolved, like a local path. A `go.mod` requiring the framework
  twice, or replacing it twice with different targets, is an error.
  The replace that counts is the one the go command applies to the
  required version (an exact-version replace over an every-version
  one; a replace of another version does not apply), so a go.mod
  carrying several replaces can report a different version, or
  resolve where it used to fail. Build the contract against a
  framework release.

- **Breaking.** Every write refuses text a column cannot store the same way on every driver (a NUL byte, invalid UTF-8, more than the column holds), with a 422 on that field. (`text-storable-on-every-driver`, behavior, [#444](https://github.com/gombit-dev/gombit/issues/444))

  It was a 500 on PostgreSQL or MySQL and stored on SQLite. A
  `size:n` / `varchar(n)` column holds n characters, a `text` column
  65,535 bytes (MySQL's `TEXT`), and an unsized primary-key, indexed,
  unique or defaulted string 191 characters (MySQL's `varchar(191)`),
  now on every driver: PostgreSQL and SQLite stored more. A row that
  already stores such text stays editable through the admin, its form
  included, and partial updates (`database.ScopeEdit` with
  `database.StoredValues` judges only what an edit changes); a generic
  `Save` of it is a 422 on that field until the value is shortened or
  cleaned (docs/database.md § Text).

- **Breaking.** `database.Search` takes a context and returns an error, like `FilterEq`: a search term with a NUL byte or invalid UTF-8 is a 422. (`database-search-takes-context`, api, [#444](https://github.com/gombit-dev/gombit/issues/444))

  Code calling `database.Search(q, columns, term)` no longer builds:
  call `database.Search(ctx, q, columns, term)` and return its error.
  Run `gombit generate` to update an app's generated `handler.gen.go`,
  which also answers a `get` of an id over `MaxInt64` with a 404.

- A scaffolded `internal/product/handler.go` answers an id over `MaxInt64` with a 404; an app scaffolded before answers a 500 on PostgreSQL. (`scaffolded-get-id-over-maxint64`, scaffold, [#444](https://github.com/gombit-dev/gombit/issues/444))

  The handler is app-owned, so `gombit generate` does not update it. In
  its `get`, parse the id with `strconv.ParseUint(input.ID, 10, 63)`
  instead of `64`: PostgreSQL's bigint cannot bind a larger id, and no
  row holds one. Apply the same to any hand-written handler that
  parses a uint id.

- **Breaking.** With auth enabled, an app that registers the session routes, the `auth-*` session operation IDs or the `AuthSession` / `AuthRevokeResult` schema names fails at startup: the framework registers them. (`auth-session-names-reserved`, api, [#335](https://github.com/gombit-dev/gombit/issues/335))

  With `GOMBIT_JWT_SECRET` set, registering a route at `GET` or
  `DELETE {prefix}/auth/sessions` or `DELETE {prefix}/auth/sessions/{id}`
  (through Huma or the raw Gin router), an operation
  `auth-list-sessions`, `auth-revoke-session` or `auth-revoke-sessions`,
  or a type Huma names `AuthSession`, `DataListAuthSession`,
  `AuthRevokeResult` or `DataAuthRevokeResult` now panics when the app
  starts. Drop the app's own session routes, which the framework's
  replace, or rename them. A resource named `Session`
  (`gombit make resource Session`) does not collide.

- **Breaking.** With auth enabled, a `GOMBIT_JWT_REFRESH_TTL` shorter than `GOMBIT_JWT_ACCESS_TTL` fails config validation, so the app does not start. (`refresh-ttl-at-least-access-ttl`, config, [#335](https://github.com/gombit-dev/gombit/issues/335))

  - Configuration: `GOMBIT_JWT_REFRESH_TTL`: some values are now refused.
  - Configuration: `GOMBIT_JWT_ACCESS_TTL`: some values are now refused.

  The refresh token's lifetime is the session's, and an access token
  must not outlive its session: it would stop authenticating when the
  session ends while its `exp`, `expires_in` and access cookie still
  promised more. Config validation (`config.Load` / `Validate`) and
  `auth.NewService` refuse that pair; equal TTLs are fine. Raise
  `GOMBIT_JWT_REFRESH_TTL` to at least `GOMBIT_JWT_ACCESS_TTL`, or
  lower `GOMBIT_JWT_ACCESS_TTL`. An access token also ends with its
  session: it stops authenticating when the session expires, not only
  when it is revoked, so a token issued before the upgrade under the
  old TTLs stops at its session's expiry, before its `exp`.

### Automatic: applied by the upgrade tooling

- `gombit new` records the app's upgrade baseline in a `gombit:` block of `gombit.yaml`. (`record-upgrade-baseline`, scaffold, action `record-baseline`, [#341](https://github.com/gombit-dev/gombit/issues/341))

  An app generated before records none, and is detected as scaffold
  version 0. `gombit upgrade baseline --write` records it.

### Informational

- `config.Load` reads a `.env` file whole: a line longer than 64 KiB no longer silently stops it, so the assignments after one now apply. (`dotenv-long-lines`, config)

  Before, the first line over 64 KiB ended the read without an
  error, and every variable after it kept its process-environment
  or default value. If a `.env` has such a line, check the values
  set after it.

- An admin relation field on a string key stores the string sent, byte for byte; a JSON number for it is a 422. (`admin-relation-string-keys`, behavior, [#452](https://github.com/gombit-dev/gombit/issues/452))

  A numeric-looking key (`"123"`, `"007"`) was stored corrupted. A
  client that sends a string key as a JSON number now gets a 422 on the
  field, as for any string field: send it as a string. A uuid key must
  be the canonical form, as a `uuid` field (no braces, with hyphens).
  An integer key still accepts a number or its digits as a string.

- An admin PATCH writes only the columns it (or a model hook) changed, never associations, and answers 404 for a row deleted meanwhile. (`admin-patch-writes-changes-only`, behavior, [#450](https://github.com/gombit-dev/gombit/issues/450))

  It used to save the whole loaded row: a concurrent change to another
  column was reverted, a deleted row came back, and `has_many`
  children were written back. `database.ScopeEdit` now narrows any
  `Select("*")` update of the scoped row the same way.

- On Windows, `gombit make resource` replaces files with a POSIX-semantics rename, so a file open with delete sharing no longer blocks it. (`make-resource-windows-posix-rename`, cli, [#341](https://github.com/gombit-dev/gombit/issues/341))

  On a volume that refuses that rename (FAT or exFAT, a network share
  or mapped drive, a `\\wsl$` path, or Windows before 10 1709) it keeps
  its previous plain rename and its rollback.

- `database.KeepStoredZeros` is deprecated: use `database.ScopeEdit` with `database.StoredValues`. (`keep-stored-zeros-deprecated`, api, [#444](https://github.com/gombit-dev/gombit/issues/444))

  `ScopeEdit` judges an edit of a loaded row on what it changes,
  compared after the model's hooks, for the text check as well as
  stored zero instants. `KeepStoredZeros` keeps working.

- `MapPersistError` and `MapLoadError` answer a database data exception (a value too long or out of range for its column) with a 422 instead of a 500. (`data-exceptions-are-422`, behavior, [#444](https://github.com/gombit-dev/gombit/issues/444))

  PostgreSQL 22001, 22003, 22007, 22008, 22021, 22P05 and MySQL 1264,
  1265, 1292, 1366, 1406 (`database.IsDataException`). A uint list
  filter over `MaxInt64` is a 422 too.

- Session management in both auth modes: `GET {prefix}/auth/sessions` lists the user's active sessions; `DELETE {prefix}/auth/sessions/{id}` and `DELETE {prefix}/auth/sessions?scope=others|all` revoke them. (`auth-session-management`, api, [#335](https://github.com/gombit-dev/gombit/issues/335))

  `auth.Service` gains `ListSessions` (returning `[]auth.AuthSession`),
  `RevokeSession`, `RevokeAllSessions` and `ErrSessionNotFound`. Cookie
  mode clears the session cookies when a request ends its own session
  (docs/auth.md § Sessions).

- A refresh token revoked by logout or session revocation is a 401 that no longer revokes the user's other sessions; only an already-rotated token counts as reuse. (`refresh-reuse-only-rotated-tokens`, security, [#335](https://github.com/gombit-dev/gombit/issues/335))

- `POST /auth/refresh` answers 500, not 401, when the database fails while the rotation locks the user's row (a deadlock, a lock timeout, a lost connection). (`refresh-lock-failure-is-500`, behavior, [#335](https://github.com/gombit-dev/gombit/issues/335))

  Only a user that no longer exists is a 401 there, so a client can
  retry instead of treating the failure as a dead credential.

- Refresh-token rotation and the session revocations lock the user's row for their transaction (`FOR NO KEY UPDATE` on PostgreSQL, `FOR UPDATE` on MySQL), so they run one at a time per user. (`auth-user-row-lock`, behavior, [#335](https://github.com/gombit-dev/gombit/issues/335))

  Application code that holds a lock on a user's row in a long
  transaction now delays that user's refreshes and revocations. Code
  that also writes a user's refresh tokens should lock the user's row
  first, as the framework does.

- The refresh-token reuse cascade takes the user's row lock, like rotation, so it also revokes the token a concurrent rotation of another of the user's sessions issues. (`refresh-reuse-cascade-takes-user-lock`, security, [#335](https://github.com/gombit-dev/gombit/issues/335))

  On PostgreSQL that token could survive the cascade.

- A new app's placeholder `schema.ts` includes the session operations; an existing app's generated client gets them from `gombit client generate`. (`client-schema-session-operations`, client, [#335](https://github.com/gombit-dev/gombit/issues/335))

- The framework requires newer AWS SDK for Go v2 modules (the S3 storage driver): `github.com/aws/aws-sdk-go-v2` v1.47.3, `github.com/aws/aws-sdk-go-v2/service/s3` v1.114.0 and `github.com/aws/smithy-go` v1.28.5. (`aws-sdk-updates`, dependency, [#570](https://github.com/gombit-dev/gombit/issues/570), [#590](https://github.com/gombit-dev/gombit/issues/590))

  Go's minimal version selection moves an app's build to them with the
  framework upgrade.

## v0.7.1

### Manual: action required

- **Breaking.** A decimal is never stored changed: a value that does not fit its column's `decimal(p,s)` (or, on SQLite, has more than 15 digits) is a 422 instead of being rounded. (`decimals-never-changed-on-write`, behavior, [#440](https://github.com/gombit-dev/gombit/issues/440))

  A decimal field whose column type is neither decimal nor text
  (`type:real`, `type:double precision`, `type:money`, `type:bigint`)
  now fails every write: declare it `decimal(p,s)`. A string written to
  a text decimal column must be the canonical spelling (`"1.5"`, not
  `"1.50"`). The generated create handler now responds with the stored
  row: run `gombit generate` to pick that up in an existing app.

- **Breaking.** Every write refuses a timestamp or date no supported driver can store and return (outside 1000..9999), with a 422 on that field. (`timestamps-in-storable-range`, behavior, [#443](https://github.com/gombit-dev/gombit/issues/443))

  That includes a zero `time.Time` a write sets (a non-pointer field
  left unset on create, a zero in a map or `Update`): it was stored on
  SQLite and PostgreSQL and was a 500 on MySQL. Use a pointer for an
  optional time. Rows that already store the zero instant stay editable
  through `Update`, a partial `Updates` and the admin; a generic `Save`
  of one is a 422 until the column is cleaned up (docs/database.md).

### Informational

- Unknown paths and recovered panics answer with the D10 error envelope (`not_found` 404, `internal` 500). (`d10-not-found-and-panics`, behavior, [#438](https://github.com/gombit-dev/gombit/issues/438))

  A 404 used to be Gin's plain-text body (or empty under an embedded
  frontend) and a panic an empty 500. A client matching those bodies
  sees JSON now; the documented error contract was already D10, so
  this is not marked breaking.

- A response that cannot be encoded as JSON is a D10 500 instead of a 200 with a plain-text body. (`unencodable-response-500`, behavior, [#442](https://github.com/gombit-dev/gombit/issues/442))

- The in-memory cache's `Increment` refuses to overflow, and a stored `nil`, as Redis does. (`memory-cache-increment-overflow`, behavior, [#437](https://github.com/gombit-dev/gombit/issues/437))

- `cache.WithJanitor` with a zero or negative interval means no janitor, instead of crashing the process. (`cache-janitor-non-positive`, behavior, [#436](https://github.com/gombit-dev/gombit/issues/436))

- Database logging goes through the app's logger, at its level and sink, and never carries parameter values. (`database-logging-through-app-logger`, security, [#439](https://github.com/gombit-dev/gombit/issues/439))

  GORM's default logger wrote to stdout in its own format and inlined
  parameter values into failed statements (a password hash, an
  email). Statements and 4xx failures now log at `debug`, slow
  statements at `warn`, other failures at `error`. A GORM logger the
  app sets on its database is kept.

- A list page so far out that its offset overflows is empty, instead of returning the first page's rows. (`page-offset-saturates`, behavior, [#441](https://github.com/gombit-dev/gombit/issues/441))

## v0.7.0

### Manual: action required

- **Breaking.** `admin.Register` refuses a model whose primary key spans several columns. (`admin-composite-primary-keys`, api, [#453](https://github.com/gombit-dev/gombit/issues/453))

  Such a model used to register, and the admin addressed its rows by
  the first key column alone. Startup now fails with `admin: <Model>
  has a composite primary key, which is not supported`. Give the
  model a single-column primary key, or keep it out of the admin
  registry.

- `OnStop` hooks get their own shutdown-timeout budget, so a full shutdown can take longer. (`stop-hook-shutdown-budget`, behavior, [#431](https://github.com/gombit-dev/gombit/issues/431))

  A shutdown can now take the drain delay plus up to twice the
  shutdown timeout (`framework.WithShutdownTimeout`, 10s by default).
  Check that the orchestrator's termination grace period (Kubernetes
  `terminationGracePeriodSeconds`, ECS `stopTimeout`) still covers
  it.

- **Breaking.** A `framework.App` runs once: every return from `Run`, `RunContext` or `RunWorker` runs the stop hooks and closes what the app opened. (`app-runs-once`, api, [#435](https://github.com/gombit-dev/gombit/issues/435))

  That includes the returns before serving (a listener that cannot
  bind, refused worker options). Code that retried `RunContext` with
  the same `*App` after such an error now runs against a closed cache
  and job dispatcher: build a new `App` (`framework.New`) to retry.

- **Breaking.** Production refuses `GOMBIT_HTTP_TRUSTED_PROXIES` values that trust every peer: a zero-length prefix in any spelling, or ranges that together cover all addresses. (`trusted-proxies-trust-all`, security, [#500](https://github.com/gombit-dev/gombit/issues/500))

  - Configuration: `GOMBIT_HTTP_TRUSTED_PROXIES`: some values are now refused in production.

  `10.0.0.0/0`, `::0/0` or `0.0.0.0/1,128.0.0.0/1` used to start;
  `Config.Validate` now refuses them in production, since trusting
  every peer lets any client spoof its forwarded IP. List only the
  addresses of the proxies you control.

### Informational

- `framework.SanitizeHTML` keeps text after a stray `<` when the value also has a real tag. (`sanitize-html-stray-angle-bracket`, security, [#433](https://github.com/gombit-dev/gombit/issues/433))

  That tail comes back as `SanitizeHTML` returns a value with no
  complete tag: raw, undecoded input. It is no safer than that case;
  escape on output as before.

- The admin and embedded SPA pages' Content-Security-Policy allows the object store's origin for images and requests. (`admin-csp-allows-storage-origin`, security, [#330](https://github.com/gombit-dev/gombit/issues/330))

  With a remote store (an S3 bucket, a CDN), its origin joins the
  policy's `img-src` and `connect-src`, so file previews and direct
  uploads work. Review it if the store's origin is shared with
  content you do not control.

- With `GOMBIT_HTTP_REQUEST_TIMEOUT` set, the 504 a timed-out handler writes reaches the client; `WriteTimeout` is the request timeout plus 5s. (`request-timeout-response-reaches-client`, behavior, [#430](https://github.com/gombit-dev/gombit/issues/430))

- Requests whose handler panics are counted in `gombit_http_requests_total` (as 500, or the status already sent). (`panicking-requests-in-metrics`, behavior, [#432](https://github.com/gombit-dev/gombit/issues/432))

- Every HTML document of an embedded frontend gets the SPA browser security policy, not only the root `index.html`. (`embedded-html-browser-policy`, security, [#434](https://github.com/gombit-dev/gombit/issues/434))

- A job whose worker died mid-attempt is no longer redelivered past `MaxAttempts`: it moves to the failed jobs as exhausted. (`jobs-crash-redelivery-max-attempts`, behavior, [#494](https://github.com/gombit-dev/gombit/issues/494))

  An attempt interrupted by `Release` or worker shutdown may still run
  once more past `MaxAttempts`, as before.

- `gombit jobs retry --all` retries each failed job at most once per invocation. (`jobs-retry-all-once`, cli, [#493](https://github.com/gombit-dev/gombit/issues/493))

  A job that fails again while the command runs is left for the next
  invocation, instead of being retried until the command times out.

- The framework requires newer database drivers: `github.com/go-sql-driver/mysql` v1.10.1 and `github.com/mattn/go-sqlite3` v1.14.52. (`database-driver-updates`, dependency, [#536](https://github.com/gombit-dev/gombit/issues/536), [#540](https://github.com/gombit-dev/gombit/issues/540))

  Go's minimal version selection moves an app's build to them with the
  framework upgrade. The framework also newly requires the AWS SDK
  for Go v2 (the S3 storage driver) and `golang.org/x/sys` directly.

- Object storage (`app.Storage()`, `GOMBIT_STORAGE_*`) and storage-backed `file` / `image` model fields. (`object-storage`, schema, [#279](https://github.com/gombit-dev/gombit/issues/279), [#323](https://github.com/gombit-dev/gombit/issues/323), [#324](https://github.com/gombit-dev/gombit/issues/324), [#325](https://github.com/gombit-dev/gombit/issues/325), [#326](https://github.com/gombit-dev/gombit/issues/326), [#327](https://github.com/gombit-dev/gombit/issues/327), [#328](https://github.com/gombit-dev/gombit/issues/328), [#329](https://github.com/gombit-dev/gombit/issues/329), [#530](https://github.com/gombit-dev/gombit/issues/530))

  - Framework schema: `storage/claims.Claim` (`storage_claims`): added.

  File fields record ownership in a framework table, `storage_claims`,
  which new apps' migrations create. An existing app that adopts file
  fields adds the table to its migrations (`claims.Models()`; see
  docs/storage.md, "Setup").

## v0.6.1

The first release the compatibility manifest covers: upgrades are
described from it. For its own changes, and earlier releases, see the
[changelog](https://github.com/gombit-dev/gombit/blob/main/CHANGELOG.md).
