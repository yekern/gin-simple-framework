package migrations

import (
	"context"

	"github.com/yekern/gin-simple-framework/database"
)

// AddPhoneToUsers 只改一个字段：新增 phone 列和索引。
type AddPhoneToUsers struct{}

func (AddPhoneToUsers) Up(ctx context.Context, s *database.Schema) error {
	return s.Table("users", func(t *database.Table) {
		t.String("phone", 20).Nullable().Index().Comment("手机号")
	})
}

func (AddPhoneToUsers) Down(ctx context.Context, s *database.Schema) error {
	return s.Table("users", func(t *database.Table) {
		t.DropIndex("users_phone_index")
		t.DropColumn("phone")
	})
}

func init() { database.Register("20261223_add_phone_to_users", AddPhoneToUsers{}) }
