# database 使用手册

> 状态：已实现｜日期：2026-12-24
> 示例：`examples/database/`
> 设计文档：[docs/database.md](../database.md)｜[docs/schema.md](../schema.md)｜[docs/sql-dialect.md](../sql-dialect.md)｜配置参考：[configuration.md](../configuration.md)

## 能做什么

- 用 `database.Open` 从 `DB_*` 配置构造多连接管理器：MySQL / PostgreSQL / 纯 Go SQLite，连接池、时区与 slog SQL 日志适配；
- 用单文件迁移（`Up`/`Down` + `init` 登记）和自研 Schema 构建器建表、改列、建索引与表注释，支持 MySQL / PostgreSQL / SQLite 方言；
- 通过 `database.Dialect` 复用方言识别、标识符引用、PostgreSQL 占位符重写与 `DELETE ... RETURNING` 能力判断；
- 用泛型 `Factory` + `Faker` 生成可复现测试数据，用 `Seeder` 组织填充顺序；
- 在单二进制应用中由 `Options.Modules.Database` 装配并注册 `db:migrate`/`db:migrate:rollback`/`db:migrate:status`/`db:seed` 命令。

完整配置键、默认值、Schema 类型映射与边界见 [docs/database.md](../database.md)、[docs/schema.md](../schema.md) 与 [docs/sql-dialect.md](../sql-dialect.md)，本页不重复维护配置表。

## 运行前准备

- Go 1.27.3 及以上，无需 CGO（SQLite 使用纯 Go 驱动 `glebarez/sqlite` + `modernc.org/sqlite`）。
- 示例默认使用 SQLite，不需要外部数据库；最小 `.env` 见 [`examples/database/.env.example`](../../examples/database/.env.example)（`DB_DRIVER=sqlite`）。
- 使用 MySQL / PostgreSQL 时需要可访问的数据库服务并配置连接参数；驱动在首次查询时才建立网络连接。

```bash
cd examples/database
cp .env.example .env
```

## 快速开始

```bash
cd examples/database
cp .env.example .env
go run .
rm .env
```

预期输出包含 `用户已创建`、两条 `迁移状态`、以及：

```text
... level=INFO msg=用户总数 component=app count=21
```

且无 `level=ERROR`。示例会在 `storage/database.sqlite` 建库并写入数据；重复演示前请删除该文件（或整个 `storage/` 目录），避免固定 seed 的填充数据与已有邮箱冲突。

## 功能：连接与多数据源

示例从 env 读取配置并检查一次错误，然后把同一个 logger 传给 `database.Open`：

```go
env := config.NewEnv(".env")
dbCfg := database.ConfigFromEnv(env)
logCfg := logging.ConfigFromEnv(env)
if err := env.Err(); err != nil {
	return
}

dbm, err := database.Open(ctx, dbCfg, logger)
if err != nil {
	return
}
defer dbm.Close()

db := dbm.Default()
// readDB, err := dbm.DB("read") // 多数据源时按名字取
```

- MySQL / PostgreSQL **惰性连接**：`Open` 只校验配置并构造句柄，不 Ping；首次查询/事务/执行才连接并把驱动错误返回。SQLite 是例外：驱动初始化时会打开/创建库文件并执行版本查询。
- 连接键使用统一的 `DB_DRIVER`/`DB_HOST`/`DB_PORT`/`DB_USER`/`DB_PASSWORD`/`DB_DATABASE`（MySQL 另有 `DB_CHARSET`，PostgreSQL 另有 `DB_SSLMODE`），不写 DSN。
- 多数据源：设置 `DB_CONNECTIONS=main,read` 后使用 `DB_MAIN_*`/`DB_READ_*` 覆盖；第一个连接是默认连接，命名连接未写的项继承不带前缀的基配置。示例中的 `DB_CONNECTIONS=main,read` 用法见 [`examples/database/main.go`](../../examples/database/main.go) 末尾注释。
- SQL 日志固定带 `component=gorm` 与 `connection=<连接名>`；`APP_DEBUG=true` 且 `LOG_LEVEL=debug` 时逐条输出 SQL 与参数值（仅开发排障，参数可能含敏感数据）。完整连接/日志规则见 [docs/database.md](../database.md)。

## 功能：迁移与 Schema

每个迁移一个文件，只有 `Up`/`Down` 两个方法，并在 `init()` 中调用 `database.Register`；应用入口空导入一次 `migrations` 包即可完成登记：

