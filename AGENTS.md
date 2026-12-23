# Repository Guidelines

## Project Overview

`gin-simple-framework` is a Go web/application framework (module `github.com/yekern/gin-simple-framework`, Go 1.27.3, no CGO) that wraps gin, GORM, go-redis, and other components behind project-native facades. One deployable binary serves the HTTP server, CLI commands, queue workers, and scheduler.

This repo is **docs-first**:

- `docs/` holds 20 module design documents plus `docs/configuration.md` (all env vars), `docs/tasks.md` (active task plan; single source of truth for open task status), and `docs/archive/tasks-completed.md` (T01–T102 completed phases, read-only).
- All framework modules, examples, generators, and scaffolding are implemented; design docs are `已实现`; `docs/tasks.md` is `已确认`. **T01–T102 are complete — wait for user confirmation before starting new work.**
- Tooling is Go packages only: `cmd/gsf` (cobra CLI) and `scaffold` (embedded templates + generators). No Makefile, CI, lint config, or shell scripts. Root `README.md` is the user-facing entry point; `LICENSE` is MIT.

## Architecture & Data Flow

- **Explicit wiring, no global singletons/container.** Entry points fill an `app.Options` table and call `app.Run(ctx, args, opts)`; `app.New` reads config, assembles built-ins by config presence, and `Run` selects the process role (default subcommand `serve`).
- **Config**: `config.NewEnv(files...)` reads real env + `.env` (real env wins; later files beat earlier; missing ignored; explicitly empty counts as set). Each subsystem owns a value-type `Config` + `ConfigFromEnv(env)`. Check `env.Err()` **once** at startup; errors carry keys/reasons, never values.
- **Activation by config prefix** (`env.HasPrefix`): any `DB_*` enables Database, any `QUEUE_*` enables Queue, any `REDIS_*` or cache/queue selecting `redis` enables Redis. Cache (default `memory`) and Filesystem (default `local`) are always assembled. `Options.Packages` is only for custom extensions (its `Configure(env)` runs before `env.Err()`, `Init` after built-ins). Auth is opt-in and not assembled by `app`.
- **Package list**: `app` (assembly: `Options`/`App`/`New`/`Run`/`Package`/`CommandPackage`), `config` (`Env`, `AppFromEnv`), `logging` (slog-based: `Into`/`From`, text/JSON, daily/single rotation in `APP_TIMEZONE`), `i18n`, `validation`, `web` (Context embeds `*gin.Context`, `Success`/`Fail` envelope, `Wrap`, middleware, CORS, `Server`), `routing` (depends on `web`, never reverse; `Engine`, groups, named routes, constraints, resources, `Fallback`, `Without`, `Build`), `database` (`Manager` multi-connection, shared `Dialect` adapter, own dialect schema builder, migrations one file per Up/Down, `Faker`/`Factory`/`Seeder`), `redis` (`Manager`, `Client` key-prefix + Lua/locks), `cache`, `queue`, `schedule`, `auth`, `filesystem`, `console`, `str`/`collection`/`cast`/`datetime`.
- **HTTP is two packages**: business code imports `web`; route registration imports `routing`. Handlers are `func(*web.Context) (any, error)`; the adapter emits `{"code","msg","data"}` on success or error. Raw endpoints write directly and return `(nil, nil)`. Middleware keeps native `gin.HandlerFunc`; business middleware uses `web.WrapMiddleware`, named middleware supports per-route exclusion via `Without`.
- **Driver registries** in `cache`, `queue`, `filesystem`: package-level `map` + `sync.RWMutex`, `RegisterDriver(name, factory)`; built-ins register from `init()`. Queue built-ins are `redis` and `database` only. Migrations self-register via `database.Register(id, Migration{Up, Down})` in `init()`.
- **Error conventions**: wrap with `fmt.Errorf("component: ...: %w", err)`; aggregate with `errors.Join` or `Unwrap() []error`. Sentinel errors per package. Config/errors never leak secrets.
- **Logging**: all application code and examples use `*slog.Logger` via the project `logging` component (`logging.Into`/`From`); stdlib `log`/`log.Fatal` is forbidden.
- **Config behavior**: `APP_*` (`APP_NAME`, `APP_ENV`, `APP_DEBUG` sole debug switch, `APP_TIMEZONE` default `Asia/Shanghai`/`PRC`, `APP_LOCALE`, `APP_FALLBACK_LOCALE`); subsystem prefixes `HTTP_*`, `CORS_*`, `DB_*`, `REDIS_*`, `CACHE_*`, `QUEUE_*`, `SCHEDULE_*`, `FILESYSTEM_*`, `LOG_*` (`LOG_LEVEL` independent of `APP_DEBUG`), `JWT_*`. `.env.example` stays minimal; `.env*` is gitignored.

