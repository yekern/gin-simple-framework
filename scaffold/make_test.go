package scaffold

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

var makeNow = time.Date(2026, 12, 23, 10, 0, 0, 0, time.Local)

func newMakeProject(t *testing.T, module string) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "go.mod"), "module "+module+"\n\ngo 1.27.3\n")
	return dir
}

func mustMake(t *testing.T, opts MakeOptions) *MakeResult {
	t.Helper()
	if opts.Now.IsZero() {
		opts.Now = makeNow
	}
	res, err := Make(opts)
	if err != nil {
		t.Fatalf("Make(%s %q): %v", opts.Kind, opts.Name, err)
	}
	return res
}

func TestMakeModel(t *testing.T) {
	t.Run("model with table name", func(t *testing.T) {
		dir := newMakeProject(t, "example.com/demo")
		res := mustMake(t, MakeOptions{Dir: dir, Kind: MakeModel, Name: "User"})
		if res.Path != "internal/model/user.go" || res.Next != "" {
			t.Fatalf("result = %+v", res)
		}
		got := readFile(t, filepath.Join(dir, "internal/model/user.go"))
		for _, want := range []string{
			"package model",
			"type User struct",
			`gorm:"primaryKey"`,
			`func (User) TableName() string { return "users" }`,
		} {
			if !strings.Contains(got, want) {
				t.Errorf("model missing %q:\n%s", want, got)
			}
		}
	})

	t.Run("name normalization follows gorm naming", func(t *testing.T) {
		dir := newMakeProject(t, "example.com/demo")
		res := mustMake(t, MakeOptions{Dir: dir, Kind: MakeModel, Name: "user_profile"})
		if res.Path != "internal/model/user_profile.go" {
			t.Fatalf("path = %q", res.Path)
		}
		got := readFile(t, filepath.Join(dir, res.Path))
		if !strings.Contains(got, "type UserProfile struct") || !strings.Contains(got, `return "user_profiles"`) {
			t.Errorf("unexpected model content:\n%s", got)
		}
		res = mustMake(t, MakeOptions{Dir: dir, Kind: MakeModel, Name: "Category"})
		if got := readFile(t, filepath.Join(dir, res.Path)); !strings.Contains(got, `return "categories"`) {
			t.Errorf("category table name:\n%s", got)
		}
	})

	t.Run("subpackage model", func(t *testing.T) {
		dir := newMakeProject(t, "example.com/demo")
		res := mustMake(t, MakeOptions{Dir: dir, Kind: MakeModel, Name: "admin/Role"})
		if res.Path != "internal/model/admin/role.go" {
			t.Fatalf("path = %q", res.Path)
		}
		got := readFile(t, filepath.Join(dir, res.Path))
		if !strings.Contains(got, "package admin") || !strings.Contains(got, "type Role struct") || !strings.Contains(got, `return "roles"`) {
			t.Errorf("unexpected model content:\n%s", got)
		}
	})

	t.Run("existing file is not overwritten", func(t *testing.T) {
		dir := newMakeProject(t, "example.com/demo")
		mustMake(t, MakeOptions{Dir: dir, Kind: MakeModel, Name: "User"})
		target := filepath.Join(dir, "internal/model/user.go")
		before := readFile(t, target)
		_, err := Make(MakeOptions{Dir: dir, Kind: MakeModel, Name: "User", Now: makeNow})
		if err == nil || !strings.Contains(err.Error(), "文件已存在") {
			t.Fatalf("second Make error = %v", err)
		}
		if after := readFile(t, target); after != before {
			t.Errorf("existing file changed:\nbefore:\n%s\nafter:\n%s", before, after)
		}
	})
}

