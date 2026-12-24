# filesystem 使用手册

> 状态：已实现｜日期：2026-12-24
> 示例：`examples/filesystem/`
> 设计文档：[docs/filesystem.md](../filesystem.md)｜配置参考：[configuration.md](../configuration.md)

## 能做什么

- 用 `filesystem.Open` 按配置创建多个命名磁盘（`Manager`），通过 `Default()`/`Disk(name)` 取用；
- 统一 `*filesystem.Disk` API：读写字节与流、存在性/元信息、复制/移动/删除、目录遍历与创建删除、URL 与临时地址；
- 内置 `local`（本地磁盘，原子替换写入）与 `s3`（AWS SDK v2，兼容 MinIO/R2 等 S3 端点）驱动；
- 通过 `filesystem.RegisterDriver` 注册自定义驱动，按 `FILESYSTEM_<NAME>_DRIVER` 选中；
- 业务路径统一 `/` 分隔并做校验，磁盘 `Prefix` 自动拼接/剥离，错误日志统一带磁盘与操作字段。

完整配置键、默认值、Driver 接口与 S3 行为见 [docs/filesystem.md](../filesystem.md)，本页不重复维护配置表。

## 运行前准备

- Go 1.27.3 及以上。
- 默认只创建单个 `local` 磁盘（根目录 `storage/app`），**不需要外部服务**；最小 `.env` 见 [`examples/filesystem/.env.example`](../../examples/filesystem/.env.example)。
- S3 属于外部依赖：需要可访问的 S3/MinIO 服务与 `FILESYSTEM_BUCKET`、`FILESYSTEM_REGION` 及凭据（或 AWS 默认凭据链）；没有 S3 时保持默认 local 路径即可，示例中的 S3 分支会被跳过。

```bash
cd examples/filesystem
cp .env.example .env
```

## 快速开始

```bash
cd examples/filesystem
cp .env.example .env
go run .
rm .env
```

预期输出包含以下内容且无 `level=ERROR`（路径写在 `storage/app` 下）：

```text
time=... level=INFO msg=默认磁盘 component=app name=default disks=[default]
time=... level=INFO msg=读取成功 component=app size=5
time=... level=INFO msg=Stat component=app exists=true size=5 modified=... content_type=""
time=... level=INFO msg=文件 component=app path=notes/big.bin
time=... level=INFO msg=全部文件 component=app path=archive/hello-copy.txt
time=... level=INFO msg=全部文件 component=app path=notes/big.bin
time=... level=INFO msg=目录 component=app path=archive
time=... level=INFO msg=目录 component=app path=notes
```

## 功能：写入、读取与流式 API

```go
disk := fs.Default()

if err := disk.Put(ctx, "notes/hello.txt", []byte("hello"), filesystem.ContentType("text/plain")); err != nil {
	return
}
data, err := disk.Get(ctx, "notes/hello.txt")
if errors.Is(err, filesystem.ErrNotFound) {
	appLog.Warn("文件不存在")
}

rc, err := disk.GetStream(ctx, "notes/hello.txt")
if err == nil {
	_, _ = io.Copy(io.Discard, rc)
	_ = rc.Close() // 读方负责关闭
}
err = disk.PutStream(ctx, "notes/big.bin", strings.NewReader("stream data"))

exists, err := disk.Exists(ctx, "notes/hello.txt")
info, err := disk.Stat(ctx, "notes/hello.txt") // info.Size / LastModified / ContentType / IsDir
```

- 小文件用 `Put`/`Get`，大文件用 `PutStream`/`GetStream`；本地 `Put`/`PutStream` 通过临时文件 + `os.Rename` 原子替换，不出现半写文件；
- 文件不存在返回包装 `filesystem.ErrNotFound`（`errors.Is` 判断）；`Exists` 把不存在转为 `false, nil`；
- `ContentType` 是可选 `PutOption`；本地 `Stat` 的 `ContentType` 为空（不嗅探），S3 可返回对象内容类型；
- `Size`/`LastModified` 是 `Stat` 的便捷封装。

## 功能：复制、移动、删除与目录

```go
if err := disk.Copy(ctx, "notes/hello.txt", "notes/hello-copy.txt"); err != nil {
	return
}
if err := disk.Move(ctx, "notes/hello-copy.txt", "archive/hello-copy.txt"); err != nil {
	return
}
if err := disk.Delete(ctx, "notes/hello.txt"); err != nil {
	return
}

if err := disk.MakeDirectory(ctx, "notes"); err != nil {
	return
}
for path, err := range disk.Files(ctx, "notes") { /* 直接子文件 */ }
for path, err := range disk.AllFiles(ctx, "")   { /* 递归全部文件 */ }
for path, err := range disk.Directories(ctx, "") { /* 直接子目录 */ }
err := disk.DeleteDirectory(ctx, "archive")
```

- `Files`/`Directories` 返回直接子项，`AllFiles` 递归全部文件；路径为相对存储根的 `/` 路径（已去掉磁盘 Prefix）；目录不存在返回空序列；
- 遍历使用 `iter.Seq2[string, error]`，错误通过 `(path, err)` 返回；调用方 `break` 可提前结束；
- `Delete` 与 `DeleteDirectory` 对不存在目标返回 nil（幂等）；路径为空、含 `..`/反斜杠/NUL 或绝对路径返回 `filesystem.ErrInvalidPath`；不能删除磁盘根；
- 跨磁盘 `Copy`/`Move` 不支持（例如 local → S3），需要时先 `GetStream` 再 `PutStream`。