## Key Directories

```text
app/             Framework application assembly (Options/App/New/Run/Package/CommandPackage)
config/ logging/ i18n/ validation/ web/ routing/ database/ redis/ cache/ queue/ schedule/ auth/ filesystem/ console/
str/ collection/ cast/ datetime/    Utility packages
cmd/gsf/         Cobra CLI: gsf new, gsf make (11 generator kinds)
scaffold/        Project generator + embedded templates (_template/app full, _template/mini, _template/make)
docs/            docs/README.md index; module design docs; configuration.md; tasks.md (active plan); archive/ (completed phases); reviews/ (read-only snapshots)
examples/        Runnable per-module examples; examples/app is the single-binary skeleton
go.mod, go.sum   Module definition and dependencies
```

## Development Commands

No Makefile, CI, or build scripts; acceptance commands live in `docs/tasks.md` §6.

```bash
# Package tests
go test -count=1 -v ./<pkg>
go test -race -count=1 ./<pkg>        # required for concurrency tests

# Example / CLI builds
go build ./examples/...
go build -o /dev/null ./cmd/gsf

# Static checks
go vet ./...
test -z "$(gofmt -l .)"

# Full acceptance gate (docs/tasks.md §6)
go test -count=1 ./...
go test -race -count=1 ./logging ./i18n ./redis ./cache ./queue ./schedule ./auth
CGO_ENABLED=0 go test -count=1 ./database ./queue ./auth
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./...
test -s CHANGELOG.md
```

## Code Conventions & Common Patterns

- **Go style**: modern idiomatic Go (generics, small single-capability interfaces, value configs, embedding). No interface+impl layering, no container lifecycle, no global driver registries by hand.
- **Constructors/options**: `NewX(...) *X`; config functions return values (`XxxConfigFromEnv(env *config.Env) XxxConfig`); functional options where designs specify (`WithTranslator`, `WithDefaultLocale`, ...).
- **HTTP context**: `*web.Context` exposes business helpers (`Success`, `Fail`, `BindAndValid`, `UserID`); binding uses native gin `ShouldBindJSON` in controllers.
- **Concurrency**: guard shared mutable state (`sync.Mutex`/`RWMutex`); managers' `Close` must be idempotent.
- **DB/Redis**: multi-connection managers; `*_CONNECTIONS` list (first = default), named connections inherit unprefixed `*_*` then `<PREFIX>_<NAME>_*`. MySQL/Postgres/Redis connections are lazy (no startup ping); **SQLite is the exception** (opening touches the file / runs a version query). SQLite is pure Go: `glebarez/sqlite` + `modernc.org/sqlite`; never `mattn/go-sqlite3` or `gorm.io/driver/sqlite`.
- **Schema/migrations**: project-owned schema builder per dialect (comments emitted in all dialects); one file declares both Up/Down; migrations target whole tables or individual columns.
- **Queue**: `Queue` mints job IDs before encoding; envelope fields `id`, `job`, `data`, `dispatched_at`; retry/DLQ policy lives in the worker.
- **Cache**: payload cap 65535 bytes (DB driver), key hashes fixed-size, case-sensitive prefix clear; TTL rounded up to ms.
- **CLI**: `gsf new [--module][--no-tidy][--mini] <dir>` (default full template; `--mini` minimal); `gsf make <kind> <Name>` with kinds `model, migration, repo, service, handler, job, task, command, factory, seeder, middleware`, optional subpackage path (`admin/user`), migration `--create`/`--table` mutually exclusive. Generators only create new files, never patch existing ones, fail on existing targets, no force flag; project root found by walking up to `go.mod`.
- **Task workflow (mandatory)**:
  - Do one task from `docs/tasks.md` at a time; after verifying it, stop and wait for confirmation.
  - Before a module's first task, confirm its `docs/<module>.md` status to `已确认`; set `已实现` when the module is done. Design docs own defaults, env keys, file layouts, and acceptance names; if implementation conflicts with a design doc, fix/confirm the doc first.
  - Flip a task row to `已完成` only after the exact acceptance command passes. Statuses: `待开始` / `进行中` / `已完成` / `阻塞` / `取消`.
  - Do not commit, push, create/delete branches, or run destructive git commands unless explicitly asked. Do not refactor unrelated code or upgrade deps inside a task.
- **Docs**: design docs start with `> 状态：草稿|评审中|已确认|已实现|已废弃｜日期：YYYY-MM-DD`; filenames lowercase kebab-case, no numeric prefixes; new docs must be linked in `docs/README.md`; one fact in one place (open task status only in `docs/tasks.md`; completed phases move as a block to `docs/archive/tasks-completed.md`; config keys/defaults in module docs). `CHANGELOG.md` records only landed work, with a version bump at closeout tasks; current version `1.13.0`.

