# database 设计（gorm + 迁移 + 工厂 + 填充）

> 状态：已实现｜日期：2026-12-24
> 模块装配：`app` 仅在 `Options.Modules.Database = true` 时调用 `ConfigFromEnv`/`Open`（`App.DB` 非 nil、注册 `db:*`）；未启用时不读取也不校验 `DB_*`，`App.DB` 为 nil。启用后无任何 `DB_*` 键时 `ConfigFromEnv` 返回无连接配置且不产生 `env.Err()`，但 `Open` 因默认连接为空失败（启动报错）；`Seeders` 需要启用 Database。详见 [app.md](app.md)「显式模块装配（Options.Modules）」
> 用法示例：`examples/database/main.go`、`examples/database/migrations/`
> Schema 详细设计：[schema.md](schema.md)
> 包路径：`github.com/yekern/gin-simple-framework/database`

## 一句话

gorm 做底层，`database` 只补四件事：从 env 建立连接管理器（支持多数据源，连接池、时区、slog 日志适配）、基于自研 Schema 构建器的迁移、泛型工厂 + 模拟数据、填充（Seeder）。对外返回 `*gorm.DB`（默认或指定名称的连接），查询/事务/关联都直接用 gorm，不包 Repository/DAO。

## 怎么用

```go
env := config.NewEnv(".env")
dbCfg := database.ConfigFromEnv(env)
logCfg := logging.ConfigFromEnv(env)
if err := env.Err(); err != nil {
    return err
}

logger, closeLog, err := logging.New(logCfg)
if err != nil {
    return err
}
defer closeLog()

// Open 只校验配置并构造连接管理器；mysql/postgres 不建立连接、不 Ping，首次查询/操作时才连接并暴露错误；SQLite 仍由驱动在 Open 初始化
dbm, err := database.Open(ctx, dbCfg, logger)
if err != nil {
    return err
}
defer dbm.Close()

db := dbm.Default()          // 默认连接
// readDB, err := dbm.DB("read") // 多数据源时按名字取；未知名称返回错误

// 迁移：每个迁移一个文件，只有 Up/Down 两个方法；导入 migrations 包触发 init 登记
err = database.Migrate(ctx, db)
err = database.Rollback(ctx, db) // 回滚最后一批（需要时调用）

// 工厂：一个模型一个文件（examples/database/factories/user_factory.go）
user, err := factories.NewUserFactory().State(func(u models.User) models.User {
    u.Name = "tom"
    return u
}).Create(ctx, db)

users, err := factories.NewUserFactory().WithSeed(42).CreateMany(ctx, db, 20)
onlyInMemory := factories.NewUserFactory().Make() // 不写库

// 填充：一个 seeder 一个文件（examples/database/seeders/）
err = database.Seed(ctx, db, seeders.All()...)

// 之后直接用 gorm
var count int64
err = db.WithContext(ctx).Model(&models.User{}).Count(&count).Error
```

## 类型与 API

### 连接与配置

> `app` 仅在 `Options.Modules.Database = true` 时调用 `ConfigFromEnv`/`Open` 并装配 Database；未启用时不读取也不校验 `DB_*`。启用后：未出现任何 `DB_*` 键时 `ConfigFromEnv` 返回 `Connections` 为空且不产生 `env.Err()`（`Open` 因默认连接为空启动失败）；出现任意 `DB_*` 键（含 `DB_CONNECTIONS` 或部分字段）按本文规则校验，配置非法仍在启动失败。

不直接写 DSN；单个连接内参数统一用 `HOST` / `PORT` / `USER` / `PASSWORD` / `DATABASE`（驱动专用 `CHARSET` / `SSLMODE`），换驱动只改 `DRIVER`。支持多数据源：`DB_CONNECTIONS` 列出名字，每个连接使用同一组后缀、前缀带连接名（`DB_<NAME>_HOST` 等）；DSN 由 `Open` 内部按驱动生成。

#### 配置结构

```go
type Config struct {
    Default     string                      // 默认连接名（不单独设环境变量）：ConfigFromEnv 取 DB_CONNECTIONS 第一个；单连接固定 "default"
    Connections map[string]ConnectionConfig // 连接名 -> 连接配置
    Timezone    string                      // 全局时区，对应 APP_TIMEZONE（由 config.AppFromEnv 读取）；默认 Asia/Shanghai；PRC 为别名
    Debug       bool                        // 全局调试开关，对应 APP_DEBUG（由 config.AppFromEnv 读取）；默认 false
}

type ConnectionConfig struct {
    Driver          string        // mysql | postgres | sqlite，默认 mysql
    Host            string        // 默认 127.0.0.1
    Port            int           // 默认 mysql 3306 / postgres 5432
    User            string        // 默认 mysql root / postgres postgres
    Password        string
    Database        string        // mysql/postgres 必填；sqlite 为文件路径（或 :memory: / file: URI）
    Charset         string        // mysql 专用，默认 utf8mb4
    SSLMode         string        // postgres 专用，默认 disable
    MaxOpenConns    int           // 默认 25
    MaxIdleConns    int           // 默认 5
    ConnMaxLifetime time.Duration // 默认 30m
    SlowThreshold   time.Duration // 默认 200ms
}

func ConfigFromEnv(env *config.Env) Config // Debug 读 config.AppFromEnv(env).Debug；Timezone 读 APP_TIMEZONE

type Manager struct { /* 连接名 -> *gorm.DB、默认名 */ }

func Open(ctx context.Context, cfg Config, logger *slog.Logger) (*Manager, error)
func (m *Manager) Default() *gorm.DB              // 默认连接（Open 已保证存在）
func (m *Manager) DB(name string) (*gorm.DB, error) // 指定连接；name 为空等价 default；未知名字返回错误
func (m *Manager) Names() []string                // 全部连接名，升序
func (m *Manager) DefaultName() string
func (m *Manager) Close() error                   // 关闭全部连接，幂等；多个错误用 errors.Join
```

