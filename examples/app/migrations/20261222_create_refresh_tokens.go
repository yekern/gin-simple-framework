package migrations

import (
	"context"

	"github.com/yekern/gin-simple-framework/auth"
	"github.com/yekern/gin-simple-framework/database"
)

type CreateRefreshTokens struct{}

func (CreateRefreshTokens) Up(ctx context.Context, s *database.Schema) error {
	return auth.CreateRefreshTokensTable(ctx, s)
}

func (CreateRefreshTokens) Down(ctx context.Context, s *database.Schema) error {
	return auth.DropRefreshTokensTable(ctx, s)
}

func init() {
	database.Register("20261222_create_refresh_tokens", CreateRefreshTokens{})
}
