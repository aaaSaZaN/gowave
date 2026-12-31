# Working in Gowave

## README changes

Treat the root `README.md` as user-managed. Edit it only when the user directly
instructs you to change that README. Code, configuration, dependency, and repository
restructuring requests do not authorize automatic README updates.

## Repository context

Gowave combines a Go backend with a Svelte 5 frontend. Compatibility with `@remnawave/backend-contract` is a core constraint, including endpoint coverage, response envelopes, status codes, and subscription output. The frontend currently pins contract version `3.4.21`; `internal/server/parity_test.go` also checks that version explicitly.

- `backend/` is the Go module (`gowave`); run Go commands there, not at the repository root. Its `go.mod` declares Go `1.27.1`.
- `frontend/` is a separate Svelte 5/TypeScript/Vite application. Use Bun 1.4.5 for dependency installation and frontend tooling locally, in CI, and in Docker. `frontend/package.json` pins the Bun version and `frontend/bun.lock` locks dependencies.
- `scripts/` contains contract export/validation, subscription differential fixtures, and a node migration installer.
- Root `README.md` links to the external project documentation and Ansible repository. For defaults, consult executable configuration (`backend/config/config.go`); the default SQLite filename is `gowave.db`.

JavaScript source files (`.js`, `.mjs`, `.cjs`, and `.jsx`) are prohibited in this project. Use TypeScript for application code, scripts, and tests, and use `lang="ts"` in Svelte script blocks. Generated bundles and third-party runtime assets such as `checker.js` may be JavaScript.

## Commands and verification

### Backend (working directory: `backend`)

Use `just check-backend`, `just test-backend`, and `just build-backend` from the repository root, or run the underlying Go commands from `backend/`.

```sh
go run ./cmd/server
CGO_ENABLED=0 go build -o /tmp/gowave ./cmd/server
go vet ./...
go test -race -count=1 ./...
gofmt -l .
```

`main.go` and `cmd/server/main.go` both call `server.Run()`; CI and release builds use `./cmd/server`. CI requires no files reported by `gofmt -l .`.

Tests default to in-memory SQLite. To run the PostgreSQL path against a test database:

```sh
GOWAVE_TEST_POSTGRES='postgres://gowave:gowave@localhost:5432/gowave_test?sslmode=disable' go test -count=1 ./...
```

CI provides PostgreSQL 18. `internal/testdb.Open` creates a separate schema for each PostgreSQL test and drops it on cleanup; its database role must be able to create/drop schemas. SQLite tests use one connection and run migrations/default seeding through the same database setup.

### Project tasks (working directory: repository root)

```sh
just install
just dev
just check
just test
just build
```

- Run `just` to list recipes. `just build` writes `bin/gowave` and `frontend/dist`. `just check` runs Go formatting and vet, frontend lint and type checks, and branding checks.
- Commit dependency changes together with `bun.lock`; use `bun install` to update it. Biome is pinned in `package.json` and configured in `biome.json`.
- `just dev` runs Go and Vite together. `just dev-frontend` and `just dev-backend` run either component separately. Backend setup requires a private `APP_SECRET` in the root/backend `.env`.
- `just build-frontend` runs Vite. `just check-frontend` runs Biome lint, formatting and import checks, Svelte UI source checks, and type checks. `just fix` applies safe Biome fixes. CI also runs unit tests and contract checks.
- `just typecheck` verifies generated CSS declarations and runs svelte-check on the application and TypeScript on the Vite configuration, tooling, and browser tests under the shared strict options in `tsconfig.base.json`. Run `just css-types` after changing CSS class names and commit the generated `*.module.d.css.ts` files. `skipLibCheck` remains enabled for incompatible upstream declarations.
- `just test-frontend` runs frontend unit and crypto interoperability tests with Bun's built-in test runner and checks response-rule schemas. `just test-browser` runs UI smoke checks using a local Chromium executable (`CHROMIUM_BIN` overrides its path). Backend tests and schema probes cover API compatibility.
- Vite listens on `0.0.0.0:3333` with `strictPort` and proxies `/api` to `127.0.0.1:3000`. `just preview` serves an existing build on loopback port 3333 and proxies `/api` to the same backend. Start the API separately.
- `just editor-assets download` fetches the hash-pinned Gowave Checker Rust/WASM module and `checker.js` from its GitHub release, plus Xray, Sing-box, and Mihomo editor schemas into `frontend/public/assets/`. Run it before a local build if you need those editor features. After the build, `just editor-assets compress` writes `.gz` siblings into `frontend/dist` and keeps `checker_bg.wasm` only as `checker_bg.wasm.gz`. `just build-frontend-release` runs both steps around the build for releases and Docker. Monaco and the validator load lazily in the administrator's browser. Xray profiles use the checker's embedded schema for completions and its diagnostics for markers. The Monaco patch limits schema validation suppression to `xray-config://` models. Hosts and snippets still use the standalone schemas. See the asset-serving caveat below before changing their paths.