#### 环境变量：单连接与多连接

**单连接**（不设置 `DB_CONNECTIONS`）：只创建一个连接，名字固定为 `default`，不读取任何连接名环境变量；键不带连接前缀：

```dotenv
DB_DRIVER=mysql
DB_HOST=127.0.0.1
DB_PORT=3306
DB_USER=root
DB_PASSWORD=pass
DB_DATABASE=app
DB_CHARSET=utf8mb4
DB_MAX_OPEN_CONNS=25
DB_MAX_IDLE_CONNS=5
DB_CONN_MAX_LIFETIME=30m
DB_SLOW_THRESHOLD=200ms
APP_TIMEZONE=Asia/Shanghai
APP_DEBUG=false           # 唯一的调试开关（SQL 详细日志/参数值见「日志适配」）
```

**多连接**：设置 `DB_CONNECTIONS=main,read`，每个连接使用 `DB_<UPPER_NAME>_` 前缀，后缀与单连接完全一致；**列表第一个就是默认连接**（`main`），需要别的默认连接就调整列表顺序：

```dotenv
DB_CONNECTIONS=main,read

DB_MAIN_DRIVER=mysql
DB_MAIN_HOST=127.0.0.1
DB_MAIN_PORT=3306
DB_MAIN_USER=root
DB_MAIN_PASSWORD=pass
DB_MAIN_DATABASE=app
DB_MAIN_CHARSET=utf8mb4
DB_MAIN_MAX_OPEN_CONNS=25

DB_READ_DRIVER=mysql
DB_READ_HOST=127.0.0.1
DB_READ_PORT=3306
DB_READ_USER=root
DB_READ_PASSWORD=pass
DB_READ_DATABASE=app
DB_READ_CHARSET=utf8mb4
DB_READ_MAX_OPEN_CONNS=10

APP_TIMEZONE=Asia/Shanghai
```

规则：

- 连接名：逗号分隔、去空白、转小写；只允许 `[a-z0-9_]`；重复或空名字在 `Open` 返回错误；同名连接的环境变量前缀为大写 `DB_<NAME>_`。
- 连接继承规则与 Redis 一致：**默认值 → 不带前缀的 `DB_*` 基配置 → `DB_<NAME>_*` 覆盖**；命名连接只写需要覆盖的项（如 `DB_READ_HOST`、`DB_READ_DATABASE`），未设置的后缀继承基配置；同名后缀显式设置为空串也按“已设置”覆盖（按 `config.Env` 空串规则）。
- 默认连接 = `DB_CONNECTIONS` 的第一个名字；不设置 `DB_CONNECTIONS` 时只有 `default` 一个连接。没有 `DB_CONNECTION` 这个单独的环境变量；未在 `DB_CONNECTIONS` 列出的 `DB_<NAME>_*` 不会被读取（也不报错）。
- 每个连接的 key 后缀与单连接一致：
  - mysql 读取 `DRIVER HOST PORT USER PASSWORD DATABASE CHARSET MAX_OPEN_CONNS MAX_IDLE_CONNS CONN_MAX_LIFETIME SLOW_THRESHOLD`；
  - postgres 读取同上但用 `SSLMODE` 替代 `CHARSET`；
  - sqlite 只读取 `DRIVER DATABASE`（多连接时若基配置没有 `DB_DATABASE`，`DB_<NAME>_DATABASE` 必填；单连接默认 `storage/database.sqlite`）以及池/日志项；`HOST/PORT/USER/PASSWORD` 不读取。
- 全局 `APP_TIMEZONE`/`APP_DEBUG` 始终从 `config.AppFromEnv(env)` 读取，不走连接前缀。
- **SQLite 使用纯 Go 驱动**：gorm Dialector 用 `github.com/glebarez/sqlite`（底层 `modernc.org/sqlite`），不引入 `gorm.io/driver/sqlite` / `mattn/go-sqlite3`；`CGO_ENABLED=0` 可构建/交叉编译，不需要 gcc 或 C 工具链（详见下节）。
- 默认值（单连接直接用这些 key；多连接在 key 前加 `DB_<NAME>_`）：

| 后缀 | 默认 | 说明 |
|---|---|---|
| `DRIVER` | `mysql` | `mysql` / `postgres` / `sqlite`（大小写不敏感） |
| `HOST` | `127.0.0.1` | mysql/postgres 使用 |
| `PORT` | `3306` / `5432` | 按驱动取默认 |
| `USER` | `root` / `postgres` | 按驱动取默认 |
| `PASSWORD` | 空 | |
| `DATABASE` | mysql/postgres 必填；sqlite 单连接默认 `storage/database.sqlite` | `Require` 缺失记入 `env.Err()`，键名带实际前缀 |
| `CHARSET` | `utf8mb4` | mysql 专用 |
| `SSLMODE` | `disable` | postgres 专用 |
| `MAX_OPEN_CONNS` | `25` | |
| `MAX_IDLE_CONNS` | `5` | |
| `CONN_MAX_LIFETIME` | `30m` | |
| `SLOW_THRESHOLD` | `200ms` | 慢 SQL 阈值（性能配置，不是调试开关） |

#### 连接行为

