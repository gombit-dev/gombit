# API contract and response envelope

Gombit's public API contract conventions: Huma-typed handlers over Gin, D10
success/error envelopes, validation tags → structured `fields`, and draft §41
application error categories mapped centrally to HTTP status codes.

ADR-011 selected Huma as the contract layer. OpenAPI emission, `/docs`, and
`gombit openapi generate` are documented in [`docs/openapi.md`](openapi.md).
The TypeScript client is documented in [`docs/client.md`](client.md).

## Registering contract routes

`framework.New` mounts a Huma API on the same `*gin.Engine` as `app.Router()`.
Register public API operations on `app.API()`:

```go
app, err := framework.New()
if err != nil {
    return err
}

prefix := app.Config().API.Prefix // default /api/v1
huma.Register(app.API(), huma.Operation{
    OperationID: "create-widget",
    Method:      http.MethodPost,
    Path:        prefix + "/widgets",
}, handler)

return framework.Run(app)
```

Use `app.Router()` only for routes that must stay outside the OpenAPI contract
(webhooks, SSE, legacy). See [`docs/router.md`](router.md).

`examples/contract` shows create, list (with `meta`), get, and not-found.

## Success envelope

```go
type createWidgetOutput struct {
    Body contract.Data[Widget] // {"data": {...}}
}

type listWidgetsOutput struct {
    // Typed meta so OpenAPI emits PageMeta fields (not empty object).
    Body contract.DataMeta[[]Widget, contract.PageMeta]
}
```

`contract.PageMeta` is the v0.1 pagination meta for collection responses.
Pass a non-nil pointer when meta should appear; a nil `Meta` is omitted.
A non-nil zero `PageMeta` still serializes (JSON `omitempty` does not drop empty structs).

Generated list handlers (`gombit new` product, `gombit make resource`, and
`examples/tutorial`) honor `page` / `per_page` query parameters the same way
the admin data plane does: default page 1, per_page 20, max 100
(`contract.ClampPage`). `meta.total` is a separate `COUNT`; `data` is the
`LIMIT`/`OFFSET` slice, so `len(data)` never exceeds `meta.per_page`.

```go
Body: contract.DataMeta[[]Widget, contract.PageMeta]{
    Data: items,
    Meta: &contract.PageMeta{Page: page, PerPage: perPage, Total: total},
},
```

```json
{
  "data": [],
  "meta": {
    "page": 1,
    "per_page": 20,
    "total": 125
  }
}
```

### List query: filter / sort / search

