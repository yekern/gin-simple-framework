# view 使用手册

> 状态：已实现｜日期：2026-12-24
> 示例：`examples/view/`
> 设计文档：[docs/view.md](../view.md)｜[docs/web.md](../web.md)｜[docs/csrf.md](../csrf.md)｜配置参考：[configuration.md](../configuration.md)

## 能做什么

- 用 `view.New(Config)` 递归加载 `.html` 模板并映射为点分视图名（`home.html` → `home`，`users/index.html` → `users.index`）；
- 支持标准 `html/template` 的 `{{template}}`、`{{block}}`、`{{define}}` 布局组合，并且**每个视图独立编译**，页面间 block 不泄漏；
- 用 `Render` 返回 HTML 字节（邮件/报表/测试），或用 `Write`/`WriteStatus` 直接写 `text/html` 响应；
- 模板来源支持本地目录（`VIEW_PATH`）或 `fs.FS`（示例使用 `go:embed`）；通过 `Funcs` 注册自定义模板函数；
- 不进入 `app` 装配；不内置业务/请求 helper，CSRF token、用户信息等由 Handler 作为页面数据传入。

完整配置、模板命名与转义规则见 [docs/view.md](../view.md)。

## 运行前准备

- Go 1.27.3 及以上，无需外部服务。
- 示例把模板通过 `go:embed` 编进二进制，无需配置模板目录；最小 `.env` 见 [`examples/view/.env.example`](../../examples/view/.env.example)（仅服务配置；使用磁盘目录时可设 `VIEW_PATH`）。

```bash
cd examples/view
cp .env.example .env
```

## 快速开始

```bash
cd examples/view
cp .env.example .env
go build -o /tmp/gsf-view-demo .
HTTP_PORT=18088 /tmp/gsf-view-demo &
SERVER_PID=$!

curl -s -o /tmp/gsf-view.html -w '%{http_code} %{content_type}\n' "http://127.0.0.1:18088/"
# 预期: 200 text/html; charset=utf-8
head -n 12 /tmp/gsf-view.html
# 预期包含 <title>首页</title>、<h1>首页</h1>、<p>欢迎使用 view 示例</p>、<li>a</li>

kill -INT "$SERVER_PID"
wait "$SERVER_PID"
rm -f .env /tmp/gsf-view-demo /tmp/gsf-view.html
```

模板渲染测试也可以直接运行：

```bash
go test -count=1 -v ./examples/view -run '^TestTemplatesRender$'
```

## 功能：模板命名与布局

示例模板位于 [`examples/view/templates/`](../../examples/view/templates/)：

- `layouts/base.html` → 视图名 `layouts.base`，使用 `{{block "content" .}}{{end}}` 提供默认区块；
- `home.html` → 视图名 `home`，通过 `{{template "layouts.base" .}}` 引用布局并在 `{{define "content"}}` 中覆盖内容：

```html
{{template "layouts.base" .}}
{{define "content"}}
<h1>{{upper .Title}}</h1>
<p>{{.Message}}</p>
<ul>
    {{range .Items}}<li>{{.}}</li>{{end}}
</ul>
{{end}}
```

```html
<!doctype html>
<html lang="zh-CN">
<head>
    <meta charset="utf-8">
    <title>{{.Title}}</title>
</head>
<body>
    <header><a href="/">示例站点</a></header>
    <main>{{block "content" .}}{{end}}</main>
</body>
</html>
```

- 只收集 `.html` 文件；相对路径去掉 `.html` 后把 `/` 替换为 `.`；文件名/目录名除扩展名外不允许再出现 `.`；
- 每个视图编译自己的引用闭包，页面定义的 `content` 不会影响其它页面；
- 启动时 `New` 会检查目录/FS、模板语法、视图名冲突与缺失引用，错误包含文件/视图名；不提供热重载，修改模板后需重建进程；
- 自动使用 `html/template` 上下文转义；可信 HTML 必须作为 `template.HTML` 传入。

## 功能：go:embed 与自定义函数

示例通过 `go:embed` 加载模板并注册 `upper` 函数：

```go
//go:embed templates
var templateFiles embed.FS

views, err := view.New(view.Config{
	FS:   templateFiles,
	Root: "templates",
	Funcs: template.FuncMap{
		"upper": strings.ToUpper,
	},
})
if err != nil {
	return
}
```

- `FS` 非 nil 时从该 FS 读取模板，`Root` 是 FS 内目录前缀（`""`/`"."` 表示根）；`FS` 为 nil 时使用 `os.DirFS(Root)`；
- `Funcs` 在解析模板前注册；函数返回 error 会导致渲染失败；
- 不使用 `embed` 时可用 `view.ConfigFromEnv(env)` 读取 `VIEW_PATH`（默认 `resources/views`）作为磁盘模板目录，并在需要时补充 `Funcs`。

