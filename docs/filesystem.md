# filesystem 设计（磁盘 + 驱动 + 泛用 API）

> 状态：已实现｜日期：2026-12-24
> 模块装配：`app` 仅在 `Options.Modules.Filesystem = true` 时读取 `FILESYSTEM_*` 并装配 `App.Filesystem`（默认 local 磁盘 `storage/app`，无 `FILESYSTEM_*` 配置也可用）；未启用时 `App.Filesystem` 为 nil 且不读取/校验 `FILESYSTEM_*`。详见 [app.md](app.md)「显式模块装配（Options.Modules）」
> 用法示例：`examples/filesystem/main.go`、`examples/filesystem/.env.example`
> 包路径：`github.com/yekern/gin-simple-framework/filesystem`

## 一句话

文件系统 = 小 `Driver` 接口（local / S3 / 自定义，注册名后按配置选中）+ `Disk` 包装（路径校验、Prefix、错误日志、Exists/Size 等便捷方法）+ `Manager` 管理多个命名磁盘 + 包级 `RegisterDriver` 扩展。业务只面对 `*filesystem.Disk`，路径统一用 `/` 分隔的相对路径；本地存到 `Root` 下的相对路径，S3 存到 `Bucket` 下的 key。

## 怎么用

```go
env := config.NewEnv(".env")
fsCfg := filesystem.ConfigFromEnv(env)
logCfg := logging.ConfigFromEnv(env)
if err := env.Err(); err != nil {
    return err
}

logger, closeLog, err := logging.New(logCfg)
if err != nil {
    return err
}
defer closeLog()
slog.SetDefault(logger)

fs, err := filesystem.Open(ctx, fsCfg, env, logger)
if err != nil {
    return err
}
defer fs.Close()

disk := fs.Default() // FILESYSTEM_DISKS 的第一个

// 写入 / 读取
err = disk.Put(ctx, "notes/hello.txt", []byte("hello"), filesystem.ContentType("text/plain"))
data, err := disk.Get(ctx, "notes/hello.txt")
if errors.Is(err, filesystem.ErrNotFound) {
    // 不存在
}

// 流式读写（大文件）
rc, err := disk.GetStream(ctx, "notes/hello.txt")
if err == nil {
    defer rc.Close()
    _, _ = io.Copy(io.Discard, rc)
}
err = disk.PutStream(ctx, "notes/big.bin", reader)

exists, err := disk.Exists(ctx, "notes/hello.txt")
info, err := disk.Stat(ctx, "notes/hello.txt") // info.Size / info.LastModified / info.ContentType / info.IsDir

// 复制、移动、删除（同一磁盘内；删除不存在返回 nil）
err = disk.Copy(ctx, "notes/hello.txt", "notes/copy.txt")
err = disk.Move(ctx, "notes/copy.txt", "archive/copy.txt")
err = disk.Delete(ctx, "notes/hello.txt")

// 目录
err = disk.MakeDirectory(ctx, "notes")
for path, err := range disk.Files(ctx, "notes") { /* 直接子文件 */ }
for path, err := range disk.AllFiles(ctx, "")   { /* 递归全部文件 */ }
for path, err := range disk.Directories(ctx, "") { /* 直接子目录 */ }
err = disk.DeleteDirectory(ctx, "notes")

// 访问地址
url, err := disk.URL(ctx, "avatars/1.png")                  // 本地需配 URL；S3 生成对象地址/自定义 CDN 域名
tmp, err := disk.TemporaryURL(ctx, "reports/2026.pdf", 15*time.Minute) // S3 预签名；本地返回 ErrUnsupported

// 多磁盘：按名字取
public, err := fs.Disk("public") // 本地 public 目录
s3, err := fs.Disk("s3")         // S3 磁盘
```

## 配置

> `Options.Modules.Filesystem = true` 时应用装配 filesystem；未设置 `FILESYSTEM_*` 时使用单 `default` local 磁盘；`FILESYSTEM_*` 配置非法或驱动依赖缺失时启动报错。