func TestMakeMigration(t *testing.T) {
	t.Run("create table inferred from name", func(t *testing.T) {
		dir := newMakeProject(t, "example.com/demo")
		res := mustMake(t, MakeOptions{Dir: dir, Kind: MakeMigration, Name: "create_users"})
		if res.Path != "migrations/20261223_create_users.go" {
			t.Fatalf("path = %q", res.Path)
		}
		if !strings.Contains(res.Next, `_ "example.com/demo/migrations"`) {
			t.Errorf("next = %q", res.Next)
		}
		got := readFile(t, filepath.Join(dir, res.Path))
		for _, want := range []string{
			`database.Register("20261223_create_users", CreateUsers{})`,
			`type CreateUsers struct{}`,
			`s.Create("users", func(t *database.Table)`,
			`t.ID()`,
			`t.Timestamps()`,
			`t.Comment("users")`,
			`s.DropTable("users")`,
		} {
			if !strings.Contains(got, want) {
				t.Errorf("migration missing %q:\n%s", want, got)
			}
		}
	})

	t.Run("create suffix _table", func(t *testing.T) {
		dir := newMakeProject(t, "example.com/demo")
		res := mustMake(t, MakeOptions{Dir: dir, Kind: MakeMigration, Name: "create_posts_table"})
		got := readFile(t, filepath.Join(dir, res.Path))
		if !strings.Contains(got, `s.Create("posts",`) {
			t.Errorf("table should be posts:\n%s", got)
		}
	})

	t.Run("alter table inferred from name", func(t *testing.T) {
		dir := newMakeProject(t, "example.com/demo")
		res := mustMake(t, MakeOptions{Dir: dir, Kind: MakeMigration, Name: "add_slug_to_users_table"})
		got := readFile(t, filepath.Join(dir, res.Path))
		if !strings.Contains(got, `s.Table("users", func(t *database.Table)`) {
			t.Errorf("alter table should use users:\n%s", got)
		}
		if strings.Contains(got, "s.DropTable") {
			t.Errorf("alter migration should not drop table:\n%s", got)
		}
	})

	t.Run("explicit create and table flags", func(t *testing.T) {
		dir := newMakeProject(t, "example.com/demo")
		res := mustMake(t, MakeOptions{Dir: dir, Kind: MakeMigration, Name: "make_posts", Create: "posts"})
		got := readFile(t, filepath.Join(dir, res.Path))
		if !strings.Contains(got, `s.Create("posts",`) {
			t.Errorf("--create ignored:\n%s", got)
		}
		res = mustMake(t, MakeOptions{Dir: dir, Kind: MakeMigration, Name: "add_featured_flag", Table: "posts"})
		got = readFile(t, filepath.Join(dir, res.Path))
		if !strings.Contains(got, `s.Table("posts",`) || !strings.Contains(got, "AddFeaturedFlag") {
			t.Errorf("--table ignored:\n%s", got)
		}
	})

	t.Run("no table yields empty migration", func(t *testing.T) {
		dir := newMakeProject(t, "example.com/demo")
		res := mustMake(t, MakeOptions{Dir: dir, Kind: MakeMigration, Name: "backfill_statuses"})
		got := readFile(t, filepath.Join(dir, res.Path))
		if !strings.Contains(got, "func (BackfillStatuses) Up") || !strings.Contains(got, "return nil") {
			t.Errorf("unexpected empty migration:\n%s", got)
		}
		if strings.Contains(got, "s.Create(") || strings.Contains(got, "s.Table(") {
			t.Errorf("empty migration should not touch schema:\n%s", got)
		}
	})

	t.Run("both flags rejected and invalid table rejected", func(t *testing.T) {
		dir := newMakeProject(t, "example.com/demo")
		if _, err := Make(MakeOptions{Dir: dir, Kind: MakeMigration, Name: "create_users", Create: "users", Table: "users", Now: makeNow}); err == nil {
			t.Error("expected error when both --create and --table are set")
		}
		if _, err := Make(MakeOptions{Dir: dir, Kind: MakeMigration, Name: "create_users", Create: "123bad", Now: makeNow}); err == nil {
			t.Error("expected error for invalid table name")
		}
	})

	t.Run("subpackage migration", func(t *testing.T) {
		dir := newMakeProject(t, "example.com/demo")
		res := mustMake(t, MakeOptions{Dir: dir, Kind: MakeMigration, Name: "admin/create_users"})
		if res.Path != "migrations/admin/20261223_create_users.go" {
			t.Fatalf("path = %q", res.Path)
		}
		got := readFile(t, filepath.Join(dir, res.Path))
		if !strings.Contains(got, "package admin") {
			t.Errorf("package must be admin:\n%s", got)
		}
		if !strings.Contains(res.Next, `_ "example.com/demo/migrations/admin"`) {
			t.Errorf("next = %q", res.Next)
		}
	})
}

