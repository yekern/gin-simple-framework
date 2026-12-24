# build 设计（`gsf build` 编译与版本注入）

> 状态：已实现｜日期：2026-12-24
> 关联代码：`cmd/gsf/`、`examples/app/cmd/app/main.go`、`scaffold/_template/{app,mini}/cmd/app/main.go`
> 关联文档：[scaffold.md](scaffold.md)、[make.md](make.md)、[app.md](app.md)、[console.md](console.md)
> 确认方式：按默认决策确认（Q-01～Q-05，2026-12-23）

## 一句话

给 gsf 项目加一个编译命令 `gsf build`：在项目根或任意子目录一条命令把 `./cmd/app` 编成目标平台的可执行文件，固定 `CGO_ENABLED=0` 以支持交叉编译，并通过 `-ldflags "-X main.version=<版本>"` 把版本号注入应用（运行产物 `--version` 可见）。

## 1. 背景与问题

- 实现前 `gsf` CLI 只有 `gsf new` 与 `gsf make <kind>`，构建靠手工执行 `go build -o myapp ./cmd/app`（见 [app.md](app.md) 与 [scaffold.md](scaffold.md)）。
- 交叉编译要自己记 `CGO_ENABLED=0 GOOS=... GOARCH=...`；漏掉 `CGO_ENABLED=0` 可能静默编成本地平台，或撞上 cgo 工具链错误。
- 产物目录/命名每个项目各写各的，`.gitignore` 也各自处理，没有统一约定。
- 实现前版本号写死在入口源码里：完整版模板与 `examples/app` 是 `const version = "1.0.0"`，`--mini` 模板是 `app.Options{Version: "0.1.0"}`。发版时要么改源码，要么手工拼 `-ldflags`；而 `const` 根本无法被 `-X` 注入。
- 项目已经满足纯 Go 条件（实测证据）：
  - `CGO_ENABLED=0 GOOS=<os> GOARCH=<arch> go build -o /dev/null ./examples/app/cmd/app` 在 linux/amd64、linux/arm64、windows/amd64、darwin/arm64 全部通过；
  - `CGO_ENABLED=0 go list -deps ./examples/app/cmd/app | grep -c runtime/cgo` 为 0；
  - SQLite 驱动为 `github.com/glebarez/sqlite` + `modernc.org/sqlite`（纯 Go）；`go.sum` 中 `mattn/go-sqlite3`、`gorm.io/driver/sqlite` 的哈希不在编译依赖图内；
  - `time/tzdata` 已由 `config/env.go` 内嵌，交叉编译产物在没有系统时区库的环境里也能解析 `APP_TIMEZONE`。

## 2. 目标 / 非目标

**目标**

- `gsf build` 一条命令完成：定位项目根、默认入口 `./cmd/app`、产物落到 `build/`、强制纯 Go、交叉/多目标编译、版本注入、稳定的 stdout/错误/退出码契约。
- 两套脚手架模板与 `examples/app` 的版本号改成可注入的 `var version`（默认值不变）：`go build` 不注入时行为不变；`gsf build` 注入后应用 `--version` 显示注入值。
- 文档、索引、`CHANGELOG`、任务表同步；根 `.gitignore` 与两套模板 `.gitignore` 忽略 `build/`。

**非目标**

- 不做通用 Go 项目构建器：默认入口与产物约定只面向 gsf 项目（`go.mod` + `cmd/app`）；其它包由 `--package` 指定。
- 不提供 CGO 开关（不暴露 `CGO_ENABLED=1` 或 `--cgo`）：项目约束就是纯 Go，需要 cgo 的依赖应在编译阶段直接失败。
- 不执行 `go test` / `go vet` / `go mod tidy`；不清理 `build/`；不打包压缩包、不生成 Docker 镜像、不写版本文件。
- 不提供 `--ldflags`、`--tags`、`--race`、`--trimpath` 等 `go build` 透传开关；需要的用户直接用 `go build`。
- 不改 `console` 的版本输出格式与 `app.Options.Version` 语义；不把版本注入 HTTP 头/健康检查等其它位置。
- 不做构建缓存管理、监听重建、交互式选择平台。

