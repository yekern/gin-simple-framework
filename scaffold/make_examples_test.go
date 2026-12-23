package scaffold

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestMakeExamples(t *testing.T) {
	repoRoot := repoRootDir(t)
	exampleRoot := filepath.Join(repoRoot, "examples/make")
	dir := newMakeProject(t, "github.com/yekern/gin-simple-framework/examples/make")

	steps := []MakeOptions{
		{Kind: MakeModel, Name: "User"},
		{Kind: MakeMigration, Name: "create_users"},
		{Kind: MakeRepo, Name: "User"},
		{Kind: MakeService, Name: "User"},
		{Kind: MakeHandler, Name: "User"},
		{Kind: MakeMiddleware, Name: "Auth"},
		{Kind: MakeJob, Name: "SendWelcomeEmail"},
		{Kind: MakeTask, Name: "SendDigest"},
		{Kind: MakeCommand, Name: "user:cleanup"},
		{Kind: MakeFactory, Name: "User"},
		{Kind: MakeSeeder, Name: "User"},
		{Kind: MakeModel, Name: "admin/Role"},
		{Kind: MakeRepo, Name: "admin/Role"},
		{Kind: MakeService, Name: "admin/Role"},
		{Kind: MakeHandler, Name: "admin/Role"},
	}
	for _, opts := range steps {
		opts.Dir = dir
		res := mustMake(t, opts)
		got, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(res.Path)))
		if err != nil {
			t.Fatalf("read generated %s: %v", res.Path, err)
		}
		want, err := os.ReadFile(filepath.Join(exampleRoot, filepath.FromSlash(res.Path)))
		if err != nil {
			t.Fatalf("read example %s: %v", res.Path, err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s differs from examples/make:\ngot:\n%s\nwant:\n%s", res.Path, got, want)
		}
	}
}
