# SQL 方言适配器（`database.Dialect`）

> 状态：已实现｜日期：2026-12-23
> 关联代码：`database/dialect.go`、`database/dialect_test.go`、`database/schema.go`、`database/schema_sql.go`、`cache/database.go`、`queue/database.go`、`auth/refresh_database.go`
> 契约：新增导出类型/方法；不改变现有 SQL 行为、错误语义与配置键
> 取代：无｜被取代：无
> 确认记录：Q-01～Q-05 按默认决策确认（2026-12-23）
> 实现记录：T100（`database.Dialect` 与 Schema 复用）、T101（cache/queue/auth 迁移）（2026-12-23）

## 1. 背景与问题

审查记录中“SQL 方言 helper 分散”一项指出：同一个 `mysql` / `postgres` / `sqlite` 方言知识在多个模块各自维护，新增方言能力或调整方言细节时需要同步改多处，容易漏改或产生不一致：

- `database/schema_sql.go`：`quoteIdentifier`、`quoteTable` 维护标识符引用规则；`database/schema.go` 的 `validateDialect` 维护方言白名单。
- `cache/database.go`：`cacheQuoteIdentifier`、`cacheRebindPlaceholders` 维护引用与 `?`→`$n` 占位符重写。
- `queue/database.go`：`rebindPlaceholders` 再次实现 `?`→`$n` 重写。
- `auth/refresh_database.go`：`Consume` 内联方言 `switch` 判断 `DELETE ... RETURNING`（SQLite/PostgreSQL）与 `SELECT ... FOR UPDATE`（MySQL）。

这不是业务 SQL 重复，而是**方言原语分散**：方言识别、标识符引用、占位符重写、能力判断应在 `database` 包只有一份定义。

## 2. 目标 / 非目标

**目标**

- 在现有 `database` 包新增轻量导出的 `Dialect` 值类型及少量方法，作为 MySQL / PostgreSQL / SQLite 方言原语的唯一来源。
- `database/schema_sql.go`、`database/schema.go`、`cache/database.go`、`queue/database.go`、`auth/refresh_database.go` 改用该适配器，删除各模块重复的方言识别/引用/占位符 helper。
- 保持现有 SQL 语句、执行结果、错误文本与测试断言不变；新 API 有独立单元测试。

**非目标**

- 不改用 GORM model、`AutoMigrate` 或 GORM clause 重写 cache/queue/auth；不把显式事务、乐观 CAS、租约条件 UPDATE、`RowsAffected` 语义交给 ORM。
- 不统一各模块的业务 SQL 形状：cache 的方言 upsert、queue 的 reserve/lease SQL、auth 的 consume 两套策略仍留在各自模块。
- 不新增顶层包，不引入查询构造器/SQL AST，不新增方言（仍只有 `mysql` / `postgres` / `sqlite`）。
- 不改变 `database/schema.md` 已约定的 `Schema.Exec` 占位符规则（仍由调用方按方言手写，不自动改写）。
- 不改变 cache/queue/auth/公开 API 语义、配置键、错误码；不改变 `database.Schema` 生成的 DDL。

## 3. 角色与权限

无。仅框架内部共享库能力，不新增权限、配置项或命令行入口。

## 4. 可验收需求

- **FR-01 方言类型与解析**：`database` 导出 `Dialect` 值类型、三个常量（`DialectMySQL`/`DialectPostgres`/`DialectSQLite`）；`ParseDialect(name string) (Dialect, bool)` 精确匹配小写方言名，未知/空名返回 `false`；`DialectorName(db *gorm.DB) string` 在 `db` 或 `Dialector` 为 nil 时返回空串，否则返回 `db.Dialector.Name()`。
- **FR-02 标识符引用**：`Dialect.QuoteIdentifier(name string) string` 对 MySQL 使用反引号、对 PostgreSQL/SQLite 使用双引号，标识符内相同引号按方言双写转义；行为与现有 `database`/`cache` 实现一致。
- **FR-03 占位符重写**：`Dialect.RebindPlaceholders(query string) string` 仅对 PostgreSQL 把每个 `?` 依次替换为 `$1`、`$2`…；MySQL/SQLite 原样返回；不解析 SQL 字面量/注释，保持现有逐字节替换行为。
- **FR-04 能力判断**：`Dialect.SupportsDeleteReturning() bool` 对 SQLite/PostgreSQL 返回 `true`、MySQL 返回 `false`，供 auth 选择 consume 策略。
- **FR-05 Schema 复用**：`database/schema_sql.go` 标识符引用委托 `Dialect.QuoteIdentifier`；`Schema.validateDialect` 使用 `ParseDialect` 校验并保留 `ErrUnsupported` 包装与现有错误文案；`Schema.Exec` 行为不变。
- **FR-06 调用方迁移**：cache/queue 的 `resolve` 返回 `database.Dialect`，删除 `cacheQuoteIdentifier`/`cacheRebindPlaceholders`/`rebindPlaceholders`，改用 `Dialect` 方法；auth `Consume` 用 `ParseDialect` + `SupportsDeleteReturning` 替代内联方言 switch；不支持方言的错误分类与模块前缀文案保持不变。
- **FR-07 测试与文档**：新增 `database/dialect_test.go` 的 `TestDialect` 覆盖解析、nil 安全、引用转义、占位符重写与能力判断；cache/queue/auth/schema 现有测试全部通过；实现完成后同步相关模块文档、`docs/tasks.md` 与 `CHANGELOG.md`。