## 3. 角色与权限

本地开发者使用；不涉及登录、权限码或租户。

## 4. 需求（可验收）

- **FR-01 命令与参数**：`gsf build [--package path] [--os goos] [--arch goarch] [--target os/arch]... [-o path] [--version string]`。
  - 在项目根或任意子目录运行：向上查找最近 `go.mod` 作为项目根（复用 `cmd/gsf/project.go` 的定位规则）；找不到返回运行错误（退出码 1）。
  - `--package` 默认 `./cmd/app`，路径相对项目根解析；实际入口由项目 `go.mod` 所在目录执行。
  - 不接受任何位置参数；多余参数为用法错误（退出码 2）。
  - `gsf build --version <值>` 是 build 子命令自己的 flag（注入应用版本）；根命令 `gsf --version` 仍输出 gsf 自身版本，二者不混淆。
- **FR-02 纯 Go 构建**：子进程环境固定设置 `CGO_ENABLED=0`，其余环境变量继承当前环境；不提供关闭开关。使用本机 `go` 工具链；`go` 不存在或编译失败均为运行错误（退出码 1），并原样透传 go 的输出。
- **FR-03 目标平台与交叉编译**：
  - 默认只构建宿主平台 `runtime.GOOS/runtime.GOARCH`。
  - `--os`、`--arch` 可单独或同时给出，未给的一半取宿主值；显式给出空字符串为用法错误。
  - `--target <os>/<arch>` 可重复，按给出顺序一次构建多个目标；格式必须恰好一个 `/` 且两侧非空，非法格式、重复目标、与 `--os`/`--arch` 同时使用均为用法错误（退出码 2）。
  - 不维护硬编码的 GOOS/GOARCH 白名单：未知平台交给 `go build` 报错（运行错误 1）。
- **FR-04 产物与命名**：
  - 默认输出目录 `<项目根>/build/`，不存在时自动创建；`-o/--output` 指定输出路径（相对项目根解析，绝对路径保持；父目录不存在时自动创建；`-o` 指向已存在目录为运行错误）。
  - `-o` 只允许单目标；多目标加 `-o` 为用法错误（退出码 2）；显式给出空 `-o/--output` 为用法错误（退出码 2）。
  - 默认二进制名取项目 `go.mod` 的 `module` 路径最后一段；`go.mod` 读不到或没有 `module` 行返回运行错误；`module` 路径最后一段无法作为文件名（含跨平台非法文件名字符、Windows 保留设备名、结尾点号）时回退项目根目录名。
  - 命名规则：
    - 单目标且等于宿主平台：`build/<name>`（Windows 宿主加 `.exe`）；
    - 其它情况（单目标跨平台，或多目标——含其中一个是宿主）：每个目标都带平台后缀 `build/<name>-<os>-<arch>`（Windows 目标加 `.exe`）。
  - 同名产物已存在时由 `go build` 覆盖（不提示、不清理其它文件）。
- **FR-05 版本注入**：
  - 完整版模板、`--mini` 模板与 `examples/app` 的 `cmd/app/main.go` 都在 `package main` 声明 `var version = "<默认值>"` 并传给 `app.Options{Version: version}`；默认值保持不变（完整版/示例 `1.0.0`，`--mini` `0.1.0`）。
  - `gsf build` 始终注入 `-ldflags "-X main.version=<版本>"`。
  - 版本解析优先级：
    1. 显式给出非空 `--version <值>`：原样使用；
    2. 未给出：在项目根执行 `git describe --tags --always --dirty`，取输出（去首尾空白）；
    3. git 不存在、项目不在 git 仓库或命令失败：回退 `dev`（不报错）。
  - 显式 `--version ""` 为用法错误；版本值不允许空白或换行（含空格/`\t`/`\r`/`\n` 为用法错误，退出码 2），避免 `-ldflags` 分词歧义。
  - 注入效果：产物运行 `--version` 输出 `<APP_NAME> <版本>`（由 `console` 现有格式输出，不改 `console`）。
  - 说明：本仓库当前没有 git tag，`git describe` 会得到 commit 短哈希；发布打 tag 后得到 tag 描述。
