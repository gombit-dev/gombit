# React frontend

`gombit new` writes a Vite + React + TypeScript app under `frontend/`.
The default UI is **minimal/headless** (C4). `--ui mui` scaffolds the
opt-in MUI CRUD preset documented in [frontend-mui.md](frontend-mui.md).
Bearer login, refresh rotation, and protected routes are documented in
[auth.md](auth.md); this page describes that (default) `--auth jwt`
wiring. `--auth cookie` swaps `auth/session.ts`, `api/client.ts`,
`auth/RequireAuth.tsx`, and `pages/LoginPage.tsx` for the cookie/CSRF
variants documented in [auth-cookie.md](auth-cookie.md). Auth behavior is
independent of the UI preset: `--auth cookie --ui mui` still has CSRF
double-submit **and** MUI screens.

See also [cli.md](cli.md) (`gombit new`, `gombit dev`, `gombit build --embed`),
[build.md](build.md) (collectstatic + SPA fallback), and
[client.md](client.md) (TypeScript client generation).

## Stack

- Vite + `@vitejs/plugin-react`
- React + TypeScript
- React Router (`BrowserRouter`)
- generated `openapi-typescript` + `openapi-fetch` client
- React Hook Form with D10 `error.fields` mapping

Package manager D6: the scaffolded `package.json` works with npm (CI uses
Node 22). `gombit dev` uses pnpm only when `frontend/pnpm-lock.yaml` exists,
otherwise npm, and pnpm only when npm is absent. The scaffold ships
`frontend/pnpm-workspace.yaml`, which approves esbuild's build script for
pnpm 11 and later. The `packages: [.]` entry keeps the workspace file valid
with pnpm 9. pnpm 10.26+ also honors `allowBuilds`; older pnpm 10 may warn
that it ignored the build script, but esbuild's optional platform package
still lets the install succeed.

## Layout

```text
frontend/src/
├── main.tsx
├── app/
│   ├── providers.tsx   # API client context (ThemeProvider when --ui mui)
│   └── router.tsx      # /login, RequireAuth, /, /products/new, /sessions
├── api/
│   ├── client.ts       # createAppClient + 401 refresh + useApiClient
│   ├── apiPrefix.ts    # runtime GOMBIT_API_PREFIX (not baked at gombit new)
│   ├── retry.ts        # buffer POST/PATCH body; rebuild 401 retry init
│   ├── formErrors.ts   # D10 fields → RHF setError
│   └── generated/      # schema.ts, client.ts, error.ts
├── auth/
│   ├── session.ts      # in-memory access + refresh tokens
│   └── RequireAuth.tsx # redirect anonymous users to /login
├── layouts/
│   └── AppLayout.tsx
├── pages/
│   ├── LoginPage.tsx
│   ├── ProductListPage.tsx
│   ├── ProductFormPage.tsx
│   └── SessionsPage.tsx    # the signed-in user's sessions
├── theme.ts            # only with --ui mui
└── resources.tsx       # rewritten by gombit make resource
```

## Talking to the API

The home page calls `unwrap(client.GET("/api/v1/products"))`. Create uses
`client.POST("/api/v1/products", { body })`. Those strings are **OpenAPI
path keys** from the generated placeholder client (D8 default `/api/v1`)
— do not hand-write DTOs.