Beyond pagination, `gombit make resource` opts declared fields into a list-query
surface (issue #260) that uses the **same query spelling as the admin data
plane** so the two contracts do not diverge. Declaration keeps the surface a
safe, indexable subset — a field is queryable only when it opts in, mirroring how
list columns are a declared subset. Add modifiers to the field grammar:

| Modifier     | Query parameter                          | Types                                |
| ------------ | ---------------------------------------- | ------------------------------------ |
| `filterable` | `?<field>=<value>` (exact match)         | string, int, int64, uint, bool, uuid, enum |
| `sortable`   | `?ordering=<field>` (`-<field>` for DESC) | any scalar but json; also a belongs_to / one_to_one FK (see below) |
| `searchable` | `?search=<term>` (case-insensitive LIKE) | string, text, email, slug, enum      |

`<field>` is the name the field has in the request and response bodies. A
column with another name (`gorm:"column:legacy_title"`, an `embeddedPrefix`)
stays out of the API.

`url` and `ip` are exact values. They are sortable and not searchable, even though the admin wire is `string`.

A filter cannot share a name with a parameter the list already has: `page`,
`per_page`, and `search`, `ordering` or `aggregate`. `gombit make resource`
refuses a field with one of these names. `gombit generate` refuses a model
where a `filterable` field clashes with a parameter that resource's list has
(`search` only when a field is `searchable`, and so on).

A `belongs_to` or `one_to_one` foreign key is **filterable by default** — no modifier needed —
so a detail page can list a record's `has_many` children with
`GET /api/v1/invoices?customer_id=<id>`. It is not sortable by default: the
generated policy is `gombit:"read,write,filterable"`, and the `make resource`
relation grammar accepts only `nullable` and `on_delete=`. To allow
`?ordering=customer_id`, add `sortable` to the foreign key's `gombit` tag on the
model and run `gombit generate`.

```bash
gombit make resource Article \
  title:string:required,searchable,sortable \
  body:text:searchable \
  status:string:filterable,sortable \
  author:belongs_to:Author
```

The generated handler applies filters and `?search=` before the `COUNT`, so
`meta.total` reflects the filtered set; the list is ordered by the model's
primary-key column (`id` for the scaffolded model) when `?ordering=` is
absent, and by the requested field, then the primary key in the same
direction as the tiebreaker (`?ordering=-price` is `price DESC, id DESC`),
when it is present, so pages neither repeat nor skip rows with equal sort
keys. One direction means one index on `(price, id)` serves both `price` and
`-price`. `?ordering=` is validated against the declared sortable set. An undeclared ordering field or an
uncoercible filter value returns a D10 `validation_error` (422). The shared
primitives live in `database` (`FilterEq`, `Search`, `Ordering` / `ParseOrdering`, and `FilterEqNamed` / `OrderingNamed` for a field whose column has another name)
and are the same behavior — and now the same code — the admin data plane applies.
Filter values are exact-match to start; ranges/operators come later. String and
enum filters bind the value as sent, whitespace included, without trimming
(only an empty value means "not supplied"); equality is up to the column's
collation, and MySQL's default ignores case and accents.

### List query: numeric aggregates

A numeric field marked `aggregatable` (issue #272) opts into server-side
`SUM`/`AVG`/`MIN`/`MAX` over the list. The dashboard "total invoiced this month"
card is the motivating consumer: client-side aggregation is unsafe once a list is
paginated or filtered, so the sum is computed on the server over the whole
matching set.

| Modifier       | Query parameter                                    | Types                        |
| -------------- | -------------------------------------------------- | ---------------------------- |
| `aggregatable` | `?aggregate=<func>:<field>[,<func>:<field>...]`    | int, int64, uint, decimal    |

`<func>` is one of `sum`, `avg`, `min`, `max`. Aggregates are computed over the
**same filtered and searched set as the list, before pagination**, so they
reflect every matching row — not one page:

```bash
gombit make resource Invoice \
  total:decimal:required,aggregatable \
  quantity:int:aggregatable,filterable \
  status:string:filterable \
  customer:belongs_to:Customer
```

```
GET /api/v1/invoices?status=paid&aggregate=sum:total,avg:total,max:total
```

The values land in `meta.aggregates`, keyed `"<func>:<field>"`, as decimal
strings (the same canonical `decimal`-field encoding — trailing zeros trimmed):

```json
{
  "data": [ /* one page of paid invoices */ ],
  "meta": {
    "page": 1,
    "per_page": 20,
    "total": 42,
    "aggregates": { "sum:total": "15230.5", "avg:total": "362.63", "max:total": "1999" }
  }
}
```

**Precision is per driver.** The value is the database's own aggregate, encoded
as a string:

- **Postgres and MySQL** compute `SUM`/`AVG`/`MIN`/`MAX` over `numeric`/`decimal`
  in fixed-point, so a decimal `SUM` (and integer aggregates on every driver) is
  **exact**. This is the configuration a production money card should run on.
- **SQLite** — the framework's dev default — has no native fixed-point aggregate:
  it computes `AVG`, and `SUM` of a fractional `decimal` column, in IEEE double.
  So `avg:total` and a fractional `sum:total` may carry float rounding on SQLite
  (e.g. `10.10 + 20.20 + 0.01` can serialize as `30.309999999999995`), and the
  string can differ from Postgres/MySQL for the same data. Integer `SUM`/`MIN`/
  `MAX`, and `MIN`/`MAX` of a decimal column, stay exact on SQLite.

For an exact money total, aggregate on Postgres/MySQL. `AVG` is fractional by
nature and is rounded to each driver's default numeric scale — treat it as an
approximation, not an exact value, everywhere.

When no `?aggregate=` is requested, `meta.aggregates` is omitted and the envelope
is byte-identical to a `PageMeta` response. An unknown function, an undeclared
(or non-`aggregatable`) field, or a malformed pair returns a D10
`validation_error` (422) on `aggregate`. An aggregate over an empty matching set
is `0`. The shared primitive lives in `database` (`ParseAggregates`,
`Aggregate`), and the meta type is `contract.ListMeta` (`PageMeta` plus the
optional `aggregates` map). Only `sum`/`avg`/`min`/`max` are supported to start;
grouping and per-bucket aggregates come later.

## Request DTOs

Go structs are the source of truth. Prefer Huma tags — not a separate
`validate:"..."` layer and not hand-written OpenAPI files. (A model-first
resource keeps its constraints in the model's `validate` tag, and
`gombit generate` turns them into these Huma tags; see
[fields.md](fields.md#constraints).)

```go
type CreateWidgetBody struct {
    Name  string `json:"name" minLength:"1" maxLength:"80" doc:"Human-readable name"`
    Color string `json:"color,omitempty" maxLength:"30"`
}
```

Conventions:

- Nest the JSON body under an input field named `Body` (Huma binding).
- Put validation metadata on body fields (`minLength`, `maxLength`, `format`,
  `enum`, `required`, and the other Huma tags).
- Document fields with `doc` / `example` so they appear in OpenAPI.
- A storage-backed field (`types.File`, `types.Image`) is written as its
  object key, taken from an upload grant. It reads back as a file object
  (`key`, `filename`, `size`, `content_type`, `url`, `missing`). The
  generated handler adds one upload-grant operation per field; see
  [fields.md § Storage-backed fields](fields.md#storage-backed-fields).

## Validation → D10 `fields`

Invalid requests return HTTP **422** with:

```json
{
  "error": {
    "code": "validation_error",
    "message": "The request contains invalid fields.",
    "fields": {
      "name": ["expected required property name to be present"]
    },
    "request_id": "..."
  }
}
```

`contract.Install` (called from `framework.New`) replaces Huma's default RFC
9457 Problem Details errors with this envelope. `fields` keys are derived from
Huma `ErrorDetail.Location` values:

| Huma location | D10 field key |
| --- | --- |
| `body.name` | `name` |
| `body.items[0].tags` | `items[0].tags` |
| `query.limit` | `query.limit` |
| `path.widget-id` | `path.widget-id` |

A missing property — required, or pulled in by `dependentRequired` — is reported
by Huma against the object that lacks it, and the property is named in the
message instead of the location, so Gombit appends it whatever kind of location
the object sits at: the top-level body yields just the property (`title`), a
nested body location grows into a field path (`address.city`, `lines[1].sku`),
a top-level array body item keys its item (`body[1]`) and grows the same way
(`body[1].sku`), and a deepObject query param grows its object key
(`query.filter.kind`) — the same shape as every other nested error, and the
path a form's field binding uses.

`request_id` comes from the runtime request-ID middleware
(`X-Request-Id` / `framework.GetRequestIDFromContext`).

Content-Type stays `application/json` (not `application/problem+json`).

## Application errors (§41 categories)

Services and handlers should return category errors, not ad-hoc status codes.
Constructors build a D10 `ErrorEnvelope` (`huma.StatusError`). Wrap with
`contract.WithContext` so `request_id` is filled:

```go
return nil, contract.WithContext(ctx, contract.NotFound("widget not found"))
```

| Category | D10 `error.code` | HTTP |
| --- | --- | --- |
| `validation` | `validation_error` | 422 |
| `authentication` | `authentication` | 401 |
| `authorization` | `authorization` | 403 |
| `not_found` | `not_found` | 404 |
| `conflict` | `conflict` | 409 |
| `rate_limited` | `rate_limited` | 429 |
| `dependency_unavailable` | `dependency_unavailable` | 503 |
| `internal` | `internal` | 500 |

Helpers: `Validation`, `Authentication`, `Authorization`, `NotFound`,
`Conflict`, `RateLimited`, `DependencyUnavailable`, `Internal`, plus
`New(category, message)`. Always wrap with `WithContext` in handlers so
`request_id` is set — constructors alone leave it empty.

GORM errors from generated list/get/create handlers (and the admin data
plane) go through `database.MapLoadError` / `database.MapPersistError`:

| Driver outcome | D10 `error.code` | HTTP |
| --- | --- | --- |
| Missing row (`gorm.ErrRecordNotFound`) | `not_found` | 404 |
| Unique / duplicate key | `conflict` | 409 |
| Foreign-key, NOT NULL, or CHECK constraint violation, or a value the database refuses as data (out of range, too long, a NUL byte; [`docs/database.md`](database.md#error-mapping)) | `validation_error` | 422 |
| Any other database error | `internal` | 500 |

`database.IsUniqueViolation` is the portable detector (`gorm.ErrDuplicatedKey`
from GORM's `TranslateError`, which `database.Open` enables, or the driver's
unique-violation code; a driver's fixed unique-violation wording only for an
error without a driver code, never the bare words `unique` / `duplicate`,
which a column name can hold). Auth registration uses the same helper
and still returns `conflict` for a taken email. Do not map every `First()`
error to 404 or every `Create()` error to 500.

Gin middleware and Huma may also emit D10 errors that are not §41 categories.
`contract.PayloadTooLarge` (`error.code` `payload_too_large`, HTTP 413) comes
from the `request_body_limit` layer for JSON POST/PUT/PATCH bodies over 8MiB
(see [`docs/router.md`](router.md)), and from Huma when a typed operation's
`MaxBodyBytes` is exceeded. `contract.HumaConfigFor` raises Huma's default
per-operation limit from 1MiB to the same 8MiB cap
(`contract.MaxRequestBodyBytes`) for root-API operations that are not
`Hidden`. Huma applies that limit to non-multipart typed bodies regardless of
content type; the Gin middleware's 8MiB limit remains JSON-only.

Huma normalizes an unset `MaxBodyBytes` and an explicitly configured
`1 << 20` to the same value before `HumaConfigFor`'s `OnAddOperation` hook
runs. For non-multipart operations an explicit 1MiB limit is therefore raised
to 8MiB like the default; other explicit values are preserved. Any operation
whose documented request body includes `multipart/form-data` is left alone,
whatever its Go input type: Huma never applies its default to a real
multipart `RawBody`, so an explicit 1MiB upload limit stays 1MiB, and the hook
treats documented multipart content as the caller's choice. A handler that
documents `multipart/form-data` but takes a non-multipart `RawBody` therefore
keeps Huma's 1MiB default and needs an explicit `MaxBodyBytes`. Choose a
different value to configure a per-operation limit (for example,
`1<<20 - 1` for just under 1MiB).

`OnAddOperation` does not run for every registration path. A `Hidden`
operation never reaches it, and an operation registered through
`huma.NewGroup` is documented from a copy, so the hook changes the OpenAPI
record but the handler keeps Huma's 1MiB default. Set `MaxBodyBytes`
explicitly on those operations, and on a documented-multipart operation whose
`RawBody` is not `multipart.Form` or `MultipartFormFiles`, to get the 8MiB
cap. The
opt-in XSS sanitizer (`GOMBIT_SECURITY_SANITIZE_INPUT=true`) runs after that
layer with the same cap, so it never produces its own 413; cookie CSRF uses
`Authorization` (403). An unsupported method on a known route yields
`contract.MethodNotAllowed` (`error.code` `method_not_allowed`, HTTP 405)
with an `Allow` header listing the methods the path supports (`HEAD` is one of
them wherever `GET` is, see [router.md](router.md#head-requests)) — the router
distinguishes this from a genuinely unknown path. That unknown path gets the
D10 `not_found` envelope (HTTP 404), with or without an embedded frontend
(whose SPA fallback answers API and other reserved paths the same way), and a
handler panic recovered by the runtime stack gets the D10 `internal` envelope
(HTTP 500), unless the handler had already started its response. Both carry
`request_id`. Do not treat 413 or 405 as a handler-level §41 category or add
them to the table above.

Response bodies carry only the D10 shape (`{data, meta?}` / `{error}`). Huma's
`$schema` link property is disabled at the adapter, so neither responses nor the
generated TS request types include a `$schema` key.

`WithFields` attaches D10 `fields` without forcing the code to
`validation_error` (for example a `conflict` with a field detail). Huma tag
validation still uses the Install path and always yields `validation_error`.
A missing JSON body is HTTP **422** `validation_error` (Huma may start as
400; Install remaps it). An unexpected non-`StatusError` from a handler is
HTTP **500** `internal` with no `fields` — not `validation_error` and not
the raw driver string.

The `validation_error` code is preserved from M3-1 / D10 (not renamed to
`validation`).

Storage failures map the same way: `storage.MapError` turns a driver error
into its category (`not_found`, `validation_error`, `conflict`,
`dependency_unavailable`, or `internal` for a bug), so a handler returns it
as is; see [storage.md § Errors](storage.md#errors).

## OpenAPI

`/openapi.json` is served from the Huma API and reflects the D10
`ErrorEnvelope` schema. `/docs` is the FastAPI-style Swagger UI (on by default
in local/dev). `gombit openapi generate` writes the live spec to disk. CI
regenerates the sample spec and TypeScript client from `client.SampleApp()`
and fails on drift — see [`docs/openapi.md`](openapi.md) and
[`docs/client.md`](client.md).

## What is not here yet

- Filter operators and ranges (list filters are exact-match), cursor
  pagination, and grouped aggregates — see
  [List query](#list-query-filter--sort--search)
- gRPC status mapping (post-v0.1)
