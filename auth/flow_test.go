package auth

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	jwtv5 "github.com/golang-jwt/jwt/v5"

	"github.com/yekern/gin-simple-framework/routing"
	"github.com/yekern/gin-simple-framework/web"
)

const (
	flowTestSecret  = "0123456789abcdef0123456789abcdef"
	flowOtherSecret = "fedcba9876543210fedcba9876543210"
)

type flowUser struct {
	ID           uint64
	Email        string
	PasswordHash string
}

func (u flowUser) AuthIdentifier() string { return strconv.FormatUint(u.ID, 10) }
func (u flowUser) AuthPassword() string   { return u.PasswordHash }

type flowAdmin struct {
	ID       uint64
	Username string
}

func (a flowAdmin) AuthIdentifier() string { return strconv.FormatUint(a.ID, 10) }

type stringIDUser struct {
	ID string
}

func (u stringIDUser) AuthIdentifier() string { return u.ID }

type flowProvider[U any] struct {
	mu    sync.RWMutex
	users map[string]*U
	err   error
}

func newFlowProvider[U any]() *flowProvider[U] {
	return &flowProvider[U]{users: make(map[string]*U)}
}

func (p *flowProvider[U]) Find(_ context.Context, id string) (*U, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.err != nil {
		return nil, p.err
	}
	user, ok := p.users[id]
	if !ok {
		return nil, ErrUserNotFound
	}
	return user, nil
}

func (p *flowProvider[U]) put(id string, user *U) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.users[id] = user
}

func (p *flowProvider[U]) remove(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.users, id)
}

func (p *flowProvider[U]) setErr(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.err = err
}

func flowClock(t time.Time) func() time.Time {
	return func() time.Time { return t }
}

func newFlowGuard[U Authenticatable](name, secret string, provider Provider[U], store RefreshStore, now time.Time) JWT[U] {
	return JWT[U]{
		Name:         name,
		Secret:       secret,
		Issuer:       "test-issuer",
		TTL:          30 * time.Minute,
		RefreshTTL:   24 * time.Hour,
		Provider:     provider,
		RefreshStore: store,
		Now:          flowClock(now),
	}
}

func flowClaims(now time.Time) jwtv5.MapClaims {
	return jwtv5.MapClaims{
		"sub":   "42",
		"guard": "user",
		"iss":   "test-issuer",
		"iat":   now.Unix(),
		"exp":   now.Add(30 * time.Minute).Unix(),
	}
}

func signFlowToken(t *testing.T, method jwtv5.SigningMethod, key any, claims jwtv5.MapClaims) string {
	t.Helper()
	signed, err := jwtv5.NewWithClaims(method, claims).SignedString(key)
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}
	return signed
}

func decodeJWTPart(t *testing.T, part string) []byte {
	t.Helper()
	decoded, err := base64.RawURLEncoding.DecodeString(part)
	if err != nil {
		t.Fatalf("decode JWT part: %v", err)
	}
	return decoded
}

type stubRefreshStore struct {
	mu         sync.Mutex
	puts       int
	consumes   int
	deletes    int
	putErr     error
	consumeErr error
	deleteErr  error
	record     RefreshRecord
	consumeOK  bool
}

func (s *stubRefreshStore) Put(context.Context, string, string, RefreshRecord, time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.puts++
	return s.putErr
}

func (s *stubRefreshStore) Consume(context.Context, string, string) (RefreshRecord, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.consumes++
	if s.consumeErr != nil {
		return RefreshRecord{}, false, s.consumeErr
	}
	return s.record, s.consumeOK, nil
}

func (s *stubRefreshStore) Delete(context.Context, string, string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deletes++
	return s.deleteErr
}