```go
type Config struct {
    Disks []DiskConfig // 至少一个；第一个是默认磁盘
}

type DiskConfig struct {
    Name string // 磁盘名；FILESYSTEM_DISKS 里的名字

    Driver string // local | s3 | 自定义注册名；FILESYSTEM_DRIVER

    Root   string // local：根目录；FILESYSTEM_ROOT，默认 storage/app
    URL    string // local：公共访问前缀（如 /storage）；S3：自定义公共地址（如 CDN）；FILESYSTEM_URL
    Prefix string // 所有驱动通用的磁盘内前缀（如 uploads）；FILESYSTEM_PREFIX

    Bucket          string // S3：FILESYSTEM_BUCKET（必填）
    Region          string // S3：FILESYSTEM_REGION，默认 us-east-1
    Endpoint        string // S3：FILESYSTEM_ENDPOINT（MinIO 等，可空）
    AccessKeyID     string // S3：FILESYSTEM_ACCESS_KEY_ID（可空，空则 AWS 默认凭据链）
    SecretAccessKey string // S3：FILESYSTEM_SECRET_ACCESS_KEY
    PathStyle       bool   // S3：FILESYSTEM_PATH_STYLE，默认 false
}

func ConfigFromEnv(env *config.Env) Config
```

| 配置键 | 默认 | 说明 |
|---|---|---|
| `FILESYSTEM_DISKS` | 未设置时只有一个 `default` | 要初始化的命名磁盘列表（逗号分隔）；**第一个是默认磁盘**；不设置时创建单个 `default` 磁盘 |
| `FILESYSTEM_DRIVER` | `local` | 驱动名（小写匹配）：`local` / `s3` / 自定义注册名 |
| `FILESYSTEM_ROOT` | `storage/app` | `local` 磁盘根目录；不存在时 `Open` 自动创建 |
| `FILESYSTEM_URL` | 空 | `local` 的公共访问前缀；`s3` 的自定义公共地址（如 CDN 域名） |
| `FILESYSTEM_PREFIX` | 空 | 磁盘内前缀，对 local / s3 都生效（见下文） |
| `FILESYSTEM_BUCKET` | 空 | S3 bucket，`driver=s3` 时必填 |
| `FILESYSTEM_REGION` | `us-east-1` | S3 region |
| `FILESYSTEM_ENDPOINT` | 空 | 自定义 S3 端点（MinIO / R2 / 自建 S3） |
| `FILESYSTEM_ACCESS_KEY_ID` / `FILESYSTEM_SECRET_ACCESS_KEY` | 空 | 静态凭据；都为空时用 AWS SDK 默认凭据链（环境变量、IAM 角色等）；只设一个会校验失败 |
| `FILESYSTEM_PATH_STYLE` | `false` | 是否使用 path-style 访问（MinIO 等通常需要 `true`） |

多磁盘覆盖规则（和 database / redis 一致）：

- 不带名字的 `FILESYSTEM_*` 是所有磁盘继承的公共基配置；
- 每个命名磁盘用 `FILESYSTEM_<NAME>_<KEY>` 覆盖（如 `FILESYSTEM_PUBLIC_ROOT`、`FILESYSTEM_S3_BUCKET`、`FILESYSTEM_S3_ACCESS_KEY_ID`）；只写需要覆盖的项，其余继承公共基配置；
- 写了 `FILESYSTEM_<NAME>_*` 就必须在 `FILESYSTEM_DISKS` 里列出该名字，否则不会被读取（不会报错）；
- 磁盘名小写字母/数字/下划线；env 中磁盘名转大写；重名、空名、非法名在 `Open` 返回错误。

`.env` 示例（多个磁盘）：

