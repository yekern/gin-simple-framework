package auth

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"regexp"

	"gorm.io/gorm"
)

const (
	defaultIDColumn    = "id"
	defaultLoginColumn = "email"
)

var providerColumnPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// Authenticatable is any user type that can be authenticated by a guard.
type Authenticatable interface {
	AuthIdentifier() string
}

// Provider loads a user by its AuthIdentifier string.
type Provider[U any] interface {
	Find(ctx context.Context, id string) (*U, error)
}

// LoginProvider optionally looks up a user by a login identifier such as an
// email address or username.
type LoginProvider[U any] interface {
	FindByLogin(ctx context.Context, login string) (*U, error)
}

// GORMProvider implements Provider and LoginProvider with GORM queries.
// Empty IDColumn and LoginColumn default to "id" and "email".
type GORMProvider[U any] struct {
	DB          *gorm.DB
	IDColumn    string
	LoginColumn string
}

func (p GORMProvider[U]) Validate() error {
	return p.validate()
}

func (p GORMProvider[U]) validate() error {
	var errs []error
	if p.DB == nil {
		errs = append(errs, fmt.Errorf("%w: DB must not be nil", ErrInvalidConfig))
	}
	idColumn := p.IDColumn
	if idColumn == "" {
		idColumn = defaultIDColumn
	}
	if !providerColumnPattern.MatchString(idColumn) {
		errs = append(errs, fmt.Errorf("%w: invalid IDColumn %q", ErrInvalidConfig, p.IDColumn))
	}
	loginColumn := p.LoginColumn
	if loginColumn == "" {
		loginColumn = defaultLoginColumn
	}
	if !providerColumnPattern.MatchString(loginColumn) {
		errs = append(errs, fmt.Errorf("%w: invalid LoginColumn %q", ErrInvalidConfig, p.LoginColumn))
	}
	return errors.Join(errs...)
}

func (p GORMProvider[U]) Find(ctx context.Context, id string) (*U, error) {
	if err := p.validate(); err != nil {
		return nil, err
	}
	idColumn := p.IDColumn
	if idColumn == "" {
		idColumn = defaultIDColumn
	}
	var user U
	if err := p.DB.WithContext(ctx).Where(idColumn+" = ?", id).First(&user).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrUserNotFound
		}
		return nil, fmt.Errorf("auth: find user: %w", err)
	}
	return &user, nil
}

func (p GORMProvider[U]) FindByLogin(ctx context.Context, login string) (*U, error) {
	if err := p.validate(); err != nil {
		return nil, err
	}
	loginColumn := p.LoginColumn
	if loginColumn == "" {
		loginColumn = defaultLoginColumn
	}
	var user U
	if err := p.DB.WithContext(ctx).Where(loginColumn+" = ?", login).First(&user).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrUserNotFound
		}
		return nil, fmt.Errorf("auth: find user by login: %w", err)
	}
	return &user, nil
}

func isNilValue(value any) bool {
	if value == nil {
		return true
	}
	rv := reflect.ValueOf(value)
	switch rv.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return rv.IsNil()
	default:
		return false
	}
}
