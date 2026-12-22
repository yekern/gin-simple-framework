package auth

import (
	"reflect"
	"strconv"

	"github.com/yekern/gin-simple-framework/web"
)

// CodeUnauthenticated is the web business code for missing or invalid
// credentials.
const CodeUnauthenticated = 40100

const authUsersContextKey = "auth.users"

type contextGuardKey struct {
	guard string
	typ   reflect.Type
}

type contextUsers struct {
	byType  map[reflect.Type]any
	byGuard map[contextGuardKey]any
}

func contextUsersFrom(c *web.Context, create bool) *contextUsers {
	if c == nil || c.Context == nil {
		return nil
	}
	if value, ok := c.Get(authUsersContextKey); ok {
		if users, ok := value.(*contextUsers); ok && users != nil {
			return users
		}
	}
	if !create {
		return nil
	}
	users := &contextUsers{
		byType:  make(map[reflect.Type]any),
		byGuard: make(map[contextGuardKey]any),
	}
	c.Set(authUsersContextKey, users)
	return users
}

func storeContextUser[U Authenticatable](c *web.Context, guard string, user *U) {
	users := contextUsersFrom(c, true)
	if users == nil || user == nil {
		return
	}
	guard = normalizeGuardName(guard)
	typ := reflect.TypeFor[U]()
	users.byType[typ] = user
	users.byGuard[contextGuardKey{guard: guard, typ: typ}] = user
	c.Set("auth_guard", guard)
	delete(c.Keys, "user_id")
	if id, err := strconv.ParseUint((*user).AuthIdentifier(), 10, 64); err == nil {
		c.Set("user_id", id)
	}
}

// User returns the current user of type U stored by Middleware, or nil.
func User[U any](c *web.Context) *U {
	users := contextUsersFrom(c, false)
	if users == nil {
		return nil
	}
	value, ok := users.byType[reflect.TypeFor[U]()]
	if !ok {
		return nil
	}
	user, _ := value.(*U)
	return user
}

// UserFrom returns the current user of type U authenticated by guard, or nil.
func UserFrom[U any](c *web.Context, guard string) *U {
	users := contextUsersFrom(c, false)
	if users == nil {
		return nil
	}
	value, ok := users.byGuard[contextGuardKey{guard: normalizeGuardName(guard), typ: reflect.TypeFor[U]()}]
	if !ok {
		return nil
	}
	user, _ := value.(*U)
	return user
}
