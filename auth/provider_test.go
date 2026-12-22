package auth

import (
	"context"
	"errors"
	"path/filepath"
	"strconv"
	"testing"

	sqlitedriver "github.com/glebarez/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

type providerTestUser struct {
	ID           uint64 `gorm:"primaryKey"`
	Email        string
	Username     string
	PasswordHash string
}

func (u providerTestUser) AuthIdentifier() string { return strconv.FormatUint(u.ID, 10) }
func (u providerTestUser) AuthPassword() string   { return u.PasswordHash }

type providerColumnUser struct {
	UserID    uint64 `gorm:"column:user_id;primaryKey"`
	LoginName string `gorm:"column:login_name"`
}

type staticAuthProvider struct {
	user *providerTestUser
	err  error
}

func (p staticAuthProvider) Find(context.Context, string) (*providerTestUser, error) {
	if p.err != nil {
		return nil, p.err
	}
	return p.user, nil
}

var (
	_ Provider[providerTestUser]      = GORMProvider[providerTestUser]{}
	_ LoginProvider[providerTestUser] = GORMProvider[providerTestUser]{}
	_ Provider[providerTestUser]      = staticAuthProvider{}
)

func openAuthSQLite(t *testing.T) *gorm.DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "auth.sqlite")
	db, err := gorm.Open(sqlitedriver.Open(path), &gorm.Config{
		DisableAutomaticPing: true,
		Logger:               gormlogger.Default.LogMode(gormlogger.Silent),
	})
	if err != nil {
		t.Fatalf("gorm.Open: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}

func TestProvider(t *testing.T) {
	ctx := context.Background()

	t.Run("custom provider implements Find", func(t *testing.T) {
		user := &providerTestUser{ID: 5, Email: "five@example.com"}
		provider := staticAuthProvider{user: user}
		got, err := provider.Find(ctx, "5")
		if err != nil || got != user {
			t.Fatalf("Find = (%v, %v), want user", got, err)
		}
		sentinel := errors.New("custom provider error")
		_, err = (staticAuthProvider{err: sentinel}).Find(ctx, "5")
		if !errors.Is(err, sentinel) {
			t.Fatalf("Find error = %v, want sentinel", err)
		}
	})

	t.Run("GORMProvider default columns", func(t *testing.T) {
		db := openAuthSQLite(t)
		if err := db.AutoMigrate(&providerTestUser{}, &providerColumnUser{}); err != nil {
			t.Fatalf("AutoMigrate: %v", err)
		}
		users := []providerTestUser{
			{ID: 1, Email: "a@example.com", Username: "alice"},
			{ID: 2, Email: "b@example.com", Username: "bob"},
		}
		if err := db.Create(&users).Error; err != nil {
			t.Fatalf("Create users: %v", err)
		}
		if err := db.Create(&providerColumnUser{UserID: 7, LoginName: "carol"}).Error; err != nil {
			t.Fatalf("Create column user: %v", err)
		}

		provider := GORMProvider[providerTestUser]{DB: db}
		if err := provider.Validate(); err != nil {
			t.Fatalf("Validate: %v", err)
		}
		user, err := provider.Find(ctx, "1")
		if err != nil || user.ID != 1 || user.Email != "a@example.com" {
			t.Fatalf("Find(1) = (%+v, %v)", user, err)
		}
		_, err = provider.Find(ctx, "999")
		if !errors.Is(err, ErrUserNotFound) {
			t.Fatalf("Find(999) = %v, want ErrUserNotFound", err)
		}
		_, err = provider.Find(ctx, "1 OR 1=1")
		if !errors.Is(err, ErrUserNotFound) {
			t.Fatalf("Find(injection) = %v, want ErrUserNotFound", err)
		}

		user, err = provider.FindByLogin(ctx, "a@example.com")
		if err != nil || user.ID != 1 {
			t.Fatalf("FindByLogin = (%+v, %v)", user, err)
		}
		_, err = provider.FindByLogin(ctx, "missing@example.com")
		if !errors.Is(err, ErrUserNotFound) {
			t.Fatalf("FindByLogin missing = %v, want ErrUserNotFound", err)
		}
		_, err = provider.FindByLogin(ctx, "' OR '1'='1")
		if !errors.Is(err, ErrUserNotFound) {
			t.Fatalf("FindByLogin injection = %v, want ErrUserNotFound", err)
		}

		columnProvider := GORMProvider[providerColumnUser]{
			DB:          db,
			IDColumn:    "user_id",
			LoginColumn: "login_name",
		}
		if err := columnProvider.Validate(); err != nil {
			t.Fatalf("column Validate: %v", err)
		}
		columnUser, err := columnProvider.Find(ctx, "7")
		if err != nil || columnUser.UserID != 7 || columnUser.LoginName != "carol" {
			t.Fatalf("column Find = (%+v, %v)", columnUser, err)
		}
		columnUser, err = columnProvider.FindByLogin(ctx, "carol")
		if err != nil || columnUser.UserID != 7 {
			t.Fatalf("column FindByLogin = (%+v, %v)", columnUser, err)
		}
	})

	t.Run("invalid config returns ErrInvalidConfig", func(t *testing.T) {
		db := openAuthSQLite(t)
		cases := []struct {
			name     string
			provider GORMProvider[providerTestUser]
			check    func(GORMProvider[providerTestUser]) error
		}{
			{
				name:     "nil db validate",
				provider: GORMProvider[providerTestUser]{},
				check:    func(p GORMProvider[providerTestUser]) error { return p.Validate() },
			},
			{
				name:     "nil db find",
				provider: GORMProvider[providerTestUser]{},
				check:    func(p GORMProvider[providerTestUser]) error { _, err := p.Find(ctx, "1"); return err },
			},
			{
				name:     "nil db find by login",
				provider: GORMProvider[providerTestUser]{},
				check: func(p GORMProvider[providerTestUser]) error {
					_, err := p.FindByLogin(ctx, "a@example.com")
					return err
				},
			},
			{
				name:     "bad id column validate",
				provider: GORMProvider[providerTestUser]{DB: db, IDColumn: "bad-id"},
				check:    func(p GORMProvider[providerTestUser]) error { return p.Validate() },
			},
			{
				name:     "bad id column find",
				provider: GORMProvider[providerTestUser]{DB: db, IDColumn: "bad-id"},
				check:    func(p GORMProvider[providerTestUser]) error { _, err := p.Find(ctx, "1"); return err },
			},
			{
				name:     "bad login column validate",
				provider: GORMProvider[providerTestUser]{DB: db, LoginColumn: "1email"},
				check:    func(p GORMProvider[providerTestUser]) error { return p.Validate() },
			},
			{
				name:     "bad login column find by login",
				provider: GORMProvider[providerTestUser]{DB: db, LoginColumn: "1email"},
				check: func(p GORMProvider[providerTestUser]) error {
					_, err := p.FindByLogin(ctx, "a@example.com")
					return err
				},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if err := tc.check(tc.provider); !errors.Is(err, ErrInvalidConfig) {
					t.Fatalf("error = %v, want ErrInvalidConfig", err)
				}
			})
		}
	})

	t.Run("database errors are returned", func(t *testing.T) {
		db := openAuthSQLite(t) // table does not exist
		provider := GORMProvider[providerTestUser]{DB: db}
		if err := provider.Validate(); err != nil {
			t.Fatalf("Validate: %v", err)
		}
		if _, err := provider.Find(ctx, "1"); err == nil || errors.Is(err, ErrUserNotFound) {
			t.Fatalf("Find error = %v, want database error", err)
		}
		if _, err := provider.FindByLogin(ctx, "a@example.com"); err == nil || errors.Is(err, ErrUserNotFound) {
			t.Fatalf("FindByLogin error = %v, want database error", err)
		}
	})
}