## 功能：URL 与 S3

```go
if url, err := disk.URL(ctx, "notes/hello.txt"); err == nil {
	appLog.Info("访问地址", "url", url)
}
```

- 本地磁盘只有配置了 `FILESYSTEM_URL` 才能生成 URL，否则返回 `filesystem.ErrUnsupported`；本地 `TemporaryURL` 始终返回 `ErrUnsupported`；
- S3 的 `URL` 可被自定义 `FILESYSTEM_URL`（如 CDN）覆盖，否则按 Endpoint/Region 生成地址；`TemporaryURL` 生成预签名 GET，TTL 必须在 1s–7d 之间；
- S3 示例配置（需要外部 S3/MinIO 服务；MinIO 通常需要 `PATH_STYLE=true`）：

  ```dotenv
  FILESYSTEM_DISKS=public,s3
  FILESYSTEM_PUBLIC_ROOT=storage/app/public
  FILESYSTEM_PUBLIC_URL=/storage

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

- 示例中的 `fs.Disk("s3")` 分支只在配置了名为 `s3` 的磁盘时执行；没有 S3 服务时请保持默认 local 配置，不要启用该分支。

## 功能：多磁盘

通过环境变量覆盖演示多磁盘（第一个磁盘是默认磁盘）：

```bash
cd examples/filesystem
cp .env.example .env
FILESYSTEM_DISKS=public,private \
FILESYSTEM_PUBLIC_ROOT=storage/app/public \
FILESYSTEM_PUBLIC_URL=/storage \
FILESYSTEM_PRIVATE_ROOT=storage/app/private \
go run .
rm -f .env
```

预期输出包含：

```text
time=... level=INFO msg=默认磁盘 component=app name=public disks="[public private]"
time=... level=INFO msg=访问地址 component=app url=/storage/notes/hello.txt
time=... level=INFO msg=头像 component=app url=/storage/avatars/1.png err=<nil>
```

规则：不带名字的 `FILESYSTEM_*` 是所有磁盘的基配置，`FILESYSTEM_<NAME>_*` 只覆盖差异项；写了命名覆盖就必须在 `FILESYSTEM_DISKS` 中列出该名字；磁盘名只允许小写字母/数字/下划线，重名、空名、非法名在 `Open` 报错；`fs.Names()` 按配置顺序返回，`fs.Disk(name)` 未知名字返回错误。

## 功能：驱动注册

内置 `local` 与 `s3` 通过同一注册表注册，`filesystem.Open` 按 `FILESYSTEM_<NAME>_DRIVER` 选择驱动，不写死 `switch`。自定义驱动：

- 实现 `filesystem.Driver` 接口（`Put`/`PutStream`/`Get`/`GetStream`/`Stat`/`Delete`/`Copy`/`Move`/`URL`/`TemporaryURL`/`Files`/`AllFiles`/`Directories`/`MakeDirectory`/`DeleteDirectory`）；
- 调用 `filesystem.RegisterDriver(name, factory)` 注册，名字只允许 `[a-z0-9_]`，空名/非法名/重复（含内置名）返回错误，并发安全；
- 工厂接收 `filesystem.DriverContext`（`Env`/`Disk`/`Logger`），在每次 `Open` 创建磁盘时调用；自定义驱动不要自行拼接 `Disk.Prefix`，由 `Disk` 统一处理；
- 不通过配置也可直接 `filesystem.New(name, driver, prefix, logger)` 包装一个 `Driver`；示例测试场景可用该方式注入。

完整 `Driver` 接口、`DriverContext` 与自定义驱动示例见 [docs/filesystem.md](../filesystem.md)「扩展自定义驱动」。

## 常见问题

- **默认需要 S3 或 MinIO 吗？** 不需要；默认单个 `local` 磁盘写到 `storage/app`；S3 是可选外部依赖，未配置时示例自动跳过 S3 分支。
- **为什么本地 `URL()` 返回不支持？** 本地磁盘需要配置 `FILESYSTEM_URL` 才能拼访问地址；未配置返回 `filesystem.ErrUnsupported`，`TemporaryURL` 在本地始终不支持。
- **`Prefix` 为什么没出现在列表路径里？** Disk 在调用驱动前拼接 Prefix、返回列表时剥离 Prefix，业务拿到的都是磁盘内相对路径。
- **可以跨磁盘复制/移动吗？** 不支持；请先 `GetStream` 再 `PutStream`。
- **本地并发写同一路径会写坏文件吗？** 不会出现半写文件（临时文件 + rename），最后写入者生效；不提供文件锁。
- **路径能逃出根目录吗？** 非法路径（`..`、绝对路径、反斜杠、NUL、空文件路径）在调用驱动前被拒绝；本地不额外防 symlink 逃逸，Root 应为专用目录。
- **S3 上传大文件有什么限制？** `PutStream` 使用分片上传；`Copy` 使用 `CopyObject`，单个对象上限 5 GiB，超过时需流式搬运或自行处理。

## 相关链接

- 设计文档：[docs/filesystem.md](../filesystem.md)、[docs/app.md](../app.md)
- 配置参考：[configuration.md](../configuration.md)
- 示例：[examples/filesystem/](../../examples/filesystem/)、[examples/filesystem/main.go](../../examples/filesystem/main.go)、[examples/filesystem/.env.example](../../examples/filesystem/.env.example)
- 手册：[用户开发者使用手册](README.md)
