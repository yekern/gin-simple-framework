# Repository Guidelines

## Project Overview

`gin-simple-framework` is a Go web/application framework inspired by laravel-go, wrapping gin, GORM, go-redis, and other components behind project-native facades. One deployable binary serves the HTTP server, CLI commands, queue workers, and scheduler.

This repo is **docs-first**:

- `docs/` contains 19 module design documents, `docs/configuration.md`, and `docs/tasks.md` (T01–T86, 86 tasks, the single source of truth for task status).
- All framework modules, examples, and generators are implemented; examples and generated projects compile and run. Design docs are marked `已实现`; `docs/tasks.md` is `已确认`.
- **T01–T86 are complete**; wait for user confirmation before starting new work.

## Architecture & Data Flow

- **Explicit wiring, no global singletons**: entry points create `config.Env`, call each component's `ConfigFromEnv(env)`, check `env.Err()` once, then pass component configs/instances explicitly.
  ```go
  env := config.NewEnv(".env")
  webCfg := web.ConfigFromEnv(env)
  if err := env.Err(); err != nil { ... }
  r, err := routing.New(webCfg)
  ```
- **Config split**: `APP_*` (`APP_NAME`, `APP_ENV`, `APP_DEBUG`, `APP_TIMEZONE` default `Asia/Shanghai`, `APP_LOCALE`, `APP_FALLBACK_LOCALE`) are read through `config.AppFromEnv(env)`. Each subsystem owns a value-type `Config` + `ConfigFromEnv(env)` with its own prefix (`HTTP_*`, `DB_*`, `REDIS_*`, `CACHE_*`, `QUEUE_*`, `SCHEDULE_*`, `FILESYSTEM_*`, `JWT_*`, `LOG_*`). No global all-in-one config struct.
- **HTTP is two packages**: `web` owns `Context` (embeds `*gin.Context`), handler wrapping, unified `{code, msg, data}` responses, middleware, CORS, and `Server`. `routing` depends on `web` (never the reverse) and owns engine/groups/routes/constraints/resources/fallback. Business code imports `web`; route registration imports `routing`.
  - Handlers are `func(*web.Context) (any, error)`; an adapter emits the success/error envelope. Raw responses return `(nil, nil)`.
  - Middleware keeps gin's `gin.HandlerFunc` signature; native gin middleware mounts directly.
- **Database**: multi-connection `database.Manager`; driver-agnostic `DB_*` fields; SQLite is pure Go (`glebarez/sqlite` + `modernc.org/sqlite`, never cgo). Project-owned schema builder per dialect; migrations are one file with Up/Down; one factory file per model.
- **Redis/cache/queue**: `redis.Manager` handles standalone/sentinel/cluster and exposes Lua primitives. Cache and queue are driver registries selected by config (no `if/switch` dispatch). Built-in queue drivers are Redis and Database only.
- **Auth**: single Laravel-style guard; JWT component is opt-in and manually wired. Access token is JWT; refresh token is opaque, hashed server-side, and consumed atomically.
- **Schedule**: a short-lived process runs every minute and claims due tasks (multi-instance safe). Sync mode changes execution ordering only, not failure handling.
- **App assembly**: framework `app` package (`app/app.go`, `app/packages.go`) wires `Options` and `Package`/`CommandPackage` values with config-driven built-in modules; feature slices (routes, handlers, jobs, seeders) stay plain packages.
- **Logging**: all application code and examples use the project logging component (slog-based), never stdlib `log`/`log.Fatal`. Context propagation uses `logging.Into`/`logging.From`.

## Key Directories

```text
app/             Framework application assembly (Options/App/New/Run/Package/CommandPackage)
cmd/gsf/         Scaffold and make CLI (cobra)
config/ logging/ i18n/ validation/ web/ routing/ database/
redis/ cache/ queue/ schedule/ auth/ filesystem/ console/   Framework packages
str/ collection/ cast/ datetime/  Utility packages
scaffold/        Project generator + embedded templates
docs/            docs/README.md index; module designs; docs/tasks.md (T01–T86)
docs/reviews/    Read-only dated review snapshots (never edited)
examples/        Runnable examples per module; examples/app is the single-binary skeleton
go.mod, go.sum   Module definition and dependency hashes
```

All packages above are implemented and documented in their module design files.

## Development Commands

No Makefile, CI, or build scripts exist; acceptance commands live in `docs/tasks.md`.

```bash
# Package tests
go test -count=1 -v ./<pkg>
go test -race -count=1 ./<pkg>        # required for concurrency tests

# Example builds
go build ./examples/...

# Static checks
go vet ./<pkg>
gofmt -l .

# Full acceptance (docs/tasks.md §6)
go test -count=1 ./...
go test -race -count=1 ./logging ./i18n ./redis ./cache ./queue ./schedule ./auth
CGO_ENABLED=0 go test -count=1 ./database ./queue ./auth
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./...
go vet ./...
test -z "$(gofmt -l .)"
```

## Code Conventions & Common Patterns

- **Go style**: modern idiomatic Go (generics, small single-capability interfaces, value configs, embedding) over Java-style layering. No interface+impl boilerplate, no container-managed lifecycle, no global driver registries.
- **Task workflow (mandatory)**:
  - Do one task from `docs/tasks.md` at a time; after completing and verifying it, stop and wait for confirmation.
  - Before a module's first task, confirm its `docs/<module>.md` status to `已确认`; set `已实现` when the module is done. Design docs own defaults, env keys, file layouts, and acceptance test names.
  - If implementation conflicts with a design doc, fix/confirm the doc first; never silently change contracts.
  - Update the task row to `已完成` only after the exact acceptance command passes. Statuses: `待开始` / `进行中` / `已完成` / `阻塞` / `取消`.
  - Do not commit, push, create/delete branches, or run destructive git commands unless the user explicitly asks. Do not refactor unrelated code or upgrade deps as part of a task.
  - Test names are defined in the module design's acceptance table; do not invent or rename them in `docs/tasks.md`.