func TestJWT(t *testing.T) {
	now := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	ctx := context.Background()

	t.Run("issue and parse round trip with claims", func(t *testing.T) {
		provider := newFlowProvider[flowUser]()
		user := &flowUser{ID: 42, Email: "u@example.com"}
		provider.put("42", user)
		guard := newFlowGuard("user", flowTestSecret, provider, nil, now)

		token, err := guard.Issue(ctx, user)
		if err != nil {
			t.Fatalf("Issue: %v", err)
		}
		parts := strings.Split(token, ".")
		if len(parts) != 3 {
			t.Fatalf("token parts = %d, want 3", len(parts))
		}
		var header map[string]any
		if err := json.Unmarshal(decodeJWTPart(t, parts[0]), &header); err != nil {
			t.Fatalf("decode header: %v", err)
		}
		if header["alg"] != "HS256" || header["typ"] != "JWT" {
			t.Fatalf("header = %v, want alg=HS256 typ=JWT", header)
		}
		var claims map[string]any
		if err := json.Unmarshal(decodeJWTPart(t, parts[1]), &claims); err != nil {
			t.Fatalf("decode claims: %v", err)
		}
		if claims["sub"] != "42" || claims["guard"] != "user" || claims["iss"] != "test-issuer" {
			t.Fatalf("claims = %v", claims)
		}
		if claims["iat"] != float64(now.Unix()) || claims["exp"] != float64(now.Add(30*time.Minute).Unix()) {
			t.Fatalf("iat/exp claims = %v/%v", claims["iat"], claims["exp"])
		}
		if _, ok := claims["nbf"]; ok {
			t.Fatalf("token unexpectedly has nbf: %v", claims)
		}

		got, err := guard.Parse(ctx, token)
		if err != nil || got != user {
			t.Fatalf("Parse = (%v, %v), want user", got, err)
		}

		if _, err := guard.Issue(ctx, nil); err == nil {
			t.Fatal("Issue(nil user) succeeded")
		}
		emptyGuard := newFlowGuard("string", flowTestSecret, newFlowProvider[stringIDUser](), nil, now)
		if _, err := emptyGuard.Issue(ctx, &stringIDUser{}); err == nil {
			t.Fatal("Issue(empty identifier) succeeded")
		}
	})

	t.Run("parse rejects invalid tokens", func(t *testing.T) {
		provider := newFlowProvider[flowUser]()
		user := &flowUser{ID: 42}
		provider.put("42", user)
		guard := newFlowGuard("user", flowTestSecret, provider, nil, now)
		validToken := signFlowToken(t, jwtv5.SigningMethodHS256, []byte(flowTestSecret), flowClaims(now))

		header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
		payload := base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"42","guard":"user","iss":"test-issuer","exp":` + strconv.FormatInt(now.Add(time.Hour).Unix(), 10) + `}`))
		sig := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
		rs256Token := header + "." + payload + "." + sig

		cases := []struct {
			name  string
			token string
		}{
			{"empty token", ""},
			{"malformed token", "not-a-jwt"},
			{"wrong secret", signFlowToken(t, jwtv5.SigningMethodHS256, []byte(flowOtherSecret), flowClaims(now))},
			{"alg none", signFlowToken(t, jwtv5.SigningMethodNone, jwtv5.UnsafeAllowNoneSignatureType, flowClaims(now))},
			{"alg rs256", rs256Token},
			{"issuer mismatch", signFlowToken(t, jwtv5.SigningMethodHS256, []byte(flowTestSecret), jwtv5.MapClaims{
				"sub": "42", "guard": "user", "iss": "other-issuer", "exp": now.Add(time.Hour).Unix(),
			})},
			{"guard mismatch", signFlowToken(t, jwtv5.SigningMethodHS256, []byte(flowTestSecret), jwtv5.MapClaims{
				"sub": "42", "guard": "admin", "iss": "test-issuer", "exp": now.Add(time.Hour).Unix(),
			})},
			{"guard wrong type", signFlowToken(t, jwtv5.SigningMethodHS256, []byte(flowTestSecret), jwtv5.MapClaims{
				"sub": "42", "guard": 7, "iss": "test-issuer", "exp": now.Add(time.Hour).Unix(),
			})},
			{"empty sub", signFlowToken(t, jwtv5.SigningMethodHS256, []byte(flowTestSecret), jwtv5.MapClaims{
				"sub": "", "guard": "user", "iss": "test-issuer", "exp": now.Add(time.Hour).Unix(),
			})},
			{"missing exp", signFlowToken(t, jwtv5.SigningMethodHS256, []byte(flowTestSecret), jwtv5.MapClaims{
				"sub": "42", "guard": "user", "iss": "test-issuer",
			})},
			{"non-numeric exp", signFlowToken(t, jwtv5.SigningMethodHS256, []byte(flowTestSecret), jwtv5.MapClaims{
				"sub": "42", "guard": "user", "iss": "test-issuer", "exp": "tomorrow",
			})},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, err := guard.Parse(ctx, tc.token)
				if !errors.Is(err, ErrTokenInvalid) {
					t.Fatalf("Parse(%q) = %v, want ErrTokenInvalid", tc.name, err)
				}
			})
		}

		expiredGuard := guard
		expiredGuard.Now = flowClock(now.Add(31 * time.Minute))
		if _, err := expiredGuard.Parse(ctx, validToken); !errors.Is(err, ErrTokenExpired) {
			t.Fatalf("Parse(expired) = %v, want ErrTokenExpired", err)
		} else if !errors.Is(err, jwtv5.ErrTokenExpired) {
			t.Fatalf("Parse(expired) = %v, want jwt expired too", err)
		}

		nbfClaims := flowClaims(now)
		nbfClaims["nbf"] = now.Add(time.Hour).Unix()
		nbfToken := signFlowToken(t, jwtv5.SigningMethodHS256, []byte(flowTestSecret), nbfClaims)
		if _, err := guard.Parse(ctx, nbfToken); err != nil {
			t.Fatalf("Parse(nbf future) = %v, want nbf ignored", err)
		}

		provider.remove("42")
		if _, err := guard.Parse(ctx, validToken); !errors.Is(err, ErrUserNotFound) {
			t.Fatalf("Parse(removed user) = %v, want ErrUserNotFound", err)
		}
		provider.put("42", user)
		providerErr := errors.New("provider down")
		provider.setErr(providerErr)
		if _, err := guard.Parse(ctx, validToken); !errors.Is(err, providerErr) {
			t.Fatalf("Parse(provider error) = %v, want provider error", err)
		}
		provider.setErr(nil)
	})

	t.Run("issue and parse validate guard config", func(t *testing.T) {
		provider := newFlowProvider[flowUser]()
		provider.put("42", &flowUser{ID: 42})
		guard := newFlowGuard("user", "short", provider, nil, now)
		if _, err := guard.Issue(ctx, &flowUser{ID: 42}); !errors.Is(err, ErrInvalidConfig) {
			t.Fatalf("Issue invalid guard = %v, want ErrInvalidConfig", err)
		}
		if _, err := guard.Parse(ctx, "any"); !errors.Is(err, ErrInvalidConfig) {
			t.Fatalf("Parse invalid guard = %v, want ErrInvalidConfig", err)
		}
	})

	t.Run("concurrent issue and parse", func(t *testing.T) {
		provider := newFlowProvider[flowUser]()
		user := &flowUser{ID: 42}
		provider.put("42", user)
		guard := newFlowGuard("user", flowTestSecret, provider, nil, now)

		var wg sync.WaitGroup
		errCh := make(chan error, 64)
		for range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for range 5 {
					token, err := guard.Issue(ctx, user)
					if err != nil {
						errCh <- err
						return
					}
					got, err := guard.Parse(ctx, token)
					if err != nil {
						errCh <- err
						return
					}
					if got != user {
						errCh <- errors.New("parsed wrong user")
						return
					}
				}
			}()
		}
		wg.Wait()
		close(errCh)
		for err := range errCh {
			t.Fatalf("concurrent error: %v", err)
		}
	})
}

func TestMultiGuard(t *testing.T) {
	now := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	ctx := context.Background()

	t.Run("shared secret still isolates guard claim", func(t *testing.T) {
		userProvider := newFlowProvider[flowUser]()
		user := &flowUser{ID: 1}
		userProvider.put("1", user)
		adminProvider := newFlowProvider[flowAdmin]()
		admin := &flowAdmin{ID: 2, Username: "root"}
		adminProvider.put("2", admin)

		userGuard := newFlowGuard("user", flowTestSecret, userProvider, nil, now)
		adminGuard := newFlowGuard("admin", flowTestSecret, adminProvider, nil, now)

		userToken, err := userGuard.Issue(ctx, user)
		if err != nil {
			t.Fatalf("Issue user: %v", err)
		}
		adminToken, err := adminGuard.Issue(ctx, admin)
		if err != nil {
			t.Fatalf("Issue admin: %v", err)
		}
		if _, err := adminGuard.Parse(ctx, userToken); !errors.Is(err, ErrTokenInvalid) {
			t.Fatalf("admin Parse(user token) = %v, want ErrTokenInvalid", err)
		}
		if _, err := userGuard.Parse(ctx, adminToken); !errors.Is(err, ErrTokenInvalid) {
			t.Fatalf("user Parse(admin token) = %v, want ErrTokenInvalid", err)
		}
		if got, err := userGuard.Parse(ctx, userToken); err != nil || got != user {
			t.Fatalf("user Parse own token = (%v, %v)", got, err)
		}
		if got, err := adminGuard.Parse(ctx, adminToken); err != nil || got != admin {
			t.Fatalf("admin Parse own token = (%v, %v)", got, err)
		}
	})

	t.Run("independent secret ttl issuer and refresh store", func(t *testing.T) {
		userProvider := newFlowProvider[flowUser]()
		user := &flowUser{ID: 1}
		userProvider.put("1", user)
		adminProvider := newFlowProvider[flowAdmin]()
		admin := &flowAdmin{ID: 2}
		adminProvider.put("2", admin)
		store := NewMemoryRefreshStore()

		userGuard := newFlowGuard("user", flowTestSecret, userProvider, store, now)
		userGuard.TTL = 10 * time.Minute
		userGuard.RefreshTTL = time.Hour
		userGuard.Issuer = "user-issuer"
		adminGuard := newFlowGuard("admin", flowOtherSecret, adminProvider, store, now)
		adminGuard.TTL = 2 * time.Hour
		adminGuard.RefreshTTL = 48 * time.Hour
		adminGuard.Issuer = "admin-issuer"

		userPair, err := userGuard.IssuePair(ctx, user)
		if err != nil {
			t.Fatalf("user IssuePair: %v", err)
		}
		adminPair, err := adminGuard.IssuePair(ctx, admin)
		if err != nil {
			t.Fatalf("admin IssuePair: %v", err)
		}
		if userPair.ExpiresIn != int((10*time.Minute).Seconds()) || userPair.RefreshExpiresIn != int(time.Hour.Seconds()) {
			t.Fatalf("user TTL fields = %+v", userPair)
		}
		if adminPair.ExpiresIn != int((2*time.Hour).Seconds()) || adminPair.RefreshExpiresIn != int((48*time.Hour).Seconds()) {
			t.Fatalf("admin TTL fields = %+v", adminPair)
		}
		if _, err := adminGuard.Parse(ctx, userPair.AccessToken); !errors.Is(err, ErrTokenInvalid) {
			t.Fatalf("admin Parse user token = %v", err)
		}
		if _, err := userGuard.Parse(ctx, userPair.AccessToken); err != nil {
			t.Fatalf("user Parse own token = %v", err)
		}

		if _, err := adminGuard.Refresh(ctx, userPair.RefreshToken); !errors.Is(err, ErrInvalidRefreshToken) {
			t.Fatalf("admin Refresh(user token) = %v, want ErrInvalidRefreshToken", err)
		}
		if _, err := userGuard.Refresh(ctx, adminPair.RefreshToken); !errors.Is(err, ErrInvalidRefreshToken) {
			t.Fatalf("user Refresh(admin token) = %v, want ErrInvalidRefreshToken", err)
		}
		if _, err := userGuard.Refresh(ctx, userPair.RefreshToken); err != nil {
			t.Fatalf("user Refresh own token = %v", err)
		}
		if _, err := adminGuard.Refresh(ctx, adminPair.RefreshToken); err != nil {
			t.Fatalf("admin Refresh own token = %v", err)
		}
	})

	t.Run("same user type multiple guards use UserFrom", func(t *testing.T) {
		userProvider := newFlowProvider[flowUser]()
		user := &flowUser{ID: 1}
		userProvider.put("1", user)
		adminProvider := newFlowProvider[flowUser]()
		adminUser := &flowUser{ID: 2}
		adminProvider.put("2", adminUser)
		store := NewMemoryRefreshStore()

		userGuard := newFlowGuard("user", flowTestSecret, userProvider, store, now)
		userGuard.Extract = func(c *web.Context) string { return c.GetHeader("X-User-Token") }
		adminGuard := newFlowGuard("admin", flowTestSecret, adminProvider, store, now)
		adminGuard.Extract = func(c *web.Context) string { return c.GetHeader("X-Admin-Token") }
		userToken, err := userGuard.Issue(ctx, user)
		if err != nil {
			t.Fatalf("Issue user: %v", err)
		}
		adminToken, err := adminGuard.Issue(ctx, adminUser)
		if err != nil {
			t.Fatalf("Issue admin: %v", err)
		}

		engine := newAuthTestEngine(t)
		var byType, fromUser, fromAdmin *flowUser
		var guardName any
		var userID uint64
		group := engine.Group("/both", web.WrapMiddleware(userGuard.Middleware()), web.WrapMiddleware(adminGuard.Middleware()))
		group.GET("/who", func(c *web.Context) (any, error) {
			byType = User[flowUser](c)
			fromUser = UserFrom[flowUser](c, "user")
			fromAdmin = UserFrom[flowUser](c, "admin")
			guardName, _ = c.Get("auth_guard")
			userID = c.UserID()
			return map[string]any{"ok": true}, nil
		})
		if err := engine.Build(); err != nil {
			t.Fatalf("Build: %v", err)
		}
		req := httptest.NewRequest(http.MethodGet, "/both/who", nil)
		req.Header.Set("X-User-Token", userToken)
		req.Header.Set("X-Admin-Token", adminToken)
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		var env authEnvelope
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode response %q: %v", rec.Body.String(), err)
		}
		if rec.Code != http.StatusOK || env.Code != 0 {
			t.Fatalf("response = %d %q", rec.Code, rec.Body.String())
		}
		if byType != adminUser { // later admin middleware overwrites same-type key
			t.Fatalf("User[flowUser] = %+v, want later admin user %+v", byType, adminUser)
		}
		if fromUser != user || fromAdmin != adminUser {
			t.Fatalf("UserFrom user=%+v admin=%+v", fromUser, fromAdmin)
		}
		if guardName != "admin" || userID != 2 {
			t.Fatalf("auth_guard=%v user_id=%d, want admin/2", guardName, userID)
		}
	})
}

func TestRefresh(t *testing.T) {
	now := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	ctx := context.Background()

	newProviderUser := func() (*flowProvider[flowUser], *flowUser) {
		provider := newFlowProvider[flowUser]()
		user := &flowUser{ID: 1001, Email: "u@example.com"}
		provider.put("1001", user)
		return provider, user
	}

	t.Run("nil store disables refresh but not issue", func(t *testing.T) {
		provider, user := newProviderUser()
		guard := newFlowGuard("user", flowTestSecret, provider, nil, now)
		token, err := guard.Issue(ctx, user)
		if err != nil {
			t.Fatalf("Issue: %v", err)
		}
		if _, err := guard.Parse(ctx, token); err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if _, err := guard.IssuePair(ctx, user); !errors.Is(err, ErrRefreshDisabled) {
			t.Fatalf("IssuePair = %v, want ErrRefreshDisabled", err)
		}
		if _, err := guard.Refresh(ctx, "token"); !errors.Is(err, ErrRefreshDisabled) {
			t.Fatalf("Refresh = %v, want ErrRefreshDisabled", err)
		}
		if err := guard.Revoke(ctx, "token"); err != nil {
			t.Fatalf("Revoke with nil store = %v, want nil", err)
		}

		store := NewMemoryRefreshStore()
		guarded := newFlowGuard("user", flowTestSecret, provider, store, now)
		if _, err := guarded.IssuePair(ctx, nil); err == nil {
			t.Fatal("IssuePair(nil user) succeeded")
		}
		emptyGuard := newFlowGuard("string", flowTestSecret, newFlowProvider[stringIDUser](), store, now)
		if _, err := emptyGuard.IssuePair(ctx, &stringIDUser{}); err == nil {
			t.Fatal("IssuePair(empty identifier) succeeded")
		}
	})

	t.Run("issuePair fields and stored hash", func(t *testing.T) {
		provider, user := newProviderUser()
		store := NewMemoryRefreshStore()
		guard := newFlowGuard("user", flowTestSecret, provider, store, now)
		guard.TTL = 15 * time.Minute
		guard.RefreshTTL = 48 * time.Hour

		pair, err := guard.IssuePair(ctx, user)
		if err != nil {
			t.Fatalf("IssuePair: %v", err)
		}
		if pair.TokenType != "Bearer" || pair.AccessToken == "" || pair.RefreshToken == "" {
			t.Fatalf("pair = %+v", pair)
		}
		if pair.ExpiresIn != int((15*time.Minute).Seconds()) || pair.RefreshExpiresIn != int((48*time.Hour).Seconds()) {
			t.Fatalf("TTL fields = %+v", pair)
		}
		decoded, err := base64.RawURLEncoding.DecodeString(pair.RefreshToken)
		if err != nil || len(decoded) != 32 || len(pair.RefreshToken) != 43 {
			t.Fatalf("refresh token len=%d decoded=%d err=%v, want 32 bytes / 43 chars", len(pair.RefreshToken), len(decoded), err)
		}
		if got, err := guard.Parse(ctx, pair.AccessToken); err != nil || got != user {
			t.Fatalf("Parse access = (%v, %v)", got, err)
		}

		sum := sha256.Sum256([]byte(pair.RefreshToken))
		wantHash := hex.EncodeToString(sum[:])
		mem, ok := store.(*memoryRefreshStore)
		if !ok {
			t.Fatal("expected memory store")
		}
		mem.mu.Lock()
		defer mem.mu.Unlock()
		if len(mem.entries) != 1 {
			t.Fatalf("stored entries = %d, want 1", len(mem.entries))
		}
		for key, entry := range mem.entries {
			if key.guard != "user" || key.hash != wantHash {
				t.Fatalf("stored key = %+v, want user/%s", key, wantHash)
			}
			if entry.record.UserID != "1001" {
				t.Fatalf("stored record = %+v", entry.record)
			}
			if key.hash == pair.RefreshToken || entry.record.UserID == pair.RefreshToken {
				t.Fatal("raw refresh token was stored")
			}
		}
	})

	t.Run("refresh rotates and keeps old access valid", func(t *testing.T) {
		provider, user := newProviderUser()
		store := NewMemoryRefreshStore()
		guard := newFlowGuard("user", flowTestSecret, provider, store, now)

		first, err := guard.IssuePair(ctx, user)
		if err != nil {
			t.Fatalf("IssuePair: %v", err)
		}
		second, err := guard.Refresh(ctx, first.RefreshToken)
		if err != nil {
			t.Fatalf("Refresh: %v", err)
		}
		if second.RefreshToken == first.RefreshToken || second.RefreshToken == "" || second.AccessToken == "" {
			t.Fatalf("rotated pair = %+v", second)
		}
		if got, err := guard.Parse(ctx, first.AccessToken); err != nil || got != user {
			t.Fatalf("old access token = (%v, %v), want still valid", got, err)
		}
		if _, err := guard.Refresh(ctx, first.RefreshToken); !errors.Is(err, ErrInvalidRefreshToken) {
			t.Fatalf("reuse old refresh = %v, want ErrInvalidRefreshToken", err)
		}
		third, err := guard.Refresh(ctx, second.RefreshToken)
		if err != nil || third.RefreshToken == "" {
			t.Fatalf("refresh rotated token = (%+v, %v)", third, err)
		}
	})

	t.Run("default ttl values", func(t *testing.T) {
		provider, user := newProviderUser()
		guard := newFlowGuard("user", flowTestSecret, provider, NewMemoryRefreshStore(), now)
		guard.TTL = 0
		guard.RefreshTTL = 0
		pair, err := guard.IssuePair(ctx, user)
		if err != nil {
			t.Fatalf("IssuePair: %v", err)
		}
		if pair.ExpiresIn != int((2*time.Hour).Seconds()) ||
			pair.RefreshExpiresIn != int((168*time.Hour).Seconds()) {
			t.Fatalf("default TTL fields = %+v", pair)
		}
	})

	t.Run("sliding refresh ttl in redis store", func(t *testing.T) {
		client, mr := openAuthRedisClient(t, "")
		store := NewRedisRefreshStore(client)
		provider, user := newProviderUser()
		guard := newFlowGuard("user", flowTestSecret, provider, store, now)
		guard.RefreshTTL = 24 * time.Hour

		first, err := guard.IssuePair(ctx, user)
		if err != nil {
			t.Fatalf("IssuePair: %v", err)
		}
		oldKey := "auth:refresh:user:" + hashRefreshToken(first.RefreshToken)
		mr.FastForward(12 * time.Hour)
		second, err := guard.Refresh(ctx, first.RefreshToken)
		if err != nil {
			t.Fatalf("Refresh after half TTL: %v", err)
		}
		if mr.Exists(oldKey) {
			t.Fatalf("old refresh key %q still exists", oldKey)
		}
		newKey := "auth:refresh:user:" + hashRefreshToken(second.RefreshToken)
		if ttl := mr.TTL(newKey); ttl < 23*time.Hour || ttl > 24*time.Hour {
			t.Fatalf("new refresh TTL = %s, want about 24h", ttl)
		}
	})

	t.Run("concurrent refresh succeeds once", func(t *testing.T) {
		provider, user := newProviderUser()
		guard := newFlowGuard("user", flowTestSecret, provider, NewMemoryRefreshStore(), now)
		pair, err := guard.IssuePair(ctx, user)
		if err != nil {
			t.Fatalf("IssuePair: %v", err)
		}

		var successes atomic.Int32
		var wg sync.WaitGroup
		errCh := make(chan error, 8)
		for range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				got, err := guard.Refresh(ctx, pair.RefreshToken)
				if err == nil {
					if got.AccessToken == "" || got.RefreshToken == "" {
						errCh <- errors.New("empty rotated pair")
						return
					}
					successes.Add(1)
					return
				}
				if !errors.Is(err, ErrInvalidRefreshToken) {
					errCh <- err
				}
			}()
		}
		wg.Wait()
		close(errCh)
		for err := range errCh {
			t.Fatalf("concurrent Refresh error: %v", err)
		}
		if successes.Load() != 1 {
			t.Fatalf("successes = %d, want 1", successes.Load())
		}
	})

	t.Run("removed user fails refresh with both errors", func(t *testing.T) {
		provider, user := newProviderUser()
		guard := newFlowGuard("user", flowTestSecret, provider, NewMemoryRefreshStore(), now)
		pair, err := guard.IssuePair(ctx, user)
		if err != nil {
			t.Fatalf("IssuePair: %v", err)
		}
		provider.remove("1001")
		_, err = guard.Refresh(ctx, pair.RefreshToken)
		if !errors.Is(err, ErrInvalidRefreshToken) || !errors.Is(err, ErrUserNotFound) {
			t.Fatalf("Refresh removed user = %v, want both errors", err)
		}
		if _, err := guard.Refresh(ctx, pair.RefreshToken); !errors.Is(err, ErrInvalidRefreshToken) {
			t.Fatalf("second Refresh removed user = %v, want ErrInvalidRefreshToken", err)
		}
	})

	t.Run("invalid token formats", func(t *testing.T) {
		provider, _ := newProviderUser()
		store := &stubRefreshStore{consumeOK: true}
		guard := newFlowGuard("user", flowTestSecret, provider, store, now)
		for _, token := range []string{"", "not a token", "abc"} {
			if _, err := guard.Refresh(ctx, token); !errors.Is(err, ErrInvalidRefreshToken) {
				t.Fatalf("Refresh(%q) = %v, want ErrInvalidRefreshToken", token, err)
			}
		}
		if store.consumes != 0 {
			t.Fatalf("Consume called %d times for invalid formats, want 0", store.consumes)
		}
	})

	t.Run("store and provider errors fail closed", func(t *testing.T) {
		provider, user := newProviderUser()
		validToken, err := newRefreshToken()
		if err != nil {
			t.Fatalf("newRefreshToken: %v", err)
		}

		putErr := errors.New("put failed")
		store := &stubRefreshStore{putErr: putErr}
		guard := newFlowGuard("user", flowTestSecret, provider, store, now)
		pair, err := guard.IssuePair(ctx, user)
		if !errors.Is(err, putErr) {
			t.Fatalf("IssuePair Put error = %v, want put error", err)
		}
		if pair != (TokenPair{}) {
			t.Fatalf("IssuePair returned token on Put error: %+v", pair)
		}

		consumeErr := errors.New("consume failed")
		store = &stubRefreshStore{consumeErr: consumeErr}
		guard = newFlowGuard("user", flowTestSecret, provider, store, now)
		if _, err := guard.Refresh(ctx, validToken); !errors.Is(err, consumeErr) {
			t.Fatalf("Refresh Consume error = %v, want consume error", err)
		}

		providerErr := errors.New("provider failed")
		store = &stubRefreshStore{consumeOK: true, record: RefreshRecord{UserID: "1001"}}
		guard = newFlowGuard("user", flowTestSecret, provider, store, now)
		provider.setErr(providerErr)
		if _, err := guard.Refresh(ctx, validToken); !errors.Is(err, providerErr) {
			t.Fatalf("Refresh provider error = %v, want provider error", err)
		}
		provider.setErr(nil)

		store = &stubRefreshStore{consumeOK: true, record: RefreshRecord{UserID: "1001"}, putErr: putErr}
		guard = newFlowGuard("user", flowTestSecret, provider, store, now)
		if _, err := guard.Refresh(ctx, validToken); !errors.Is(err, putErr) {
			t.Fatalf("Refresh Put error = %v, want put error", err)
		}
	})
}

func TestRevoke(t *testing.T) {
	now := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	ctx := context.Background()

	provider := newFlowProvider[flowUser]()
	user := &flowUser{ID: 1001}
	provider.put("1001", user)
	store := NewMemoryRefreshStore()
	guard := newFlowGuard("user", flowTestSecret, provider, store, now)

	first, err := guard.IssuePair(ctx, user)
	if err != nil {
		t.Fatalf("IssuePair first: %v", err)
	}
	second, err := guard.IssuePair(ctx, user)
	if err != nil {
		t.Fatalf("IssuePair second: %v", err)
	}
	if err := guard.Revoke(ctx, first.RefreshToken); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if _, err := guard.Refresh(ctx, first.RefreshToken); !errors.Is(err, ErrInvalidRefreshToken) {
		t.Fatalf("Refresh revoked token = %v, want ErrInvalidRefreshToken", err)
	}
	if got, err := guard.Parse(ctx, first.AccessToken); err != nil || got != user {
		t.Fatalf("access token after Revoke = (%v, %v), want still valid", got, err)
	}
	if _, err := guard.Refresh(ctx, second.RefreshToken); err != nil {
		t.Fatalf("Refresh other device token = %v, want success", err)
	}

	missingToken, err := newRefreshToken()
	if err != nil {
		t.Fatalf("newRefreshToken: %v", err)
	}
	for _, token := range []string{"", "garbage", missingToken} {
		if err := guard.Revoke(ctx, token); err != nil {
			t.Fatalf("Revoke(%q) = %v, want nil", token, err)
		}
	}

	shortGuard := newFlowGuard("user", flowTestSecret, provider, NewMemoryRefreshStore(), now)
	shortGuard.RefreshTTL = 5 * time.Millisecond
	expiring, err := shortGuard.IssuePair(ctx, user)
	if err != nil {
		t.Fatalf("IssuePair expiring: %v", err)
	}
	time.Sleep(15 * time.Millisecond)
	if err := shortGuard.Revoke(ctx, expiring.RefreshToken); err != nil {
		t.Fatalf("Revoke expired token = %v, want nil", err)
	}

	deleteErr := errors.New("delete failed")
	failing := &stubRefreshStore{deleteErr: deleteErr}
	failingGuard := newFlowGuard("user", flowTestSecret, provider, failing, now)
	if err := failingGuard.Revoke(ctx, "token"); !errors.Is(err, deleteErr) {
		t.Fatalf("Revoke Delete error = %v, want delete error", err)
	}
}

type authEnvelope struct {
	Code int             `json:"code"`
	Msg  string          `json:"msg"`
	Data json.RawMessage `json:"data"`
}

func newAuthTestEngine(t *testing.T) *routing.Engine {
	t.Helper()
	oldLogger := slog.Default()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	t.Cleanup(func() { slog.SetDefault(oldLogger) })
	gin.SetMode(gin.TestMode)
	engine, err := routing.New(web.Config{Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatalf("routing.New: %v", err)
	}
	return engine
}

func serveAuthRequest(t *testing.T, engine *routing.Engine, target string, headers map[string]string) (*httptest.ResponseRecorder, authEnvelope) {
	t.Helper()
	if err := engine.Build(); err != nil {
		t.Fatalf("Build: %v", err)
	}
	req := httptest.NewRequest(http.MethodGet, target, nil)
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	var env authEnvelope
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode envelope %q: %v", rec.Body.String(), err)
		}
	}
	return rec, env
}

func TestMiddleware(t *testing.T) {
	now := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	ctx := context.Background()

	t.Run("rejects missing malformed invalid and expired tokens", func(t *testing.T) {
		provider := newFlowProvider[flowUser]()
		user := &flowUser{ID: 1001}
		provider.put("1001", user)
		guard := newFlowGuard("user", flowTestSecret, provider, nil, now)

		engine := newAuthTestEngine(t)
		ran := false
		afterRan := false
		group := engine.Group("/protected",
			web.WrapMiddleware(guard.Middleware()),
			gin.HandlerFunc(func(*gin.Context) { afterRan = true }),
		)
		group.GET("/me", func(c *web.Context) (any, error) {
			ran = true
			return map[string]any{"ok": true}, nil
		})

		wrongSecretGuard := guard
		wrongSecretGuard.Secret = flowOtherSecret
		wrongToken, err := wrongSecretGuard.Issue(ctx, user)
		if err != nil {
			t.Fatalf("Issue wrong secret: %v", err)
		}
		oldGuard := guard
		oldGuard.Now = flowClock(now.Add(-time.Hour))
		expiredToken, err := oldGuard.Issue(ctx, user)
		if err != nil {
			t.Fatalf("Issue expired: %v", err)
		}

		cases := []struct {
			name    string
			headers map[string]string
		}{
			{"missing header", nil},
			{"wrong scheme", map[string]string{"Authorization": "Basic abc"}},
			{"missing token", map[string]string{"Authorization": "Bearer"}},
			{"blank token", map[string]string{"Authorization": "Bearer   "}},
			{"extra fields", map[string]string{"Authorization": "Bearer one two"}},
			{"malformed token", map[string]string{"Authorization": "Bearer not-a-jwt"}},
			{"wrong signature", map[string]string{"Authorization": "Bearer " + wrongToken}},
			{"expired token", map[string]string{"Authorization": "Bearer " + expiredToken}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				ran, afterRan = false, false
				rec, env := serveAuthRequest(t, engine, "/protected/me", tc.headers)
				if rec.Code != http.StatusOK {
					t.Fatalf("HTTP status = %d, want 200", rec.Code)
				}
				if env.Code != CodeUnauthenticated || env.Msg != "未登录或登录已过期" || string(env.Data) != "null" {
					t.Fatalf("envelope = %+v", env)
				}
				if ran {
					t.Fatal("handler ran for rejected request")
				}
				if afterRan {
					t.Fatal("middleware after guard ran despite Abort")
				}
			})
		}

		validToken, err := guard.Issue(ctx, user)
		if err != nil {
			t.Fatalf("Issue valid: %v", err)
		}
		provider.remove("1001")
		rec, env := serveAuthRequest(t, engine, "/protected/me", map[string]string{"Authorization": "Bearer " + validToken})
		if rec.Code != http.StatusOK || env.Code != CodeUnauthenticated || env.Msg != "未登录或登录已过期" {
			t.Fatalf("missing user envelope = %d %+v", rec.Code, env)
		}
	})

	t.Run("valid token populates context and calls next", func(t *testing.T) {
		provider := newFlowProvider[flowUser]()
		user := &flowUser{ID: 1001, Email: "u@example.com"}
		provider.put("1001", user)
		guard := newFlowGuard("user", flowTestSecret, provider, nil, now)
		token, err := guard.Issue(ctx, user)
		if err != nil {
			t.Fatalf("Issue: %v", err)
		}

		engine := newAuthTestEngine(t)
		var (
			ran         bool
			afterRan    bool
			gotUser     *flowUser
			gotFrom     *flowUser
			gotWrong    *flowUser
			gotOtherTyp *flowAdmin
			guardValue  any
			guardFound  bool
			userID      uint64
		)
		group := engine.Group("/protected",
			web.WrapMiddleware(guard.Middleware()),
			gin.HandlerFunc(func(*gin.Context) { afterRan = true }),
		)
		group.GET("/me", func(c *web.Context) (any, error) {
			ran = true
			gotUser = User[flowUser](c)
			gotFrom = UserFrom[flowUser](c, "user")
			gotWrong = UserFrom[flowUser](c, "admin")
			gotOtherTyp = User[flowAdmin](c)
			guardValue, guardFound = c.Get("auth_guard")
			userID = c.UserID()
			return map[string]any{"ok": true}, nil
		})

		for _, scheme := range []string{"Bearer", "bearer", "BEARER"} {
			ran, afterRan = false, false
			rec, env := serveAuthRequest(t, engine, "/protected/me", map[string]string{
				"Authorization": scheme + " " + token,
			})
			if rec.Code != http.StatusOK || env.Code != 0 {
				t.Fatalf("scheme %q response = %d %+v", scheme, rec.Code, env)
			}
			if !ran || !afterRan {
				t.Fatalf("scheme %q ran=%v afterRan=%v, want both true", scheme, ran, afterRan)
			}
			if gotUser != user || gotFrom != user || gotWrong != nil || gotOtherTyp != nil {
				t.Fatalf("scheme %q users: user=%+v from=%+v wrong=%+v other=%+v", scheme, gotUser, gotFrom, gotWrong, gotOtherTyp)
			}
			if !guardFound || guardValue != "user" || userID != 1001 {
				t.Fatalf("scheme %q auth_guard=%v/%v user_id=%d", scheme, guardValue, guardFound, userID)
			}
		}
	})

	t.Run("custom extract reads cookie", func(t *testing.T) {
		provider := newFlowProvider[flowUser]()
		user := &flowUser{ID: 1001}
		provider.put("1001", user)
		guard := newFlowGuard("user", flowTestSecret, provider, nil, now)
		guard.Extract = func(c *web.Context) string {
			value, _ := c.Cookie("access_token")
			return value
		}
		token, err := guard.Issue(ctx, user)
		if err != nil {
			t.Fatalf("Issue: %v", err)
		}

		engine := newAuthTestEngine(t)
		ran := false
		group := engine.Group("/cookie", web.WrapMiddleware(guard.Middleware()))
		group.GET("/me", func(c *web.Context) (any, error) {
			ran = true
			if User[flowUser](c) != user {
				return nil, errors.New("wrong context user")
			}
			return map[string]any{"ok": true}, nil
		})

		rec, env := serveAuthRequest(t, engine, "/cookie/me", map[string]string{
			"Cookie": "access_token=" + token,
		})
		if rec.Code != http.StatusOK || env.Code != 0 || !ran {
			t.Fatalf("cookie request = %d %+v ran=%v", rec.Code, env, ran)
		}

		ran = false
		rec, env = serveAuthRequest(t, engine, "/cookie/me", nil)
		if rec.Code != http.StatusOK || env.Code != CodeUnauthenticated || ran {
			t.Fatalf("missing cookie request = %d %+v ran=%v", rec.Code, env, ran)
		}
	})

	t.Run("non numeric identifier leaves user_id unset", func(t *testing.T) {
		provider := newFlowProvider[stringIDUser]()
		user := &stringIDUser{ID: "user-abc"}
		provider.put("user-abc", user)
		guard := newFlowGuard("uuid", flowTestSecret, provider, nil, now)
		token, err := guard.Issue(ctx, user)
		if err != nil {
			t.Fatalf("Issue: %v", err)
		}

		engine := newAuthTestEngine(t)
		var (
			gotUser     *stringIDUser
			gotFrom     *stringIDUser
			userIDValue any
			userIDFound bool
			guardValue  any
			guardFound  bool
			gotID       uint64
		)
		group := engine.Group("/uuid", web.WrapMiddleware(guard.Middleware()))
		group.GET("/me", func(c *web.Context) (any, error) {
			gotUser = User[stringIDUser](c)
			gotFrom = UserFrom[stringIDUser](c, "uuid")
			userIDValue, userIDFound = c.Get("user_id")
			guardValue, guardFound = c.Get("auth_guard")
			gotID = c.UserID()
			return map[string]any{"ok": true}, nil
		})
		rec, env := serveAuthRequest(t, engine, "/uuid/me", map[string]string{
			"Authorization": "Bearer " + token,
		})
		if rec.Code != http.StatusOK || env.Code != 0 {
			t.Fatalf("response = %d %+v", rec.Code, env)
		}
		if gotUser != user || gotFrom != user {
			t.Fatalf("users = %+v/%+v", gotUser, gotFrom)
		}
		if userIDFound {
			t.Fatalf("user_id should be unset, got %v", userIDValue)
		}
		if !guardFound || guardValue != "uuid" || gotID != 0 {
			t.Fatalf("auth_guard=%v/%v user_id=%d", guardValue, guardFound, gotID)
		}
	})

	t.Run("later guard with non numeric id clears user_id", func(t *testing.T) {
		numericProvider := newFlowProvider[flowUser]()
		numericUser := &flowUser{ID: 1001}
		numericProvider.put("1001", numericUser)
		stringProvider := newFlowProvider[stringIDUser]()
		stringUser := &stringIDUser{ID: "user-abc"}
		stringProvider.put("user-abc", stringUser)

		numericGuard := newFlowGuard("numeric", flowTestSecret, numericProvider, nil, now)
		numericGuard.Extract = func(c *web.Context) string { return c.GetHeader("X-Numeric-Token") }
		stringGuard := newFlowGuard("uuid", flowTestSecret, stringProvider, nil, now)
		stringGuard.Extract = func(c *web.Context) string { return c.GetHeader("X-String-Token") }
		numericToken, err := numericGuard.Issue(ctx, numericUser)
		if err != nil {
			t.Fatalf("Issue numeric: %v", err)
		}
		stringToken, err := stringGuard.Issue(ctx, stringUser)
		if err != nil {
			t.Fatalf("Issue string: %v", err)
		}

		engine := newAuthTestEngine(t)
		var (
			fromNumeric *flowUser
			fromString  *stringIDUser
			guardValue  any
			guardFound  bool
			userIDValue any
			userIDFound bool
			gotUserID   uint64
		)
		group := engine.Group("/multi",
			web.WrapMiddleware(numericGuard.Middleware()),
			web.WrapMiddleware(stringGuard.Middleware()),
		)
		group.GET("/who", func(c *web.Context) (any, error) {
			fromNumeric = UserFrom[flowUser](c, "numeric")
			fromString = UserFrom[stringIDUser](c, "uuid")
			guardValue, guardFound = c.Get("auth_guard")
			userIDValue, userIDFound = c.Get("user_id")
			gotUserID = c.UserID()
			return map[string]any{"ok": true}, nil
		})
		rec, env := serveAuthRequest(t, engine, "/multi/who", map[string]string{
			"X-Numeric-Token": numericToken,
			"X-String-Token":  stringToken,
		})
		if rec.Code != http.StatusOK || env.Code != 0 {
			t.Fatalf("response = %d %+v", rec.Code, env)
		}
		if fromNumeric != numericUser || fromString != stringUser {
			t.Fatalf("guard users numeric=%+v string=%+v", fromNumeric, fromString)
		}
		if !guardFound || guardValue != "uuid" {
			t.Fatalf("auth_guard = %v/%v, want uuid", guardValue, guardFound)
		}
		if userIDFound {
			t.Fatalf("stale user_id remains: %v", userIDValue)
		}
		if gotUserID != 0 {
			t.Fatalf("UserID = %d, want 0", gotUserID)
		}
	})

	t.Run("unauthenticated accessors return nil", func(t *testing.T) {
		if User[flowUser](nil) != nil || UserFrom[flowUser](nil, "user") != nil {
			t.Fatal("nil context accessors should return nil")
		}
		engine := newAuthTestEngine(t)
		var gotUser *flowUser
		var gotFrom *flowUser
		engine.GET("/public", func(c *web.Context) (any, error) {
			gotUser = User[flowUser](c)
			gotFrom = UserFrom[flowUser](c, "user")
			return map[string]any{"ok": true}, nil
		})
		rec, env := serveAuthRequest(t, engine, "/public", nil)
		if rec.Code != http.StatusOK || env.Code != 0 {
			t.Fatalf("public response = %d %+v", rec.Code, env)
		}
		if gotUser != nil || gotFrom != nil {
			t.Fatalf("unauthenticated accessors = %+v/%+v, want nil", gotUser, gotFrom)
		}
	})
}

func TestMiddlewareErrorClassification(t *testing.T) {
	now := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	ctx := context.Background()

	t.Run("provider failure returns 50000 and logs cause without token", func(t *testing.T) {
		provider := newFlowProvider[flowUser]()
		user := &flowUser{ID: 2001}
		provider.put("2001", user)
		guard := newFlowGuard("user", flowTestSecret, provider, nil, now)
		token, err := guard.Issue(ctx, user)
		if err != nil {
			t.Fatalf("Issue: %v", err)
		}

		engine := newAuthTestEngine(t)
		var logs bytes.Buffer
		slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
		ran := false
		group := engine.Group("/protected", web.WrapMiddleware(guard.Middleware()))
		group.GET("/me", func(c *web.Context) (any, error) {
			ran = true
			return map[string]any{"ok": true}, nil
		})

		cases := []struct {
			name string
			err  error
		}{
			{"database failure", errors.New("database connection refused")},
			{"io EOF", io.ErrUnexpectedEOF},
			{"context deadline", context.DeadlineExceeded},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				logs.Reset()
				ran = false
				provider.setErr(tc.err)
				rec, env := serveAuthRequest(t, engine, "/protected/me", map[string]string{
					"Authorization": "Bearer " + token,
				})
				if rec.Code != http.StatusOK {
					t.Fatalf("HTTP status = %d, want 200", rec.Code)
				}
				if env.Code != 50000 || env.Msg != "系统内部错误" || string(env.Data) != "null" {
					t.Fatalf("envelope = %+v, want 50000 fixed internal failure", env)
				}
				if ran {
					t.Fatal("handler ran despite provider failure")
				}
				out := logs.String()
				if !strings.Contains(out, tc.err.Error()) {
					t.Fatalf("logs = %q, want provider cause %q", out, tc.err.Error())
				}
				if strings.Contains(out, token) {
					t.Fatalf("logs leaked access token: %q", out)
				}
			})
		}
	})

	t.Run("expected authentication failures keep fixed 40100", func(t *testing.T) {
		provider := newFlowProvider[flowUser]()
		user := &flowUser{ID: 2002}
		provider.put("2002", user)
		guard := newFlowGuard("user", flowTestSecret, provider, nil, now)
		missingUserToken, err := guard.Issue(ctx, user)
		if err != nil {
			t.Fatalf("Issue: %v", err)
		}
		oldGuard := guard
		oldGuard.Now = flowClock(now.Add(-time.Hour))
		expiredToken, err := oldGuard.Issue(ctx, user)
		if err != nil {
			t.Fatalf("Issue expired: %v", err)
		}
		provider.remove("2002")

		engine := newAuthTestEngine(t)
		var logs bytes.Buffer
		slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
		ran := false
		group := engine.Group("/protected", web.WrapMiddleware(guard.Middleware()))
		group.GET("/me", func(c *web.Context) (any, error) {
			ran = true
			return map[string]any{"ok": true}, nil
		})

		cases := []struct {
			name    string
			headers map[string]string
		}{
			{"unauthenticated", nil},
			{"invalid token", map[string]string{"Authorization": "Bearer not-a-jwt"}},
			{"expired token", map[string]string{"Authorization": "Bearer " + expiredToken}},
			{"user not found", map[string]string{"Authorization": "Bearer " + missingUserToken}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				ran = false
				rec, env := serveAuthRequest(t, engine, "/protected/me", tc.headers)
				if rec.Code != http.StatusOK {
					t.Fatalf("HTTP status = %d, want 200", rec.Code)
				}
				if env.Code != CodeUnauthenticated || env.Msg != "未登录或登录已过期" || string(env.Data) != "null" {
					t.Fatalf("envelope = %+v, want fixed 40100", env)
				}
				if ran {
					t.Fatal("handler ran for expected auth failure")
				}
			})
		}
	})

	t.Run("invalid guard configuration returns 50000", func(t *testing.T) {
		provider := newFlowProvider[flowUser]()
		badGuard := newFlowGuard("user", "short", provider, nil, now)
		engine := newAuthTestEngine(t)
		var logs bytes.Buffer
		slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
		ran := false
		group := engine.Group("/protected", web.WrapMiddleware(badGuard.Middleware()))
		group.GET("/me", func(c *web.Context) (any, error) {
			ran = true
			return map[string]any{"ok": true}, nil
		})

		rec, env := serveAuthRequest(t, engine, "/protected/me", map[string]string{"Authorization": "Bearer any-token"})
		if rec.Code != http.StatusOK {
			t.Fatalf("HTTP status = %d, want 200", rec.Code)
		}
		if env.Code != 50000 || env.Msg != "系统内部错误" || string(env.Data) != "null" {
			t.Fatalf("envelope = %+v, want 50000 fixed internal failure", env)
		}
		if ran {
			t.Fatal("handler ran despite invalid guard configuration")
		}
		if out := logs.String(); !strings.Contains(out, "secret must be at least") {
			t.Fatalf("logs = %q, want secret validation cause", out)
		}
	})
}