## 5. 边界与失败

- **不支持的方言名**：由各调用方保留自己的错误分类与文案：
  - cache：`cache: unsupported database dialect %q`
  - queue：`queue: unsupported database dialect %q`
  - auth：`auth: consume database refresh token: unsupported dialect %q`
  - schema：包装 `database.ErrUnsupported` 并带 `dialect %q`
  - 适配器本身只返回 `(Dialect, bool)`，不替调用方决定错误前缀。
- **nil 连接/`Dialector`**：`DialectorName(nil)`、`DialectorName(&gorm.DB{})`（内嵌 `Config` 为 nil）或 `DialectorName(db with nil Dialector)` 返回 `""`，随后 `ParseDialect("")` 返回 `false`；不 panic。
- **零值或非法 `Dialect`**：只保证 `ParseDialect` 成功后调用方法；`QuoteIdentifier`/`RebindPlaceholders`/`SupportsDeleteReturning` 对零值不 panic（按非 MySQL/非 PostgreSQL 的安全默认处理）。
- **占位符**：`RebindPlaceholders` 只替换 `?` 字符，沿用现有实现，不处理字符串常量中的 `?`；cache/queue 继续使用预改写查询，auth raw SQL 继续交给 GORM 绑定 `?`，不改变 SQL 发送方式。
- **Schema.Exec**：仍不自动改写占位符，用户按 [schema.md](schema.md) 约定写 MySQL/SQLite `?` 或 PostgreSQL `$1/$2`。
- **失败语义**：本次不改变事务、重试、唯一冲突判断、租约或幂等逻辑；错误出现时仍返回原错误。

## 6. 设计

### 6.1 API（`database/dialect.go`）

```go
package database

import "gorm.io/gorm"

type Dialect string

const (
	DialectMySQL    Dialect = "mysql"
	DialectPostgres Dialect = "postgres"
	DialectSQLite   Dialect = "sqlite"
)

// ParseDialect 校验 gorm dialector 名；仅接受小写 mysql/postgres/sqlite。
func ParseDialect(name string) (Dialect, bool)

// DialectorName 返回 db.Dialector.Name()；db 或 Dialector 为 nil 时返回 ""。
func DialectorName(db *gorm.DB) string

// QuoteIdentifier 按方言引用并双写转义标识符。
func (d Dialect) QuoteIdentifier(name string) string

// RebindPlaceholders 在 PostgreSQL 下把 ? 依次替换为 $1、$2…；其他方言原样返回。
func (d Dialect) RebindPlaceholders(query string) string

// SupportsDeleteReturning 报告是否支持 DELETE ... RETURNING（SQLite/PostgreSQL 为 true）。
func (d Dialect) SupportsDeleteReturning() bool
```

### 6.2 各文件改动映射