## 功能：渲染与 HTTP 输出

示例 Handler 直接写 HTML 并返回 `(nil, nil)`：

```go
func home(views *view.Engine) web.DataHandlerFunc {
	return func(c *web.Context) (any, error) {
		page := HomePage{
			Title:   "首页",
			Message: "欢迎使用 view 示例",
			Items:   []string{"a", "b"},
		}
		if err := views.Write(c, "home", page); err != nil {
			return nil, err
		}
		return nil, nil // HTML 已直接写出，不再进入 Success 封套
	}
}
```

- `Write(c, name, data)` 写 HTTP 200 与 `Content-Type: text/html; charset=utf-8`；`WriteStatus(c, status, name, data)` 写指定状态码；
- 渲染先写入内存缓冲，成功后才写响应；模板执行出错时 `Write*` 不写响应体并返回错误，Handler 可 `return nil, err` 走统一失败封套；
- `Render(name, data)` 返回 `[]byte`，适合邮件、报表或测试；视图不存在返回包装 `view.ErrNotFound` 的错误，`Exists(name)` 可判断；
- 直接写 HTML 的 Handler 返回 `(nil, nil)`，`web.Wrap` 不会再输出 `{code,msg,data}` 封套。

## 功能：配置与请求数据传递

- `ConfigFromEnv(env)` 只读取 `VIEW_PATH`（默认 `resources/views`，显式空串归一默认）；`FS` 与 `Funcs` 为代码字段；
- 不内置 auth/session/csrf/资源 URL 等模板函数；请求相关数据由 Handler 组装成显式结构体传入：

  ```go
  page := PageData{
      Title:     "表单",
      CSRFToken: csrf.Token(c),
      UserID:    c.UserID(),
  }
  if err := views.Write(c, "form", page); err != nil {
      return nil, err
  }
  return nil, nil
  ```

- `Engine` 构造后只读、可并发用于多个请求；`Render` 每次使用独立缓冲；模板函数并发安全由调用方保证；
- 错误文本包含视图名与模板错误上下文，不主动转储渲染数据。

## 常见问题

- **为什么响应不是 `{code,msg,data}` 封套？** `Write`/`WriteStatus` 是直接写 HTML 响应的接口，Handler 返回 `(nil, nil)` 即可；需要封套时用 `Render` 取字节后自行返回数据。
- **为什么修改模板后没有生效？** 模板在 `view.New` 时一次性加载编译，不支持热重载；修改后需重启进程或重建 `Engine`。
- **不同页面的 `content` block 会互相覆盖吗？** 不会；每个视图独立编译其引用闭包，页面定义的 block 只作用于该视图。
- **`{{template "layouts.base" .}}` 报找不到模板？** `New` 要求所有静态引用可解析；检查文件路径对应的点分视图名、文件扩展名是否为 `.html`，以及 `FS`/`Root` 前缀是否正确。
- **`VIEW_PATH` 配置没生效？** 示例使用 `FS: templateFiles` 从 `go:embed` 加载，不读取 `VIEW_PATH`；改用磁盘模板时请在代码中使用 `view.ConfigFromEnv(env)`（或手动设置 `Root`）。
- **模板里怎么拿 CSRF token 或当前用户？** `view` 不自动注入请求上下文；由 Handler 从 `csrf.Token(c)`、`session.From(c)`、`auth.User[U](c)` 等取得后作为页面字段传入。
- **HTML 会被转义吗？** 会使用 `html/template` 自动转义；可信 HTML 请使用 `template.HTML`，不要拼接字符串绕过。
- **`view` 会进入 `app` 装配吗？** 不会；没有 `App.View`，业务手动 `view.New` 并注入 Handler。

## 相关链接

- 设计文档：[docs/view.md](../view.md)、[docs/web.md](../web.md)、[docs/routing.md](../routing.md)、[docs/csrf.md](../csrf.md)、[docs/session.md](../session.md)
- 示例：[examples/view/](../../examples/view/)、[examples/view/main.go](../../examples/view/main.go)、[examples/view/main_test.go](../../examples/view/main_test.go)、[examples/view/templates/home.html](../../examples/view/templates/home.html)、[examples/view/templates/layouts/base.html](../../examples/view/templates/layouts/base.html)、[examples/view/.env.example](../../examples/view/.env.example)
- 手册：[用户开发者使用手册](README.md)、[csrf.md](csrf.md)、[session.md](session.md)
