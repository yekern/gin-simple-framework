# captcha 使用手册

> 状态：已实现｜日期：2026-12-25
> 示例：`examples/captcha/`
> 设计文档：[docs/captcha.md](../captcha.md)｜[docs/cache.md](../cache.md)｜配置参考：[configuration.md](../configuration.md)

## 能做什么

- 用统一 `Captcha` 接口提供两种一次性人机验证挑战：`image`（base64Captcha：digit/char/math/audio 图片或音频）与 `behavior`（go-captcha：slide/drag/click/rotate）；
- `Generate` 返回挑战 `id` 与 `Payload`（图片/音频或行为验证码的 data URI），答案存入框架 `cache` 并设置 TTL；
- `Verify` 用 `cache.Pull` 原子取出并删除挑战：任何一次校验尝试（正确/错误/畸形/过期）都会消耗挑战，同一 `id` 不能重放；
- 通过 `CAPTCHA_*` 配置模式、类型、尺寸、干扰、容差与 TTL；不进入 `app` 装配，由业务手动构造并挂到路由。

完整配置键、答案格式与边界见 [docs/captcha.md](../captcha.md)，本页不重复维护配置表。

## 运行前准备

- Go 1.27.3 及以上。
- 示例默认 `CACHE_DRIVER=memory`，**无需外部服务**；最小 `.env` 见 [`examples/captcha/.env.example`](../../examples/captcha/.env.example)。
- 多实例部署必须把挑战存储切到共享后端（`redis` 或 `database`），并在 `cache.Dependencies` 注入对应管理器（示例注释已标明）；单实例/本地演示保持 memory 即可。
- `behavior` 模式所需的背景图、拼图块与字体已内嵌在依赖包中，不访问网络。

```bash
cd examples/captcha
cp .env.example .env
```

## 快速开始

```bash
cd examples/captcha
cp .env.example .env
go build -o /tmp/gsf-captcha-demo .
HTTP_PORT=18087 /tmp/gsf-captcha-demo &
SERVER_PID=$!

curl -s "http://127.0.0.1:18087/api/captcha" > /tmp/gsf-captcha.json
python3 -c "import json; d=json.load(open('/tmp/gsf-captcha.json'))['data']; print('id=', d['id']); print('mode=', d['payload']['mode']); print('image_prefix=', d['payload'].get('image','')[:30])"
# 预期 code=0、mode=image、image 为 data:image/png;base64 开头的 data URI

CAPTCHA_ID=$(python3 -c "import json; print(json.load(open('/tmp/gsf-captcha.json'))['data']['id'])")

curl -s -X POST "http://127.0.0.1:18087/api/login" \
  -H 'Content-Type: application/json' \
  -d "{\"username\":\"tom\",\"password\":\"secret\",\"captcha_id\":\"$CAPTCHA_ID\",\"captcha_answer\":\"0000\"}"
# 答案错误或已过期: {"code":40001,"msg":"验证码错误或已过期","data":null}
# 同一 CAPTCHA_ID 再次提交同样返回 40001（挑战已被一次性消耗）

kill -INT "$SERVER_PID"
wait "$SERVER_PID"
rm -f .env /tmp/gsf-captcha-demo /tmp/gsf-captcha.json
```

要验证登录成功，可把返回的 `payload.image`（`data:image/png;base64,...`）base64 解码为 PNG，人工读取图片字符作为 `captcha_answer` 提交；示例图片答案不返回给客户端接口，校验成功后返回 `{"code":0,"msg":"success","data":{"token":"demo-token"}}`。

## 功能：生成挑战与 Payload

示例 [`examples/captcha/main.go`](../../examples/captcha/main.go) 的挑战下发接口：

```go
r.GET("/api/captcha", func(ctx *web.Context) (any, error) {
	id, payload, err := cp.Generate(ctx.Request.Context())
	if err != nil {
		return nil, err
	}
	return captchaResponse{ID: id, Payload: payload}, nil
})
```

`Payload` 字段：

- `image` 模式只填 `image`（图片 data URI；`audio` 类型为音频 data URI）；
- `behavior` 模式：`slide`/`drag` 填 `background` + `puzzle`，`click`/`rotate` 填 `background` + `thumb`；
- 响应示例：`{"id":"...","payload":{"mode":"image","image":"data:image/png;base64,..."}}`。

`CAPTCHA_MODE=image`（默认）支持 `CAPTCHA_TYPE` 为 `digit`/`char`/`math`/`audio`；`CAPTCHA_MODE=behavior` 支持 `CAPTCHA_BEHAVIOR_TYPE` 为 `slide`/`drag`/`click`/`rotate`，容差由 `CAPTCHA_TOLERANCE` 控制。切换 behavior 示例（无需改代码）：

```bash
CAPTCHA_MODE=behavior CAPTCHA_BEHAVIOR_TYPE=slide HTTP_PORT=18087 /tmp/gsf-captcha-demo
```

此时 `/api/captcha` 返回 `mode=behavior`、`background` 与 `puzzle` data URI。

## 功能：登录校验与一次性消耗

```go
r.POST("/api/login", func(ctx *web.Context) (any, error) {
	var req loginRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		return nil, err
	}
	if !cp.Verify(ctx.Request.Context(), req.CaptchaID, req.CaptchaAnswer) {
		return nil, web.NewBizError(40001, "验证码错误或已过期")
	}
	return loginResponse{Token: "demo-token"}, nil
})
```