```go
// examples/database/migrations/20261222_create_users.go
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

列级变更同样通过 Schema 构建器完成（示例 `20261223_add_phone_to_users.go` 添加 `phone` 列与索引）：

```go
func (AddPhoneToUsers) Up(ctx context.Context, s *database.Schema) error {
	return s.Table("users", func(t *database.Table) {
		t.String("phone", 20).Nullable().Index().Comment("手机号")
	})
}
```

执行与状态查询：

```go
if err := database.Migrate(ctx, db); err != nil {
	return
}
status, err := database.MigrateStatus(ctx, db)
for _, m := range status {
	appLog.Info("迁移状态", "id", m.ID, "applied", m.Applied, "batch", m.Batch)
}
```

- 按迁移 ID 字符串升序执行；迁移记录表固定为 `schema_migrations`；一次调用中成功的迁移写入同一 batch；
- `database.Rollback(ctx, db)` 回滚最后一批（按 ID 逆序执行 `Down`）；`Down` 不可逆时返回 `database.ErrIrreversible`；
- MySQL DDL 隐式提交，多语句迁移不包大事务；单条迁移需要原子性时自行使用 `s.DB().Transaction`；
- Schema 构建器支持 `Create`/`Table`/`DropTable`/`DropTableIfExists`/`RenameTable`/`TruncateTable`/`Exec`/`DB`，列类型与修饰（`ID`/`String`/`Text`/`JSON`/`UUID`/`Timestamps`、`Nullable`/`Default`/`Index`/`Unique`/`Comment` 等）和三方言映射见 [docs/schema.md](../schema.md)。SQLite 不支持 `Change()`，表/列注释在 SQLite 为 no-op，但接受调用不报错。

## 功能：SQL 方言适配器

跨模块的方言原语统一由 `database.Dialect` 提供，业务和迁移无需自己写方言分支：

- `database.ParseDialect(name)` 校验 `mysql`/`postgres`/`sqlite`；
- `database.DialectorName(db)` 从 `*gorm.DB` 取得方言名（nil 安全返回空串）；
- `Dialect.QuoteIdentifier(name)` 按方言引用并转义标识符；
- `Dialect.RebindPlaceholders(sql)` 仅 PostgreSQL 把 `?` 依次改写为 `$1`、`$2`…；
- `Dialect.SupportsDeleteReturning()` 判断 `DELETE ... RETURNING` 能力（SQLite/PostgreSQL 支持）。

Schema 构建器的标识符引用与方言校验、cache/queue/auth 的数据库实现都复用该适配器；业务 SQL 仍直接手写，不使用通用查询构造器。API 与迁移说明见 [docs/sql-dialect.md](../sql-dialect.md)。

## 功能：Factory 与 Faker

每个模型一个工厂文件，定义 `XxxFactory` 的 `Definition(f *database.Faker) T` 并导出 `NewXxxFactory()`：

```go
// examples/database/factories/user_factory.go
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

示例在写入填充数据前先创建一条用户：

```go
user, err := factories.NewUserFactory().State(func(u models.User) models.User {
	u.Name = "tom"
	return u
}).Create(ctx, db)
```

`Faker` 提供 `Name`/`Email`/`Mobile`/`Int`/`Bool`/`String`（并发安全，不用于安全随机）。`WithSeed(seed)` 返回使用确定性 Faker 的新工厂副本（用于可复现测试），`WithFaker` 可注入自定义 Faker，`State` 在 `Definition` 之后依次修改字段；`Make` 不写库，`Create` 回填主键，`CreateMany` 批量写入（`n <= 0` 返回空切片）。

## 功能：Seeder 与 DB 命令

每个 seeder 一个文件实现 `database.Seeder` 的 `Name()`/`Run(ctx, db)`，`All()` 控制顺序：

```go
type UserSeeder struct{}

func (UserSeeder) Name() string { return "users" }

func (UserSeeder) Run(ctx context.Context, db *gorm.DB) error {
	_, err := factories.NewUserFactory().WithSeed(42).CreateMany(ctx, db, 20)
	return err
}
```

示例中主流程先创建 1 条用户，再由 `database.Seed(ctx, db, seeders.All()...)` 写入 20 条，最终 `count=21`；主流程不再使用与 seeder 相同的 `WithSeed(42)`，避免邮箱重复触发唯一约束。框架不记录是否已填充，seeder 应自行保证幂等；`Seed` 按传入顺序执行、遇到首个错误停止，重复/空 `Name()` 在启动前校验失败且不执行任何 seeder。

在单二进制应用（见 [`examples/app/`](../../examples/app/)）中启用 `Options.Modules.Database` 后自动注册 `db:migrate`、`db:migrate:rollback`、`db:migrate:status`、`db:seed` 命令；命令行为见 [docs/app.md](../app.md) 与 [docs/console.md](../console.md)。

## 常见问题

- **需要安装 C 编译器吗？** 不需要；SQLite 使用纯 Go 驱动，`CGO_ENABLED=0` 可构建与交叉编译。
- **MySQL/PostgreSQL 在启动时连不上会报错吗？** 不会；`Open` 不建立网络连接，首次查询/操作才返回连接错误。SQLite 例外，`Open` 会打开或创建库文件。
- **怎么连接多个数据库？** 设置 `DB_CONNECTIONS=main,read` 并用 `DB_MAIN_*`/`DB_READ_*` 覆盖；第一个是默认连接，用 `dbm.DB("read")` 取命名连接；没有单独的 `DB_CONNECTION` 变量。
- **示例第二次运行为什么邮箱冲突？** 示例用固定 seed 的 seeder 写入 20 条数据，重复运行前删除 `storage/database.sqlite`；框架不记录填充状态，生产 seeder 应自行做幂等（如 `FirstOrCreate`）。
- **为什么 SQLite 不支持 `Change()`？** SQLite 没有对应的 `ALTER COLUMN` 能力；Schema 会返回 `ErrUnsupported`，需要重建表迁移或使用 `s.Exec` 原生 SQL。
- **迁移会并发加锁吗？** 不会；迁移由单个 CLI/发布步骤执行，不要在多个实例同时执行。
- **错误里会泄露密码吗？** 配置与初始化错误只携带连接名/键名与原因，不包含密码或 DSN。

## 相关链接

- 设计文档：[docs/database.md](../database.md)、[docs/schema.md](../schema.md)、[docs/sql-dialect.md](../sql-dialect.md)、[docs/app.md](../app.md)
- 配置参考：[configuration.md](../configuration.md)
- 示例：[examples/database/](../../examples/database/)、[examples/database/main.go](../../examples/database/main.go)、[examples/database/migrations/20261222_create_users.go](../../examples/database/migrations/20261222_create_users.go)、[examples/database/factories/user_factory.go](../../examples/database/factories/user_factory.go)、[examples/database/seeders/user_seeder.go](../../examples/database/seeders/user_seeder.go)
- 手册：[用户开发者使用手册](README.md)