- **DSN 内部生成**，不在 `Config` 暴露 DSN，也不要求用户手写：
  - MySQL：用 `go-sql-driver/mysql` 的 `mysql.Config`（`User/Passwd/Net/Addr/DBName/ParseTime=true/Loc=配置时区/Params[charset]`）；
  - PostgreSQL：用 `net/url` 构造 `postgres://user:pass@host:port/db?sslmode=...`；
  - SQLite：`Database` 路径（或 `:memory:` / `file:` URI）透传给 `github.com/glebarez/sqlite` 的 `sqlite.Open`；既不是 `:memory:` 也不是 `file:` URI 时自动创建父目录。
  - **SQLite 内存库**：`Database == ":memory:"` 时强制 `MaxOpenConns=1`、`MaxIdleConns=1`（忽略配置中的更大值），避免连接池为每个连接创建独立空库；需要多连接共享内存库时用户显式使用 `file:...mode=memory&cache=shared` URI 并自行管理生命周期（`Open` 不改其池参数）。
- **SQLite 纯 Go 驱动**：
  - 使用 `github.com/glebarez/sqlite`（gorm Dialector）+ `modernc.org/sqlite`（纯 Go SQLite 实现）；不引入 `gorm.io/driver/sqlite`（依赖 `mattn/go-sqlite3`，需要 CGO 和 C 编译器）；
  - `CGO_ENABLED=0` 可正常构建、测试和交叉编译（Linux/Windows/macOS、精简容器、静态二进制都不需要 gcc）；
  - `db.Dialector.Name()` 仍返回 `"sqlite"`，Schema 方言识别（`database.DialectorName` + `ParseDialect`）和 SQL 生成不变；
  - 代价：二进制体积更大、SQLite 性能低于 CGO 版本（开发和中小流量足够）；生产若有极端 SQLite 性能需求可自行替换 Dialector，`database` 包不内置双驱动；
  - `database` 及 `schema`/`queue`/`auth`/示例的 SQLite 测试统一走纯 Go 驱动，不需要本机安装 C 编译器。
- **`Open` 只校验配置并构造全部连接句柄**（按连接名升序依次处理）：mysql/postgres 不建立网络连接、不调用 `PingContext`；SQLite 例外——`glebarez/sqlite` 的 `Dialector.Initialize` 在 `gorm.Open` 时执行 `select sqlite_version()`，因此 `Open` 仍会打开/创建库文件并可能暴露文件/连接错误；配置/驱动构造失败时关闭已创建的句柄并返回错误（错误带连接名与原因，**不含密码/DSN**），成功返回 `*Manager`。
- 校验：至少一个连接；`Default` 非空且存在于连接表；每个连接 `Driver` 只能是 `mysql`/`postgres`/`sqlite`；mysql/postgres 的端口 1..65535、`Host`/`User`/`Database` 非空；SQLite `Database` 非空；池参数/阈值不能为负；时区必须可加载。
- 每个连接执行连接池设置（`SetMaxOpenConns` / `SetMaxIdleConns` / `SetConnMaxLifetime`）；**mysql/postgres 不调用 `sql.DB.PingContext(ctx)`**，首次查询/事务/执行操作时由数据库驱动建立连接，不可达、鉴权失败、网络错误在该次操作返回；SQLite 仍由驱动初始化查询建立文件/连接。
- 每个连接 `gorm.Config.NowFunc` 用配置时区（`time.Now().In(loc)`），使 gorm 自动维护的 `CreatedAt`/`UpdatedAt` 使用该时区时间。
- **会话时区**按全局 `APP_TIMEZONE`（`config.AppFromEnv(env).Timezone`）为**每条物理连接**设置（不能用一次 `db.Exec` 代替，连接池中其它连接不会生效）：
  - MySQL：通过自定义 connector/连接初始化 hook 在每个新连接上执行 `SET time_zone`（当前偏移，如 `+08:00`），并可同时在 DSN 配置 `Loc` 用于客户端时间解析；
  - PostgreSQL：在 DSN/连接参数传 `timezone=<IANA>`（或连接初始化 hook 每条连接执行 `SET TIME ZONE '<IANA>'`）；
  - SQLite：跳过（按写入值保存）。
  - 时区配置在 `Open` 校验加载，失败返回错误并关闭已创建句柄（mysql/postgres 此时不涉及物理连接）；每条物理连接的会话时区初始化 hook（MySQL `BeforeConnect` / Postgres DSN `timezone`）在该连接首次建立时执行，初始化失败由那次查询/操作返回错误。
- 日志适配器按连接安装：`logger.With("component", "gorm", "connection", name)`；`logger == nil` 时用 `slog.Default()`。
- `Manager.DB(name)` 未知连接名返回错误；`Default()` 与 `DB("")` 返回默认连接；`Close()` 幂等、关闭全部连接并 `errors.Join` 返回错误；关闭后再次取用连接由 gorm/`sql.DB` 返回错误。

### 日志适配（gorm → slog）

- `database.Open` 接收调用方用 `logging.New` 创建的同一个 `*slog.Logger`，**不自己创建日志输出、不重复配置文件和按日切割**；main 里可选 `slog.SetDefault(logger)` 让直接用 `slog.Default()` 的代码也走同一输出。
- 业务日志用 `logger.With("component", "...")` 或 `logging.From(ctx)`；SQL 日志由每个连接的适配器用 `logger.With("component", "gorm", "connection", name)` 派生的 logger。
- 所有 SQL 日志固定 `component=gorm`，并带 `connection=<连接名>`。
- 字段：`component=gorm`、`connection`、`sql`、`duration`、`rows`；出错时带 `err`。
- 级别：查询错误（`gorm.ErrRecordNotFound` 除外）→ `error`；执行时间 ≥ `SlowThreshold` 的慢 SQL → `warn`。
- 调试开关只有全局 `APP_DEBUG`（`Config.Debug`），不再有 `DB_LOG_SQL_VALUES`/`DB_DEBUG`：
  - `Debug=false`（默认）：正常 SQL 不逐条记录；SQL 日志不展开参数值；
  - `Debug=true`：所有 SQL 以 `debug` 级别记录并展开参数值（等价 gorm `ParameterizedQueries=false`；参数可能含敏感数据，只用于开发/排障）。
