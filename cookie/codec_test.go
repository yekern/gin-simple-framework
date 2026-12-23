package cookie

import (
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yekern/gin-simple-framework/web"
)

const (
	testKey1 = "0123456789abcdef0123456789abcdef"
	testKey2 = "fedcba9876543210fedcba9876543210"
)

func mustJar(t *testing.T, keys ...string) *Jar {
	t.Helper()
	cfg := DefaultConfig()
	cfg.Keys = keys
	jar, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return jar
}

func contextWithCookie(t *testing.T, name, value string) *web.Context {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(&http.Cookie{Name: name, Value: value})
	return newTestContext(httptest.NewRecorder(), req)
}

func tamperSignedToken(t *testing.T, token string) string {
	t.Helper()
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("unexpected signed token %q", token)
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || len(payload) == 0 {
		t.Fatalf("decode payload %q: %v", token, err)
	}
	payload[0] ^= 0xff
	parts[1] = base64.RawURLEncoding.EncodeToString(payload)
	return strings.Join(parts, ".")
}

func encryptedRaw(t *testing.T, token string) []byte {
	t.Helper()
	if !strings.HasPrefix(token, "v1.") {
		t.Fatalf("missing v1 prefix: %q", token)
	}
	raw, err := base64.RawURLEncoding.DecodeString(token[3:])
	if err != nil {
		t.Fatalf("decode encrypted token: %v", err)
	}
	return raw
}

func encryptedToken(raw []byte) string {
	return "v1." + base64.RawURLEncoding.EncodeToString(raw)
}

