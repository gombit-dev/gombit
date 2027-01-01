# Production build and frontend embedding

Split deploy is the **default** (build plan C5). The Vite app under
`frontend/` is a separate origin (or CDN) in production. Embedding the
frontend into the Go binary is **opt-in**.

Django's `collectstatic` is folded into `gombit build --embed` — there is
no separate collectstatic command.

See also [cli.md](cli.md#gombit-build---embed) and [frontend.md](frontend.md).

## Default: split

```text
Static frontend / CDN
        ↓
      browser
        ↓
Go API service
```

After `gombit new`, `go run ./cmd/server` serves the API, probes, and
OpenAPI without a Vite `dist`. The scaffold always wires
`framework.WithEmbeddedFrontend`, but the placeholder `internal/web/static`
tree has only `.keep` (no `index.html`), so the runtime does not install
SPA fallback. Unknown paths stay 404.

`VITE_API_URL` is public. For a split deploy, set it to the API **origin
only**, in the app's root `.env` or the environment of the Vite build. Leave it
empty for `gombit build --embed`, whose build reads it too: the binary serves
the API on the frontend's own origin. OpenAPI path keys stay `/api/v1/...`; `createAppClient` rewrites
them to the prefix from `index.html`. Embed injects that prefix; a CDN
must replace `__GOMBIT_API_PREFIX__` in `dist/index.html` (or set
`window.__GOMBIT_API_PREFIX__`) before serving. Do not bake the prefix
into `VITE_*`. Never put JWT secrets in `VITE_*`. Access tokens stay in
memory.

## Opt-in: `gombit build --embed`

```text
Vite production build
   ↓
frontend/dist
   ↓
collectstatic → internal/web/static
   ↓
go:embed + go build ./cmd/server
   ↓
single binary
```

```sh
gombit build --embed
gombit build --embed --out bin/server
gombit build --embed --dry-run
```

When the build target is Windows, the default `--out` is `bin/server.exe`:
the suffix comes from the toolchain's `go env GOEXE`, so `GOOS`, `go env -w`
and the toolchain default resolve the way they do for `go build`. Run the
artifact as `.\bin\server.exe`. An explicit `--out` is taken literally, like
`go build -o`: `--out bin/` still writes `bin/server.exe` on Windows, and
`--out dist/myapp-v1.2` keeps that name.

A bare `gombit build` without `--embed` is refused (exit 1). That is
deliberate: the build must not silently change the default production path to
embed. For a split deploy, build the API with `go build ./cmd/server`.

A build that is interrupted fails too: see
[Interrupting a command](cli.md#interrupting-a-command).

The compiled binary serves:

| Request | Result |
| --- | --- |
| Huma `/api/*`, `/openapi.json`, `/docs` | API / contract (not `index.html`) |
| `/livez`, `/readyz`, `/metrics` | Probes |
| GET `/assets/…` when the file exists in the embed FS | That file, with a sane Content-Type |
| GET `/about` when the embed FS has `about/index.html` | That document, as for `/` (see [Pages of their own](#pages-of-their-own)) |
| GET `/`, `/login`, `/products/new`, other missing frontend paths | `index.html` (SPA fallback); `__GOMBIT_API_PREFIX__` is replaced with `config.API.Prefix`, as in every `index.html` |
| Non-GET unmatched routes | 404 — not `index.html` |

Path names are cleaned; `..` cannot escape the embed FS. Application
`NoRoute` does not serve `/admin/` — that prefix is reserved for the
framework-owned admin SPA (ADMIN-2), which uses explicit Gin routes and
only mounts in cookie mode. See [admin.md](admin.md).

## Pages of their own

An SPA answers every URL with one `index.html`, and its client draws the page.
Search engines and link previews that don't run JavaScript then see the same
page everywhere. A build with a document per URL (prerendered routes, a
multi-page Vite app, a static site) is served as it is laid out:
`about/index.html` answers `/about` and `/about/`. Link to assets from the root
(`/assets/app.js`, Vite's default), since `/about` has no trailing slash for a
relative URL to start from.

The server can't tell a client-side route from a mistyped URL, so by default
both are a 200 with `index.html`, which search engines call a soft 404. Name the
paths the client's router owns, and any other path the build has nothing for
becomes a 404:

```go
framework.New(
	framework.WithEmbeddedFrontend(web.FS()),
	framework.WithSPAFallback("/login", "/app"), // /app and below, not /apple
)
```

The 404's body is the build's `404.html` when it has one, and the JSON error
envelope when not. `WithSPAFallback()` with no paths falls back for none.

## Caching assets

Name the directories whose file names change with their content, and browsers
and CDNs keep those files for a year without asking again
(`Cache-Control: public, max-age=31536000, immutable`):

```go
framework.WithImmutableAssets("/assets") // Vite's hashed output
```

It is opt-in because the server can't check it. A file replaced under the same
name stays stale in every cache that has it, and Vite copies `public/assets/`
into the same directory without hashing its names. HTML is never marked.

In cookie mode, pages set the CSRF cookie and static files don't, so a CDN can
store them (a response that sets a cookie is not cached).

## SPA Content-Security-Policy

The security-headers middleware scopes its policy by response kind (see
[security.md](security.md)). JSON API responses, probes, and `/metrics` get the
strict API policy `default-src 'none'; frame-ancestors 'none'`. When the
embedded frontend serves `index.html` (GET `/` and SPA fallback), the response
is promoted to the browser policy so `--ui mui` + `--embed` can load Roboto and
Emotion-injected `<style>` tags:

- `default-src 'self'` — same-origin baseline for the document
- `script-src 'self'` — Vite production JS is hashed same-origin modules
  (no `'unsafe-inline'` scripts)
- `style-src 'self' 'unsafe-inline' https://fonts.googleapis.com` — Emotion
  runtime styles plus the Google Fonts stylesheet
- `font-src 'self' https://fonts.gstatic.com` — Roboto font files
- `connect-src 'self'` — same-origin API
- `img-src 'self' data:`
- when the object store serves files from another origin (an S3 bucket or
  CDN), that origin joins `img-src` and `connect-src`, for file previews and
  direct uploads (see [security.md](security.md))

plus `Referrer-Policy` and `X-Frame-Options: DENY`. `/docs` (when enabled)
keeps Huma's own Swagger UI CSP and additionally gets the browser hardening
headers. See [security.md](security.md) for the full per-response-kind table.

## Scaffold hook

`gombit new` writes:

```
internal/web/embed.go     //go:embed all:static; web.FS()
internal/web/static/.keep // placeholder so embed compiles; no index.html
```

`cmd/server` always passes `framework.WithEmbeddedFrontend(web.FS())`.
Collectstatic output lives in `internal/web/static/` — not `dist/`, which
goldens and `.gitignore` already skip. Generated `.gitignore` keeps Vite
output out of git:

```
internal/web/static/*
!internal/web/static/.keep
```

(`frontend/dist` is already ignored via `dist/`.)

## Example

[`examples/embed`](../examples/embed) mounts a tiny `embed.FS` with
`index.html`, a page of its own (`about/index.html`), a `404.html` and
`assets/app.js`, next to a Huma API route: API, static files, pages, the
fallback for `/login`, and a 404 for anything else.
