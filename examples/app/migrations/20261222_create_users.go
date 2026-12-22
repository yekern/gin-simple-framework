package migrations

import (
	"context"

	"github.com/yekern/gin-simple-framework/database"
)

type CreateUsers struct{}

func (CreateUsers) Up(ctx context.Context, s *database.Schema) error {
	return s.Create("users", func(t *database.Table) {
		t.ID()
		t.String("name", 64).NotNull()
		t.String("email", 128).NotNull().Unique()
		t.String("mobile", 20).NotNull()
		t.String("password_hash", 255).NotNull()
		t.Timestamps()
		t.Comment("用户")
	})
}

func (CreateUsers) Down(ctx context.Context, s *database.Schema) error {
	return s.DropTable("users")
}

func init() {
	database.Register("20261222_create_users", CreateUsers{})
}
