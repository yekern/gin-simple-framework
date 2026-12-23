package csrf

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/http"
)

const (
	tokenContextKey = "csrf.token"
	tokenBytes      = 32
)

var randomRead = rand.Read

func generateToken() (string, error) {
	var b [tokenBytes]byte
	if _, err := randomRead(b[:]); err != nil {
		return "", fmt.Errorf("csrf: generate token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b[:]), nil
}

func isSafeMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodTrace:
		return true
	default:
		return false
	}
}

// isToken reports whether s is non-empty and made only of HTTP token
// characters (RFC 7230), which covers cookie names and header field names.
func isToken(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
			continue
		}
		switch c {
		case '!', '#', '$', '%', '&', '\'', '*', '+', '-', '.', '^', '_', '`', '|', '~':
			continue
		default:
			return false
		}
	}
	return true
}
