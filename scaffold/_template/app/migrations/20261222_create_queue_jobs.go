package migrations

import (
	"context"

	"github.com/yekern/gin-simple-framework/database"
	"github.com/yekern/gin-simple-framework/queue"
)

type CreateQueueJobs struct{}

func (CreateQueueJobs) Up(ctx context.Context, s *database.Schema) error {
	return queue.CreateTable(ctx, s, "")
}

func (CreateQueueJobs) Down(ctx context.Context, s *database.Schema) error {
	return queue.DropTable(ctx, s, "")
}

func init() {
	database.Register("20261222_create_queue_jobs", CreateQueueJobs{})
}