```dotenv
# 要初始化的磁盘；第一个是默认磁盘
FILESYSTEM_DISKS=public,private,s3

# 公共基配置：所有磁盘继承
FILESYSTEM_DRIVER=local
FILESYSTEM_ROOT=storage/app
FILESYSTEM_REGION=us-east-1

# public：本地公开目录（覆盖 Root 和 URL）
FILESYSTEM_PUBLIC_DRIVER=local
FILESYSTEM_PUBLIC_ROOT=storage/app/public
FILESYSTEM_PUBLIC_URL=/storage

# private：本地私有目录，继承 DRIVER/Root 之外的公共配置
FILESYSTEM_PRIVATE_ROOT=storage/app/private

# s3：对象存储
FILESYSTEM_S3_DRIVER=s3
FILESYSTEM_S3_BUCKET=my-bucket
FILESYSTEM_S3_REGION=ap-southeast-1
FILESYSTEM_S3_PREFIX=uploads
# MinIO 示例：
# FILESYSTEM_S3_ENDPOINT=http://127.0.0.1:9000
# FILESYSTEM_S3_PATH_STYLE=true
# FILESYSTEM_S3_ACCESS_KEY_ID=minioadmin
# FILESYSTEM_S3_SECRET_ACCESS_KEY=minioadmin
```

单磁盘时不用设 `FILESYSTEM_DISKS`：

```dotenv
FILESYSTEM_DRIVER=local
FILESYSTEM_ROOT=storage/app
# 或
# FILESYSTEM_DRIVER=s3
# FILESYSTEM_BUCKET=my-bucket
# FILESYSTEM_REGION=ap-southeast-1
```

## 类型与 API

### Manager 与 Open

```go
type Manager struct { /* disks map + 顺序 + logger */ }

func Open(ctx context.Context, cfg Config, env *config.Env, logger *slog.Logger) (*Manager, error)
func (m *Manager) Default() *Disk              // 第一个磁盘
func (m *Manager) Disk(name string) (*Disk, error) // 未知名字返回错误
func (m *Manager) Names() []string             // 按配置顺序
func (m *Manager) Close() error                // 关闭实现 io.Closer 的驱动；幂等

type DriverContext struct {
    Env    *config.Env    // 自定义驱动可读取自己的配置键；可为 nil
    Disk   DiskConfig     // 当前磁盘的已解析配置
    Logger *slog.Logger   // 已注入的 logger
}
type DriverFactory func(DriverContext) (Driver, error)

// 注册/扩展驱动：名字小写匹配，只允许 [a-z0-9_]；空名/非法/重复（含内置名）返回 error；并发安全
func RegisterDriver(name string, factory DriverFactory) error
```

`Open` 的校验与行为：

- 每个磁盘：名字非空且唯一、合法；`Driver` 非空且已在注册表注册；
- `local`：`Root` 非空，目录不存在时创建（0755），路径为文件时报错；
- `s3`：`Bucket`、`Region` 非空；`AccessKeyID`/`SecretAccessKey` 要么都设、要么都空；`Endpoint` 若非空必须是 `http(s)://` URL；
- 任一磁盘创建失败则整体返回错误（错误带磁盘名，不含密钥）；内置驱动无长连接，失败无需清理；
- 内置 `local`、`s3` 也在同一注册表登记（包初始化时），`Open` 不写死 `switch`；新增驱动 = 实现 `Driver` + `RegisterDriver`。

### Disk API