func TestMakeLayered(t *testing.T) {
	t.Run("prerequisites are enforced", func(t *testing.T) {
		dir := newMakeProject(t, "example.com/demo")
		if _, err := Make(MakeOptions{Dir: dir, Kind: MakeRepo, Name: "User", Now: makeNow}); err == nil || !strings.Contains(err.Error(), "internal/model/user.go") || !strings.Contains(err.Error(), "gsf make:model User") {
			t.Fatalf("repo without model error = %v", err)
		}
		if _, err := Make(MakeOptions{Dir: dir, Kind: MakeHandler, Name: "admin/Role", Now: makeNow}); err == nil || !strings.Contains(err.Error(), "internal/service/admin/role.go") || !strings.Contains(err.Error(), "gsf make:service admin/Role") {
			t.Fatalf("handler without service error = %v", err)
		}
	})

	t.Run("model repo service handler chain", func(t *testing.T) {
		dir := newMakeProject(t, "example.com/demo")
		mustMake(t, MakeOptions{Dir: dir, Kind: MakeModel, Name: "User"})
		repo := mustMake(t, MakeOptions{Dir: dir, Kind: MakeRepo, Name: "User"})
		if repo.Path != "internal/repo/user.go" {
			t.Fatalf("repo path = %q", repo.Path)
		}
		gotRepo := readFile(t, filepath.Join(dir, repo.Path))
		for _, want := range []string{
			"package repo",
			`"example.com/demo/internal/model"`,
			"type UserRepo struct",
			"func NewUserRepo(db *gorm.DB) *UserRepo",
			"func (r *UserRepo) Get(ctx context.Context, id uint64) (model.User, error)",
		} {
			if !strings.Contains(gotRepo, want) {
				t.Errorf("repo missing %q:\n%s", want, gotRepo)
			}
		}

		svc := mustMake(t, MakeOptions{Dir: dir, Kind: MakeService, Name: "User"})
		gotSvc := readFile(t, filepath.Join(dir, svc.Path))
		for _, want := range []string{
			"package service",
			`"example.com/demo/internal/model"`,
			`"example.com/demo/internal/repo"`,
			"type UserService struct",
			"func (s *UserService) Get(ctx context.Context, id uint64) (model.User, error)",
		} {
			if !strings.Contains(gotSvc, want) {
				t.Errorf("service missing %q:\n%s", want, gotSvc)
			}
		}

		h := mustMake(t, MakeOptions{Dir: dir, Kind: MakeHandler, Name: "User"})
		if h.Path != "internal/handler/user.go" {
			t.Fatalf("handler path = %q", h.Path)
		}
		if !strings.Contains(h.Next, "internal/routes/routes.go") {
			t.Errorf("handler next = %q", h.Next)
		}
		gotH := readFile(t, filepath.Join(dir, h.Path))
		for _, want := range []string{
			"package handler",
			`"example.com/demo/internal/service"`,
			"type UserHandler struct",
			"func NewUserHandler(svc *service.UserService) *UserHandler",
			"func (h *UserHandler) Get(c *web.Context) (any, error)",
			"web.NewBizError(40000",
			"web.NewBizError(40400",
		} {
			if !strings.Contains(gotH, want) {
				t.Errorf("handler missing %q:\n%s", want, gotH)
			}
		}
		if strings.Contains(gotH, "u.GET(") {
			t.Errorf("handler should not register routes:\n%s", gotH)
		}
	})

	t.Run("suffix is stripped and normalization is shared", func(t *testing.T) {
		dir := newMakeProject(t, "example.com/demo")
		mustMake(t, MakeOptions{Dir: dir, Kind: MakeModel, Name: "UserProfile"})
		res := mustMake(t, MakeOptions{Dir: dir, Kind: MakeRepo, Name: "user_profile_repo"})
		if res.Path != "internal/repo/user_profile.go" {
			t.Fatalf("path = %q", res.Path)
		}
		got := readFile(t, filepath.Join(dir, res.Path))
		if !strings.Contains(got, "type UserProfileRepo struct") || !strings.Contains(got, "model.UserProfile") {
			t.Errorf("unexpected repo content:\n%s", got)
		}
	})

	t.Run("subpackage chain uses aliased imports", func(t *testing.T) {
		dir := newMakeProject(t, "example.com/demo")
		mustMake(t, MakeOptions{Dir: dir, Kind: MakeModel, Name: "admin/Role"})
		repo := mustMake(t, MakeOptions{Dir: dir, Kind: MakeRepo, Name: "admin/Role"})
		svc := mustMake(t, MakeOptions{Dir: dir, Kind: MakeService, Name: "admin/Role"})
		h := mustMake(t, MakeOptions{Dir: dir, Kind: MakeHandler, Name: "admin/Role"})
		if repo.Path != "internal/repo/admin/role.go" || svc.Path != "internal/service/admin/role.go" || h.Path != "internal/handler/admin/role.go" {
			t.Fatalf("paths = %q %q %q", repo.Path, svc.Path, h.Path)
		}
		gotRepo := readFile(t, filepath.Join(dir, repo.Path))
		if !strings.Contains(gotRepo, "package admin") || !strings.Contains(gotRepo, `model "example.com/demo/internal/model/admin"`) || !strings.Contains(gotRepo, "model.Role") {
			t.Errorf("subpackage repo:\n%s", gotRepo)
		}
		gotSvc := readFile(t, filepath.Join(dir, svc.Path))
		if !strings.Contains(gotSvc, "package admin") ||
			!strings.Contains(gotSvc, `model "example.com/demo/internal/model/admin"`) ||
			!strings.Contains(gotSvc, `repo "example.com/demo/internal/repo/admin"`) ||
			!strings.Contains(gotSvc, "model.Role") || !strings.Contains(gotSvc, "repo.RoleRepo") {
			t.Errorf("subpackage service:\n%s", gotSvc)
		}
		gotH := readFile(t, filepath.Join(dir, h.Path))
		if !strings.Contains(gotH, "package admin") || !strings.Contains(gotH, `service "example.com/demo/internal/service/admin"`) || !strings.Contains(gotH, "service.RoleService") {
			t.Errorf("subpackage handler:\n%s", gotH)
		}
	})
}