func TestSigned(t *testing.T) {
	fixed := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	jar := mustJar(t, testKey1)

	t.Run("round trip and attributes", func(t *testing.T) {
		withFixedNow(t, fixed)
		ck, err := jar.Signed("uid", "用户-42", 2*time.Hour)
		if err != nil {
			t.Fatalf("Signed: %v", err)
		}
		if ck.Name != "uid" || !strings.HasPrefix(ck.Value, "v1.") || strings.Count(ck.Value, ".") != 2 {
			t.Fatalf("unexpected cookie: %+v", ck)
		}
		if ck.Path != "/" || !ck.HttpOnly || ck.SameSite != http.SameSiteLaxMode {
			t.Fatalf("defaults not inherited: %+v", ck)
		}
		if ck.MaxAge != 7200 || !ck.Expires.Equal(fixed.Add(2*time.Hour)) {
			t.Fatalf("MaxAge=%d Expires=%v", ck.MaxAge, ck.Expires)
		}

		c := contextWithCookie(t, "uid", ck.Value)
		got, err := jar.GetSigned(c, "uid")
		if err != nil {
			t.Fatalf("GetSigned: %v", err)
		}
		if got != "用户-42" {
			t.Fatalf("got %q", got)
		}
	})

	t.Run("session cookie has no server expiry", func(t *testing.T) {
		withFixedNow(t, fixed)
		ck, err := jar.Signed("uid", "42", 0)
		if err != nil {
			t.Fatalf("Signed: %v", err)
		}
		if ck.MaxAge != 0 || !ck.Expires.IsZero() {
			t.Fatalf("session cookie should have no expiry: %+v", ck)
		}

		withFixedNow(t, fixed.Add(10*365*24*time.Hour))
		c := contextWithCookie(t, "uid", ck.Value)
		if got, err := jar.GetSigned(c, "uid"); err != nil || got != "42" {
			t.Fatalf("GetSigned = %q, %v", got, err)
		}
	})

	t.Run("server expiry", func(t *testing.T) {
		withFixedNow(t, fixed)
		ck, err := jar.Signed("uid", "42", 10*time.Minute)
		if err != nil {
			t.Fatalf("Signed: %v", err)
		}
		c := contextWithCookie(t, "uid", ck.Value)

		withFixedNow(t, fixed.Add(10*time.Minute-time.Nanosecond))
		if _, err := jar.GetSigned(c, "uid"); err != nil {
			t.Fatalf("before expiry: %v", err)
		}

		withFixedNow(t, fixed.Add(10*time.Minute))
		if _, err := jar.GetSigned(c, "uid"); !errors.Is(err, ErrExpired) {
			t.Fatalf("at expiry: got %v, want ErrExpired", err)
		}
	})

	t.Run("tampering and malformed tokens", func(t *testing.T) {
		withFixedNow(t, fixed)
		ck, err := jar.Signed("uid", "42", time.Hour)
		if err != nil {
			t.Fatalf("Signed: %v", err)
		}

		bad := []string{
			"",
			"garbage",
			"v1",
			"v1.",
			"v1..",
			"v1.a.b",
			"v1.!!!!.AAAA",
			"v1." + strings.TrimPrefix(ck.Value, "v1.") + ".extra",
			"v2." + strings.TrimPrefix(ck.Value, "v1."),
			tamperSignedToken(t, ck.Value),
		}
		for _, token := range bad {
			c := contextWithCookie(t, "uid", token)
			if _, err := jar.GetSigned(c, "uid"); !errors.Is(err, ErrInvalid) {
				t.Fatalf("token %q: got %v, want ErrInvalid", token, err)
			}
		}

		// Flipping the MAC also fails.
		parts := strings.Split(ck.Value, ".")
		sig, err := base64.RawURLEncoding.DecodeString(parts[2])
		if err != nil {
			t.Fatalf("decode sig: %v", err)
		}
		sig[0] ^= 0xff
		parts[2] = base64.RawURLEncoding.EncodeToString(sig)
		c := contextWithCookie(t, "uid", strings.Join(parts, "."))
		if _, err := jar.GetSigned(c, "uid"); !errors.Is(err, ErrInvalid) {
			t.Fatalf("tampered MAC: got %v, want ErrInvalid", err)
		}
	})

	t.Run("bound to cookie name", func(t *testing.T) {
		withFixedNow(t, fixed)
		ck, err := jar.Signed("uid", "42", time.Hour)
		if err != nil {
			t.Fatalf("Signed: %v", err)
		}
		c := contextWithCookie(t, "other", ck.Value)
		if _, err := jar.GetSigned(c, "other"); !errors.Is(err, ErrInvalid) {
			t.Fatalf("got %v, want ErrInvalid", err)
		}
	})

	t.Run("wrong key", func(t *testing.T) {
		withFixedNow(t, fixed)
		ck, err := jar.Signed("uid", "42", time.Hour)
		if err != nil {
			t.Fatalf("Signed: %v", err)
		}
		other := mustJar(t, testKey2)
		c := contextWithCookie(t, "uid", ck.Value)
		if _, err := other.GetSigned(c, "uid"); !errors.Is(err, ErrInvalid) {
			t.Fatalf("got %v, want ErrInvalid", err)
		}
	})

	t.Run("key rotation", func(t *testing.T) {
		withFixedNow(t, fixed)
		oldJar := mustJar(t, testKey2)
		oldCK, err := oldJar.Signed("uid", "old", time.Hour)
		if err != nil {
			t.Fatalf("Signed: %v", err)
		}

		rotated := mustJar(t, testKey1, testKey2)
		c := contextWithCookie(t, "uid", oldCK.Value)
		if got, err := rotated.GetSigned(c, "uid"); err != nil || got != "old" {
			t.Fatalf("old key verify = %q, %v", got, err)
		}

		newOnly := mustJar(t, testKey1)
		if _, err := newOnly.GetSigned(c, "uid"); !errors.Is(err, ErrInvalid) {
			t.Fatalf("new key only: got %v, want ErrInvalid", err)
		}

		newCK, err := rotated.Signed("uid", "new", time.Hour)
		if err != nil {
			t.Fatalf("Signed: %v", err)
		}
		newCtx := contextWithCookie(t, "uid", newCK.Value)
		if got, err := newOnly.GetSigned(newCtx, "uid"); err != nil || got != "new" {
			t.Fatalf("current key signs = %q, %v", got, err)
		}
		if _, err := oldJar.GetSigned(newCtx, "uid"); !errors.Is(err, ErrInvalid) {
			t.Fatalf("old jar reading new token: got %v, want ErrInvalid", err)
		}
	})

	t.Run("missing key", func(t *testing.T) {
		noKeys := mustJar(t)
		if _, err := noKeys.Signed("uid", "42", time.Hour); !errors.Is(err, ErrKeyMissing) {
			t.Fatalf("Signed: got %v, want ErrKeyMissing", err)
		}
		missing := contextWithCookie(t, "absent", "x")
		if _, err := noKeys.GetSigned(missing, "uid"); !errors.Is(err, http.ErrNoCookie) {
			t.Fatalf("missing cookie: got %v, want http.ErrNoCookie", err)
		}
		present := contextWithCookie(t, "uid", "whatever")
		if _, err := noKeys.GetSigned(present, "uid"); !errors.Is(err, ErrKeyMissing) {
			t.Fatalf("present cookie: got %v, want ErrKeyMissing", err)
		}
	})
}

