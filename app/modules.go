package app

import (
	"github.com/yekern/gin-simple-framework/apidoc"
	"github.com/yekern/gin-simple-framework/websocket"
)

// Modules 显式声明要装配的可选模块。零值表示全部不装配：不读取也不校验对应
// 环境变量，App 上对应字段为 nil，也不注册对应内置命令。非零字段/非 nil 指针
// 启用对应模块；启用后从对应环境变量读取配置（缺失键取默认值，非空非法值或
// 缺失必填项导致启动失败）。
//
// 依赖关系显式声明、不隐式启用：Seeders 需要 Database；Jobs/QueueEvents 需要
// Queue；缓存/队列选择 redis 驱动需要 Redis；选择 database 驱动需要 Database。
type Modules struct {
	Database   bool               // 读取 DB_*
	Redis      bool               // 读取 REDIS_*
	Cache      bool               // 读取 CACHE_*（默认 memory）
	Queue      bool               // 读取 QUEUE_*（默认驱动 redis，需要 Redis）
	Filesystem bool               // 读取 FILESYSTEM_*（默认 local）
	APIDoc     *apidoc.Options    // 非 nil 启用：读取 API_DOCS_*，并携带文档信息/安全方案
	WebSocket  *websocket.Options // 非 nil 启用：读取 WEBSOCKET_*，并携带代码字段
}