- **FR-06 输出与错误契约**：
  - 每个目标构建前在 stdout 输出一行 `build <os>/<arch>: <展示用 go build 命令>`（含 `-ldflags "-X main.version=<版本>"`、`-o <产物路径>`、`<package>`；产物路径相对项目根显示、`/` 分隔）；成功后输出一行 `built <产物路径>`。
  - `go build` 自身的 stdout/stderr 直接转发到 gsf 的 stdout/stderr；某个目标失败即停止后续目标并返回运行错误（退出码 1）。
  - 帮助/成功退出 0；用法错误退出 2（stderr 输出 `error: <消息>` + build 命令 usage）；运行错误退出 1（只输出 `error: <消息>`，不打印 usage）；均沿用 `cmd/gsf/errors.go` 的类型化分类。
  - 上下文取消（SIGINT/SIGTERM）传递给子进程，按运行错误退出 1。
- **FR-07 模板与示例同步**：
  - `examples/app/cmd/app/main.go` 与 `scaffold/_template/app/cmd/app/main.go` 保持字节一致；`scaffold/_template/mini/cmd/app/main.go` 同样改为 `var version`。
  - 生成文件数量不变：完整版 21 个、`--mini` 5 个。
  - 根 `.gitignore` 与两套模板 `.gitignore` 增加 `build/` 忽略项（构建产物默认位置）。
  - 不注入版本时 `go build ./examples/app/cmd/app` 的行为与 `--version` 输出保持 `my-app 1.0.0`。
- **FR-08 文档与发布**：
  - 本文件实现完成后状态改为 `已实现` 并回填实际标志、输出示例与验收结果；`docs/README.md` 挂索引；
  - [scaffold.md](scaffold.md)、[make.md](make.md) 的 CLI 命令树处补 `gsf build` 引用（不复制本文件事实）；
  - `CHANGELOG.md` 记录一条（版本 `1.18.0`，含 `gsf build`、模板 `var version` 与 `.gitignore` 变化）；任务切片与状态先记录在 `docs/tasks.md`，阶段完成后整段迁入 `docs/archive/tasks-completed.md`。

## 5. 边界与失败

- 找不到 `go.mod`、`go` 不在 PATH、`go build` 失败、输出目录无法创建、`-o` 指向目录：运行错误（退出码 1）。
- 参数/flag 错误（位置参数、非法或重复 target、`--os`/`--arch` 与 `--target` 冲突、`-o` 配多目标、显式空 `-o`、空或含空白的版本、显式空 `--os`/`--arch`）：用法错误（退出码 2）。
- 目标包不是 `main`、编译错误、未知 GOOS/GOARCH、用户引入 cgo-only 依赖：`go build` 报错透传，运行错误（退出码 1）。
- git 不可用/不在仓库/无 commit：版本推导静默回退 `dev`，不阻断构建；`--version` 显式指定始终优先。
- 不锁产物路径：并发对同一输出路径构建由用户自行避免。
- 交叉编译产物无法在宿主直接运行（测试只检查文件存在、命名与可执行格式魔数；版本注入用宿主单目标产物验证）。

## 6. 设计（已确认）

### 6.1 命令树与参数

```text
gsf
├── new [--module path] [--no-tidy] [--mini] <dir>
├── make <kind> <Name> [...]
└── build [--package path] [--os goos] [--arch goarch] [--target os/arch]... [-o path] [--version string]
```