- `gorm.ErrRecordNotFound` 默认不记为 error；调试模式也不把 NotFound 记成 error。

### 迁移

一个迁移一个文件，只有 `Up`/`Down` 两个方法，参数是 `*database.Schema`（不用 import gorm）；`init()` 里 `database.Register("ID", 实例)` 登记，ID 与文件名一致。应用里 `import _ "app/migrations"` 导入一次即可。

```go
type Migration interface {
    Up(ctx context.Context, s *Schema) error
    Down(ctx context.Context, s *Schema) error
}

var ErrIrreversible = errors.New("migration is irreversible") // Down 不可回滚时返回它

func Register(id string, m Migration) // 迁移文件 init() 中调用

func Migrate(ctx context.Context, db *gorm.DB) error        // 执行所有未执行的已登记迁移
func Rollback(ctx context.Context, db *gorm.DB) error       // 回滚最后一批
func MigrateStatus(ctx context.Context, db *gorm.DB) ([]MigrationStatus, error)

type MigrationStatus struct {
    ID        string
    Applied   bool
    Batch     int
    AppliedAt time.Time
}
```

迁移示例：

```go
// examples/database/migrations/20261222_create_users.go
type CreateUsers struct{}

func (CreateUsers) Up(ctx context.Context, s *database.Schema) error {
    return s.Create("users", func(t *database.Table) {
        t.Comment("用户表")
        t.ID().Comment("主键")
        t.String("name", 64).NotNull().Comment("姓名")
        t.String("email", 128).NotNull().Unique().Comment("邮箱")
        t.Timestamps()
    })
}

func (CreateUsers) Down(ctx context.Context, s *database.Schema) error {
    return s.DropTable("users")
}

func init() { database.Register("20261222_create_users", CreateUsers{}) }
```

```go
// examples/database/migrations/20261223_add_phone_to_users.go
type AddPhoneToUsers struct{}

func (AddPhoneToUsers) Up(ctx context.Context, s *database.Schema) error {
    return s.Table("users", func(t *database.Table) {
        t.String("phone", 20).Nullable().Index().Comment("手机号")
    })
}

func (AddPhoneToUsers) Down(ctx context.Context, s *database.Schema) error {
    return s.Table("users", func(t *database.Table) {
        t.DropIndex("users_phone_index")
        t.DropColumn("phone")
    })
}

func init() { database.Register("20261223_add_phone_to_users", AddPhoneToUsers{}) }
```

Schema 构建器的类型、列修饰、Comment、方言映射、表操作与支持矩阵见 **[schema.md](schema.md)**。迁移里需要数据回填或原生 SQL 时用 `s.Exec(...)` / `s.DB()`。

SQL 方言原语（方言解析、标识符引用、PostgreSQL 占位符重写、`DELETE ... RETURNING` 能力判断）统一由 `database.Dialect` 提供，详见 **[sql-dialect.md](sql-dialect.md)**；Schema 与 cache/queue/auth 的数据库实现复用该适配器。

迁移执行规则：

- 登记与校验：`Register` 在 `init()` 中调用；`Migrate`/`Rollback`/`MigrateStatus` 先校验已登记迁移：ID 为空、重复或迁移为 nil → 返回错误，不执行任何迁移。
- 测试隔离：迁移登记表是进程级全局表；不同测试包有独立进程；`database` 包内测试通过包内 `resetRegistryForTest()` helper 在每个用例前清空并恢复，不导出公开 Reset。
- 排序：按登记的 ID 字符串升序执行（ID 约定 `YYYYMMDD_描述`，与文件名一致），不依赖 `init` 顺序。
- 迁移记录表固定为 `schema_migrations`（列：`id` 主键、`batch`、`applied_at`）；首次使用时自动建表。
- `Migrate`：读取已执行 ID，按 ID 升序执行未执行迁移的 `Up`；**本次调用只计算一次 `batch = max(已有 batch)+1`**（无记录时为 1），本次所有成功的迁移写入同一 `batch`，`applied_at` 为各自执行时间；某个失败立即停止并返回错误，已成功的保留记录。不把多个迁移包进大事务（MySQL DDL 隐式提交）；单个迁移需要原子性时自己用 `s.DB().Transaction(...)`。
- `Rollback` 回滚最后一批（最大 `batch` 的所有记录），按 ID 逆序调用 `Down`，每个成功后删除对应记录；`Down` 返回错误（含 `ErrIrreversible`）立即停止并返回；最后一批记录中的迁移未登记时同样返回错误并停止（不执行该条 `Down`，已完成的保留）。
- `MigrateStatus` 对全部已登记的迁移按 ID 升序返回 `{ID, Applied, Batch, AppliedAt}`；未执行的 `Batch=0`、`AppliedAt` 零值。
- 不做并发迁移锁：多个实例同时执行 `Migrate` 不保证互斥，迁移由单个 CLI/发布步骤执行。
- 测试隔离：`database.Register` 是进程级注册表；不同 Go 包测试天然相互隔离；`database` 包内多个测试需要独立注册表时通过包内 `resetRegistryForTest()`（仅测试文件可用，不导出）恢复；不提供公开 Reset API，生产代码只在迁移文件 `init()` 中注册。
- 迁移不引用业务 model，历史迁移不随模型变化；不用 `AutoMigrate` 整表同步。