### API contract checks

After frontend dependencies are installed, run from the repository root:

```sh
bun scripts/export-contract.ts > /tmp/commands.json
diff -u backend/internal/contracts/commands.json /tmp/commands.json
bun scripts/export-contract.ts --openapi > /tmp/openapi.json
cmp backend/internal/contracts/openapi.json /tmp/openapi.json
```

To capture and validate live handler responses:

```sh
# From backend:
GOWAVE_PROBE_OUT=/tmp/probe.json go test ./internal/server -run Probe -count=1
# From the repository root:
bun scripts/validate-contract.ts /tmp/probe.json
bun scripts/validate-contract.ts /tmp/probe-mutations.json
```

CI performs these checks for SQLite and PostgreSQL. The exporter and validator resolve the contract from `frontend/node_modules`; they do not require a root package install. When updating the pinned contract, regenerate the committed `commands.json` and `openapi.json` using the exporter and inspect parity tests and scope registries as well.

## Backend architecture and data flow

`internal/server/server.go` is the composition root: `Run` loads configuration, opens/migrates the database, handles CLI modes, validates configuration, constructs `NewApp`, and calls `App.Start`. `NewApp` wires services and the Chi router; worker startup is deferred to `Start`, allowing HTTP tests to use `app.Router` without starting loops.

- Domain packages such as `users`, `nodes`, and `configprofiles` use handlers/services backed by GORM. Other domains register handlers directly against the database; follow the surrounding package rather than imposing a uniform layer structure.
- `users.Service` persists changes and enqueues node synchronization in the same transaction. `jobs` implements a persistent transactional outbox with leased workers. Node startup/stop/retire and other commands are registered in `NewApp`. Preserve the transaction boundary when changing mutations so state and downstream work stay consistent.
- `nodes` owns node RPC clients, health/usage collection, and applying queued work. `keygen` supplies certificates/keys. Config-profile and user services share the node service for synchronization.
- `cron` runs lifecycle work; `notify` handles queued webhook/Telegram delivery; `prometheus` runs collection and the separate metrics HTTP listener.
- `subscription` handles public `/api/sub/...` requests. `subtpl` renders client formats and templates, including custom JavaScript/object-path compatibility helpers in `subtpl/js` and `subtpl/ojson`. `subtemplates` manages stored templates/page configurations; `configrender` is a separate configuration-rendering package.
- `stubs` contains substantial real feature implementations (including integrations and authentication-related functionality), despite its name. Check `stubs.RegisterRoutes` and its individual files before assuming a route is unimplemented.
- `cli` contains rescue, import, and migration workflows. Both ordinary startup and most CLI paths initialize/migrate the database; inspect `Run` before invoking administrative commands.

### HTTP compatibility

Public routes and the protected router group are registered in `server.go`; the protected group uses `middleware.Auth`. SSH WebSocket and system tools also have registrations outside that group, so preserve their own authentication paths.

Use `internal/httpx` for upstream-compatible JSON: success is commonly `{"response": ...}`, while errors contain `timestamp`, `path`, `message`, and `errorCode`. Unsupported capabilities use HTTP 501 and `GW501`. `middleware.ContractStatus` aligns successful status codes with the pinned contract; assess the final router response, not just the status written inside a handler.

`internal/contracts` contains embedded endpoint/scope data and scope lookup rules. `AdminOnly` restricts specific API prefixes. Changes to routes or authorization need corresponding parity/security coverage, not just handler tests.

## Database constraints