```go
type Disk struct { /* name、prefix、driver、logger */ }

// 直接注入自定义 Driver / 测试用；logger 可 nil（用 slog.Default()）
func New(name string, driver Driver, prefix string, logger *slog.Logger) *Disk
func (d *Disk) Name() string

func (d *Disk) Put(ctx context.Context, path string, data []byte, opts ...PutOption) error
func (d *Disk) PutStream(ctx context.Context, path string, r io.Reader, opts ...PutOption) error
func (d *Disk) Get(ctx context.Context, path string) ([]byte, error)
func (d *Disk) GetStream(ctx context.Context, path string) (io.ReadCloser, error)
func (d *Disk) Exists(ctx context.Context, path string) (bool, error)
func (d *Disk) Stat(ctx context.Context, path string) (FileInfo, error)
func (d *Disk) Size(ctx context.Context, path string) (int64, error)
func (d *Disk) LastModified(ctx context.Context, path string) (time.Time, error)
func (d *Disk) Delete(ctx context.Context, path string) error
func (d *Disk) Copy(ctx context.Context, from, to string) error
func (d *Disk) Move(ctx context.Context, from, to string) error
func (d *Disk) URL(ctx context.Context, path string) (string, error)
func (d *Disk) TemporaryURL(ctx context.Context, path string, ttl time.Duration) (string, error)
func (d *Disk) Files(ctx context.Context, directory string) iter.Seq2[string, error]
func (d *Disk) AllFiles(ctx context.Context, directory string) iter.Seq2[string, error]
func (d *Disk) Directories(ctx context.Context, directory string) iter.Seq2[string, error]
func (d *Disk) MakeDirectory(ctx context.Context, path string) error
func (d *Disk) DeleteDirectory(ctx context.Context, path string) error

type PutOptions struct {
    ContentType string // 如 "image/png"；为空时由驱动决定（本地按扩展名/不设置；S3 不设置）
}
type PutOption func(*PutOptions)
func ContentType(value string) PutOption

type FileInfo struct {
    Size         int64
    LastModified time.Time
    ContentType  string
    IsDir        bool
}

var (
    ErrNotFound    = errors.New("filesystem: not found")
    ErrUnsupported = errors.New("filesystem: unsupported")
    ErrInvalidPath = errors.New("filesystem: invalid path")
)
```

### Driver 接口（自定义驱动实现这组方法）

```go
type Driver interface {
    Put(ctx context.Context, path string, data []byte, opts PutOptions) error
    PutStream(ctx context.Context, path string, r io.Reader, opts PutOptions) error
    Get(ctx context.Context, path string) ([]byte, error)
    GetStream(ctx context.Context, path string) (io.ReadCloser, error)
    Stat(ctx context.Context, path string) (FileInfo, error)
    Delete(ctx context.Context, path string) error
    Copy(ctx context.Context, from, to string) error
    Move(ctx context.Context, from, to string) error
    URL(ctx context.Context, path string) (string, error)
    TemporaryURL(ctx context.Context, path string, ttl time.Duration) (string, error)
    Files(ctx context.Context, directory string) iter.Seq2[string, error]
    AllFiles(ctx context.Context, directory string) iter.Seq2[string, error]
    Directories(ctx context.Context, directory string) iter.Seq2[string, error]
    MakeDirectory(ctx context.Context, path string) error
    DeleteDirectory(ctx context.Context, path string) error
}
```

驱动实现的约定：

- 路径都是 `/` 分隔、相对于存储根（local 的 Root / S3 的 Bucket）的路径，不含 Disk 的 Prefix——**Prefix 由 Disk 在调用 Driver 前拼上、返回列表时去掉**；
- 文件不存在返回包装 `ErrNotFound` 的错误（`errors.Is` 可判断）；不支持的操作用 `ErrUnsupported`；
- `Delete` 和 `DeleteDirectory` 对不存在的目标返回 nil（幂等）；
- `Files`/`Directories` 返回直接子项，`AllFiles` 递归全部文件；路径都相对于存储根；目录不存在返回空序列（不报错）；错误通过 `(path, err)` yield 出去；**以 `/` 结尾的对象视为目录占位符，不出现在 `Files`/`AllFiles` 中**；`Stat` 对 `/` 结尾 key 返回 `ErrNotFound`；
- `URL`/`TemporaryURL` 只生成地址，不检查对象是否存在；不支持的返回 `ErrUnsupported`。

## 内置驱动

### Local（本地磁盘）