func TestMakeJobsTasksCommands(t *testing.T) {
	t.Run("job", func(t *testing.T) {
		dir := newMakeProject(t, "example.com/demo")
		res := mustMake(t, MakeOptions{Dir: dir, Kind: MakeJob, Name: "SendWelcomeEmail"})
		if res.Path != "jobs/send_welcome_email.go" {
			t.Fatalf("path = %q", res.Path)
		}
		if !strings.Contains(res.Next, "jobs.All()") || !strings.Contains(res.Next, "Jobs: jobs.All()") {
			t.Errorf("next = %q", res.Next)
		}
		got := readFile(t, filepath.Join(dir, res.Path))
		for _, want := range []string{"package jobs", "type SendWelcomeEmail struct{}", `func (SendWelcomeEmail) JobName() string { return "send_welcome_email" }`, "func (SendWelcomeEmail) Handle(ctx context.Context) error", "logging.From(ctx).Info"} {
			if !strings.Contains(got, want) {
				t.Errorf("job missing %q:\n%s", want, got)
			}
		}
	})

	t.Run("job subpackage", func(t *testing.T) {
		dir := newMakeProject(t, "example.com/demo")
		res := mustMake(t, MakeOptions{Dir: dir, Kind: MakeJob, Name: "admin/SendWelcomeEmail"})
		if res.Path != "jobs/admin/send_welcome_email.go" {
			t.Fatalf("path = %q", res.Path)
		}
		if !strings.Contains(res.Next, `admin.SendWelcomeEmail{}`) || !strings.Contains(res.Next, `"example.com/demo/jobs/admin"`) {
			t.Errorf("next = %q", res.Next)
		}
		if got := readFile(t, filepath.Join(dir, res.Path)); !strings.Contains(got, "package admin") {
			t.Errorf("job subpackage content:\n%s", got)
		}
	})

	t.Run("task", func(t *testing.T) {
		dir := newMakeProject(t, "example.com/demo")
		res := mustMake(t, MakeOptions{Dir: dir, Kind: MakeTask, Name: "SendDigest"})
		if res.Path != "tasks/send_digest.go" {
			t.Fatalf("path = %q", res.Path)
		}
		if !strings.Contains(res.Next, "registerSchedule") || !strings.Contains(res.Next, "tasks.RegisterSendDigest(s)") {
			t.Errorf("next = %q", res.Next)
		}
		got := readFile(t, filepath.Join(dir, res.Path))
		for _, want := range []string{"package tasks", "func RegisterSendDigest(s *schedule.Schedule)", `s.Call("send_digest",`, ".Daily()"} {
			if !strings.Contains(got, want) {
				t.Errorf("task missing %q:\n%s", want, got)
			}
		}
	})

	t.Run("task subpackage", func(t *testing.T) {
		dir := newMakeProject(t, "example.com/demo")
		res := mustMake(t, MakeOptions{Dir: dir, Kind: MakeTask, Name: "report/DailyReport"})
		if res.Path != "tasks/report/daily_report.go" {
			t.Fatalf("path = %q", res.Path)
		}
		if !strings.Contains(res.Next, "report.RegisterDailyReport(s)") || !strings.Contains(res.Next, `"example.com/demo/tasks/report"`) {
			t.Errorf("next = %q", res.Next)
		}
	})

	t.Run("command with separator", func(t *testing.T) {
		dir := newMakeProject(t, "example.com/demo")
		res := mustMake(t, MakeOptions{Dir: dir, Kind: MakeCommand, Name: "user:cleanup"})
		if res.Path != "commands/user_cleanup.go" {
			t.Fatalf("path = %q", res.Path)
		}
		if !strings.Contains(res.Next, "&commands.UserCleanup{}") || !strings.Contains(res.Next, "commands.All()") {
			t.Errorf("next = %q", res.Next)
		}
		got := readFile(t, filepath.Join(dir, res.Path))
		for _, want := range []string{"package commands", "type UserCleanup struct{}", `func (c *UserCleanup) Name() string { return "user:cleanup" }`, `Description() string { return "执行 user:cleanup" }`} {
			if !strings.Contains(got, want) {
				t.Errorf("command missing %q:\n%s", want, got)
			}
		}
	})

	t.Run("command without separator uses kebab", func(t *testing.T) {
		dir := newMakeProject(t, "example.com/demo")
		res := mustMake(t, MakeOptions{Dir: dir, Kind: MakeCommand, Name: "UserCleanup"})
		if res.Path != "commands/user_cleanup.go" {
			t.Fatalf("path = %q", res.Path)
		}
		got := readFile(t, filepath.Join(dir, res.Path))
		if !strings.Contains(got, `return "user-cleanup"`) {
			t.Errorf("command name should be kebab:\n%s", got)
		}
	})

	t.Run("command subpackage", func(t *testing.T) {
		dir := newMakeProject(t, "example.com/demo")
		res := mustMake(t, MakeOptions{Dir: dir, Kind: MakeCommand, Name: "admin/user:cleanup"})
		if res.Path != "commands/admin/user_cleanup.go" {
			t.Fatalf("path = %q", res.Path)
		}
		if !strings.Contains(res.Next, `admin.UserCleanup{}`) || !strings.Contains(res.Next, `"example.com/demo/commands/admin"`) {
			t.Errorf("next = %q", res.Next)
		}
		if got := readFile(t, filepath.Join(dir, res.Path)); !strings.Contains(got, "package admin") {
			t.Errorf("command subpackage content:\n%s", got)
		}
	})
}

