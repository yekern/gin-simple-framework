package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newCLIProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/demo\n\ngo 1.27.3\n"), 0o644); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}
	t.Chdir(dir)
	return dir
}

func TestMakeCommandsListed(t *testing.T) {
	for _, args := range [][]string{{"make"}, {"make", "--help"}} {
		code, out, errOut := runApp(t, "dev", args...)
		if code != 0 || errOut != "" {
			t.Fatalf("%v exit = %d, stderr = %q", args, code, errOut)
		}
		if !strings.Contains(out, "Usage:\n  gsf make") {
			t.Errorf("%v stdout missing make usage:\n%s", args, out)
		}
		for _, want := range []string{
			"command", "factory", "handler", "job", "middleware", "migration",
			"model", "repo", "seeder", "service", "task",
		} {
			if !strings.Contains(out, "\n  "+want+" ") {
				t.Errorf("%v help missing subcommand %q:\n%s", args, want, out)
			}
		}
	}
}

func TestMakeBuiltinsAndRemovedCommands(t *testing.T) {
	t.Run("completion bash", func(t *testing.T) {
		code, out, errOut := runApp(t, "dev", "completion", "bash")
		if code != 0 || errOut != "" {
			t.Fatalf("exit = %d, stderr = %q", code, errOut)
		}
		if out == "" || !strings.Contains(out, "gsf") {
			t.Errorf("completion output = %q", out)
		}
	})

	t.Run("help command", func(t *testing.T) {
		code, out, errOut := runApp(t, "dev", "help", "make")
		if code != 0 || errOut != "" {
			t.Fatalf("exit = %d, stderr = %q", code, errOut)
		}
		if !strings.Contains(out, "Usage:\n  gsf make") {
			t.Errorf("stdout = %q", out)
		}
	})

	t.Run("old commands exit 2", func(t *testing.T) {
		for _, args := range [][]string{
			{"make:model", "User"},
			{"list"},
			{"-version"},
		} {
			code, out, errOut := runApp(t, "dev", args...)
			if code != 2 {
				t.Errorf("%v exit = %d, want 2; stderr = %q", args, code, errOut)
			}
			if out != "" {
				t.Errorf("%v stdout = %q, want empty", args, out)
			}
			if !strings.Contains(errOut, "error: ") || !strings.Contains(errOut, "Usage:\n  gsf") {
				t.Errorf("%v stderr = %q", args, errOut)
			}
		}
	})
}

func TestMakeSuccessOutput(t *testing.T) {
	dir := newCLIProject(t)

	code, out, errOut := runApp(t, "dev", "make", "model", "User")
	if code != 0 || errOut != "" {
		t.Fatalf("make model exit = %d, stderr = %q", code, errOut)
	}
	if out != "created internal/model/user.go\n" {
		t.Fatalf("make model stdout = %q", out)
	}
	if _, err := os.Stat(filepath.Join(dir, "internal/model/user.go")); err != nil {
		t.Fatalf("model file missing: %v", err)
	}

	for _, step := range []struct {
		args []string
		path string
		next string
	}{
		{[]string{"make", "repo", "User"}, "internal/repo/user.go", ""},
		{[]string{"make", "service", "User"}, "internal/service/user.go", ""},
		{[]string{"make", "handler", "User"}, "internal/handler/user.go", "next: 在 internal/routes/routes.go 注册 h.Get"},
		{[]string{"make", "factory", "User"}, "factories/user_factory.go", ""},
		{[]string{"make", "seeder", "User"}, "seeders/user_seeder.go", "next: 将 seeders.UserSeeder{} 加入 seeders.All()"},
		{[]string{"make", "job", "SendWelcomeEmail"}, "jobs/send_welcome_email.go", "next: 将 jobs.SendWelcomeEmail{} 加入 jobs.All()"},
		{[]string{"make", "task", "SendDigest"}, "tasks/send_digest.go", "next: 在 cmd/app/main.go 的 registerSchedule 中调用 tasks.RegisterSendDigest(s)"},
		{[]string{"make", "command", "user:cleanup"}, "commands/user_cleanup.go", "next: 将 &commands.UserCleanup{} 加入 commands.All()"},
		{[]string{"make", "middleware", "Auth"}, "internal/middleware/auth.go", "next: 在 internal/routes/routes.go 用 web.WrapMiddleware(middleware.Auth) 挂载"},
	} {
		code, out, errOut := runApp(t, "dev", step.args...)
		if code != 0 || errOut != "" {
			t.Fatalf("%v exit = %d, stderr = %q", step.args, code, errOut)
		}
		if !strings.HasPrefix(out, "created "+step.path+"\n") {
			t.Errorf("%v stdout = %q, want created %s", step.args, out, step.path)
		}
		if step.next != "" && !strings.Contains(out, step.next) {
			t.Errorf("%v stdout missing %q:\n%s", step.args, step.next, out)
		}
		if _, err := os.Stat(filepath.Join(dir, step.path)); err != nil {
			t.Errorf("%v missing %s: %v", step.args, step.path, err)
		}
	}
}