- 根目录 `Root`（`Open` 时自动 `MkdirAll`）；业务路径映射到 `Root/<Prefix>/<path>`，全部操作限制在 Root 内；
- `Put`：在目标目录写临时文件 → 关闭 → `os.Rename` 覆盖（原子替换，不出现半写文件）；目录不存在时自动创建；文件权限 `0644`；
- `PutStream`：同 `Put`，流式写入临时文件后 rename；失败清理临时文件；
- `Get`：`os.ReadFile`；不存在映射 `ErrNotFound`；`GetStream` 返回打开的文件（调用方负责 `Close`）；
- `Stat`：`os.Stat`；不存在 `ErrNotFound`；`IsDir` 反映目录；`Size`/`LastModified` 直接来自文件系统；`ContentType` 不填（空）；
- `Delete`：删除文件；不存在返回 nil；目标是目录时返回错误（用 `DeleteDirectory`）；
- `Copy`：读源 → 写目标（同 `Put` 原子写）；源不存在 `ErrNotFound`；
- `Move`：确保目标父目录存在后 `os.Rename`（同一磁盘根内原子）；跨文件系统错误原样返回；源不存在 `ErrNotFound`；
- `MakeDirectory`：`MkdirAll`，已存在为目录时 nil；路径已是文件时报错；
- `DeleteDirectory`：`os.RemoveAll`；不存在返回 nil；路径为空（磁盘根）拒绝，`ErrInvalidPath`；
- `Files`/`AllFiles`/`Directories`：遍历目录，路径用 `/` 分隔；`directory==""` 表示根；目录不存在返回空序列；`ctx` 取消时 yield `ctx.Err()`；
- `URL`：配置了 `URL` 时返回 `<URL>/<路径（逐段转义）>`；`URL` 为空返回 `ErrUnsupported`；`TemporaryURL` 始终 `ErrUnsupported`；
- 不做全局锁：并发写同一路径是最后写入者生效（不会写坏文件）；不做符号链接逃逸检测（Root 应为专用目录，不要在其中放指向外部的 symlink）。

### S3（对象存储，基于 AWS SDK v2）

依赖：`github.com/aws/aws-sdk-go-v2`（`config`、`credentials`、`service/s3`、`feature/s3/manager`）。

- 客户端创建：`Region` +（设置了静态凭据则用静态凭据，否则用 SDK 默认凭据链）；`Endpoint` 设置了则覆盖服务地址；`PathStyle=true` 时启用 path-style；`Prefix` 与业务 path 拼成对象 key；
- `Put`：`PutObject`（设置 ContentType，有 `PutOptions.ContentType` 时）；`PutStream`：`manager.Uploader` 流式上传（大文件自动分片，不要求已知长度）；
- `Get`：`GetObject` + `io.ReadAll`；`GetStream`：返回响应体 `Body`（调用方 `Close`）；`NoSuchKey`/`NotFound`/404 映射 `ErrNotFound`；
- `Stat`：`HeadObject`，返回 `Size`、`LastModified`、`ContentType`；不存在 `ErrNotFound`；
- `Delete`：`DeleteObject`（幂等，不存在也 nil）；
- `Copy`：`CopyObject`（源/目标在同一 bucket）；`Move`：`CopyObject` 后 `DeleteObject`；`CopyObject` 单次上限 5 GiB，超出时返回驱动错误（需要更大文件时用流式读写自行搬运）；
- `MakeDirectory`：创建一个以 `/` 结尾的 0 字节占位对象（如 `prefix/`）；`DeleteDirectory`：列举该目录前缀下全部对象并分批（1000 个/批）删除，不存在返回 nil；路径为空拒绝；
- `Files`：`ListObjectsV2` + `Delimiter="/"`，返回直接子对象 key（跳过以 `/` 结尾的目录占位对象）；`Directories`：返回 `CommonPrefixes`；`AllFiles`：不带 Delimiter 递归列举全部对象 key（分页），**跳过所有以 `/` 结尾的目录占位对象**；
- `URL`：优先用自定义 `URL`（如 CDN）拼 `<URL>/<key>`；否则按 `Endpoint`/`Region` 拼地址：`PathStyle=true` 用 `scheme://host/<endpoint path>/bucket/key`，否则 `scheme://bucket.host/<endpoint path>/key`（`<endpoint path>` 是 `Endpoint` 的路径前缀并去掉末尾 `/`，如 `https://host/minio` 保留 `/minio`，无路径时为空）；默认 AWS 地址 `https://<bucket>.s3.<region>.amazonaws.com/<key>`；
- `TemporaryURL`：预签名 GET（SigV4），`ttl` 必须在 `1s` 到 `7d` 之间，否则返回错误；
- 对象 key 用 `/` 分隔，路径校验与 local 相同；`Get`/`Put` 传入的路径必须是确定的文件路径（空路径拒绝）；
- 错误信息不输出 AccessKey/Secret；SDK 自身会做有限重试，本包不额外重试。

