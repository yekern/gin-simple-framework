package scaffold

import (
	"context"
	"path/filepath"
	"testing"
)

func TestMakeGeneratedProject(t *testing.T) {
	repoRoot := repoRootDir(t)
	dir := filepath.Join(t.TempDir(), "demo-app")
	if _, err := Generate(context.Background(), Options{
		Dir:    dir,
		Module: "example.com/demo",
		Mini:   true,
	}); err != nil {
		t.Fatalf("Generate: %v", err)
	}

	steps := []MakeOptions{
		{Kind: MakeModel, Name: "User"},
		{Kind: MakeMigration, Name: "create_users"},
		{Kind: MakeRepo, Name: "User"},
		{Kind: MakeService, Name: "User"},
		{Kind: MakeHandler, Name: "User"},
		{Kind: MakeJob, Name: "SendWelcomeEmail"},
		{Kind: MakeTask, Name: "SendDigest"},
		{Kind: MakeCommand, Name: "user:cleanup"},
		{Kind: MakeFactory, Name: "User"},
		{Kind: MakeSeeder, Name: "User"},
		{Kind: MakeMiddleware, Name: "Auth"},
		{Kind: MakeModel, Name: "admin/Role"},
		{Kind: MakeRepo, Name: "admin/Role"},
		{Kind: MakeService, Name: "admin/Role"},
		{Kind: MakeHandler, Name: "admin/Role"},
		{Kind: MakeFactory, Name: "admin/Role"},
		{Kind: MakeSeeder, Name: "admin/Role"},
		{Kind: MakeJob, Name: "admin/SendWelcomeEmail"},
		{Kind: MakeTask, Name: "admin/DailyReport"},
		{Kind: MakeCommand, Name: "admin/user:cleanup"},
		{Kind: MakeMiddleware, Name: "admin/Auth"},
		{Kind: MakeMigration, Name: "admin/create_roles"},
	}
	for _, opts := range steps {
		opts.Dir = dir
		mustMake(t, opts)
	}

	runGo(t, dir, "mod", "edit",
		"-require=github.com/yekern/gin-simple-framework@v0.0.0",
		"-replace=github.com/yekern/gin-simple-framework="+repoRoot,
	)
	runGo(t, dir, "mod", "tidy")
	runGo(t, dir, "build", "./...")
}