func TestEncrypted(t *testing.T) {
	fixed := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	jar := mustJar(t, testKey1)

	t.Run("round trip and attributes", func(t *testing.T) {
		withFixedNow(t, fixed)
		values := []string{
			"plain-token",
			"用户-42",
			"a.b.c:d=e|f,g",
			"",
			strings.Repeat("x", 128),
		}
		for _, value := range values {
			ck, err := jar.Encrypted("refresh", value, 2*time.Hour)
			if err != nil {
				t.Fatalf("Encrypted(%q): %v", value, err)
			}
			if ck.Name != "refresh" || !strings.HasPrefix(ck.Value, "v1.") ||
				strings.Count(ck.Value, ".") != 1 {
				t.Fatalf("unexpected token for %q: %q", value, ck.Value)
			}
			if value != "" && strings.Contains(ck.Value, value) {
				t.Fatalf("token contains plaintext %q", value)
			}
			if ck.Path != "/" || !ck.HttpOnly || ck.SameSite != http.SameSiteLaxMode {
				t.Fatalf("defaults not inherited: %+v", ck)
			}
			if ck.MaxAge != 7200 || !ck.Expires.Equal(fixed.Add(2*time.Hour)) {
				t.Fatalf("MaxAge=%d Expires=%v", ck.MaxAge, ck.Expires)
			}

			c := contextWithCookie(t, "refresh", ck.Value)
			got, err := jar.GetEncrypted(c, "refresh")
			if err != nil {
				t.Fatalf("GetEncrypted(%q): %v", value, err)
			}
			if got != value {
				t.Fatalf("got %q, want %q", got, value)
			}
		}
	})

	t.Run("random nonce produces distinct tokens", func(t *testing.T) {
		withFixedNow(t, fixed)
		a, err := jar.Encrypted("refresh", "same-value", time.Hour)
		if err != nil {
			t.Fatalf("Encrypted: %v", err)
		}
		b, err := jar.Encrypted("refresh", "same-value", time.Hour)
		if err != nil {
			t.Fatalf("Encrypted: %v", err)
		}
		if a.Value == b.Value {
			t.Fatal("two encryptions should use different nonces")
		}
		for _, ck := range []*http.Cookie{a, b} {
			c := contextWithCookie(t, "refresh", ck.Value)
			if got, err := jar.GetEncrypted(c, "refresh"); err != nil || got != "same-value" {
				t.Fatalf("GetEncrypted = %q, %v", got, err)
			}
		}
	})

	t.Run("session cookie has no server expiry", func(t *testing.T) {
		withFixedNow(t, fixed)
		ck, err := jar.Encrypted("refresh", "token", 0)
		if err != nil {
			t.Fatalf("Encrypted: %v", err)
		}
		if ck.MaxAge != 0 || !ck.Expires.IsZero() {
			t.Fatalf("session cookie should have no expiry: %+v", ck)
		}
		withFixedNow(t, fixed.Add(10*365*24*time.Hour))
		c := contextWithCookie(t, "refresh", ck.Value)
		if got, err := jar.GetEncrypted(c, "refresh"); err != nil || got != "token" {
			t.Fatalf("GetEncrypted = %q, %v", got, err)
		}
	})

	t.Run("server expiry", func(t *testing.T) {
		withFixedNow(t, fixed)
		ck, err := jar.Encrypted("refresh", "token", 5*time.Minute)
		if err != nil {
			t.Fatalf("Encrypted: %v", err)
		}
		c := contextWithCookie(t, "refresh", ck.Value)

		withFixedNow(t, fixed.Add(5*time.Minute-time.Nanosecond))
		if _, err := jar.GetEncrypted(c, "refresh"); err != nil {
			t.Fatalf("before expiry: %v", err)
		}
		withFixedNow(t, fixed.Add(5*time.Minute))
		if _, err := jar.GetEncrypted(c, "refresh"); !errors.Is(err, ErrExpired) {
			t.Fatalf("at expiry: got %v, want ErrExpired", err)
		}
	})

	t.Run("tampering", func(t *testing.T) {
		withFixedNow(t, fixed)
		ck, err := jar.Encrypted("refresh", "secret-token", time.Hour)
		if err != nil {
			t.Fatalf("Encrypted: %v", err)
		}
		raw := encryptedRaw(t, ck.Value)

		tampered := make([]byte, len(raw))
		copy(tampered, raw)
		tampered[0] ^= 0xff // nonce
		cases := map[string][]byte{
			"nonce":      tampered,
			"ciphertext": append(append([]byte(nil), raw[:len(raw)-1]...), raw[len(raw)-1]^0xff),
			"truncated":  raw[:len(raw)-1],
			"nonce only": raw[:nonceSize],
			"too short":  raw[:5],
		}
		for name, bytes := range cases {
			c := contextWithCookie(t, "refresh", encryptedToken(bytes))
			if _, err := jar.GetEncrypted(c, "refresh"); !errors.Is(err, ErrInvalid) {
				t.Fatalf("%s: got %v, want ErrInvalid", name, err)
			}
		}
	})

	t.Run("malformed tokens", func(t *testing.T) {
		withFixedNow(t, fixed)
		ck, err := jar.Encrypted("refresh", "token", time.Hour)
		if err != nil {
			t.Fatalf("Encrypted: %v", err)
		}
		rawPart := strings.TrimPrefix(ck.Value, "v1.")
		bad := []string{
			"",
			"garbage",
			"v1",
			"v1.",
			"v1.!!!!",
			"v2." + rawPart,
			ck.Value + ".extra",
		}
		for _, token := range bad {
			c := contextWithCookie(t, "refresh", token)
			if _, err := jar.GetEncrypted(c, "refresh"); !errors.Is(err, ErrInvalid) {
				t.Fatalf("token %q: got %v, want ErrInvalid", token, err)
			}
		}
	})

	t.Run("bound to cookie name", func(t *testing.T) {
		withFixedNow(t, fixed)
		ck, err := jar.Encrypted("refresh", "token", time.Hour)
		if err != nil {
			t.Fatalf("Encrypted: %v", err)
		}
		c := contextWithCookie(t, "other", ck.Value)
		if _, err := jar.GetEncrypted(c, "other"); !errors.Is(err, ErrInvalid) {
			t.Fatalf("got %v, want ErrInvalid", err)
		}
	})

	t.Run("wrong key", func(t *testing.T) {
		withFixedNow(t, fixed)
		ck, err := jar.Encrypted("refresh", "token", time.Hour)
		if err != nil {
			t.Fatalf("Encrypted: %v", err)
		}
		other := mustJar(t, testKey2)
		c := contextWithCookie(t, "refresh", ck.Value)
		if _, err := other.GetEncrypted(c, "refresh"); !errors.Is(err, ErrInvalid) {
			t.Fatalf("got %v, want ErrInvalid", err)
		}
	})

	t.Run("key rotation", func(t *testing.T) {
		withFixedNow(t, fixed)
		oldJar := mustJar(t, testKey2)
		oldCK, err := oldJar.Encrypted("refresh", "old", time.Hour)
		if err != nil {
			t.Fatalf("Encrypted: %v", err)
		}

		rotated := mustJar(t, testKey1, testKey2)
		c := contextWithCookie(t, "refresh", oldCK.Value)
		if got, err := rotated.GetEncrypted(c, "refresh"); err != nil || got != "old" {
			t.Fatalf("old key decrypt = %q, %v", got, err)
		}

		newOnly := mustJar(t, testKey1)
		if _, err := newOnly.GetEncrypted(c, "refresh"); !errors.Is(err, ErrInvalid) {
			t.Fatalf("new key only: got %v, want ErrInvalid", err)
		}

		newCK, err := rotated.Encrypted("refresh", "new", time.Hour)
		if err != nil {
			t.Fatalf("Encrypted: %v", err)
		}
		newCtx := contextWithCookie(t, "refresh", newCK.Value)
		if got, err := newOnly.GetEncrypted(newCtx, "refresh"); err != nil || got != "new" {
			t.Fatalf("current key encrypts = %q, %v", got, err)
		}
		if _, err := oldJar.GetEncrypted(newCtx, "refresh"); !errors.Is(err, ErrInvalid) {
			t.Fatalf("old jar reading new token: got %v, want ErrInvalid", err)
		}
	})

	t.Run("missing key", func(t *testing.T) {
		noKeys := mustJar(t)
		if _, err := noKeys.Encrypted("refresh", "token", time.Hour); !errors.Is(err, ErrKeyMissing) {
			t.Fatalf("Encrypted: got %v, want ErrKeyMissing", err)
		}
		missing := contextWithCookie(t, "absent", "x")
		if _, err := noKeys.GetEncrypted(missing, "refresh"); !errors.Is(err, http.ErrNoCookie) {
			t.Fatalf("missing cookie: got %v, want http.ErrNoCookie", err)
		}
		present := contextWithCookie(t, "refresh", "whatever")
		if _, err := noKeys.GetEncrypted(present, "refresh"); !errors.Is(err, ErrKeyMissing) {
			t.Fatalf("present cookie: got %v, want ErrKeyMissing", err)
		}
	})

	t.Run("signed and encrypted tokens are not interchangeable", func(t *testing.T) {
		withFixedNow(t, fixed)
		signedCK, err := jar.Signed("value", "token", time.Hour)
		if err != nil {
			t.Fatalf("Signed: %v", err)
		}
		encryptedCK, err := jar.Encrypted("value", "token", time.Hour)
		if err != nil {
			t.Fatalf("Encrypted: %v", err)
		}

		c := contextWithCookie(t, "value", signedCK.Value)
		if _, err := jar.GetEncrypted(c, "value"); !errors.Is(err, ErrInvalid) {
			t.Fatalf("signed as encrypted: got %v, want ErrInvalid", err)
		}
		c = contextWithCookie(t, "value", encryptedCK.Value)
		if _, err := jar.GetSigned(c, "value"); !errors.Is(err, ErrInvalid) {
			t.Fatalf("encrypted as signed: got %v, want ErrInvalid", err)
		}
	})
}