### 工厂（Factory）与模拟数据（Faker）

一个模型一个工厂文件，放在应用的 `factories` 包里；文件定义 `XxxFactory` 类型 + `Definition(f *database.Faker) T` 方法，再提供 `NewXxxFactory()` 返回 `*database.Factory[T]`。工厂只描述“默认生成哪些字段”，Faker 由工厂传给 `Definition`，不需要全局 `fake()` 单例。

```go
// examples/database/factories/user_factory.go
package factories

type UserFactory struct{}

func (UserFactory) Definition(f *database.Faker) models.User {
    return models.User{
        Name:  f.Name(),
        Email: f.Email(),
        Phone: f.Mobile(),
    }
}

func NewUserFactory() *database.Factory[models.User] {
    return database.NewFactory(UserFactory{}.Definition)
}
```

使用：

```go
// 单条写库
user, err := factories.NewUserFactory().State(func(u models.User) models.User {
    u.Name = "tom"
    return u
}).Create(ctx, db)

// 批量写库；WithSeed 用于测试/可复现数据，返回副本，不影响原工厂
users, err := factories.NewUserFactory().WithSeed(42).CreateMany(ctx, db, 20)

// 只生成不写库
onlyMemory := factories.NewUserFactory().Make()
```

`NewUserFactory()` 每次返回新工厂（独立 Faker）；如确实需要短写法，可在工厂文件里自行导出 `var User = NewUserFactory()`，但框架默认不提供全局工厂变量，避免共享 Faker 状态。

API：

```go
type Faker struct { /* 内部有锁，确定性/伪随机 */ }

func NewFaker(seed int64) *Faker // 独立使用时用；Factory 内部会自动持有一个 Faker
func (f *Faker) Name() string
func (f *Faker) Email() string
func (f *Faker) Mobile() string              // 1[3-9]\d{9}，符合 web 的 mobile 校验
func (f *Faker) Int(min, max int) int        // [min, max] 闭区间；min > max 时交换
func (f *Faker) Bool() bool
func (f *Faker) String(n int) string         // 长度 n 的 a-z0-9 字符串

type Factory[T any] struct { /* definition、faker、states */ }

func NewFactory[T any](definition func(f *Faker) T) *Factory[T]
func (f *Factory[T]) WithSeed(seed int64) *Factory[T]  // 返回副本，替换成确定性 Faker
func (f *Factory[T]) WithFaker(faker *Faker) *Factory[T] // 返回副本，使用指定 Faker
func (f *Factory[T]) State(fn func(T) T) *Factory[T]   // 返回副本，不修改原工厂
func (f *Factory[T]) Make() T                          // definition + State，之后不写库
func (f *Factory[T]) MakeMany(n int) []T               // n <= 0 返回空切片
func (f *Factory[T]) Create(ctx context.Context, db *gorm.DB) (T, error)
func (f *Factory[T]) CreateMany(ctx context.Context, db *gorm.DB, n int) ([]T, error) // n <= 0 返回空切片、nil error
```

规则：

- `Factory` 内部持有一个 `*Faker`：每次 `Make` 调 `definition(f)` 时把工厂自己的 Faker 传进去；`State` 在 `definition` 之后依次应用；不提供全局 Faker 单例。
- 默认 Faker 的 seed 在创建工厂时随机生成（多次启动/多次调用数据不同）；需要可复现时用 `WithSeed(seed)` 或 `WithFaker(NewFaker(seed))`；`WithSeed`/`WithFaker`/`State` 都返回新副本，原工厂不被修改。
- `Faker` 方法可并发调用（内部加锁）；相同 seed 的序列可复现；不用于密码/密钥等安全随机。
- `Create` 调 `db.WithContext(ctx).Create(&v)`，返回写库后的值（主键等由 gorm 回填）；`CreateMany` 用批量 `Create(&values)`，`n <= 0` 不访问数据库。
- 不处理关联自动构建（关联字段在 `definition` 或 `State` 里显式赋值）；不隐藏 gorm 错误，直接返回。
- 工厂文件里可以增加可复用的状态函数（返回 `database.NewFactory` 派生结果或 `State` 函数），放在同一个工厂文件即可。

### 填充（Seeder）

一个 seeder 一个文件，放在应用的 `seeders` 包里；文件定义一个类型并实现 `database.Seeder` 接口（`Name()` / `Run(ctx, db)` 两个方法），再有一个 `All()` 列表文件控制执行顺序。

```go
// examples/database/seeders/user_seeder.go
package seeders

type UserSeeder struct{}

func (UserSeeder) Name() string { return "users" }

func (UserSeeder) Run(ctx context.Context, db *gorm.DB) error {
    _, err := factories.NewUserFactory().WithSeed(42).CreateMany(ctx, db, 20)
    return err
}
```

```go
// examples/database/seeders/seeders.go
package seeders

func All() []database.Seeder {
    return []database.Seeder{UserSeeder{}}
}
```

main 里显式传入：

```go
err := database.Seed(ctx, db, seeders.All()...)
```

后续 CLI 可按 `Name()` 单独执行某一个 seeder（`db:seed [name]` 的底层逻辑）：

