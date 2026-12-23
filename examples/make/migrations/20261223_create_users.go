package migrations

import (
	"context"

	"github.com/yekern/gin-simple-framework/database"
)

// CreateUsers 对应迁移 20261223_create_users。
type CreateUsers struct{}

func (CreateUsers) Up(ctx context.Context, s *database.Schema) error {
	return s.Create("users", func(t *database.Table) {
		t.ID()
		t.Timestamps()
		t.Comment("users")
	})
}

func (CreateUsers) Down(ctx context.Context, s *database.Schema) error {
	return s.DropTable("users")
}

func init() { database.Register("20261223_create_users", CreateUsers{}) }