| flag | 默认 | 说明 |
|---|---|---|
| `--package` | `./cmd/app` | 要编译的 main 包路径（相对项目根） |
| `--os` | 宿主 GOOS | 单目标覆盖；显式空串为用法错误 |
| `--arch` | 宿主 GOARCH | 单目标覆盖；显式空串为用法错误 |
| `--target` | 无（用宿主单目标） | 可重复，`<os>/<arch>`；与 `--os`/`--arch` 互斥 |
| `-o, --output` | 见 §6.3 | 仅单目标可用；相对项目根解析；显式空串为用法错误 |
| `--version` | `git describe --tags --always --dirty`，失败 `dev` | 注入应用版本；与根命令 `gsf --version` 独立 |
| 位置参数 | 无 | 任何位置参数为用法错误 |

- 用法错误统一输出 `用法: gsf build [--package path] [--os goos] [--arch goarch] [--target os/arch]... [-o path] [--version string]`（`Args` 与 `PreRunE` 返回 `usageError`）。
- `--os`/`--arch`/`--version` 通过 `cmd.Flags().Changed` 区分「未给出」与「显式空串」。
- 冲突/非法提示（中文）：`--os/--arch 与 --target 不能同时使用`、`无效的目标平台 "<值>"（应为 os/arch）`、`重复的目标平台: <os>/<arch>`、`多目标构建不能使用 -o`、`版本号不能为空或包含空白/换行`。

### 6.2 规划与执行流程

1. `findProjectRoot(".")` 得到项目根；后续 `go`, `git` 子进程均以项目根为工作目录。
2. 读取 `<root>/go.mod` 的 `module` 行取最后一段作为二进制名；最后一段无法作为文件名时回退 `filepath.Base(root)`；读不到 `go.mod` 或没有 `module` 行返回运行错误。
3. 解析目标：`--target` 列表（去重校验）；否则 `--os`/`--arch`（缺省宿主）；最终至少一个目标，保持给出顺序。
4. 解析版本：`--version` > `git describe --tags --always --dirty`（`exec.CommandContext`，失败静默回退）> `dev`；校验非空且不含空白/换行。
5. 解析产物路径：`-o`（单目标；绝对路径保持，相对路径用 `filepath.Join(root, o)` 解析到项目根；已存在目录报运行错误）或按 §6.3 默认命名；`os.MkdirAll(filepath.Dir(out), 0o755)`。
6. 逐目标执行：先向 stdout 打印 `build <os>/<arch>: go build -ldflags "-X main.version=<v>" -o <显示路径> <package>`；再执行 `go build -ldflags "-X main.version=<v>" -o <绝对路径> <package>`（`cmd.Dir = root`，`cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+os, "GOARCH="+arch)`，stdin 不接，stdout/stderr 转发到 gsf 的流）；成功后打印 `built <显示路径>`。任一目标失败即返回 `构建 <os>/<arch> 失败: <err>`（运行错误，退出码 1）。
- 展示路径：位于项目根内时显示相对路径（`/` 分隔），否则显示绝对路径；展示命令对含空白参数加引号（实际执行始终用独立 argv）。
- 内部把 `git describe` 与 `go build` 执行封装成函数变量（`detectVersion`、`goBuild`），单元测试可替换；真实构建由 E2E 测试执行。

### 6.3 产物命名

二进制名取 `module` 最后一段（如 `github.com/acme/myapp` → `myapp`）。路径相对项目根：

| 目标情况 | 默认路径 |
|---|---|
| 单目标 = 宿主平台（默认） | `build/<name>`；Windows 宿主 `build/<name>.exe` |
| 单目标非宿主（`--os`/`--arch`/`--target` 指定） | `build/<name>-<os>-<arch>`；`os=windows` 加 `.exe` |
| 多目标（含其中一个是宿主） | 全部带后缀 `build/<name>-<os>-<arch>`；`os=windows` 加 `.exe` |
| `-o <path>`（仅单目标） | `<path>`（相对项目根或绝对路径） |

示例（module `github.com/acme/myapp`，macOS arm64 宿主机）：