func TestErrors(t *testing.T) {
	fixed := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	plaintext := "super-secret-plaintext"
	jar := mustJar(t, testKey1)

	t.Run("missing cookie", func(t *testing.T) {
		c := contextWithCookie(t, "absent", "x")
		for name, fn := range map[string]func() error{
			"plain": func() error {
				_, err := jar.Get(c, "missing")
				return err
			},
			"signed": func() error {
				_, err := jar.GetSigned(c, "missing")
				return err
			},
			"encrypted": func() error {
				_, err := jar.GetEncrypted(c, "missing")
				return err
			},
		} {
			err := fn()
			if !errors.Is(err, http.ErrNoCookie) {
				t.Fatalf("%s: got %v, want http.ErrNoCookie", name, err)
			}
			if strings.Contains(err.Error(), plaintext) || strings.Contains(err.Error(), testKey1) {
				t.Fatalf("%s: error leaks secret: %v", name, err)
			}
		}
	})

	t.Run("key missing", func(t *testing.T) {
		noKeys := mustJar(t)
		signedErr := func() error {
			_, err := noKeys.Signed("uid", plaintext, time.Hour)
			return err
		}()
		encryptedErr := func() error {
			_, err := noKeys.Encrypted("refresh", plaintext, time.Hour)
			return err
		}()
		present := contextWithCookie(t, "uid", plaintext)
		getSignedErr := func() error {
			_, err := noKeys.GetSigned(present, "uid")
			return err
		}()
		getEncryptedErr := func() error {
			_, err := noKeys.GetEncrypted(present, "uid")
			return err
		}()
		for name, err := range map[string]error{
			"signed":        signedErr,
			"encrypted":     encryptedErr,
			"get signed":    getSignedErr,
			"get encrypted": getEncryptedErr,
		} {
			if !errors.Is(err, ErrKeyMissing) {
				t.Fatalf("%s: got %v, want ErrKeyMissing", name, err)
			}
			if strings.Contains(err.Error(), plaintext) || strings.Contains(err.Error(), testKey1) {
				t.Fatalf("%s: error leaks secret: %v", name, err)
			}
		}
	})

	t.Run("expired", func(t *testing.T) {
		withFixedNow(t, fixed)
		signedCK, err := jar.Signed("uid", plaintext, time.Minute)
		if err != nil {
			t.Fatalf("Signed: %v", err)
		}
		encryptedCK, err := jar.Encrypted("refresh", plaintext, time.Minute)
		if err != nil {
			t.Fatalf("Encrypted: %v", err)
		}
		withFixedNow(t, fixed.Add(2*time.Minute))

		signedCtx := contextWithCookie(t, "uid", signedCK.Value)
		signedErr := func() error {
			_, err := jar.GetSigned(signedCtx, "uid")
			return err
		}()
		encryptedCtx := contextWithCookie(t, "refresh", encryptedCK.Value)
		encryptedErr := func() error {
			_, err := jar.GetEncrypted(encryptedCtx, "refresh")
			return err
		}()
		for name, err := range map[string]error{"signed": signedErr, "encrypted": encryptedErr} {
			if !errors.Is(err, ErrExpired) {
				t.Fatalf("%s: got %v, want ErrExpired", name, err)
			}
			if strings.Contains(err.Error(), plaintext) || strings.Contains(err.Error(), testKey1) {
				t.Fatalf("%s: error leaks secret: %v", name, err)
			}
		}
	})

	t.Run("invalid", func(t *testing.T) {
		withFixedNow(t, fixed)
		signedCK, err := jar.Signed("uid", plaintext, time.Hour)
		if err != nil {
			t.Fatalf("Signed: %v", err)
		}
		encryptedCK, err := jar.Encrypted("refresh", plaintext, time.Hour)
		if err != nil {
			t.Fatalf("Encrypted: %v", err)
		}

		tamperedSigned := tamperSignedToken(t, signedCK.Value)
		signedCtx := contextWithCookie(t, "uid", tamperedSigned)
		signedErr := func() error {
			_, err := jar.GetSigned(signedCtx, "uid")
			return err
		}()
		raw := encryptedRaw(t, encryptedCK.Value)
		raw[len(raw)-1] ^= 0xff
		encryptedCtx := contextWithCookie(t, "refresh", encryptedToken(raw))
		encryptedErr := func() error {
			_, err := jar.GetEncrypted(encryptedCtx, "refresh")
			return err
		}()
		for name, err := range map[string]error{"signed": signedErr, "encrypted": encryptedErr} {
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("%s: got %v, want ErrInvalid", name, err)
			}
			if strings.Contains(err.Error(), plaintext) || strings.Contains(err.Error(), testKey1) {
				t.Fatalf("%s: error leaks secret: %v", name, err)
			}
		}
	})
}