## 扩展自定义驱动

```go
// 自己的驱动包
type OSSDriver struct { /* 第三方客户端 */ }

var _ filesystem.Driver = (*OSSDriver)(nil)

func (s *OSSDriver) Put(ctx context.Context, p string, data []byte, opts filesystem.PutOptions) error { /* ... */ }
// ... 其余 Driver 方法

func init() {
    err := filesystem.RegisterDriver("oss", func(dc filesystem.DriverContext) (filesystem.Driver, error) {
        endpoint := ""
        if dc.Env != nil { // DriverContext.Env 可能为 nil
            endpoint = dc.Env.String("FILESYSTEM_OSS_ENDPOINT", "")
        }
        // 不要传 dc.Disk.Prefix:Prefix 由 Disk 统一拼接/剥离,驱动只处理磁盘内相对路径
        return NewOSSDriver(endpoint, dc.Disk.Bucket, dc.Logger)
    })
    if err != nil {
        panic(err)
    }
}
```

```dotenv
FILESYSTEM_DISKS=public,images
FILESYSTEM_IMAGES_DRIVER=oss
FILESYSTEM_IMAGES_BUCKET=images-bucket
FILESYSTEM_IMAGES_ENDPOINT=https://oss.example.com
```

```go
fs, err := filesystem.Open(ctx, filesystem.ConfigFromEnv(env), env, logger)
images, err := fs.Disk("images")
```

规则：

- 注册工厂在每次 `Open` 创建对应磁盘时调用一次；`DriverContext.Env` 供驱动读取自己额外的配置键（可能为 nil，内置驱动不依赖它）；
- 不想走配置名时可以直接 `filesystem.New("name", &OSSDriver{...}, "prefix", logger)`；
- 内置名字 `local`/`s3` 已占用，重复注册返回错误；注册名只允许 `[a-z0-9_]`。

## 行为规则

### 路径与 Prefix