- **Constructors and options**: constructors are `NewX(...) *X`; component config functions return values (`XxxConfigFromEnv(env *config.Env) XxxConfig`). Functional options (`WithTranslator`, `WithDefaultLocale`, etc.) are used where designs specify them.
- **Config behavior**: real env vars beat `.env`; later files beat earlier files; missing files are ignored; explicitly set empty strings count as set (typed parsing fails and records an error). Keys are uppercase snake case. `APP_DEBUG` is the only debug switch; `LOG_LEVEL` is independent. `.env.example` stays minimal (required keys + deployment overrides) with comments pointing to module docs; `.env` is gitignored.
- **Error handling**: wrap causes with `fmt.Errorf("...: %w", err)`; aggregate with `errors.Join` or custom multi-errors implementing `Unwrap() []error` (see `config/env.go`). `config.Env` errors never include config values. Check aggregated `env.Err()` once at startup.
- **Concurrency**: shared mutable state must be guarded (e.g. `config.Env` error state uses `sync.Mutex`). Tests for concurrency requirements must run with `-race`.
- **Docs**: design docs start with `> 状态：草稿|评审中|已确认|已实现|已废弃｜日期：YYYY-MM-DD`; filenames are lowercase kebab-case with no numeric prefixes. One fact lives in one place: defaults/keys in module docs, task status only in `docs/tasks.md`. New docs must be added to `docs/README.md`.

## Important Files

- `go.mod`, `go.sum` — module `github.com/yekern/gin-simple-framework`, Go 1.27.3; key direct deps include gin, GORM + pure-Go SQLite, go-redis, AWS SDK v2, validator/v10, godotenv, JWT, cobra
- `config/env.go` — `Env` API; `config/env_test.go` — env config tests and helper patterns
- `docs/README.md` — documentation index
- `docs/tasks.md` — task list, dependencies, acceptance commands, status (T01–T86 complete)
- `docs/*.md` — module design docs (all `已实现`); `docs/config.md` owns env config design
- `examples/config/main.go`, `examples/config/.env.example` — config example usage
- `examples/app/cmd/app/main.go` — single-binary example entry
- `app/app.go`, `app/packages.go` — framework application assembly (`Options`/`App`/`New`/`Run`/`Package`/`CommandPackage`)
- `examples/app/internal/routes/routes.go`, `handler/user.go` — route/handler conventions
- `.gitignore` — ignores `.env*` (except `.env.example`), `storage/`, logs, SQLite files, test/build artifacts

## Runtime/Tooling Preferences

- **Go 1.27.3**, module `github.com/yekern/gin-simple-framework`. Standard Go toolchain only; no Makefile, linter config, or CI.
- **Dependencies**: keep third-party surface minimal; direct deps cover gin, GORM, pure-Go SQLite, go-redis, AWS SDK v2, validator/v10, godotenv (via `godotenv.Parse` per file), JWT, cobra, and utility libs. Third-party libraries are wrapped behind project facades so business code uses project types. Mentioned native exception: gin middleware mounts directly.
- **No CGO**: SQLite tests/builds run with `CGO_ENABLED=0`; do not use `mattn/go-sqlite3` or `gorm.io/driver/sqlite`.
- **Test doubles**: unit tests use pure-Go SQLite, miniredis, `httptest`, in-memory/fake drivers; real service integration tests only run when env vars such as `TEST_MYSQL_DSN`, `TEST_POSTGRES_DSN`, or `TEST_S3_*` are set.
- **Single artifact**: HTTP/CLI/queue/scheduler all live in one binary; examples under `examples/` compile against the implemented project packages.

## Testing & QA

- **Framework**: stdlib `testing` only (no testify). Tests live next to code in package-internal files (`package config`), allowing access to unexported behavior.
- **Existing patterns** (`config/env_test.go`):
  - `Test<Feature>` names must match design-doc acceptance names; group cases with `t.Run("lowercase phrase", ...)`.
  - Helpers use `t.Helper()`. `unsetEnv(t, keys...)` saves/unsets/restores in `t.Cleanup` to isolate host env; use namespaced keys like `GOFRAMEWORK_T01_*`. Also use `t.Setenv`, `t.TempDir()`, `t.Chdir`.
  - Assert error key presence, absence of secret/value leakage, `errors.Is`/`errors.As` reachability, and idempotence of repeated checks.
- **Acceptance rules**:
  - Every listed test must actually run: use `go test -count=1 -v ... -run '...'` and verify `=== RUN` + `PASS`; **0 matching tests is a failure even if exit code is 0**.
  - External integration tests must remain in acceptance commands, `t.Skip` when env is unset, and be reported as skipped.
  - Example build checks are assigned to specific tasks (see `docs/tasks.md`); T47/T48 are final build checks only and should not require code edits.
  - Tasks with concurrency requirements must run `go test -race -count=1` in that task.
- **Final gate (T52)**: full test suite, race subset, `CGO_ENABLED=0` tests/build, `go vet ./...`, `gofmt` clean, non-empty `CHANGELOG.md`, no `草稿` status in design docs, and valid relative links in `docs/`.
