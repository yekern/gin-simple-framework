// Package auth provides an opt-in JWT guard, user providers, password
// helpers, and refresh-token storage.
package auth

import "errors"

var (
	ErrUnauthenticated     = errors.New("auth: unauthenticated")
	ErrTokenExpired        = errors.New("auth: token expired")
	ErrTokenInvalid        = errors.New("auth: invalid token")
	ErrUserNotFound        = errors.New("auth: user not found")
	ErrInvalidCredentials  = errors.New("auth: invalid credentials")
	ErrInvalidConfig       = errors.New("auth: invalid config")
	ErrRefreshDisabled     = errors.New("auth: refresh token disabled")
	ErrInvalidRefreshToken = errors.New("auth: invalid refresh token")
)
