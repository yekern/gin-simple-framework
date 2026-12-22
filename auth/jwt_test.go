package auth

import (
	"context"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

type testAuthUser struct {
	ID       uint64
	Password string
}

func (u testAuthUser) AuthIdentifier() string { return strconv.FormatUint(u.ID, 10) }
func (u testAuthUser) AuthPassword() string   { return u.Password }

type testProvider struct {
	user *testAuthUser
	err  error
}

func (p testProvider) Find(context.Context, string) (*testAuthUser, error) {
	if p.err != nil {
		return nil, p.err
	}
	return p.user, nil
}

type validatingTestProvider struct {
	err error
}

func (p validatingTestProvider) Find(context.Context, string) (*testAuthUser, error) {
	return nil, nil
}

func (p validatingTestProvider) Validate() error { return p.err }

func TestValidate(t *testing.T) {
	secret := strings.Repeat("s", 32)

	t.Run("valid guard and defaults", func(t *testing.T) {
		guard := JWT[testAuthUser]{
			Secret:   secret,
			Provider: testProvider{},
		}
		if err := guard.Validate(); err != nil {
			t.Fatalf("Validate = %v", err)
		}
		if guard.Name != "" || guard.Issuer != "" || guard.TTL != 0 || guard.RefreshTTL != 0 {
			t.Fatalf("Validate mutated guard: %+v", guard)
		}

		guard = JWT[testAuthUser]{
			Name:     "  USER_1  ",
			Secret:   secret,
			Provider: testProvider{},
		}
		if err := guard.Validate(); err != nil {
			t.Fatalf("normalized guard Validate = %v", err)
		}
	})

	t.Run("secret length", func(t *testing.T) {
		short := strings.Repeat("s", 31)
		guard := JWT[testAuthUser]{Secret: short, Provider: testProvider{}}
		err := guard.Validate()
		if !errors.Is(err, ErrInvalidConfig) {
			t.Fatalf("Validate(short secret) = %v, want ErrInvalidConfig", err)
		}
		if strings.Contains(err.Error(), short) {
			t.Fatalf("error leaked secret: %v", err)
		}

		guard.Secret = secret
		if err := guard.Validate(); err != nil {
			t.Fatalf("Validate(32-byte secret) = %v", err)
		}
	})

	t.Run("invalid guard names", func(t *testing.T) {
		for _, name := range []string{"bad-name", "bad name", "üñî", "user!"} {
			guard := JWT[testAuthUser]{Name: name, Secret: secret, Provider: testProvider{}}
			err := guard.Validate()
			if !errors.Is(err, ErrInvalidConfig) {
				t.Fatalf("Validate(name=%q) = %v, want ErrInvalidConfig", name, err)
			}
			assertErrorContains(t, err, "guard name")
		}
	})

	t.Run("missing or typed-nil provider", func(t *testing.T) {
		guard := JWT[testAuthUser]{Secret: secret}
		if err := guard.Validate(); !errors.Is(err, ErrInvalidConfig) {
			t.Fatalf("Validate(nil provider) = %v, want ErrInvalidConfig", err)
		}

		var nilProvider *testProvider
		guard.Provider = nilProvider
		if err := guard.Validate(); !errors.Is(err, ErrInvalidConfig) {
			t.Fatalf("Validate(typed nil provider) = %v, want ErrInvalidConfig", err)
		}
	})

	t.Run("negative ttls", func(t *testing.T) {
		guard := JWT[testAuthUser]{
			Secret:     secret,
			Provider:   testProvider{},
			TTL:        -time.Second,
			RefreshTTL: -time.Minute,
		}
		err := guard.Validate()
		if !errors.Is(err, ErrInvalidConfig) {
			t.Fatalf("Validate(negative ttl) = %v, want ErrInvalidConfig", err)
		}
		assertErrorContains(t, err, "TTL", "RefreshTTL")
	})

	t.Run("provider Validate error is propagated", func(t *testing.T) {
		sentinel := errors.New("provider config invalid")
		guard := JWT[testAuthUser]{
			Secret:   secret,
			Provider: validatingTestProvider{err: sentinel},
		}
		if err := guard.Validate(); !errors.Is(err, sentinel) {
			t.Fatalf("Validate = %v, want provider error", err)
		}

		guard.Provider = GORMProvider[testAuthUser]{}
		if err := guard.Validate(); !errors.Is(err, ErrInvalidConfig) {
			t.Fatalf("Validate(GORMProvider nil DB) = %v, want ErrInvalidConfig", err)
		}
	})

	t.Run("aggregates all errors without mutating guard", func(t *testing.T) {
		shortSecret := "tiny-secret"
		guard := JWT[testAuthUser]{
			Name:       "Bad-Name",
			Secret:     shortSecret,
			Provider:   nil,
			TTL:        -time.Second,
			RefreshTTL: -time.Minute,
		}
		before := guard
		err := guard.Validate()
		if !errors.Is(err, ErrInvalidConfig) {
			t.Fatalf("Validate = %v, want ErrInvalidConfig", err)
		}
		assertErrorContains(t, err, "guard name", "secret", "Provider", "TTL", "RefreshTTL")
		if strings.Contains(err.Error(), shortSecret) {
			t.Fatalf("error leaked secret: %v", err)
		}
		if !reflect.DeepEqual(guard, before) {
			t.Fatalf("Validate mutated guard: got %+v, want %+v", guard, before)
		}
	})
}
