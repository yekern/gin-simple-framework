package migrations

import (
	"context"

	"github.com/yekern/gin-simple-framework/database"
)

// CreateUsers 初始建表：用 schema 显式写当时的表结构，不引用业务 model。
type CreateUsers struct{}

func (CreateUsers) Up(ctx context.Context, s *database.Schema) error {
	return s.Create("users", func(t *database.Table) {
		t.Comment("用户表")
		t.ID().Comment("主键")
		t.String("name", 64).NotNull().Comment("姓名")
		t.String("email", 128).NotNull().Unique().Comment("邮箱")
		t.Timestamps()
	})
}

func (CreateUsers) Down(ctx context.Context, s *database.Schema) error {
	return s.DropTable("users")
}

func init() { database.Register("20261222_create_users", CreateUsers{}) }
