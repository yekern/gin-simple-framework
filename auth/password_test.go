package auth

import (
	"errors"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

type passwordUser struct {
	Hash string
}

func (u passwordUser) AuthPassword() string { return u.Hash }

func TestPassword(t *testing.T) {
	hash, err := HashPassword("secret")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if hash == "secret" || !strings.HasPrefix(hash, "$2") {
		t.Fatalf("hash = %q, want bcrypt hash", hash)
	}
	if strings.Contains(hash, "secret") {
		t.Fatalf("hash contains plaintext: %q", hash)
	}
	if cost, err := bcrypt.Cost([]byte(hash)); err != nil || cost != bcrypt.DefaultCost {
		t.Fatalf("bcrypt cost = %d, err=%v, want %d", cost, err, bcrypt.DefaultCost)
	}
	other, err := HashPassword("secret")
	if err != nil {
		t.Fatalf("second HashPassword: %v", err)
	}
	if other == hash {
		t.Fatal("two hashes for the same password should use distinct salts")
	}

	if err := CheckPassword(passwordUser{Hash: hash}, "secret"); err != nil {
		t.Fatalf("CheckPassword matching = %v", err)
	}
	if err := CheckPassword(passwordUser{Hash: hash}, "wrong"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("CheckPassword wrong = %v, want ErrInvalidCredentials", err)
	}
	if err := CheckPassword(passwordUser{}, "secret"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("CheckPassword empty hash = %v, want ErrInvalidCredentials", err)
	}
	if err := CheckPassword(nil, "secret"); err == nil {
		t.Fatal("CheckPassword nil user succeeded")
	} else if !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("CheckPassword nil user = %v, want ErrInvalidCredentials", err)
	}

	var nilUser *passwordUser
	if err := CheckPassword(nilUser, "secret"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("CheckPassword typed nil user = %v, want ErrInvalidCredentials", err)
	}

	long := strings.Repeat("a", 73)
	if _, err := HashPassword(long); err == nil {
		t.Fatal("HashPassword accepted a password longer than 72 bytes")
	}
	if _, err := HashPassword(strings.Repeat("a", 72)); err != nil {
		t.Fatalf("HashPassword(72 bytes) = %v", err)
	}
}
