# Admin (ADMIN-1 through ADMIN-3)

Gombit's Django-style admin is a **runtime generic admin** over an explicit
model registry, a Huma introspection + data-plane API, and a
framework-owned React SPA under `/admin/`
([ADR-013](adr/013-runtime-generic-admin.md)). Feature packages call
`admin.Register` only — there is **zero** per-model frontend code.

| Issue | What it ships |
| --- | --- |
| ADMIN-0 (#33) | ADR-013. Done. |
| ADMIN-1 (#34) | `admin.Register` + `GET /api/v1/admin/meta` + generic `/api/v1/admin/resources/{slug}` |
| ADMIN-2 (#35) | Framework-owned SPA under `/admin/` |
| ADMIN-3 (#36) | Session-gated direct/group permissions with a superuser bypass |

## When routes mount

`framework.New` mounts admin Huma routes **and** the `/admin/` SPA **only**
when cookie session auth is on (`cfg.Auth.Mode == cookie` /
`AuthModeCookie`) and a database is attached. JWT-only apps do not get
`/api/v1/admin/…` or `/admin/` (they 404; the SPA paths are absent from
OpenAPI). Dual Bearer-API + cookie-admin in one process is not introduced
here.

Session is required for the API. Regular users receive permission keys
directly or through `auth.Group`; `auth.User.IsSuperuser` bypasses every
permission check (`gombit createsuperuser`). `/auth/register` never sets
that flag. The SPA itself is public HTML (anonymous `GET /admin/` returns
the shell and redirects to `/admin/login`).

| Caller | Admin API result |
| --- | --- |
| Anonymous | D10 `authentication` (401) |
| Authenticated without a required permission | D10 `authorization` (403) |
| Superuser, enabled action | Allowed without a permission row |
| Any authenticated user, disabled action | D10 `authorization` (403) |
| Any authenticated user, unknown slug or id | D10 `not_found` (404) |

`GET /admin/meta` returns only models for which the user has the registered
view key. A regular user with no visible model receives 403, preventing
catalog probing. Each model includes current-user `can.view/create/update/delete`;
each value requires both the permission grant and an enabled action.

Seed a group after the application has migrated the auth models:

```go
permission, _ := auth.EnsurePermission(ctx, db, "admin.widgets.view", "View widgets")
viewers, _ := auth.EnsureGroup(ctx, db, "viewers")
_ = auth.GrantPermissionToGroup(ctx, db, &viewers, &permission)
_ = auth.AddUserToGroup(ctx, db, &user, &viewers)
```

Generated applications include every framework model (the auth models,
`auth.User`, `auth.Group` and `auth.Permission` among them, and
`claims.Claim`) in their complete `AutoMigrate`/Atlas desired-schema list. Production `gombit createsuperuser` still does not run
`AutoMigrate`; migrate the application before invoking it.

CSRF on POST/PATCH/DELETE is the existing M5-3 global middleware
(`X-CSRF-Token`). See [auth-cookie.md](auth-cookie.md).

## Admin SPA (`/admin/`)

The UI lives in `internal/adminui` and is versioned with the Gombit module.
`framework.New` embeds the production `dist/` (`//go:embed all:dist`) and
registers explicit Gin GET/HEAD routes for `/admin` and `/admin/*filepath`
so they win over Huma and over an application `WithEmbeddedFrontend`
NoRoute. Those routes stay **out of OpenAPI**. If `dist/` has no
`index.html`, the SPA is not mounted (same placeholder rule as M5-5).

Open http://127.0.0.1:8082/admin/ after `go run ./examples/admin` (cookie
mode + seeded superuser). Screens are driven only by:

- `GET /api/v1/admin/meta` and `GET /api/v1/admin/meta/{slug}`
- `GET/POST /api/v1/admin/resources/{slug}` and
  `GET/PATCH/DELETE /api/v1/admin/resources/{slug}/{id}`
- cookie auth: `GET /api/v1/auth/csrf`, `POST /api/v1/auth/login`,
  `POST /api/v1/auth/logout`, `GET /api/v1/me`

Anonymous `/admin` redirects to `/admin/login`. After login the catalog
lists authorized `data.models` (a superuser can receive an empty catalog
when nothing is registered; models with `actions.list === false` are shown
but not linked). List/detail/create/edit/delete honor both `actions.*` and
the current user's `can.*`. Switching models remounts the list route
(`key={slug}`) so page, search, ordering, and filters start empty.
Create and edit remount on slug/id (`key={`${slug}-${id || "new"}`}`) so
overlapping field names do not leak onto the next model or row. Edit
requires a GET of the current row (`actions.detail` + `can.view`); if
detail is disabled, the edit screen is hidden rather than PATCHing empty
boolean defaults (`false`) over stored `true` values.
Field widgets cover the closed field types; `belongs_to` and `one_to_one` are a
single-select picker (storing the foreign key); `has_many` is a read-only list of the related
children; `many_to_many` is a
multi-select. The relation pickers are searchable Autocompletes backed by the
related model's list endpoint, showing its label field. When the related model
supports search, typing issues a debounced server-side `search` (surfacing rows
beyond the first page) and the local filter is off; otherwise it filters the
loaded page client-side. A model registered without a `Search` defaults it to
its text columns (an explicit empty `Search` opts out), so pickers search out of
the box.
`datetime-local` values are converted to RFC3339 before POST/PATCH. The edit
form PATCHes only the fields the operator changed (compared with the values
it loaded): an untouched field is not written back through the form, which
shows a datetime to the minute and reads an integer past 2^53 rounded. An
integer typed past 2^53 is sent as a string, which the server reads exactly.
A `json` field shows and takes the document's JSON text, so a string document
has its quotes (`"42"` is a string, `42` a number). The API stores a string for
a `json.RawMessage`, or another JSON type stored as bytes such as
`gorm.io/datatypes.JSON`, as a string too: it does not parse JSON text inside
one. A `[]byte` field is read and written as a base64 string.
Empty optional (non-boolean) inputs — string, text, date, datetime, json,
number, relation — are sent as JSON `null` (on an edit, a field changed to
empty), so a partial PATCH can clear them. On create, booleans and numeric `0` are always included; an edit sends
the fields it changed, plus the model's optimistic-lock `version` (meta
`version`) as loaded, so a concurrent edit is a 409.
401 (including session expiry on list/detail/edit) returns to login;
catalog 403 shows a forbidden page; other catalog errors show the D10
message. Silent `POST /auth/refresh` after a 401 **awaits** CSRF bootstrap
so a reload with an expired access cookie does not send refresh without
`X-CSRF-Token` and drop a still-valid refresh cookie.

The SPA does **not** bake `/api/v1` at Vite build time. Gin injects
`config.API.Prefix` when serving `index.html` (placeholder
`__GOMBIT_API_PREFIX__`) and `GET /admin/config.json`. The client
prefixes `/auth/*` and `/admin/*` with that value (default `/api/v1`).
Resource IDs (and slugs) are `encodeURIComponent`'d as a single path
segment so a string PK such as `foo/bar` or `../widgets/1` is not split
or normalized by `new URL()`.

The SPA may use MUI internally. That is **not** a C4 violation: `--ui mui`
remains the generated **application** preset. `gombit new` trees do not
gain `@mui` from this package. `gombit make resource` does not grow
`--admin`. Cookie-mode `gombit dev` prints the Admin SPA URL and Vite
proxies `/admin` to the Go origin so `http://127.0.0.1:5173/admin/` reaches
the framework admin instead of the generated application SPA.

Rebuild: see [`internal/adminui/README.md`](../internal/adminui/README.md).
Commit `dist/` with source changes so consumers `go get` a working embed.

## Registration

Feature packages register models explicitly — typically from
`internal/<feature>/admin.go` or `routes.go`. The framework never walks
GORM models, AutoMigrate lists, or packages.

```go
func RegisterAdmin(app *framework.App) error {
    return admin.Register(app, Product{}, admin.Options{
        Slug:     "products",
        Singular: "Product",
        Plural:   "Products",
        Fields: []admin.Field{
            {Name: "id", Type: admin.TypeInteger, ReadOnly: true},
            {Name: "name", Type: admin.TypeString, Required: true},
            {
                Name: "category_id",
                Type: admin.TypeRelation,
                Related: &admin.Relation{
                    Slug:       "categories",
                    Kind:       admin.RelBelongsTo,
                    LabelField: "name",
                },
            },
        },
        List:     []string{"name", "category_id"},
        Search:   []string{"name"},
        Filter:   []string{"category_id"},
        Ordering: []string{"name", "created_at"},
        Actions: admin.Actions{
            List: true, Detail: true, Create: true, Update: true, Delete: true,
        },
        Permissions: admin.Permissions{
            View:   "admin.products.view",
            Create: "admin.products.create",
            Update: "admin.products.update",
            Delete: "admin.products.delete",
        },
    })
}
```

`Options` is the source of truth. Missing or duplicate `Slug` is an error at
`Register`. After `Register` returns, handlers read stored values plus a
constructor for `T` (`Register[T any]`). They do **not** reflect over
arbitrary Go types.

### Fields, PK, and names

- **`Field.Name`** is the JSON object key in meta and in data-plane rows.
  For v1, `Name` is also the GORM/SQL column unless `Field.Column` is set
  (use that when the Go exported name or GORM column differs). A set
  `Column` alone picks the model field the admin reads and writes, and `Name`
  is then only the JSON key; a `Column` the model does not have is a
  registration error.
- **Constraints** — `minimum`, `maximum`, `max_length`, `pattern`, `default`,
  `format`, and `choices` — appear in meta when set, and admin writes enforce
  them. A field the registrar leaves empty copies them from the model:
  `minimum`, `maximum`, `max_length`, `pattern`, and `default` from its
  `validate` tag, `choices` (each enum's stored value and label) from that tag's
  `enum=` and `label=` keys, and `format` from the separate `format` struct tag
  (`format:"email"`), not from `validate`.
- **`Options.PK`** is the JSON/field name of the primary key. Empty means
  derive the GORM primary key **at Register** and store it. The PK field
  must appear in `Fields`. An auto-increment primary key is read-only.
  A manual primary key is required on create and cannot be changed on
  update. A model whose primary key spans several columns is refused at
  `Register` (`admin: T has a composite primary key, which is not
  supported`), the same shape `gombit make resource` rejects: the admin
  addresses a row by one column, so the other key columns would not be
  part of the URL. Naming one of them in `PK` does not lift the
  restriction. Give an admin-managed model a single-column primary key.
  A string key must also be a value the admin can address in one path
  segment: a key containing `/`, or a key that is `.` or `..`, is refused
  on create with a 422 on the key field. A `/` splits the `{id}` segment,
  and a URL parser removes a dot segment before the request is sent, so
  neither value could ever name the row. The rule judges the key the row
  would be created with, including one from a field default or a model
  hook: a hook runs inside the create, so its key is checked after the
  INSERT and the row is rolled back. Rows written outside the admin (app
  code, a seed, a migration) are not checked — such a row stays
  unaddressable in the admin until someone renames or deletes it there —
  and an update cannot change a key.

- The admin keeps integer primary keys and relation IDs outside JavaScript's
  safe integer range exact when building record links and submitting selections.
  The data-plane API retains its existing JSON representation.
- **Empty `Fields`** derives a default from the struct once, inside
  `Register`, via `admin.FieldsFrom(T)`. That helper may use `reflect`
  **only at registration time**. Do not call it from request handlers.
  The derived list uses the same `gombit` policy as the generated API:
  `gombit:"-"` is omitted, a response-only or `server` column is
  read-only, and `gombit:"write"` is accepted on create but left out of
  row JSON. A NOT NULL `server` column that the create body did not set
  fails create instead of being stored as the zero value, including
  `server` and `-,server`, which stay out of the field list. That check
  runs only when `Fields` were derived. An explicit `Fields` list is the
  handler's list, so Register does not reject a NOT NULL `gombit:"read"`
  tag the caller did not ask to derive, and a column that list makes
  writable is stored when the body sets it. The admin create form reports
  a field error for any name that is not a mounted input. A write-only
  boolean starts unchanged and can be set to true or false; only the
  unchanged state is omitted. When the model declares that policy and
  `Filter`, `Ordering`, or `Search` were left unset, those lists follow
  the tag (`filterable`, `sortable`, `searchable`) rather than every
  text column.
- **`created_at` / `updated_at`** are implicit GORM timestamp columns.
  They may appear in `List` and `Ordering` even when omitted from
  `Fields`. When the model has those columns, list and detail row JSON
  include the values. Search and filter still require an explicit field.
  If the model has no such GORM column, `Register` errors.
- Zero `Actions` defaults to all enabled. Empty `Permissions` default to
  `admin.{slug}.{view,create,update,delete}`. Admin handlers enforce the
  stored keys, including custom keys, and echo them in meta.

Closed field types: `string`, `text`, `integer`, `float`, `decimal`,
`boolean`, `datetime`, `date`, `time`, `duration`, `uuid`, `json`, `file`, `image`, `relation`. These strings are
the admin projection of the shared vocabulary in [fields.md](fields.md).

An integer value must fit the model field's Go type, and the int64 range
(the column is a signed bigint on PostgreSQL and SQLite): 300 for an `int8`,
-5 for a `uint`, or 2^63 for a `uint64` is a 422 on that field, never a
wrapped value, whatever admin type the field is declared as. A JSON number is
decoded as a float64, which keeps integers exactly only within ±(2^53 - 1),
so a larger integer is sent as a string (`"9007199254740993"`), which is read
exactly; as a JSON number it is a 422, unless it is the row's stored value
rounded the same way, which is the bundled admin UI sending a field back
unchanged (it sends integers as JSON numbers): the stored value is kept. The
UI cannot set such an integer to another value; send it as a string through
the API. The admin stores integers within int64, so a `uint64` above
9223372036854775807 is a 422 too.

### File and image fields

A `types.File` or `types.Image` column (see
[fields.md § Storage-backed fields](fields.md#storage-backed-fields)) is a
`file` or `image` field. Its upload policy comes from the model's `storage`
tag. Without a `prefix`, the field owns `<table>/<column>/`. Meta carries the
policy as hints: `accept` (media types) and `max_bytes`.

- **Rows** carry a file object: `key`, `filename`, `size`, `content_type`,
  and `url`, which is signed for 15 minutes unless the file is public.
  `missing` is `true` when the store no longer has the file. Lists resolve
  files a few rows at a time.
- **Uploads:** `POST /api/v1/admin/resources/{slug}/uploads/{field}` with
  `{size, content_type, filename}` grants one direct upload
  ([storage.md § Direct uploads](storage.md#direct-uploads)). The grant needs
  the model's create or update permission, and the declared size and type
  must fit the policy. The grant claims the key as a staged upload (see
  [storage.md § Cleanup](storage.md#cleanup)): the SPA sends the bytes to
  `_staging/<key>` with the grant, then puts the key in the form, and the
  write's check promotes the staged object to the key. The app needs the
  `storage_claims` table (apps made by `gombit new` migrate it).
- **Writes** take the key, or the row's file object (sending it back keeps
  the file), or `null` to remove it. A blank key (`""`, or a file object
  whose `key` is `""`) is `null` too, so a required file field refuses it, on
  create and on update. A malformed file object (no `key`, or a null or
  non-string one) is a field error, never a removal. A changed key is accepted only if it is:
  - an upload that passes the policy by its bytes (a refused file is
    deleted, unless a record holds it);
  - under the field's prefix;
  - granted for this field: the admin's grants are claimed for
    `admin:<slug>.<field>`, so another field's grant (even under the same
    prefix) is refused ("is not an upload for this field");
  - still live: held by no other record, and not expired, swept, or
    discarded by a failed save ("has expired or was discarded; choose the
    file again").

  Anything else is a field error: 422 with `fields.<name>`.
- **Concurrent writers:** an update or a delete is fenced on the file keys
  it loaded, empty ones included. If another writer attached, replaced or
  removed a file of the row meanwhile, it matches no row: a 409, nothing
  written, and its new uploads are discarded. After any failed save (a field
  error raised inside the write discards them too), the SPA drops the files
  uploaded for it from the form and asks for them again. An update writes a
  file column only when it changes its key; an unchanged one is left out of
  the write.
- **Fields and storage:** an explicit `Options.Fields` entry for a file or
  image column must be declared as the column's own kind (`image` for a
  `types.Image` column, `file` for a `types.File` one): another type would
  write keys past the upload protocol, and the other kind would change the
  policy (a `file` field accepts any type), so registration refuses it.
  File fields need the host's object storage; a host without it cannot
  register them.
- **Unmapped file columns:** a file column the admin does not map, because
  it is hidden (`gombit:"server"`, `gombit:"-"`) or left out of explicit
  `Fields`, cannot be written at all. Delete is then off, and create too
  when the column is required (it would store an empty key). Asking for
  either is a registration error. Updates leave the column out of their
  write.
- **Cleanup:** a write moves the record's file claims in its own
  transaction (`claims.Update`): new keys are held, and replaced or removed
  ones released. A write that fails (a stale version, say) abandons the new
  uploads and keeps the old files. Once it commits, the released files are
  deleted; a delete releases all of the record's files the same way. A failed
  file delete is retried by the claims sweep, which also removes uploads the
  operator chose but never saved (the widget uploads as soon as a file is
  picked). Run `claims.Sweep(ctx, grace)` periodically; one sweep covers every
  field. A file without a claim (stored before the app adopted claims) is
  never deleted.
- **The SPA:**
  - the list links each file;
  - the detail page and the form preview an image;
  - the form's widget uploads a chosen file at once, and offers Remove for an
    optional field;
  - the server checks a file's type from its contents, and that must match
    the type the browser declares: a file whose contents read as another
    type (a CSV is plain text, a DOCX or XLSX a zip) can be refused after it
    is uploaded, even on a field that accepts any type. The widget's hint
    says so.

  The admin page's Content-Security-Policy allows the store's origin, such as
  an S3 bucket or a CDN, for images and requests, so previews and direct
  uploads work there too.

Relation `kind` is `belongs_to`, `one_to_one`, `has_many`, or `many_to_many`.
**`belongs_to`** and **`one_to_one`** are stored as the foreign key on
create/update. `one_to_one` is the unique foreign key. Auto-derivation
(`FieldsFrom`) renders the FK column as a relation field (target `slug` = the
related table, label = the field name of its `name` column when present) so
the SPA shows a picker instead of a
bare integer, and the picker submits the selected primary key. The value is
coerced as the foreign-key column's Go type: a string key (a country code, a
SKU) is the string sent, byte for byte (`"007"` stays `"007"`; a JSON number
is refused, as for any string field), an integer key accepts a number or its
digits as a string (`"7"`), and a uuid key a uuid in its canonical form, as a
`uuid` field does. A primary key declared as a relation (a shared-key
`one_to_one`) is read the same way in the path. Filters on the field read
the value the same way. **`has_many` is
read-only**: auto-derivation emits it, and when it maps to a real GORM has_many
association the list/detail responses preload it and return the related
children's primary keys (the SPA shows them as read-only chips); a `has_many`
field declared without a matching association is meta-only and reads empty.
Writes to a `has_many` field are rejected, and `Register` rejects `has_many`
(and any field with no SQL column) in Search, Filter, or Ordering.

**`many_to_many`** round-trips as a list of related primary keys (#223): the
list/detail responses read the related ids (the association is preloaded), and
create/update sync the join table to the submitted id list. An empty list
clears the relation; omitting the field on a PATCH leaves it unchanged. Every
submitted id must reference an existing related row — a missing id is a 422, so
you cannot point the join table at a row that does not exist. Auto-derivation
(`FieldsFrom`) emits a `many_to_many` relation field for each association (with
the related table as the default target `slug`) instead of dropping it; register
an explicit `admin.Field` to set the `slug`/`label_field` when they differ. The
framework admin SPA renders it as a multi-select backed by the related model's
list endpoint.

`Register` does not AutoMigrate. The application still owns schema
(Atlas / `AutoMigrate` in examples).

Generated apps are **not** auto-registered. Prefer an explicit
`product.RegisterAdmin` in the app; this repo does not scaffold that call
so JWT goldens stay still.

## HTTP (Huma on `app.API()`, D10)

Paths honor `config.API.Prefix` (default `/api/v1`) and appear in OpenAPI.

| Method | Path | Body |
| --- | --- | --- |
| `GET` | `/api/v1/admin/meta` | `{ "data": { "models": [ ... ] }, "meta"?: { "auth": { "mode": "cookie", "bootstrap": "permissions" } } }` |
| `GET` | `/api/v1/admin/meta/{slug}` | `{ "data": { /* one model */ } }` — 404 `not_found` if unknown |
| `GET` | `/api/v1/admin/resources/{slug}` | list; `meta` is `contract.PageMeta` (`page`, `per_page`, `total`) |
| `POST` | `/api/v1/admin/resources/{slug}` | create writable fields |
| `GET` | `/api/v1/admin/resources/{slug}/{id}` | detail |
| `PATCH` | `/api/v1/admin/resources/{slug}/{id}` | update writable fields |
| `DELETE` | `/api/v1/admin/resources/{slug}/{id}` | `{ "data": { "ok": true } }` |

`data.models` is required on the catalog (empty array when nothing is
registered). Raw `*gin.Engine` is **not** used for these endpoints. It
**is** used for `/admin/` static files and SPA fallback, which must not
appear in OpenAPI.

**Deleting referenced records (referential integrity).** The admin data plane
**hard-deletes** through `database.Delete`
([ADR-019](adr/019-hard-delete-semantics.md)), so the database's own foreign keys enforce
referential integrity in one statement (#220). A model embedding `gorm.Model`
would otherwise be *soft*-deleted — `deleted_at` is set with no physical
`DELETE` — and the database's `ON DELETE RESTRICT`/`NO ACTION` constraints would
never fire, leaving a live child row pointing at a parent the API now reports as
404. A real `DELETE` means:

- `RESTRICT`/`NO ACTION`: deleting a referenced row fails atomically and returns
  `409 conflict` (`resource is still referenced by other records`) — no
  time-of-check/time-of-use race, because the constraint *is* the check.
- `ON DELETE CASCADE` / `SET NULL`: actually execute at the database (children
  removed / child FKs nulled), rather than being silently skipped.

Because the delete is physical, the admin does not keep soft-deleted rows around
(it has never exposed a restore/trash path). This is the framework-owned admin
surface; generated per-resource handlers live in generator-owned `*.gen.go`
files and are customized through hooks, not by editing them
([ADR-016](adr/016-model-first-resource-generation.md)).

List query parameters:

- `page`, `per_page` (default page 1, per_page 20, max 100; same
  `contract.ClampPage` as generated list handlers)
- `search` (OR `LIKE` across `Options.Search`, ASCII case-insensitive on
  every supported driver — SQLite's built-in `LOWER()` folds ASCII only, so
  full Unicode case-folding parity with Django's `icontains` is not
  guaranteed for accented/non-Latin search terms)
- `ordering` (a field from `Options.Ordering`; prefix `-` for DESC). The
  list is ordered by the primary key when it is absent, and ends on the
  primary key, in the requested direction, as the tiebreaker when it is
  present (`?ordering=-created_at` is `created_at DESC, id DESC`, which an
  index on `created_at` serves on MySQL/InnoDB, and one on `(created_at, id)`
  on PostgreSQL), so pages neither repeat nor skip a row
- one query key per `Options.Filter` field: a string filter binds the value as
  sent, whitespace included, without trimming; only an empty value means "not
  supplied" (equality is up to the column's collation, and MySQL's default
  ignores case and accents). Non-string filters continue to trim surrounding
  whitespace

Row JSON is keyed by registered field names, plus implicit `created_at` /
`updated_at` when the GORM model has them and they were omitted from
`Fields`, plus the model's optimistic-lock `version` column when it has one.
The lock version is always on the row, whatever `Fields` or the field's
`WriteOnly` flag says: a lock token is not row data, and a row without it
produces a version-less `PATCH` that cannot be refused as stale. A `version`
column hidden from JSON (`json:"-"`) has no name on the wire; it is left off,
and `meta` advertises no version for that model.
Create/update accept only writable (non-readonly) fields.
`PATCH` is partial: omitted keys are left unchanged. The update writes only
the columns whose value the request, a model hook or a GORM callback
changed from the row as loaded (`database.ScopeEdit`), so another request's
change to a column this one did not touch is kept, and the response is the
row read back after the write (a delete landing in between makes it a 404). It never writes the row's associations: a `has_many` child moved
or deleted meanwhile stays so, and `many_to_many` ids are synced only when the
request sends them. A row deleted since it was loaded is a 404, not inserted
again. (Two edits of the same column still race: the last one wins, except
on a model with a `version` column.) A present JSON `null`
(or `""` for string/text) clears an optional field — pointer dests become
SQL NULL, non-pointer strings become `""`, `time.Time` becomes zero,
`json.RawMessage` / `[]byte` become nil. Required fields with `null` still
422 (`is required`). Unknown keys, readonly keys, and type failures render
D10 `validation_error` with `fields`. JSON object/array values populate
`json.RawMessage`, `[]byte`, and nested structs (`json.Unmarshal` /
`json.Unmarshaler`). UUID strings populate `uuid.UUID`
(`encoding.TextUnmarshaler` / `sql.Scanner`). `FieldsFrom` infers
`uuid.UUID` as `uuid`, not `json`. A `uuid` value for a `uuid.UUID` field (a
key, a field, a belongs_to or many-to-many key), written, filtered or named in
the path, is read as `uuid.Parse` reads it and used in its canonical lower
case, the form `uuid.UUID` stores: `/resources/docs/3F2B8C1A-…`,
`{3f2b8c1a-…}`, `urn:uuid:…` and the unhyphenated form all find the row a
`char(36)` column holds as `3f2b8c1a-…`, on every driver. A Go `string` field
declared `Type: admin.TypeUUID` must be the hyphenated 36-character form and
keeps the spelling sent, written and compared: in a text (`char(36)`) column,
which holds whatever spelling was written, it is found on SQLite and
PostgreSQL by that spelling only (a native PostgreSQL `uuid` column stores
and compares any spelling canonically). A string primary key in path `{id}` binds the value as sent, preserving
leading and trailing whitespace without trimming (`GET/PATCH/DELETE …/%20sku`),
addressing the exact row. Equality is up to the column's collation (MySQL's
default collation ignores case and accents).

The application's public CRUD API stays the feature's own typed Huma
routes. Admin does not replace them.

## Example

[`examples/admin`](../examples/admin) — cookie mode + SQLite +
`admin.Register` of `widget.Widget`, plus the `/admin/` SPA. It seeds a
superuser with `auth.Service.CreateSuperuser` (the same path as
`gombit createsuperuser`) and a `viewers` group with only
`admin.widgets.view`. Curl for meta and one CRUD cycle is in that README.

## Out of scope

- Full users/groups management screens in the admin SPA
- `--admin` generator / golden template changes / copying the SPA into
  generated `frontend/`
- M6 batteries (events, scheduler, mail, storage, gRPC, multi-tenancy, i18n)
- `localStorage` tokens