## Important Files

- `go.mod`, `go.sum` — module `github.com/yekern/gin-simple-framework`, Go 1.27.3; direct deps gin, gin-contrib/cors, GORM + MySQL/Postgres drivers + `glebarez/sqlite`, go-redis v9, AWS SDK v2 S3, validator/v10, godotenv, JWT v5, cobra, `x/crypto` (bcrypt), `x/sync` (singleflight), `gofrs/flock`, `miniredis` (tests only)
- `app/app.go`, `app/packages.go` — application assembly (`Options`, `App`, `New`, `Run`)
- `config/env.go` — `Env` API and `AppFromEnv`; `config/env_test.go` — env test helpers (`unsetEnv`, etc.)
- `web/context.go`, `web/handler.go`, `web/error.go`, `web/server.go`; `routing/engine.go`, `routing/route.go`, `routing/group.go`
- `database/config.go`, `database/open.go`, `database/schema.go`, `database/migrate.go`
- `logging/logging.go`, `logging/config.go`, `logging/writer.go`
- `console/console.go`, `console/commands/`
- `cmd/gsf/main.go`, `cmd/gsf/new.go`, `cmd/gsf/make.go`; `scaffold/scaffold.go`, `scaffold/make.go`
- `examples/app/cmd/app/main.go`, `examples/app/internal/routes/routes.go`, `examples/app/internal/handler/user.go`
- `README.md`, `LICENSE` (MIT); `docs/README.md` (index), `docs/tasks.md` (open task status), `docs/archive/tasks-completed.md` (completed phases, read-only), `docs/configuration.md` (env summary), `docs/app.md`, `docs/config.md`, `docs/database.md`, and the remaining module design docs in `docs/*.md`
- `.gitignore` — ignores `.env*` except `.env.example`, `storage/`, logs, SQLite files, artifacts

## Runtime/Tooling Preferences

- **Go 1.27.3**, standard toolchain only, no vendoring; `go mod tidy` only from scaffold E2E.
- **No CGO**: SQLite tests/builds run with `CGO_ENABLED=0`; cross-compile must pass `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./...`.
- **Third-party surface**: keep minimal; wrap libraries behind project facades. Native gin middleware is the deliberate exception (mounts directly). Cobra is scoped to `cmd/gsf`; `console` keeps its own stdlib-`flag` implementation.
- **Tests need no external services** by default: pure-Go SQLite, miniredis, `httptest`, fake drivers. Real service tests run only when env vars are set (see below).
- **Single artifact**: HTTP/CLI/queue/scheduler all share one binary; `examples/app` and the full scaffold default to SQLite + memory cache + database queue + local filesystem (no Redis required).

## Testing & QA

- **Framework**: stdlib `testing` only (no testify). Tests live beside code (`*_test.go`, internal package) except two `database_test` files.
- **Naming**: top-level `Test<Feature>` names must match the module design's acceptance table and `docs/tasks.md`; group cases with `t.Run("lowercase phrase", ...)`, commonly via table loops.
- **Acceptance rules**:
  - Commands carry `-count=1 -v` and a `-run` regex; verify `=== RUN` + `PASS`; **0 matching tests is a failure even if exit code is 0**.
  - External integration tests (`TEST_MYSQL_DSN`, `TEST_POSTGRES_DSN`, `TEST_REDIS_SENTINEL_ADDRS`/`TEST_REDIS_CLUSTER_ADDRS`, `TEST_S3_*`) stay in acceptance commands, `t.Skip` when unset, and are reported as skipped.
  - Concurrency requirements run `go test -race -count=1` in the task's acceptance.
  - Example builds are assigned to tasks (T05/T06/T12/.../T53/T59); full examples build also at the gate.
- **Helpers/isolation**: `t.Helper()`; cleanup via `t.Cleanup`; `unsetEnv(t, keys...)` saves/unsets/restores host env; `t.Setenv`, `t.TempDir`, `t.Chdir`; restore global state (`slog.SetDefault`, registries, test drivers) in cleanup; namespaced keys like `GOFRAMEWORK_T01_*`.
- **Test doubles**: pure-Go SQLite (`:memory:`/temp file), `miniredis.RunT(t)`, `httptest.NewRecorder`, in-process S3 stub, fake queue/cache drivers registered via `RegisterDriver`, GORM DryRun SQL recorder for schema tests, `fakePackage`/`fakeCommandPackage` in `app/app_test`.
- **Coverage**: no thresholds or coverage tooling defined.