| 文件 | 现状 | 迁移后 |
|---|---|---|
| `database/schema_sql.go` | 私有 `quoteIdentifier(dialect, name)` 拼接引号 | 委托 `Dialect(dialect).QuoteIdentifier(name)`；`quoteTable` 继续按 `.` 分段调用；DDL 专用类型映射与 `quoteStringLiteral` 留在 schema |
| `database/schema.go` | `NewSchema` 手工取 `db.Dialector.Name()`；`validateDialect` 内联 switch | `NewSchema` 用 `DialectorName`；`validateDialect` 用 `ParseDialect` 校验，失败仍返回 `fmt.Errorf("%w: dialect %q", ErrUnsupported, s.dialect)` |
| `cache/database.go` | `resolve` 返回方言字符串；`cacheQuoteIdentifier`/`cacheRebindPlaceholders`；`putSQL`/`isCacheUniqueViolation` 用字符串分支 | `resolve` 返回 `database.Dialect`；使用 `DialectorName`/`ParseDialect`；删除两个 helper；引用与占位符改调 `Dialect` 方法；upsert 与唯一冲突 switch 使用 `Dialect` 常量；`cache/database_test.go` 中对 `putSQL`/`clearPrefixSelectSQL`/`incrementSQLs` 的调用改传 `database.Dialect` |
| `queue/database.go` | `resolve` 返回方言字符串；`rebindPlaceholders`；各方法手工调用 | `resolve` 返回 `database.Dialect`；使用 `DialectorName`/`ParseDialect`；删除 helper；各 SQL 改调 `dialect.RebindPlaceholders`；表名处理不变 |
| `auth/refresh_database.go` | `Consume` 内联 `switch dialect` 分发 `consumeReturning`/`consumeLocked` | `Consume` 用 `DialectorName` + `ParseDialect`，按 `SupportsDeleteReturning()` 分发；两套 consume 实现和 raw SQL 占位符保持不变 |

### 6.3 明确不统一的部分

- cache 的 `Put` 方言 upsert 子句（MySQL `ON DUPLICATE KEY UPDATE` vs SQLite/PostgreSQL `ON CONFLICT ... DO UPDATE`）保留在 `cache/database.go`，按 `Dialect` 常量分支；不抽到 adapter 成查询构造器。
- queue 的租约/条件 UPDATE/Sizes 聚合 SQL 留在 `queue/database.go`；仅共享占位符重写。
- auth 的 `DELETE ... RETURNING`（SQLite/PostgreSQL）与 `SELECT ... FOR UPDATE`（MySQL）两套事务策略留在 `auth/refresh_database.go`；adapter 只提供能力判断。
- `database/schema_sql.go` 中具体 DDL 类型/注释/ALTER 语义保留在 `database` 包内，不因本次任务扩大到 `Dialect` 化所有内部 switch。

### 6.4 文件布局

```text
database/
├── dialect.go        # 新增：Dialect 类型、常量、解析、引用、占位符、能力
├── dialect_test.go   # 新增：TestDialect
├── schema.go         # validateDialect/NewSchema 使用方言适配器
└── schema_sql.go     # quoteIdentifier 委托 Dialect
```

不新增顶层包；`cache`/`queue`/`auth` 继续从现有 `database` 包导入。

## 7. 验收

| 场景 | 预期 | 证据 |
|---|---|---|
| 方言原语 | 解析三种方言、拒绝未知/空名、nil 安全；引用与转义正确；PostgreSQL 占位符 `$1`/`$2` 顺序正确、其他方言不变；`SupportsDeleteReturning` 三方言正确 | `go test -count=1 -v ./database -run '^TestDialect$'` |
| Schema 回归 | 三方言 Create/Table/Drop/Rename/Truncate DDL、注释与转义、SQLite 校验、错误 `ErrUnsupported` 均与现状一致 | `go test -count=1 -v ./database -run '^(TestSchemaSQL\|TestSchemaEscaping\|TestSchemaComments\|TestSchemaValidation\|TestSchemaSQLite)$'` |
| Cache 回归 | database 驱动 Get/Put/Delete/Pull/Increment/ClearPrefix、三方言 SQL 断言、唯一冲突错误重试行为不变 | `go test -count=1 -v ./cache -run '^(TestDatabase\|TestDatabaseIncrementNonUniqueError\|TestAtomic)$'` |
| Queue 回归 | DatabaseDriver Push/Reserve/Release/Renew/Delete/Clear/Sizes 与并发 Reserve 测试不变 | `go test -count=1 -v ./queue -run '^(TestDatabaseDriver\|TestDatabaseReserveReleaseInterleaving)$'` |
| Auth 回归 | DatabaseRefreshStore Create/Consume/Put/Delete 与并发/错误行为不变 | `go test -count=1 -v ./auth -run '^(TestDatabaseRefreshStore\|TestRefresh)$'` |
| 重复 helper 清理 | `cacheQuoteIdentifier`/`cacheRebindPlaceholders`/`queue.rebindPlaceholders` 不存在，cache/queue/auth 通过 `database.Dialect` 使用方言原语 | `! rg -n 'cacheQuoteIdentifier\|cacheRebindPlaceholders\|func rebindPlaceholders' cache queue` |
| 静态检查 | 编译、vet、格式通过 | `go vet ./database ./cache ./queue ./auth`；`test -z "$(gofmt -l database cache queue auth)"` |
| 文档收尾 | 新文档状态 `已实现`；`database.md`/`schema.md`/`cache.md`/`queue.md`/`auth.md` 引用同步；`README.md` 索引状态与当前阶段、`AGENTS.md` 文档数/版本、`tasks.md` 状态、`CHANGELOG.md` 1.13.0 同步 | 文档链接检查（§6 命令）；`go test -count=1 ./...`（收尾） |