func TestMakeDatabaseMiddleware(t *testing.T) {
	t.Run("factory and seeder require prerequisites", func(t *testing.T) {
		dir := newMakeProject(t, "example.com/demo")
		if _, err := Make(MakeOptions{Dir: dir, Kind: MakeFactory, Name: "User", Now: makeNow}); err == nil || !strings.Contains(err.Error(), "internal/model/user.go") {
			t.Fatalf("factory without model error = %v", err)
		}
		if _, err := Make(MakeOptions{Dir: dir, Kind: MakeSeeder, Name: "User", Now: makeNow}); err == nil || !strings.Contains(err.Error(), "factories/user_factory.go") {
			t.Fatalf("seeder without factory error = %v", err)
		}
	})

	t.Run("factory then seeder", func(t *testing.T) {
		dir := newMakeProject(t, "example.com/demo")
		mustMake(t, MakeOptions{Dir: dir, Kind: MakeModel, Name: "User"})
		factory := mustMake(t, MakeOptions{Dir: dir, Kind: MakeFactory, Name: "User"})
		if factory.Path != "factories/user_factory.go" || factory.Next != "" {
			t.Fatalf("factory result = %+v", factory)
		}
		gotFactory := readFile(t, filepath.Join(dir, factory.Path))
		for _, want := range []string{
			"package factories",
			"type UserFactory struct{}",
			"func (UserFactory) Definition(f *database.Faker) model.User",
			"func NewUserFactory() *database.Factory[model.User]",
		} {
			if !strings.Contains(gotFactory, want) {
				t.Errorf("factory missing %q:\n%s", want, gotFactory)
			}
		}

		seeder := mustMake(t, MakeOptions{Dir: dir, Kind: MakeSeeder, Name: "User"})
		if seeder.Path != "seeders/user_seeder.go" {
			t.Fatalf("seeder path = %q", seeder.Path)
		}
		if !strings.Contains(seeder.Next, "seeders.All()") {
			t.Errorf("seeder next = %q", seeder.Next)
		}
		gotSeeder := readFile(t, filepath.Join(dir, seeder.Path))
		for _, want := range []string{
			"package seeders",
			"type UserSeeder struct{}",
			`func (UserSeeder) Name() string { return "users" }`,
			"factories.NewUserFactory().CreateMany(ctx, db, 10)",
		} {
			if !strings.Contains(gotSeeder, want) {
				t.Errorf("seeder missing %q:\n%s", want, gotSeeder)
			}
		}
	})

	t.Run("seeder strips suffix and subpackage imports are aliased", func(t *testing.T) {
		dir := newMakeProject(t, "example.com/demo")
		mustMake(t, MakeOptions{Dir: dir, Kind: MakeModel, Name: "admin/Role"})
		mustMake(t, MakeOptions{Dir: dir, Kind: MakeFactory, Name: "admin/Role"})
		seeder := mustMake(t, MakeOptions{Dir: dir, Kind: MakeSeeder, Name: "admin/RoleSeeder"})
		if seeder.Path != "seeders/admin/role_seeder.go" {
			t.Fatalf("path = %q", seeder.Path)
		}
		got := readFile(t, filepath.Join(dir, seeder.Path))
		if !strings.Contains(got, "package admin") ||
			!strings.Contains(got, `factories "example.com/demo/factories/admin"`) ||
			!strings.Contains(got, `return "roles"`) {
			t.Errorf("subpackage seeder:\n%s", got)
		}
	})

	t.Run("middleware", func(t *testing.T) {
		dir := newMakeProject(t, "example.com/demo")
		res := mustMake(t, MakeOptions{Dir: dir, Kind: MakeMiddleware, Name: "Auth"})
		if res.Path != "internal/middleware/auth.go" {
			t.Fatalf("path = %q", res.Path)
		}
		if !strings.Contains(res.Next, "web.WrapMiddleware(middleware.Auth)") {
			t.Errorf("next = %q", res.Next)
		}
		got := readFile(t, filepath.Join(dir, res.Path))
		if !strings.Contains(got, "package middleware") || !strings.Contains(got, "func Auth(c *web.Context)") || !strings.Contains(got, "c.Next()") {
			t.Errorf("middleware:\n%s", got)
		}
	})

	t.Run("middleware subpackage", func(t *testing.T) {
		dir := newMakeProject(t, "example.com/demo")
		res := mustMake(t, MakeOptions{Dir: dir, Kind: MakeMiddleware, Name: "admin/Auth"})
		if res.Path != "internal/middleware/admin/auth.go" {
			t.Fatalf("path = %q", res.Path)
		}
		if !strings.Contains(res.Next, "web.WrapMiddleware(admin.Auth)") {
			t.Errorf("next = %q", res.Next)
		}
		if got := readFile(t, filepath.Join(dir, res.Path)); !strings.Contains(got, "package admin") || !strings.Contains(got, "func Auth(c *web.Context)") {
			t.Errorf("subpackage middleware:\n%s", got)
		}
	})
}

