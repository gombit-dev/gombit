# Gombit documentation

New here? [Install](installation.md), then work through the
[tutorial](tutorial.md). The latest release's docs are also at
[gombit.dev/guide](https://gombit.dev/guide), with search.

## Getting started

| Doc | What it covers |
| --- | --- |
| [installation.md](installation.md) | Prerequisites, install paths, verification, troubleshooting |
| [tutorial.md](tutorial.md) | Build a task app end to end — API, migration, client, React, auth, admin |
| [cli.md](cli.md) | Every command and flag: `new`, `dev`, `worker`, `jobs`, `build`, `make`, `generate`, `db`, `openapi`, `client`, `contract`, `routes`, `doctor`, `config`, `createsuperuser`, `version`, `upgrade` |
| [upgrade.md](upgrade.md) | Upgrading an application between framework versions: planning an upgrade (`gombit upgrade --dry-run`), the upgrade baseline (`gombit upgrade baseline`) and the compatibility manifest (`gombit upgrade notes`) |
| [upgrade-notes.md](upgrade-notes.md) | What each release asks of an application moving to it, rendered from the compatibility manifest |
| [compatibility.md](compatibility.md) | The compatibility and deprecation policy: what each kind of release may change, the security exception, the deprecation window, and how long upgrade rules and codemods are supported |
| [migration-model-first-resources.md](migration-model-first-resources.md) | Migrating resources from the old human-owned `handler.go` to the model-first, generator-owned layout (ADR-016) |

## Runtime

| Doc | What it covers |
| --- | --- |
| [config.md](config.md) | Typed `config.Config`, environment variables, redaction |
| [lifecycle.md](lifecycle.md) | `framework.App`, `OnStart` / `OnStop` hooks, graceful shutdown |
| [health.md](health.md) | The `/livez` + `/readyz` health probes and the host readiness contract |
| [router.md](router.md) | Application-owned route registration and the raw `*gin.Engine` escape hatch |
| [logging.md](logging.md) | Runtime logging |
| [cache.md](cache.md) | Cache runtime (memory, Redis, noop) |
| [storage.md](storage.md) | Object storage: the `storage.Storage` contract, `app.Storage()`, the local, in-memory, and S3-compatible drivers, portable keys, public and signed URLs, uploads and direct uploads, claim-based cleanup (`storage/claims`), classified errors, the driver conformance suite |
| [jobs.md](jobs.md) | Background jobs: typed jobs and payload versioning, queue drivers, the worker, retries, delayed and failed jobs, duplicate handling, metrics |
| [security.md](security.md) | The security headers applied per response kind (API vs HTML) and why |

## Data

| Doc | What it covers |
| --- | --- |
| [database.md](database.md) | GORM setup and the SQLite / PostgreSQL / MySQL support matrix |
| [migrations.md](migrations.md) | Atlas-backed `gombit db` migrations, revisions, rollback |
| [migration-safety.md](migration-safety.md) | Migration safety manifests + the `gombit db verify` verifier for deployment hosts |
| [validation.md](validation.md) | Model `Validate` hooks (API + admin), `app.Tx`, and optimistic locking |
| [fields.md](fields.md) | Field types, `make resource` tokens, constraints, storage-backed `file` / `image` fields, and how to add a kind |

## Contract

| Doc | What it covers |
| --- | --- |
| [contract.md](contract.md) | Huma DTO and validation conventions, the D10 response envelope |
| [app-contract.md](app-contract.md) | The machine-readable application contract for deployment hosts (`gombit contract app`) |
| [openapi.md](openapi.md) | OpenAPI 3.1 emission and the `/docs` UI |
| [client.md](client.md) | TypeScript client generation and the contract drift check |

## Frontend

| Doc | What it covers |
| --- | --- |
| [frontend.md](frontend.md) | The Vite + React + TypeScript skeleton |
| [frontend-mui.md](frontend-mui.md) | The MUI CRUD preset (`--ui mui`) |
| [build.md](build.md) | Optional single-binary production builds (`gombit build --embed`) |

## Auth and admin

| Doc | What it covers |
| --- | --- |
| [auth.md](auth.md) | Bearer JWT login and refresh rotation (the API default), sessions, email verification, password reset and change, email change, account state, MFA, external identity providers (OIDC), abuse protection, and the audit trail |
| [auth-cookie.md](auth-cookie.md) | Cookie/session auth, CSRF double-submit, threat model |
| [admin.md](admin.md) | The admin registry, introspection API, SPA, permissions, and file and image fields |

## Testing

| Doc | What it covers |
| --- | --- |
| [testing/fault-injection.md](testing/fault-injection.md) | Fault injection and chaos testing: resilience invariants and their tests, guarantees vs application responsibilities, `make test-faults` / `make test-chaos`, reproducing from a seed |

## Project

| Doc | What it covers |
| --- | --- |
| [GOMBIT_BUILD_PLAN.md](GOMBIT_BUILD_PLAN.md) | The original v0.1 build plan and locked decisions — historical, no longer maintained |
| [GO_FULLSTACK_FRAMEWORK_DESIGN.md](GO_FULLSTACK_FRAMEWORK_DESIGN.md) | Long-form rationale — prose only, never a source of scope |
| [releasing.md](releasing.md) | Maintainer release runbook |
| [adr/](adr/) | Accepted architecture decision records |
| [plans/](plans/) | Per-issue implementation plans |

## Architecture decisions

| ADR | Decision |
| --- | --- |
| [011](adr/011-contract-layer-huma.md) | Huma-typed handlers are the contract source of truth |
| [012](adr/012-migrations-atlas-gorm-provider.md) | Migrations wrap Atlas + `atlas-provider-gorm` |
| [013](adr/013-runtime-generic-admin.md) | The admin is a runtime surface over an explicit registry |
| [014](adr/014-cli-cobra.md) | Cobra is the CLI framework |
| [015](adr/015-host-deployment-contracts.md) | Host/deployment contracts: application contract, health convention, migration safety manifest |
| [016](adr/016-model-first-resource-generation.md) | Resource contracts are model-derived and generator-owned; customization via hooks, not edits to generated plumbing |
| [017](adr/017-request-timeout-opt-in.md) | The per-handler request timeout is opt-in |
| [018](adr/018-input-sanitization-opt-in.md) | Request-input HTML sanitization is opt-in |
| [019](adr/019-hard-delete-semantics.md) | Deletion is the database's deletion: rows are removed physically and `ON DELETE` decides the rest |

## Contributing

[CONTRIBUTING.md](../CONTRIBUTING.md) · [CODE_OF_CONDUCT.md](../CODE_OF_CONDUCT.md) · [SECURITY.md](../SECURITY.md) · [CHANGELOG.md](../CHANGELOG.md)