```text
gsf build
→ build/myapp

gsf build --os linux --arch amd64
→ build/myapp-linux-amd64

gsf build --target linux/amd64 --target windows/amd64
→ build/myapp-linux-amd64
→ build/myapp-windows-amd64.exe
```

### 6.4 版本注入与模板

- `examples/app/cmd/app/main.go` 与 `scaffold/_template/app/cmd/app/main.go`（同步源，字节一致）：
  `var version = "1.0.0"` → `app.Options{Version: version}`。
- `scaffold/_template/mini/cmd/app/main.go`：`var version = "0.1.0"` → `app.Options{Version: version}`。
- 直接 `go build ./cmd/app`（不注入）时产物 `--version` 仍输出默认值（`my-app 1.0.0`）；`gsf build --version v1.2.3` 注入 `-X main.version=v1.2.3` 后输出 `my-app v1.2.3`。
- `console` 输出格式不变：`<APP_NAME> <version>`（`app.Options.Version` 原样传入 `console.New`）。
- 版本注入只覆盖 `main.version`；不写文件、不改源码、不注入其它符号。
- 根 `.gitignore` 与两套模板 `.gitignore` 在 `# Build / test artifacts` 段增加 `build/`。

### 6.5 输出与退出码

```text
$ gsf build --version v1.2.3
build darwin/arm64: go build -ldflags "-X main.version=v1.2.3" -o build/myapp ./cmd/app
built build/myapp
```

| 情况 | 输出 | 退出码 |
|---|---|---|
| 成功 | stdout：每目标 `build ...` + `built ...`；go 输出原样转发 | 0 |
| 用法错误（位置参数、flag 冲突/非法/重复、空版本、空输出路径、`-o` 多目标） | stderr：`error: <消息>` + build usage | 2 |
| 运行错误（无 `go.mod`、go 缺失、编译失败、目录错误、上下文取消） | stderr：`error: <消息>`（不打印 usage）；go 自身错误已转发 | 1 |

### 6.6 文件布局

```text
cmd/gsf/
├── main.go               # 注册 new/make/build 子命令
├── build.go              # build 子命令、flag、PreRunE 校验、runBuild、输出与子进程
├── build_target.go       # 目标解析、重复/冲突校验、产物命名、输出路径、module 名读取
├── build_version.go      # 版本解析（--version / git describe / dev）与校验
├── build_test.go         # 单元：目标规划/命名/版本/输出格式/错误契约（假执行器）
└── build_e2e_test.go     # 真实 go build：版本注入/交叉多目标/ELF/PE/示例项目
examples/app/cmd/app/main.go                   # var version（与完整版模板字节一致）
scaffold/_template/app/cmd/app/main.go         # var version
scaffold/_template/mini/cmd/app/main.go        # var version
.gitignore                                     # + build/
scaffold/_template/{app,mini}/.gitignore       # + build/
```

- 不新增框架包；不改 `scaffold.Make`/`scaffold.Generate` 公共 API；不改 `console`。
- `scaffold/scaffold_test.go` 的 `.gitignore` 断言补充 `build/`；模板字节同步测试随 `var version` 改动同步通过。

## 7. 默认值（已确认）

| ID | 决策 |
|---|---|
| Q-01 | 版本默认来源：项目根 `git describe --tags --always --dirty`，失败回退 `dev`；`--version` 覆盖；显式空值或含空白/换行报用法错误 |
| Q-02 | 注入版本 flag：`gsf build --version <string>`（build 子命令自己的 flag）；根 `gsf --version` 仍表示 gsf 工具版本；不设 `--app-version` |
| Q-03 | 产物：默认 `<项目根>/build/`；宿主单目标 `build/<name>[.exe]`；跨平台或多目标 `build/<name>-<os>-<arch>[.exe]`；`<name>` 取 `module` 最后一段；`-o` 仅单目标；根与两套模板 `.gitignore` 增加 `build/` |
| Q-04 | 多目标：可重复 `--target os/arch`；`--os`/`--arch` 只用于单目标并与 `--target` 互斥；重复目标报用法错误；默认仅宿主 |
| Q-05 | 版本注入落点与实现：两套模板 + `examples/app` 改 `var version` 并注入 `main.version`；构建逻辑放 `cmd/gsf/`，不新增框架包、不改 `console`；错误/退出码沿用 `errors.go`；文档新增 `docs/build.md` |

