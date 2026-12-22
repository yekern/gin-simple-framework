package commands

import (
	"context"
	"errors"
	"flag"
	"strconv"
	"strings"
	"time"

	"github.com/yekern/gin-simple-framework/console"
	"github.com/yekern/gin-simple-framework/queue"
)

type queueWorkCommand struct {
	q             *queue.Queue
	defaultQueues []string
	queueSpec     string
	once          bool
	tries         int
	timeout       time.Duration
	backoff       time.Duration
	sleep         time.Duration
}

// QueueWork returns the queue:work command that consumes jobs from q.
func QueueWork(q *queue.Queue, defaultQueues ...string) console.Command {
	return &queueWorkCommand{
		q:             q,
		defaultQueues: append([]string(nil), defaultQueues...),
	}
}

func (c *queueWorkCommand) Name() string { return "queue:work" }

func (c *queueWorkCommand) Description() string { return "运行队列 worker 处理任务" }

func (c *queueWorkCommand) Flags(fs *flag.FlagSet) {
	fs.StringVar(&c.queueSpec, "queue", "", "消费队列列表，逗号分隔，按顺序优先")
	fs.BoolVar(&c.once, "once", false, "最多处理一个任务后退出")
	fs.IntVar(&c.tries, "tries", 0, "单任务最大尝试次数（0 继承配置）")
	fs.DurationVar(&c.timeout, "timeout", 0, "单任务超时时间（0 继承配置）")
	fs.DurationVar(&c.backoff, "backoff", 0, "失败重试延迟（0 继承配置）")
	fs.DurationVar(&c.sleep, "sleep", 0, "空闲轮询间隔（0 继承配置）")
}

func (c *queueWorkCommand) Run(ctx context.Context, cmd *console.Context) error {
	if c.q == nil {
		return errors.New("queue:work: nil queue")
	}
	if c.tries < 0 {
		return console.Usagef("--tries 不能为负数")
	}
	if c.timeout < 0 {
		return console.Usagef("--timeout 不能为负数")
	}
	if c.backoff < 0 {
		return console.Usagef("--backoff 不能为负数")
	}
	if c.sleep < 0 {
		return console.Usagef("--sleep 不能为负数")
	}

	queues := splitQueueList(c.queueSpec)
	if len(queues) == 0 {
		queues = normalizeQueueNames(c.defaultQueues)
	}
	worker, err := c.q.Worker(queues...).WithOptions(queue.WorkerOptions{
		MaxAttempts:  c.tries,
		Timeout:      c.timeout,
		Backoff:      c.backoff,
		PollInterval: c.sleep,
	})
	if err != nil {
		return console.Usagef("%v", err)
	}

	if !c.once {
		return worker.Run(ctx)
	}
	res, workErr := worker.Work(ctx)
	cmd.Linef(
		"processed=%s id=%s job=%s queue=%s attempts=%d outcome=%s err=%s",
		strconv.FormatBool(res.Processed),
		dashIfEmpty(res.ID),
		dashIfEmpty(res.Job),
		dashIfEmpty(res.Queue),
		res.Attempts,
		dashIfEmpty(string(res.Outcome)),
		errorText(res.Err),
	)
	return workErr
}

func splitQueueList(spec string) []string {
	if strings.TrimSpace(spec) == "" {
		return nil
	}
	var out []string
	for _, item := range strings.Split(spec, ",") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

func normalizeQueueNames(names []string) []string {
	var out []string
	for _, name := range names {
		if name = strings.TrimSpace(name); name != "" {
			out = append(out, name)
		}
	}
	return out
}

func dashIfEmpty(value string) string {
	if value == "" {
		return "-"
	}
	return value
}

func errorText(err error) string {
	if err == nil {
		return "-"
	}
	return err.Error()
}