- 业务路径统一用 `/` 相对路径，如 `avatars/2026/1.png`；禁止空路径（文件操作）、绝对路径、`..`、反斜杠 `\`、NUL；重复斜杠和 `./` 用 `path.Clean` 收敛，首尾 `/` 去掉；
- 目录 API 允许 `directory==""` 表示根；`MakeDirectory("")` 返回 `ErrInvalidPath`；`DeleteDirectory("")` 返回 `ErrInvalidPath`（不能删磁盘根）；
- 磁盘 `Prefix` 规整为同样规则（去首尾 `/`，空表示无前缀）；Disk 对文件路径拼 `prefix/path` 后交给 Driver；列表结果去掉 `prefix/` 前缀后返回给业务；列表返回的路径可直接再传给 `Get`/`Delete` 等；
- 非法路径返回包装 `ErrInvalidPath` 的错误，不调用 Driver；磁盘名字/驱动名校验错误在 `Open` 返回。

### 错误与日志

- `ErrNotFound`：通过 `errors.Is(err, filesystem.ErrNotFound)` 判断；`Exists` 把 `ErrNotFound` 转为 `false, nil`，其他错误原样返回；
- `errors.Is(err, filesystem.ErrUnsupported)` 表示该驱动/配置不支持（本地 TemporaryURL、本地未配 URL 的 URL 等）；
- 错误消息带磁盘名、操作、业务路径，不含文件内容与密钥；
- `Disk` 在返回非 `ErrNotFound`/`ErrInvalidPath`/`ErrUnsupported` 错误时用 logger 记录 error（`component=filesystem`、`disk`、`op`、`path`、`err`）；`logger == nil` 用 `slog.Default()`；驱动不要重复打日志；
- 不自动重试；不静默吞掉错误。

### 流式与并发

- `Get`/`Put` 是整块字节便捷方法；大文件用 `GetStream`/`PutStream`，流的所有权归调用方（`Close` 由调用方负责）；
- `Put` 写入成功前不应被读到半写内容（本地靠临时文件 + rename；S3 靠对象原子可见）；
- 并发写同一路径由底层后写覆盖前写；不提供文件锁；跨进程/多实例仅 S3 天然共享，本地磁盘只属于单机；
- `Disk`、`Manager` 并发安全（无共享可变状态，除只读字段）；`Close` 幂等。

## 文件布局

```text
filesystem/
├── config.go    // Config、DiskConfig、ConfigFromEnv
├── filesystem.go // Manager、Open、Disk、错误、PutOption、RegisterDriver
├── local.go     // Local 驱动
├── s3.go        // S3 驱动（AWS SDK v2）
└── *_test.go
```

示例：`examples/filesystem/main.go`、`examples/filesystem/.env.example`。

## 边界与不做

- 内置只提供 `local` 和 `s3`；OSS/COS/MinIO 等通过自定义驱动接入（MinIO 可直接用 `s3` + `Endpoint` + `PathStyle=true`）；不内置其他云厂商 SDK；
- `Open` 中途失败清理：按创建逆序调用已创建驱动中实现 `io.Closer` 的 `Close()`（尽力关闭并 `errors.Join` 打开错误与清理错误），不泄漏句柄；
- 不支持跨磁盘 `Copy`/`Move`（例如 local → S3）；需要时先 `GetStream` 再 `PutStream`，或以后再加 `CopyTo`；
- 不做文件锁、版本控制、生命周期/过期清理、加密/压缩、图片处理、断点续传、分片前端直传、签名上传 URL；
- `URL` 不校验对象是否存在；本地 `TemporaryURL` 不支持（返回 `ErrUnsupported`）；S3 预签名 TTL 限 1s–7d；
- S3 `Copy` 使用 `CopyObject`，不处理超过 5 GiB 的单对象复制；
- 本地驱动不防符号链接逃逸（Root 应为专用目录）；不提供网络共享盘（NFS/SMB）一致性保证；
- 不做文件内容类型嗅探（除调用方传 `ContentType(...)`）；不解析/改写文件内容；
- 不自动重试、不做离线队列、不做异步操作。

## 验收

| 场景 | 预期 | 测试 |
|---|---|---|
| 配置与多磁盘 | `ConfigFromEnv` 读取 `FILESYSTEM_DISKS` 与公共/命名覆盖、默认值（local Root `storage/app`、Region `us-east-1`、PathStyle false）；未设 `FILESYSTEM_DISKS` 时单个 `default`；第一个为默认磁盘；管理器中 `Disk(name)` 取对应磁盘，未知名字报错；覆盖项只写部分字段时其余继承 | `go test ./filesystem -run TestConfig` |
| 驱动注册与校验 | 内置 local/s3 已注册；自定义驱动注册后按 `FILESYSTEM_<NAME>_DRIVER` 选中；未注册驱动、非法名、重复名（含内置）报错；`Open` 校验磁盘名重复/非法、local Root、s3 Bucket/Region/凭据成对/Endpoint 格式；错误带磁盘名且不含密钥；`Open` 中途失败时逆序关闭已创建驱动并 join 错误 | `go test ./filesystem -run TestDriverRegistry`、`TestOpenCleanup` |
| 路径与 Prefix | 合法路径规整；`..`、绝对路径、反斜杠、NUL、空文件路径返回 `ErrInvalidPath`；`DeleteDirectory("")` 拒绝；Prefix 拼接与列表结果去前缀；非法磁盘名报错 | `go test ./filesystem -run TestPaths` |
| Local 读写与原子性 | Put/Get/PutStream/GetStream/Exists/Stat/Size/LastModified 正确；自动建父目录；并发 Put 后读到的总是某个完整内容；不存在返回 `ErrNotFound`；`Url` 未配置返回 `ErrUnsupported`，配置后拼接正确；`TemporaryURL` 返回 `ErrUnsupported` | `go test ./filesystem -run TestLocal` |
| Local 复制/移动/删除/目录 | Copy/Move 正确（Move 后源不存在）；Delete 不存在返回 nil；删除目录用 DeleteDirectory，Delete 目录报错；MakeDirectory 幂等；Files 仅直接子文件、AllFiles 递归、Directories 仅直接子目录；目录不存在返回空序列；路径不能逃出 Root | `go test ./filesystem -run TestLocalDirectory` |
| S3 驱动(离线) | 用本地 httptest S3 stub 覆盖 Put/Get/Stream/Stat/Delete/Copy/Move、Files/AllFiles/Directories(目录占位 `/` 被 Files/AllFiles 跳过、Stat 返回 ErrNotFound)、DeleteDirectory、URL（自定义 URL / path-style / 默认域名 / Endpoint 路径前缀在 path-style 与虚拟主机下保留）、TemporaryURL（TTL 越界报错）、不存在映射 ErrNotFound、凭据/配置校验；测试不依赖真实网络 | `go test ./filesystem -run 'TestS3URLEndpointPath\|TestS3Unit'` |
| S3 集成(可选) | 真实 MinIO/S3 端点覆盖同上与分页/大文件流式上传；未设置 `TEST_S3_*` 环境变量时 `t.Skip` | `go test ./filesystem -run TestS3Integration`(需 `TEST_S3_ENDPOINT`/`TEST_S3_BUCKET`) |
| 日志 | 非 `ErrNotFound`/`ErrInvalidPath`/`ErrUnsupported` 错误产生 `component=filesystem`、`disk`、`op`、`path` 的 error 日志；不含内容/密钥 | `go test ./filesystem -run TestLogging` |
| Close | 实现 `io.Closer` 的驱动被调用一次；重复 Close 不报错 | `go test ./filesystem -run TestClose` |

## 默认值（已确认）

| 项 | 默认 |
|---|---|
| 包名/文档 | `filesystem`（`docs/filesystem.md`） |
| 配置命名 | `FILESYSTEM_DISKS` + `FILESYSTEM_*` 公共基配置 + `FILESYSTEM_<NAME>_*` 覆盖（同 database/redis 规则：第一个为默认磁盘） |
| 内置驱动 | `local`、`s3`；其他驱动通过 `RegisterDriver` 接入；OSS/COS 不内置 |
| 多磁盘 | `Open` 返回 `*Manager`；`Default()`、`Disk(name)`、`Names()`、`Close()` |
| Prefix | 所有驱动通用，由 `Disk` 统一拼接/剥离；空表示无前缀 |
| 本地根目录 | `FILESYSTEM_ROOT` 默认 `storage/app`，`Open` 自动创建 |
| S3 默认值 | `Region` 默认 `us-east-1`；`PathStyle` 默认 `false`；静态凭据为空时走 AWS 默认凭据链；`Prefix` 默认空 |
| 删除不存在 | `Delete`/`DeleteDirectory` 幂等返回 nil |
| 列表 | `Files`/`Directories` 直接子项，`AllFiles` 递归；目录不存在返回空序列；返回相对路径（已去 Prefix） |
| 跨磁盘复制/移动 | v1 不做 |
| 本地 URL | 需要 `URL` 配置（公共前缀或 CDN）；未配置 `ErrUnsupported`；`TemporaryURL` 不支持 |
| S3 临时地址 | 预签名 GET，TTL 1s–7d；`URL` 可被自定义 `URL`（CDN）覆盖 |
| S3 Copy 限制 | 使用 `CopyObject`，单对象 5 GiB 上限，超过返回驱动错误 |
| 并发 | 不做文件锁；本地 Put 原子替换，后写覆盖；S3 由对象存储保证；`Disk`/`Manager` 并发安全 |
| 路径安全 | 拒绝 `..`、绝对路径、反斜杠、NUL；本地不额外防 symlink 逃逸（Root 应为专用目录） |
| 本地 `ContentType` | 不嗅探，`Stat` 返回空 |