```go
func runSeeder(ctx context.Context, db *gorm.DB, name string) error {
    if name == "" {
        return database.Seed(ctx, db, seeders.All()...) // db:seed：全部按顺序执行
    }
    for _, s := range seeders.All() {
        if s.Name() == name {
            return database.Seed(ctx, db, s) // db:seed users：只执行这一个
        }
    }
    return fmt.Errorf("seeder %q not found", name)
}
```

- 单独执行某个 seeder 不会自动执行它依赖的 seeder；有前置数据要求的 seeder 需要自己幂等/先调用依赖，或先跑依赖的 seeder。
- CLI 不传名字时仍按 `seeders.All()` 顺序执行全部。

API：

```go
type Seeder interface {
    Name() string // 非空、唯一，供 CLI db:seed <name> 过滤
    Run(ctx context.Context, db *gorm.DB) error
}

func Seed(ctx context.Context, db *gorm.DB, seeders ...Seeder) error
```

规则：

- 新增 seeder = 在 `seeders` 目录新增一个文件（实现 `Name()`/`Run()`）+ 在 `All()` 里加一个类型；顺序就是 `All()` 的顺序（不依赖 init/文件名）。
- 执行前校验：seeder 为 nil、`Name()` 为空、传入列表内 `Name()` 重复；不满足返回错误且不执行任何 seeder（校验阶段先把每个 seeder 的 `Name()` 取出来）。
- 按传入顺序执行，遇到第一个错误立即停止并返回；不自动包事务，seeder 自己需要原子性时用 `db.Transaction`。
- 框架不记录“是否已填充”，每次调用都会执行传入的 seeder；seeder 应自己保证幂等（例如固定数据用 `FirstOrCreate`，演示用随机批量数据只执行一次）。
- 不通过 init 注册、不使用反射自动发现；CLI `db:seed` 可以拿 `All()` 后按 `Name` 筛选。
- seeder 内使用 Factory、Faker 和原生 gorm；Faker 不直接绑在 Seeder 上（需要时用 `database.NewFaker(seed)` 或通过工厂）。

## 文件布局

```text
database/
├── config.go      // Config、ConfigFromEnv
├── open.go        // Open、Manager、驱动、连接池、时区
├── logger.go      // gorm logger 适配到 slog
├── dialect.go     // Dialect 方言适配器：解析、标识符引用、占位符重写、能力判断
├── schema.go      // Schema、Table、Column、操作收集与校验
├── schema_sql.go  // mysql / postgres / sqlite 方言 SQL 生成
├── migrate.go     // Migration（Up/Down）、Register、Migrate、Rollback、MigrateStatus
├── factory.go     // Factory[T]、Faker
├── seed.go        // Seeder、Seed
└── *_test.go
```

示例：`examples/database/main.go`、`examples/database/.env.example`、`examples/database/models/user.go`、`examples/database/migrations/20261222_create_users.go`、`examples/database/migrations/20261223_add_phone_to_users.go`、`examples/database/factories/user_factory.go`、`examples/database/seeders/user_seeder.go`、`examples/database/seeders/seeders.go`。

## 边界与不做

- 不做 Repository/DAO/Model 基类/查询构建器包装；业务直接拿 `*gorm.DB`（`db.WithContext(ctx)`、事务、Preload、Scope 都用原生）。
- 不做读写分离、分库分表、自动重试/熔断、连接预热循环；mysql/postgres 的 `Open` 不做连接/Ping，连接失败延迟到首次使用；SQLite 仍由驱动在 `Open` 执行初始化查询；首次连接错误由驱动/gorm 原样返回，不经过 `Open` 的 `connectionError` 脱敏包装（如需查询期统一脱敏另行设计）。
- 迁移不做并发锁、不做自动事务回滚、不做 schema 差异比对、不自动生成迁移文件；失败时已成功的保留。
- Schema 构建器的类型/操作边界见 `schema.md`（当前不做外键/复合主键/CHECK/ENUM 等，用 `s.Exec` 原生 SQL）。
- Factory 不做关联自动构造、不做自动持久化批量分片；数据量大的填充由 seeder 自己控制。
- Faker 只覆盖常用字段；不做多语言 Faker 数据集、不用于安全随机。
- SQL 调试只由 `APP_DEBUG` 控制：默认不含参数值；`APP_DEBUG=true` 且日志级别为 debug 时才逐条记录 SQL 并带参数值。gorm 日志适配细节（如何参数化）实现时按 gorm 版本能力落地，但对外字段与开关按本节。

## 验收