func TestMakeMigration(t *testing.T) {
	dir := newCLIProject(t)

	code, out, errOut := runApp(t, "dev", "make", "migration", "create_users")
	if code != 0 || errOut != "" {
		t.Fatalf("make migration exit = %d, stderr = %q", code, errOut)
	}
	matches, err := filepath.Glob(filepath.Join(dir, "migrations", "*_create_users.go"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("migration files = %v, err = %v, stdout = %q", matches, err, out)
	}
	if !strings.HasPrefix(out, "created migrations/") || !strings.Contains(out, "next: 确保 cmd/app/main.go 导入 _ \"example.com/demo/migrations\"") {
		t.Errorf("stdout = %q", out)
	}
	data, err := os.ReadFile(matches[0])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `s.Create("users",`) || !strings.Contains(string(data), `database.Register(`) {
		t.Errorf("migration content:\n%s", data)
	}

	code, out, errOut = runApp(t, "dev", "make", "migration", "--create", "posts", "make_posts")
	if code != 0 || errOut != "" {
		t.Fatalf("--create exit = %d, stderr = %q, stdout = %q", code, errOut, out)
	}
	matches, _ = filepath.Glob(filepath.Join(dir, "migrations", "*_make_posts.go"))
	if len(matches) != 1 {
		t.Fatalf("--create migration files = %v", matches)
	}
	data, _ = os.ReadFile(matches[0])
	if !strings.Contains(string(data), `s.Create("posts",`) {
		t.Errorf("--create table not used:\n%s", data)
	}

	code, out, errOut = runApp(t, "dev", "make", "migration", "add_featured_flag", "--table", "posts")
	if code != 0 || errOut != "" {
		t.Fatalf("--table exit = %d, stderr = %q, stdout = %q", code, errOut, out)
	}
	matches, _ = filepath.Glob(filepath.Join(dir, "migrations", "*_add_featured_flag.go"))
	if len(matches) != 1 {
		t.Fatalf("--table migration files = %v", matches)
	}
	data, _ = os.ReadFile(matches[0])
	if !strings.Contains(string(data), `s.Table("posts",`) {
		t.Errorf("--table table not used:\n%s", data)
	}
}