- `Verify(ctx, id, answer)` 用 `cache.Pull` 原子取出并删除答案：命中后无论答案对错、是否为空或格式畸形，挑战都已删除，不能重试或重放；并发校验同一 `id` 只有一个成功；
- 不存在的 id、已过期、缓存读错误、空 id 均返回 `false`；`Verify` 只返回布尔值，不返回 error；
- 答案格式：`image` 去空白后大小写不敏感比较；`slide` 接受 `x` 或 `x,y`；`drag` 必须 `x,y`；`click` 为有序坐标 `x0,y0,x1,y1,...` 且数量等于目标点数；`rotate` 为整数角度；坐标/角度在容差内通过；
- 登录接口校验失败返回业务码 `40001`（HTTP 200 封套），客户端必须重新获取挑战再试。

## 功能：存储与多实例

- 挑战答案写入传入的 `*cache.Cache`（键 `captcha:image:<id>` / `captcha:behavior:<id>`，再叠加 `CACHE_PREFIX`），TTL 为 `CAPTCHA_TTL`（默认 120s）；
- 示例默认 memory cache；多实例部署必须在 `cache.Dependencies` 注入共享 Redis 或数据库管理器并把 `CACHE_DRIVER` 切到对应驱动，否则各实例只能看到自己进程内生成的挑战；
- 示例中 `captcha.New(capCfg, c)` 要求非 nil `cache.Cache`；`captcha` 自身不进入 `app` 装配，也不读取除 `CAPTCHA_*` 外的配置；
- `Generate` 在答案写入缓存失败时返回包装错误（不回滚已生成的图片）；不记录答案或图片到日志。

## 功能：配置

- `CAPTCHA_MODE`：`image`（默认）/`behavior`；
- image：`CAPTCHA_TYPE`（`digit`/`char`/`math`/`audio`）、`CAPTCHA_LENGTH`、`CAPTCHA_WIDTH`、`CAPTCHA_HEIGHT`；
- image 干扰：`CAPTCHA_NOISE_COUNT`（干扰字符数，默认 `0` 关闭，必须非负）、`CAPTCHA_LINES`（`none`/`hollow`/`slime`/`sine`/`all`，默认 `none`）；
- behavior：`CAPTCHA_BEHAVIOR_TYPE`（`slide`/`drag`/`click`/`rotate`）、`CAPTCHA_TOLERANCE`；
- `CAPTCHA_TTL`：挑战有效期（默认 120s，必须 > 0）。

两个入口都会校验全部 10 个字段：`ConfigFromEnv` 对枚举非法、类型化字段显式空串/解析失败/非正值（`CAPTCHA_NOISE_COUNT` 允许 `0`，负数非法）记入 `env.Err()` 并回退默认；直接构造 `Config` 时 `New` 把空串/零值当作默认值，仅对未知枚举或负值返回含字段名的错误（`NoiseCount: 0` 合法）。完整键与默认值见 [docs/captcha.md](../captcha.md)。

```dotenv
# 默认最清晰；需要更强干扰时按需调大
CAPTCHA_NOISE_COUNT=0     # 干扰字符数
CAPTCHA_LINES=none        # none | hollow | slime | sine | all
```

## 常见问题

- **默认需要外部服务吗？** 不需要；示例使用 memory cache，`behavior` 资源内嵌在依赖包中；多实例部署请改用共享的 redis/database cache。
- **为什么校验失败后同一 id 再试也失败？** `Verify` 是原子取出并删除：任何一次尝试都会消耗挑战，即使答案错误或格式畸形；失败后必须重新获取。
- **为什么接口不返回答案？** 答案只保存在服务端缓存中；需要人工读取图片/完成行为验证后提交答案，自动化测试可通过框架测试或可预测挑战验证。
- **图片答案大小写敏感吗？** 不敏感；服务端去除两侧空白后按小写常量时间比较。
- **行为验证码答案格式是什么？** `slide` 为 `x` 或 `x,y`，`drag` 为 `x,y`，`click` 为按顺序的 `x0,y0,x1,y1,...`，`rotate` 为整数角度；容差默认 5（`CAPTCHA_TOLERANCE`）。
- **支持限流/防刷吗？** 不支持；可在路由上叠加限流中间件或业务风控。
- **支持多种图片类型和行为类型吗？** 支持；通过 `CAPTCHA_MODE` + `CAPTCHA_TYPE`/`CAPTCHA_BEHAVIOR_TYPE` 切换，无需改代码。
- **图片验证码太花/看不清怎么调？** 默认使用可读字体 `wqy-microhei` 且关闭干扰（`CAPTCHA_NOISE_COUNT=0`、`CAPTCHA_LINES=none`）；需要更强干扰时调大 `CAPTCHA_NOISE_COUNT` 或把 `CAPTCHA_LINES` 设为 `hollow`/`slime`/`sine`/`all`。
- **`captcha` 会进入 `app` 装配吗？** 不会；没有 `App.Captcha`，业务手动 `captcha.New` 并注册路由；`CAPTCHA_*` 只在 `ConfigFromEnv` 读取。

## 相关链接

- 设计文档：[docs/captcha.md](../captcha.md)、[docs/cache.md](../cache.md)、[docs/web.md](../web.md)、[docs/routing.md](../routing.md)
- 配置参考：[configuration.md](../configuration.md)
- 示例：[examples/captcha/](../../examples/captcha/)、[examples/captcha/main.go](../../examples/captcha/main.go)、[examples/captcha/.env.example](../../examples/captcha/.env.example)
- 手册：[用户开发者使用手册](README.md)