| 场景 | 预期 | 测试 |
|---|---|---|
| 配置读取（单连接） | 不设 `DB_CONNECTIONS`：统一读取 `DB_HOST`/`DB_PORT`/`DB_USER`/`DB_PASSWORD`/`DB_DATABASE`；按 `DB_DRIVER` 取默认端口/用户、只读对应专用 key；连接名固定为 `default`；mysql/postgres 缺 `DB_DATABASE` 进 `env.Err()`；sqlite 默认 `storage/database.sqlite` 且不要求 host/port/user | `go test ./database -run TestConfigSingle` |
| 配置读取（多连接） | `DB_CONNECTIONS=main,read`：解析每个连接的 `DB_MAIN_*`/`DB_READ_*`（含各自池/慢 SQL 设置）；默认连接为列表第一个（main）；命名连接继承不带前缀的基配置（DRIVER/HOST/PORT/USER/PASSWORD/DATABASE/CHARSET/SSLMODE/池/慢 SQL），只覆盖显式设置项；未列出的 `DB_<NAME>_*` 不读取；sqlite 多连接继承/覆盖 `DATABASE` 规则正确；大小写/空名/重复名处理正确 | `go test ./database -run TestConfigMulti` |
| DSN 构造 | 每个连接的 MySQL DSN 含 host/port/user/password/db/charset/parseTime/loc 且 user/password 正确转义；Postgres URL 转义 user/password 与 sslmode；SQLite 使用 `Database` 路径；错误与日志不含密码/DSN | `go test ./database -run TestDSN` |
| Manager 行为 | `Open` 构造全部连接句柄（mysql/postgres 不连接；SQLite 由驱动初始化）；`Default()`、`DB("")`、`DB("read")` 返回对应连接；未知名称返回错误；`Names()` 升序；`DefaultName()` 正确；`Close()` 关闭全部且幂等、多错误合并 | `go test ./database -run TestManager` |
| Open 惰性连接（mysql/postgres） | 服务不可达（如关闭的本地端口）时 `database.Open` 成功；首次查询/操作返回驱动连接错误（未经 `Open` 脱敏包装）；`Close` 幂等 | `go test ./database -run '^TestOpenDoesNotConnect$'` |
| 多连接失败处理 | 任一连接配置/句柄构造失败时返回错误（含连接名、不含密码），并关闭已打开的其他连接；SQLite 驱动初始化失败返回错误；非法默认连接名、空连接表、非法连接名校验报错 | `go test ./database -run TestManagerFailures` |
| Open 校验 | 非法驱动、端口越界、mysql/postgres 空 Host/User/Database、SQLite 空 Database、负数池大小、非法时区返回错误，错误不含密码/DSN | `go test ./database -run TestOpenValidation` |
| Open（sqlite 临时库） | 自动创建父目录与库文件；SQLite 驱动初始化成功（仍执行 `select sqlite_version()`）、连接池参数生效、`Close` 后可用；`:memory:` 强制 MaxOpenConns=1/MaxIdleConns=1，并发查询能看到已建表；多连接 sqlite 可用；使用 `github.com/glebarez/sqlite` / `modernc.org/sqlite` | `go test ./database -run TestOpenSQLite` |
| 方言适配器 | `ParseDialect` 仅接受小写 `mysql`/`postgres`/`sqlite`，未知/空/大小写不符返回 false；`DialectorName` 对 nil db、零值 `gorm.DB`、nil `Dialector` 返回空串；`QuoteIdentifier` 按方言引用并双写转义；`RebindPlaceholders` 仅 PostgreSQL 将 `?` 依次重写为 `$1`/`$2`…；`SupportsDeleteReturning` 对 SQLite/PostgreSQL 为 true、MySQL 为 false | `go test -count=1 -v ./database -run '^TestDialect$'` |
| SQLite 纯 Go / 无 CGO | `CGO_ENABLED=0 go test ./database ./queue ./auth` 通过（schema 测试在 `./database -run TestSchema`）；`CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./...` 成功；go.mod 不含 `mattn/go-sqlite3` / `gorm.io/driver/sqlite` | `CGO_ENABLED=0 go test ...`、`CGO_ENABLED=0 GOOS=linux go build ./...` |
| 时区 | `APP_TIMEZONE=PRC` 归一为 `Asia/Shanghai`；`NowFunc` 使用全局 APP 时区；MySQL/PostgreSQL 会话时区通过每条连接初始化生效（集成测试，环境变量开启，默认跳过）；配置时区非法时启动失败 | `go test ./database -run TestTimezone` |
| gorm 日志 | 查询错误（非 NotFound）与慢 SQL 进入传入 slog；含 `component=gorm`、`connection`、`sql`、`duration`、`rows`；NotFound 不记 error；`APP_DEBUG=false` 时正常 SQL 不记录且不含参数值；`APP_DEBUG=true` 时所有 SQL 以 debug 级记录并含参数值（测试需用 Level=debug 的 logger / `LOG_LEVEL=debug`）；多个连接日志带各自连接名 | `go test ./database -run TestLogger` |
| 迁移登记与校验 | init 中 `Register` 登记；空 ID、重复 ID、nil 迁移时 Migrate 返回错误且不执行；ID 按升序处理 | `go test ./database -run TestMigrationRegistry` |
| Migrate | 首次按 ID 升序执行所有待执行迁移并写入记录、全部使用同一 `batch=1`；第二次调用有新迁移时统一写 `batch=2`；再次调用不重复执行；迁移失败停止且之前的保留；`Rollback` 只回滚最新 batch | `go test ./database -run TestMigrate` |
| Rollback | 回滚最后一批（按 ID 逆序执行 Down 并删除记录）；Down 返回错误（含 ErrIrreversible）停止；回滚后可再次迁移 | `go test ./database -run TestRollback` |
| MigrateStatus | 按 ID 升序返回 Applied/Batch/AppliedAt；未执行状态正确 | `go test ./database -run TestMigrateStatus` |
| 迁移示例 | `examples/database/migrations` 两个迁移文件只有 Up/Down 方法 + init 登记，使用 Schema API；由 `docs/schema.md` 的 `TestSchemaMigration`（`go test ./database -run TestSchemaMigration`）在 sqlite 临时库上验证 Migrate/Rollback | `go test ./database -run TestSchemaMigration` |
| Faker | 相同 seed 输出序列一致；`Mobile` 符合 `^1[3-9]\d{9}$`；`Int(min,max)` 边界与交换；`String(n)` 长度与字符集；并发调用安全 | `go test ./database -run TestFaker` |
| Factory | definition 收到工厂自己的 Faker 并生成字段；默认多次 Make 数据有变化；`WithSeed` 可复现且不修改原工厂；`State` 不影响原工厂；`Make` 不写库；`Create` 回填主键；`CreateMany` 写库条数正确；`n <= 0` 返回空切片 | `go test ./database -run TestFactory` |
| Seed | `seeders.All()` 顺序执行；按 `Name()` 筛选单独执行一个 seeder（不存在返回错误）；新增 seeder 文件只需加列表一行；重复/空 Name() 报错且不执行；遇错停止；不自动去重（二次调用会再执行） | `go test ./database -run TestSeed` |
| 工厂/Seeder 示例 | `factories.UserFactory.Definition` + `NewUserFactory()` 一个文件；`seeders.UserSeeder` 实现 `Name()`/`Run()` 一个文件 + `All()`；示例 API 名与 database.md 一致且可编译 | `go build -o /dev/null ./examples/database` |