- `database.AutoMigrate` is a project wrapper: it applies numbered, embedded SQL migrations and seeds defaults. It does **not** invoke GORM's destructive type reconciliation. Changing a model alone does not migrate the schema.
- Add schema changes under `internal/database/migrations/sqlite/` and `postgres/`. The runner sorts filenames, records them in `gowave_migrations`, and executes statements **one non-comment line at a time**. Preserve that format. Its special `ADD COLUMN table column definition` syntax checks whether the column already exists.
- Imported upstream database types are deliberately preserved. PostgreSQL migration handling includes matching imported foreign-key types; examine migration and schema-export tests before changing existing types or relations.
- SQLite enables foreign keys, WAL, and a busy timeout, and limits the pool to one connection. Use the transaction handle inside transaction callbacks; separate database access can contend for that single connection.
- Timestamps are UTC: `Run` sets `time.Local = time.UTC`, GORM uses UTC `NowFunc`, and `testdb.Open` mirrors production. This matters for SQLite text ordering and upstream ISO timestamp parity.

## Frontend patterns

`src/svelte/main.ts` mounts `App.svelte`, which provides TanStack Query, notifications and the router. Routes in `src/svelte/router.ts` load dashboard screens on demand. Components and queries are grouped by feature in `src/svelte/`.

- Feature queries use `@tanstack/svelte-query`. The helpers in `src/svelte/commands.ts` validate request and response bodies with schemas from the pinned backend contract.
- `shared/api/axios.ts` owns backend-domain selection, authorization headers, browser-client headers, and logout on 401. Production defaults to `window.location.origin`; `DOMAIN_OVERRIDE=1` forces the compiled backend domain. Vite injects `DOMAIN_BACKEND`, `DOMAIN_OVERRIDE`, and `NODE_ENV` at build time.
- The sample frontend environment uses an empty `DOMAIN_BACKEND` and `DOMAIN_OVERRIDE=0`, so development and preview requests use Vite’s proxy to the Go default port **3000**. Remote APIs require a full `DOMAIN_BACKEND` and `DOMAIN_OVERRIDE=1`. Do not pin `NODE_ENV` in frontend environment files.
- TypeScript paths for `@shared`, `@entities` and `@public` are declared in `tsconfig.json`.
- Components use scoped Svelte styles, shared panel controls in `src/svelte/ui`, and CSS modules for shell and dashboard layouts. Keep exact CSS module declarations current with `just css-types`.
- Translations live in `public/locales`. `just i18n-types` regenerates `@types/resources.ts` from English resources. Translations are maintained locally.

### UI consistency

- Before changing a screen, inspect `frontend/src/svelte/ui/` and find an existing screen with the same interaction pattern. Use it as the visual reference.
- Reuse the existing layout, components, theme tokens, spacing, typography, action placement, responsive behavior and accessible states.
- For entity lists, inspect `ConfigProfiles.svelte`, `EntityCard.svelte` and `EntityCount.svelte`. Use `ActionMenu` and `ActionMenuItem` for actions. For editor validation and application results, inspect `XrayEditor.svelte`, `CheckerStatus.svelte` and `ConfigApplyStatus.svelte`. Treat validation and deployment as separate states.
- Prefer composing existing components such as `EntityFormDialog`, `TextInput`, `Tabs`, `RouteLoading`, `QueryError` and `EmptyState`. Extract shared presentation when multiple screens implement the same pattern. Keep domain logic with its current owner.
- Preserve all supported themes, keyboard navigation, localization and focus behavior. Do not introduce a new visual language without explicit user approval.
- Compare changed screens with their reference in a browser at desktop and mobile widths. Verify loading, empty, success and error states where applicable. Report any states that could not be verified.

## Tests and fixtures

Backend tests live beside their packages. `internal/server` includes route parity, response probes, mutation probes, and review/security behavior tests. Use `testdb.Open(t)` for migrated isolated databases and `server.NewApp`/HTTP test helpers for router behavior.

Subscription parity tests compare output against committed upstream fixtures under `internal/subtpl/testdata` and `internal/subscription`. The TypeScript scripts in `scripts/subscription-diff` explain how to generate matrix, golden, crypto, YAML, and JavaScript vectors. Ordinary Go tests use the committed fixtures.

