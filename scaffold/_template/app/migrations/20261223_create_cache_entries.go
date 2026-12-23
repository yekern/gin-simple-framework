package migrations

import (
	"context"

	"github.com/yekern/gin-simple-framework/cache"
	"github.com/yekern/gin-simple-framework/database"
)

type CreateCacheEntries struct{}

func (CreateCacheEntries) Up(ctx context.Context, s *database.Schema) error {
	return cache.CreateTable(ctx, s, "")
}

func (CreateCacheEntries) Down(ctx context.Context, s *database.Schema) error {
	return cache.DropTable(ctx, s, "")
}

func init() {
	database.Register("20261223_create_cache_entries", CreateCacheEntries{})
}