func TestMakeSubpackage(t *testing.T) {
	dir := newCLIProject(t)
	for _, args := range [][]string{
		{"make", "model", "admin/User"},
		{"make", "repo", "admin/User"},
		{"make", "service", "admin/User"},
		{"make", "handler", "admin/User"},
	} {
		code, out, errOut := runApp(t, "dev", args...)
		if code != 0 || errOut != "" {
			t.Fatalf("%v exit = %d, stderr = %q", args, code, errOut)
		}
		if args[len(args)-1] == "admin/User" && args[1] == "handler" && !strings.Contains(out, "created internal/handler/admin/user.go\n") {
			t.Errorf("handler stdout = %q", out)
		}
	}
	data, err := os.ReadFile(filepath.Join(dir, "internal/repo/admin/user.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "package admin") || !strings.Contains(string(data), `model "example.com/demo/internal/model/admin"`) {
		t.Errorf("subpackage repo:\n%s", data)
	}
}

func TestMakeErrors(t *testing.T) {
	dir := newCLIProject(t)

	t.Run("missing and extra positional args exit 2", func(t *testing.T) {
		cases := []struct {
			args  []string
			usage string
		}{
			{[]string{"make", "model"}, "Usage:\n  gsf make model <Name>"},
			{[]string{"make", "model", "User", "Extra"}, "Usage:\n  gsf make model <Name>"},
			{[]string{"make", "migration"}, "Usage:\n  gsf make migration"},
		}
		for _, tc := range cases {
			code, out, errOut := runApp(t, "dev", tc.args...)
			if code != 2 {
				t.Errorf("%v exit = %d, want 2", tc.args, code)
			}
			if out != "" {
				t.Errorf("%v stdout = %q, want empty", tc.args, out)
			}
			if !strings.Contains(errOut, "error: 用法: gsf make") {
				t.Errorf("%v stderr = %q", tc.args, errOut)
			}
			if !strings.Contains(errOut, tc.usage) {
				t.Errorf("%v stderr missing %q:\n%s", tc.args, tc.usage, errOut)
			}
			if strings.Contains(errOut, "Available Commands:") {
				t.Errorf("%v stderr printed parent/root usage:\n%s", tc.args, errOut)
			}
		}
	})

	t.Run("unknown subcommand exits 2 with make usage", func(t *testing.T) {
		code, out, errOut := runApp(t, "dev", "make", "bogus")
		if code != 2 || out != "" {
			t.Fatalf("exit = %d, stdout = %q, stderr = %q", code, out, errOut)
		}
		if !strings.Contains(errOut, `error: 未知生成类型 "bogus"`) {
			t.Errorf("stderr = %q", errOut)
		}
		if !strings.Contains(errOut, "Usage:\n  gsf make") || !strings.Contains(errOut, "Available Commands:") {
			t.Errorf("stderr missing make usage:\n%s", errOut)
		}
	})

	t.Run("unknown flag exits 2 with subcommand usage", func(t *testing.T) {
		code, out, errOut := runApp(t, "dev", "make", "model", "--bogus", "User")
		if code != 2 || out != "" {
			t.Fatalf("exit = %d, stdout = %q, stderr = %q", code, out, errOut)
		}
		if !strings.Contains(errOut, "error: ") || !strings.Contains(errOut, "bogus") {
			t.Errorf("stderr = %q", errOut)
		}
		if !strings.Contains(errOut, "Usage:\n  gsf make model <Name>") {
			t.Errorf("stderr = %q", errOut)
		}
	})

	t.Run("migration flags conflict exits 2", func(t *testing.T) {
		code, out, errOut := runApp(t, "dev", "make", "migration", "--create", "a", "--table", "b", "create_a")
		if code != 2 || out != "" {
			t.Fatalf("exit = %d, stdout = %q, stderr = %q", code, out, errOut)
		}
		if !strings.Contains(errOut, "error: --create 与 --table 不能同时使用") {
			t.Errorf("stderr = %q", errOut)
		}
		if !strings.Contains(errOut, "Usage:\n  gsf make migration") {
			t.Errorf("stderr = %q", errOut)
		}
	})

	t.Run("migration help lists flags", func(t *testing.T) {
		code, out, errOut := runApp(t, "dev", "make", "migration", "--help")
		if code != 0 || errOut != "" {
			t.Fatalf("exit = %d, stderr = %q", code, errOut)
		}
		for _, want := range []string{"--create", "--table", "要新建的表名", "要修改的表名"} {
			if !strings.Contains(out, want) {
				t.Errorf("help missing %q:\n%s", want, out)
			}
		}
	})

	t.Run("existing file stays unchanged", func(t *testing.T) {
		code, _, errOut := runApp(t, "dev", "make", "model", "Post")
		if code != 0 || errOut != "" {
			t.Fatalf("first exit = %d, stderr = %q", code, errOut)
		}
		target := filepath.Join(dir, "internal/model/post.go")
		before, err := os.ReadFile(target)
		if err != nil {
			t.Fatal(err)
		}
		code, out, errOut := runApp(t, "dev", "make", "model", "Post")
		if code != 1 || out != "" {
			t.Fatalf("second exit = %d, stdout = %q, stderr = %q", code, out, errOut)
		}
		if !strings.Contains(errOut, "error: 文件已存在") {
			t.Errorf("stderr = %q", errOut)
		}
		if strings.Contains(errOut, "Usage:") {
			t.Errorf("run error printed usage:\n%s", errOut)
		}
		after, _ := os.ReadFile(target)
		if string(after) != string(before) {
			t.Errorf("existing file changed")
		}
	})

	t.Run("missing prerequisite reports next command", func(t *testing.T) {
		code, _, errOut := runApp(t, "dev", "make", "repo", "Order")
		if code != 1 {
			t.Fatalf("exit = %d, stderr = %q", code, errOut)
		}
		if !strings.Contains(errOut, "internal/model/order.go") || !strings.Contains(errOut, "gsf make model Order") {
			t.Errorf("stderr = %q", errOut)
		}
		if strings.Contains(errOut, "Usage:") {
			t.Errorf("run error printed usage:\n%s", errOut)
		}
	})

	t.Run("missing go.mod", func(t *testing.T) {
		t.Chdir(t.TempDir())
		code, out, errOut := runApp(t, "dev", "make", "model", "User")
		if code != 1 || out != "" {
			t.Fatalf("exit = %d, stdout = %q, stderr = %q", code, out, errOut)
		}
		if !strings.Contains(errOut, "error: 找不到 go.mod") {
			t.Errorf("stderr = %q", errOut)
		}
		if strings.Contains(errOut, "Usage:") {
			t.Errorf("run error printed usage:\n%s", errOut)
		}
	})
}