Schema 的 SQL 生成、校验、方言兼容测试见 `schema.md` 的验收表。

### 验收（显式模块装配）

| 场景 | 预期 | 测试 |
|---|---|---|
| 未配置 DB | 无任何 `DB_*` 键时 `ConfigFromEnv` 返回空连接配置、`env.Err()` 为 nil；应用层仅在 `Options.Modules.Database = true` 时打开 Manager，启用但无 `DB_*` 时 `Open` 报错 | `go test ./database -run '^TestConfigUnconfigured$'`；应用层见 `app` 的 `TestModulesAssembly` |
| 显式启用与校验 | `Options.Modules.Database = true` 后读取 `DB_*`，缺失必填项/非法字段在启动期报错；连接保持惰性（mysql/postgres 首次查询报错，SQLite 驱动在 Open 初始化） | `go test ./database -run '^TestConfigSingle$'`；`go test ./database -run '^TestConfigMulti$'`；`go test ./database -run '^TestOpenValidation$'`；`go test ./database -run '^TestOpenDoesNotConnect$'` |

## 默认值（已确认）

> 启用由 `app.Options.Modules.Database` 声明（默认 false = 不装配、不读取 `DB_*`）；启用后按本文校验/打开。

| 项 | 默认 |
|---|---|
| ORM | gorm（`gorm.io/gorm`）；驱动：`mysql`（`gorm.io/driver/mysql`）、`postgres`（`gorm.io/driver/postgres`）、`sqlite`（`github.com/glebarez/sqlite` + `modernc.org/sqlite`，纯 Go，无 CGO） |
| 配置来源 | 单连接用统一 key：`DB_DRIVER`、`DB_HOST`、`DB_PORT`、`DB_USER`、`DB_PASSWORD`、`DB_DATABASE`（专用 `DB_CHARSET`/`DB_SSLMODE`）；多连接用 `DB_CONNECTIONS` + `DB_<NAME>_*` 同后缀；SQLite 用 `DATABASE` 作路径；不写 DSN |
| 多数据源 | `Open` 返回 `*Manager`，按 `DB_CONNECTIONS` 校验配置并构造全部连接句柄（mysql/postgres 不建立网络连接，SQLite 仍由驱动在 `Open` 初始化）；`Default()` / `DB(name)` 取指定连接；`Names()` / `DefaultName()` / `Close()`；默认连接为列表第一个（单连接固定 `default`），没有 `DB_CONNECTION` 环境变量 |
| DSN 生成 | 由 `Open` 内部按驱动生成（mysql.Config / net/url / sqlite 路径），配置结构体和错误中不暴露 DSN/密码 |
| 返回对象 | 每个连接是 `*gorm.DB`（不封 Repository）；迁移/工厂/填充接收指定的 `*gorm.DB` |
| 日志适配 | 适配 `*slog.Logger`，`component=gorm`、`connection=<连接名>`；`APP_DEBUG=false` 时只记错误与慢 SQL（200ms）且不展开参数值；`APP_DEBUG=true`（`Config.Debug`）时逐条记录 SQL（debug）并展开参数值；不再有 `DB_LOG_SQL_VALUES` |
| 时区 | 全局 `APP_TIMEZONE` 默认 `Asia/Shanghai`，`PRC` 别名；会话时区 + gorm `NowFunc` 均使用它；不再读取裸 `TIMEZONE` |
| 迁移定义 | 一个迁移一个文件，只有 `Up(ctx, *database.Schema)` / `Down(ctx, *database.Schema)` 两个方法；`init()` 中 `database.Register("ID", 实例)`；`Down` 不可回滚返回 `ErrIrreversible` |
| 迁移注册 | `database.Register` 在迁移文件 init 中登记；`import _ "app/migrations"` 触发；按 ID 升序；库内全局登记表 |
| 迁移执行 | 记录表 `schema_migrations`，批次递增，不做并发锁/大事务；回滚最后一批，错误即停；Schema 能力见 `schema.md` |
| 工厂 | 一个模型一个文件（应用 `factories` 包）：`XxxFactory` 类型 + `Definition(*Faker) T` 方法 + `NewXxxFactory()`；泛型 `Factory[T]` 提供 `Make/MakeMany/Create/CreateMany`、不可变 `State`/`WithSeed`/`WithFaker` |
| Faker | 工厂内部持有并传入 definition（不用全局单例）；`NewFaker(seed)` 可独立使用；方法 Name/Email/Mobile/Int/Bool/String；有锁并发安全；默认随机 seed，`WithSeed` 可复现；非安全随机 |
| 填充 | 一个 seeder 一个文件（应用 `seeders` 包，类型实现 `database.Seeder` 的 `Name()`/`Run()` 方法）+ `All()` 列表；显式传给 `Seed`；框架不记录执行状态；业务自行幂等 |
