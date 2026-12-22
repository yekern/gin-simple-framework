package auth

import "golang.org/x/crypto/bcrypt"

// HasPassword is implemented by users whose password hash can be verified.
type HasPassword interface {
	AuthPassword() string
}

// HashPassword hashes plain with bcrypt at the default cost.
func HashPassword(plain string) (string, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(plain), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	return string(hash), nil
}

// CheckPassword verifies plain against user's bcrypt hash. Missing users,
// empty hashes, and mismatches all return ErrInvalidCredentials.
func CheckPassword(user HasPassword, plain string) error {
	if isNilValue(user) {
		return ErrInvalidCredentials
	}
	hash := user.AuthPassword()
	if hash == "" {
		return ErrInvalidCredentials
	}
	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(plain)); err != nil {
		return ErrInvalidCredentials
	}
	return nil
}