## 8. 验收

| 场景 | 预期 | 证据 |
|---|---|---|
| 参数与规划（纯单元） | 目标解析/冲突/重复/非法、`-o` 限制、产物命名规则、版本优先级与校验、stdout 展示格式、错误分类 | `go test -count=1 -v ./cmd/gsf -run '^TestBuild'` |
| 版本注入 E2E | 临时最小 module（`var version = "1.0.0"`，无外部依赖）：`gsf build --version v9.9.9` 后运行产物输出 `v9.9.9`；未给 `--version` 时 git 仓库取 `git describe` 输出，非 git 目录回退 `dev`；不注入（`go build` 直编）仍输出 `1.0.0` | `go test -count=1 -v ./cmd/gsf -run '^TestBuildVersion'` |
| 交叉与多目标 | 临时项目 `--target linux/amd64 --target windows/amd64` 生成 `build/<name>-linux-amd64` 与 `build/<name>-windows-amd64.exe`（ELF/PE 魔数正确）；宿主单目标输出 `build/<name>` 且可执行 | `go test -count=1 -v ./cmd/gsf -run '^TestBuildTargets'` |
| 本仓库真实示例 | 仓库根 `gsf build --package ./examples/app/cmd/app --version v9.9.9 -o <临时路径>` 成功；产物在 `APP_NAME=my-app` 下 `--version` 输出 `my-app v9.9.9`；默认宿主目标与版本注入路径由临时 module E2E 覆盖 | `go test -count=1 -v ./cmd/gsf -run '^TestBuildE2E$'`；`go test -count=1 -v ./cmd/gsf -run '^(TestBuildVersion|TestBuildTargets)$'` |
| 模板与示例同步 | `_template/app` 与 `examples/app` 19 个非测试文件字节一致；`_template/mini` 为 `var version`；生成文件数 21/5 不变；三处 `.gitignore` 含 `build/`；未注入时示例 e2e `--version` 仍为 `my-app 1.0.0` | `go test -count=1 -v ./scaffold -run '^(TestTemplate|TestGenerate)$'`；`go test -count=1 -v ./examples/app/...` |
| CLI 错误契约 | 无 `go.mod`、编译失败 = 退出 1 且仅 `error: `；参数类错误 = 退出 2 且含 usage；帮助退出 0 | `go test -count=1 -v ./cmd/gsf -run '^TestBuildErrors'` |
| 静态与文档 | `go vet ./cmd/gsf ./scaffold ./examples/app`、`gofmt` 无输出；文档链接可达；`docs/build.md` 状态 `已实现`、索引/`tasks.md`/`CHANGELOG.md` 同步（`1.18.0`） | `go vet ./cmd/gsf ./scaffold ./examples/app`；`test -z "$(gofmt -l .)"`；文档链接检查 |

> 验收结果（2026-12-24）：T119–T122 验收命令全部通过：`go test -count=1 -v ./cmd/gsf -run '^TestBuild'`、`go test -count=1 -v ./scaffold -run '^(TestTemplate|TestGenerate)$'`、`go test -count=1 -v ./examples/app/...`、`go vet ./cmd/gsf ./scaffold ./examples/app`、`test -z "$(gofmt -l .)"`、文档链接检查与草稿检查；无跳过的外部环境用例。

## 9. 开发任务

任务切片与状态见 [`archive/tasks-completed.md`](archive/tasks-completed.md) 阶段 24：T119（可注入版本入口与模板同步）、T120（`gsf build` 本地构建与版本注入）、T121（交叉编译与多目标）、T122（文档与发布收尾）。