func TestMakeNames(t *testing.T) {
	t.Run("invalid names and paths are rejected", func(t *testing.T) {
		dir := newMakeProject(t, "example.com/demo")
		cases := []struct {
			kind MakeKind
			name string
		}{
			{MakeModel, ""},
			{MakeModel, "1User"},
			{MakeModel, "user/test_test"},
			{MakeModel, "user_test"},
			{MakeModel, "../user"},
			{MakeModel, "admin/"},
			{MakeModel, "/user"},
			{MakeModel, "admin//user"},
			{MakeModel, "Admin/user"},
			{MakeModel, "func/User"},
			{MakeModel, "main/User"},
			{MakeCommand, "user:bad name"},
			{MakeCommand, ":"},
			{MakeKind("nope"), "User"},
		}
		for _, tc := range cases {
			if _, err := Make(MakeOptions{Dir: dir, Kind: tc.kind, Name: tc.name, Now: makeNow}); err == nil {
				t.Errorf("Make(%s %q) succeeded, want error", tc.kind, tc.name)
			}
		}
	})

	t.Run("missing go.mod is reported", func(t *testing.T) {
		dir := t.TempDir()
		if _, err := Make(MakeOptions{Dir: dir, Kind: MakeModel, Name: "User", Now: makeNow}); err == nil || !strings.Contains(err.Error(), "找不到 go.mod") {
			t.Fatalf("missing go.mod error = %v", err)
		}
	})

	t.Run("normalized names map to the same file", func(t *testing.T) {
		dir := newMakeProject(t, "example.com/demo")
		first := mustMake(t, MakeOptions{Dir: dir, Kind: MakeJob, Name: "UserProfile"})
		if first.Path != "jobs/user_profile.go" {
			t.Fatalf("path = %q", first.Path)
		}
		if _, err := Make(MakeOptions{Dir: dir, Kind: MakeJob, Name: "user_profile", Now: makeNow}); err == nil {
			t.Error("normalized duplicate should collide with existing file")
		}
	})

	t.Run("concurrent generation to different directories", func(t *testing.T) {
		const n = 4
		dirs := make([]string, n)
		for i := range dirs {
			dirs[i] = newMakeProject(t, "example.com/demo")
		}
		var wg sync.WaitGroup
		errs := make([]error, n)
		for i := range dirs {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				_, errs[i] = Make(MakeOptions{Dir: dirs[i], Kind: MakeModel, Name: "User", Now: makeNow})
			}(i)
		}
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Errorf("dir %d: %v", i, err)
			}
			if _, err := os.Stat(filepath.Join(dirs[i], "internal/model/user.go")); err != nil {
				t.Errorf("dir %d missing generated file: %v", i, err)
			}
		}
	})
}