`createAppClient` rewrites that typed `/api/v1` prefix to the live
`config.API.Prefix` / `GOMBIT_API_PREFIX` on the way out
(`rewriteAPIRequest` in `src/api/apiPrefix.ts`). Changing `.env` and
restarting does **not** require regenerating frontend **page** source.
`gombit client generate` / `gombit dev` rewrite live Huma paths in a
temporary spec copy from `GOMBIT_API_PREFIX` to `/api/v1` before
`openapi-typescript` ([client.md](client.md#generate)), so
`schema.ts` keys stay `/api/v1/...` and `tsc` still accepts the
scaffolded calls. The committed `openapi.json` keeps the live prefix
(contract-drift compares that document). Cookie-mode CSRF/refresh
`fetch()` URLs go through `apiPath("/auth/csrf")` the same way.

The prefix is injected at serve time, matching the admin SPA, **only**
when Gombit serves `index.html`:

- `gombit build --embed`: Gin replaces `__GOMBIT_API_PREFIX__` in
  `index.html` when it serves the SPA.
- `gombit dev`: Vite's `transformIndexHtml` plugin does the same from
  `GOMBIT_API_PREFIX` (passed in the child environment). Production Vite
  builds **leave the placeholder** so embed can inject the live value.

**Split deploy (C5, the default) does not inject automatically.** A CDN
or static host is not Gin. After `vite build`, replace
`__GOMBIT_API_PREFIX__` in `dist/index.html` with the live prefix before
uploading, or set `window.__GOMBIT_API_PREFIX__` to the same value.
Leaving the placeholder makes `apiPrefix()` fall back to `/api/v1`. Do
not put the prefix in `VITE_*`.

```sh
# same token Gin substitutes for gombit build --embed
sed "s|__GOMBIT_API_PREFIX__|${GOMBIT_API_PREFIX:-/api/v1}|g" \
  dist/index.html > dist/index.html.tmp && mv dist/index.html.tmp dist/index.html
```

`createGombitClient` `baseUrl` is `import.meta.env.VITE_API_URL` (public).
Vite reads it from the app's root `.env` (`envDir` in `vite.config.ts`), like
every `VITE_*` variable, or from the environment of the build, which wins; it
reads no `.env` in `frontend/`. Empty means same-origin so the Vite `/api` proxy used by `gombit dev`
works. For a split deploy, set the API **origin only** (for example
`http://127.0.0.1:8080`); OpenAPI path keys stay `/api/v1/...` and
`rewriteAPIRequest` maps them to the prefix injected (or substituted) in
`index.html`. Prefixes that still start with `/api` (such as `/api/v2`)
hit the existing `/api` proxy during `gombit dev`; a prefix that does not
(`/svc/v2`) gets an extra Vite proxy entry. Vite also proxies `/docs` and
`/admin` so interactive docs and the cookie-mode admin SPA are reachable on
the frontend origin.

`VITE_*` values are baked into the browser bundle. Never put JWT secrets,
database passwords, or other server credentials there. Do not put
`GOMBIT_API_PREFIX` in `VITE_*` — that would freeze it at Vite build
time.

## Access token (in memory)

`src/auth/session.ts` holds the access and refresh tokens in module
variables. `getAccessToken` is passed into `createGombitClient`.
`createAppClient` attaches `Authorization: Bearer` and, on 401, calls
`POST /auth/refresh` once using the in-memory refresh token (typed
OpenAPI path `/api/v1/auth/refresh`, rewritten to the live prefix).
Concurrent 401s wait on that refresh and retry instead of returning the
stale failure. The retry rebuilds the request from buffered body bytes
(gated on method, not the Request.body getter — unimplemented in Firefox)
rather than cloning the consumed `Request`, so POST/PATCH JSON survives
silent refresh. A refresh answered with a 401 ends the session. One that fails
in another way (a 5xx, a network error) keeps the tokens: the waiting requests
fail with that error, and the next request tries again. `RequireAuth` sends
anonymous users to `/login`. Logout
clears memory and revokes the refresh token. Generated source never reads
`localStorage` or `sessionStorage`. See [auth.md](auth.md).

## Sessions page

`/sessions` (`pages/SessionsPage.tsx`, linked from the layout as
"Sessions") lists the signed-in user's sessions from `GET
{prefix}/auth/sessions` ([auth.md](auth.md#sessions)): one row per
sign-in, the current one marked "this device", each with the device it
signed in from (a short label made from `user_agent`, such as "Firefox on
Linux", by `describeDevice`, with the raw value as the cell's tooltip), its
`location` and `client_address` network, when it last refreshed and when
it expires. "Sign out" on a row ends that session (`DELETE
/auth/sessions/{id}`) and removes the row; "Sign out other sessions" and
"Sign out everywhere" call `DELETE /auth/sessions?scope=others|all`.
Ending the current session, or all of them, clears the local session and
returns to `/login`, in both auth modes (in cookie mode the server also
clears the cookies). A session that had already ended by the time its
"Sign out" is pressed (signed out on its own device, or from another tab)
answers 404: the page says so and lists again, and the buttons wait for
that list, so an older list never brings back a row signed out meanwhile.
A failed list (any answer but a 401, which signs this browser out) is shown
and not retried. Each row's "Sign out" is named for assistive technology
after the session it ends (device, place, last active, "this device"), and
the status line is a live region. The page is the app's own, written once
by `gombit new` and never rewritten; `describeDevice` knows a few common
browsers and systems (including Chrome, Firefox and Edge on iOS, which also
say Safari), a User-Agent is only a hint (iPadOS sends a Mac one), and a
full parser can replace it.

## D10 field errors

`src/api/formErrors.ts` maps `ContractError.fields` or a D10 error body
onto React Hook Form:

```ts
try {
  await unwrap(await client.POST("/api/v1/products", { body }));
} catch (err: unknown) {
  if (!applyContractErrors(setError, err)) {
    // non-field error (message / request_id)
  }
}
```

A body like `{"error":{"code":"validation_error","message":"...","fields":{"name":["required"]}}}`
calls `setError("name", { type: "server", message: "required" })`. Do not
invent another error shape.

Minimal `type="number"` inputs use React Hook Form `setValueAs` so a
cleared field becomes `0`, not `NaN` (`JSON.stringify` would emit
`null` and Huma would 422 a non-pointer Go int). The MUI preset does
the same with `raw === "" ? 0 : Number(raw)`. A `nullable` `uint` (such as a
nullable foreign key) is a pointer (`*uint`), so both presets submit `null` for
it instead. A nullable `int`, `int64`, or `float` is not a pointer and still
submits `0`.

## Generated client placeholder

`frontend/src/api/generated` ships a placeholder product contract so
`npm run typecheck` / `npm run build` succeed right after `gombit new`.
Those files carry the generated banner. `gombit client generate` and
`gombit dev` overwrite them from the live OpenAPI 3.1 document.

After `gombit make resource`, regenerate the client so new paths exist:

```sh
gombit client generate --spec openapi.json
# or
gombit dev
```

`gombit make resource` reads `ui:` in `gombit.yaml`. The `minimal` preset
stays headless and is also used when the setting is empty or missing.
The `mui` preset emits MUI Table/TextField pages. An unknown preset or
malformed YAML stops the command, including `--dry-run`, before any files
are written.

A `file` or `image` field gets a file input in the generated form. On
submit, the form asks the field's upload operation for a grant, sends the
bytes straight to storage, and submits the returned key. The list links
each file to its URL. With an S3 store, the bucket needs a CORS rule for the
app's origin; see [fields.md § Storage-backed fields](fields.md#storage-backed-fields)
and [storage.md § Direct uploads](storage.md#direct-uploads).

## Split vs embed (C5)

Split deploy is the default. The Vite app is a separate origin; set
`VITE_API_URL` to the API origin for production. Optional single-binary
deploy is `gombit build --embed`: Vite production build, collectstatic into
`internal/web/static`, `go:embed`, `go build ./cmd/server`. The binary
serves API + static assets + `index.html` SPA fallback. After `gombit new`,
`go run ./cmd/server` still works without a Vite `dist` — the placeholder
embed has no `index.html`, so unknown paths stay 404.

See [build.md](build.md) and [cli.md](cli.md#gombit-build---embed).
