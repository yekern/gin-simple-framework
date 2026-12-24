// event 包的目标用法示例（先定用法，再写设计文档和实现）。
// 目前 event 包还没实现，这个文件暂时不能编译；看的是写法风格。
package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/yekern/gin-simple-framework/event"
	"github.com/yekern/gin-simple-framework/logging"
)

type OrderPlaced struct {
	OrderID int64
	Email   string
}

type Auditable interface {
	AuditEntry() string
}

func (e OrderPlaced) AuditEntry() string {
	return fmt.Sprintf("order %d placed", e.OrderID)
}

func main() {
	ctx := context.Background()
	logger := logging.From(ctx)

	events, err := event.New(
		// 同一事件按注册顺序执行
		event.Listen(func(ctx context.Context, e OrderPlaced) error {
			logger.Info("发送收据", "email", e.Email, "order", e.OrderID)
			return nil
		}),
		// 接口监听：所有实现了 Auditable 的事件都会被调用
		event.Listen(func(ctx context.Context, e Auditable) error {
			logger.Info("记录审计", "entry", e.AuditEntry())
			return nil
		}),
		// ContinueOnError：该监听失败不阻止后续监听，错误最终合并返回
		event.Listen(func(ctx context.Context, e OrderPlaced) error {
			return errors.New("通知服务暂不可用")
		}).ContinueOnError(),
		event.Listen(func(ctx context.Context, e OrderPlaced) error {
			logger.Info("准备发货", "order", e.OrderID)
			return nil
		}),
	)
	if err != nil {
		logger.Error("构造事件分发器失败", "err", err)
		return
	}

	if events.HasListeners(OrderPlaced{}) {
		logger.Info("OrderPlaced 已注册监听器")
	}

	// 派发：同步执行所有匹配监听器；ContinueOnError 的错误合并返回
	if err := events.Dispatch(ctx, OrderPlaced{OrderID: 42, Email: "tom@example.com"}); err != nil {
		logger.Warn("部分监听失败", "err", err)
	}

	// 查看已注册监听器（可用于打印事件清单/诊断）
	for _, info := range events.Listeners() {
		logger.Info("监听器",
			"event", info.Event,
			"listener", info.Listener,
			"queued", info.Queued,
			"continue_on_error", info.ContinueOnError,
		)
	}
}