For fixture regeneration, `setup-upstream.sh <work-dir>` extracts a pinned upstream commit from `UPSTREAM_REPO` (or the default local checkout), migrates its `package-lock.json` with `bun pm migrate`, installs from the migrated lock with `--frozen-lockfile`, and generates the Prisma client. Use the printed `UPSTREAM_DIR` with the documented Bun generator commands. Rendering pins time and randomness, so preserve `TZ=UTC` when refreshing golden outputs.

## Runtime and deployment gotchas

- Go configuration loads `.env` and `../.env` relative to the working directory. `APP_SECRET` must be private and at least 32 characters; startup rejects known placeholder values. Optional notification settings also have validation gates. Consult `backend/config/config.go` rather than assuming every variable in `.env.sample` is consumed.
- Defaults are API port 3000 and metrics port 3001. PostgreSQL is inferred from a PostgreSQL DSN when `DB_DRIVER` is absent; otherwise SQLite is the default.
- The frontend is **not embedded in the Go binary**. `NewApp` searches, in order, `./frontend/dist`, `./dist`, `../frontend/dist`, `./static`, `/opt/gowave/frontend/dist`, and `/opt/gowave/dist`. The first existing directory wins at construction time.
- Static serving has an `/assets/` fallback to files in the static root for editor WASM/runtime/schema URLs. A `name.gz` sibling is served with `Content-Encoding: gzip` when accepted and decoded otherwise. Missing file-like requests return 404; extensionless SPA routes fall back to `index.html`. Keep this behavior when modifying asset paths or router fallback.
- The native service runs as `gowave`; `internal/serviceunit/install.sh` (embedded, run by `gowave service install`) keeps `gowave-server` and `frontend/` root-owned, makes the install directory `root:gowave` with the sticky bit for SQLite files, and installs `gowave-update.path`/`.service`. In-panel updates only drop `/run/gowave/update-request`; the root helper `gowave update apply <dir>` verifies `SHA256SUMS` and refuses to run unless its binary and directory are root-controlled. Never make code paths writable by the service account: root executes the same binary for installer and CLI commands. Running the server as root only logs a warning; root services are not migrated automatically.
- Running the executable as root attempts to create/update `/usr/local/bin/gowave`. `scripts/migrate-node.sh` is a privileged systemd installer for a separate Gowave Node binary and can stop a Docker node; it is not a local development setup script.
- `.github/workflows/release.yml` triggers on `v*` tags. Dev builds run on pushes to `main` whose head has no `v*` tag, or by manual dispatch. Both workflows run `ci.yml` and use `build.yml` to package a frontend tarball and Linux amd64/arm64 backend binaries, verify the embedded version with `--version`, and hand off the assets with `SHA256SUMS`. They also publish multi-arch images to `ghcr.io/<owner>/gowave`. Version tags containing `-` become pre-releases.
- The release version comes from the Git tag or the version supplied when dispatching a release candidate. Use `vMAJOR.MINOR.PATCH` with an optional SemVer prerelease suffix such as `-rc.1` or `-beta.1`. Leave `frontend/package.json` at `0.0.0`. The dashboard reads the running version from the backend.
- From the commit you want to release, run `just bump` for a patch or `just bump minor` or `just bump major` for a larger release. The recipe calculates the version from the latest stable tag on `origin`, tags `HEAD`, and pushes the tag to trigger the release workflow. The `patch-rc`, `minor-rc`, and `major-rc` modes start at `-rc.1` or increment the highest RC number for that version on `origin`. Push any local release tag newer than the latest tag on `origin` before running `just bump`.
- To publish a release candidate, open **Actions → Release Candidate → Run workflow** and select the source branch under **Use workflow from**. The branch must contain the release workflows. Enter a version such as `v1.4.0-rc.1` and run it. CI, release assets, and the Docker image use the dispatch commit. It tags that commit and records the branch and full SHA in the GitHub pre-release. The RC image tag is `1.4.0-rc.1`.

## Branding and dashboard location

Use Gowave for project-owned names. Preserve dependency identifiers, license attribution, and the exact legacy protocol/database/migration identifiers recorded in `scripts/branding-allowlist.json`; run `bun scripts/check-branding.ts` after changes. `PANEL_BASE_PATH` moves only dashboard routes and static assets; API and public subscription URLs remain unchanged.