外部集成测试保持原规则：`TestSchemaIntegration`、`TestRedisClusterClearPrefix`、`TestS3Integration` 等未设置环境变量时继续 `Skip`，不属于本次适配器范围。

## 8. 未决问题（已确认）

| ID | 问题 | 已确认决策 |
|---|---|---|
| Q-01 | 适配器归属：新建顶层包还是复用现有 `database` 包？ | 放在 `database/dialect.go`，不新建包：三个调用方已依赖 `database`，且 schema builder 已在 `database` 内，能保持单一来源 |
| Q-02 | 抽象边界：只统一方言原语/能力，还是连 upsert/reserve/consume 等业务 SQL 一起抽象？ | 只统一原语与能力判断；业务 SQL 留在各模块，避免做成查询构造器/ORM |
| Q-03 | auth 占位符：保持 GORM `?` 绑定，还是像 cache/queue 一样预改写为 `$n`？ | 保持现状（auth raw SQL 仍用 `?`，由 GORM 绑定）；仅接入 `ParseDialect`/`SupportsDeleteReturning` |
| Q-04 | `database/schema_sql.go` 是否把全部内部 `dialect string` switch 改为 `Dialect`？ | 不全部改写：只让引用与方言校验走 `Dialect`，DDL 专用分支留在 `database` 包内，控制重构面 |
| Q-05 | 收尾是否更新 `CHANGELOG.md` 版本？ | 是，新增 `1.13.0`：记录 `database.Dialect` 新 API 与 cache/queue/auth/schema 内部迁移，无破坏性升级步骤 |

## 9. 开发任务（已写入 `docs/tasks.md`）

| 任务 ID | 行为切片 | 主要文件 | 依赖 | 验收线 |
|---|---|---|---|---|
| T100 | 新增 `database.Dialect` 适配器并让 schema 引用/校验复用 | `database/dialect.go`、`database/dialect_test.go`、`database/schema.go`、`database/schema_sql.go` | T99 | `go test -count=1 -v ./database -run '^(TestDialect\|TestSchemaSQL\|TestSchemaEscaping\|TestSchemaComments\|TestSchemaValidation\|TestSchemaSQLite)$'`；`go vet ./database`；`test -z "$(gofmt -l database)"` |
| T101 | 迁移 cache/queue/auth 到 `database.Dialect`，删除重复 helper | `cache/database.go`、`cache/database_test.go`、`queue/database.go`、`auth/refresh_database.go` | T100 | `go test -count=1 -v ./cache -run '^(TestDatabase\|TestDatabaseIncrementNonUniqueError\|TestAtomic)$'`；`go test -count=1 -v ./queue -run '^(TestDatabaseDriver\|TestDatabaseReserveReleaseInterleaving)$'`；`go test -count=1 -v ./auth -run '^(TestDatabaseRefreshStore\|TestRefresh)$'`；`! rg -n 'cacheQuoteIdentifier\|cacheRebindPlaceholders\|func rebindPlaceholders' cache queue` |
| T102 | 文档与收尾：更新模块文档、新文档状态与 `CHANGELOG.md` 1.13.0 | `docs/database.md`、`docs/schema.md`、`docs/cache.md`、`docs/queue.md`、`docs/auth.md`、`docs/sql-dialect.md`、`docs/README.md`、`AGENTS.md`、`docs/tasks.md`、`CHANGELOG.md` | T101 | `go vet ./...`；`test -z "$(gofmt -l .)"`；§6 文档链接检查；`go test -count=1 ./...` |
