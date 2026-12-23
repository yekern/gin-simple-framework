package config

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func unsetEnv(t *testing.T, keys ...string) {
	t.Helper()
	for _, key := range keys {
		key := key
		old, existed := os.LookupEnv(key)
		if err := os.Unsetenv(key); err != nil {
			t.Fatalf("unsetenv %s: %v", key, err)
		}
		t.Cleanup(func() {
			if existed {
				_ = os.Setenv(key, old)
			} else {
				_ = os.Unsetenv(key)
			}
		})
	}
}

func writeTestFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	return path
}

func missingEnv(t *testing.T) *Env {
	t.Helper()
	return NewEnv(filepath.Join(t.TempDir(), "missing.env"))
}

func TestEnvPrecedence(t *testing.T) {
	const (
		kReal  = "GOFRAMEWORK_T01_PREC_REAL"
		kOrder = "GOFRAMEWORK_T01_PREC_ORDER"
		kBase  = "GOFRAMEWORK_T01_PREC_BASE"
		kMiss  = "GOFRAMEWORK_T01_PREC_MISSING"
	)
	unsetEnv(t, kReal, kOrder, kBase, kMiss)
	t.Setenv(kReal, "from-real")

	dir := t.TempDir()
	first := writeTestFile(t, dir, "first.env",
		kReal+"=from-first-file\n"+
			kOrder+"=first\n"+
			kBase+"=base\n")
	second := writeTestFile(t, dir, "second.env", kOrder+"=second\n")
	missing := filepath.Join(dir, "absent.env")

	env := NewEnv(missing, first, second)
	if got := env.String(kReal, ""); got != "from-real" {
		t.Fatalf("real env should win, got %q", got)
	}
	if got := env.String(kOrder, ""); got != "second" {
		t.Fatalf("later file should override earlier, got %q", got)
	}
	if got := env.String(kBase, ""); got != "base" {
		t.Fatalf("earlier file value should remain, got %q", got)
	}
	if got := env.String(kMiss, "fallback"); got != "fallback" {
		t.Fatalf("missing key should use fallback, got %q", got)
	}
	if err := env.Err(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Values are snapshotted when NewEnv is called.
	t.Setenv(kBase, "changed-after")
	if got := env.String(kBase, ""); got != "base" {
		t.Fatalf("env changed after NewEnv, got %q", got)
	}

	t.Run("missing file ignored", func(t *testing.T) {
		env := NewEnv(filepath.Join(t.TempDir(), "nope.env"))
		if err := env.Err(); err != nil {
			t.Fatalf("missing file should be ignored: %v", err)
		}
		if got := env.String("GOFRAMEWORK_T01_PREC_UNSET", "fallback"); got != "fallback" {
			t.Fatalf("got %q", got)
		}
	})

	t.Run("default .env", func(t *testing.T) {
		const key = "GOFRAMEWORK_T01_PREC_DEFAULT_FILE"
		unsetEnv(t, key)
		t.Chdir(t.TempDir())
		writeTestFile(t, ".", ".env", key+"=from-default-file\n")
		env := NewEnv()
		if got := env.String(key, ""); got != "from-default-file" {
			t.Fatalf("got %q", got)
		}
		if err := env.Err(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("default .env missing", func(t *testing.T) {
		t.Chdir(t.TempDir())
		env := NewEnv()
		if err := env.Err(); err != nil {
			t.Fatalf("missing default .env should be ignored: %v", err)
		}
	})
}

func TestEnvTypes(t *testing.T) {
	t.Run("string", func(t *testing.T) {
		const key = "GOFRAMEWORK_T01_TYPE_STRING"
		unsetEnv(t, key)
		env := missingEnv(t)
		if got := env.String(key, "fallback"); got != "fallback" {
			t.Fatalf("missing key: got %q", got)
		}
		if err := env.Err(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		t.Setenv(key, "value")
		env = missingEnv(t)
		if got := env.String(key, "fallback"); got != "value" {
			t.Fatalf("set key: got %q", got)
		}

		t.Setenv(key, "")
		env = missingEnv(t)
		if got := env.String(key, "fallback"); got != "" {
			t.Fatalf("empty key should be treated as set: got %q", got)
		}
		if err := env.Err(); err != nil {
			t.Fatalf("String should not record errors: %v", err)
		}
	})

	t.Run("bool", func(t *testing.T) {
		const key = "GOFRAMEWORK_T01_TYPE_BOOL"
		unsetEnv(t, key)
		env := missingEnv(t)
		if got := env.Bool(key, true); got != true {
			t.Fatalf("missing key: got %v", got)
		}
		if err := env.Err(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		t.Setenv(key, "true")
		env = missingEnv(t)
		if got := env.Bool(key, false); got != true {
			t.Fatalf("true: got %v", got)
		}

		t.Setenv(key, "0")
		env = missingEnv(t)
		if got := env.Bool(key, true); got != false {
			t.Fatalf("0: got %v", got)
		}

		t.Setenv(key, "not-a-bool")
		env = missingEnv(t)
		if got := env.Bool(key, false); got != false {
			t.Fatalf("invalid should return fallback, got %v", got)
		}
		if err := env.Err(); err == nil || !strings.Contains(err.Error(), key) {
			t.Fatalf("expected error mentioning %s, got %v", key, err)
		}

		t.Setenv(key, "")
		env = missingEnv(t)
		if got := env.Bool(key, true); got != true {
			t.Fatalf("empty should return fallback, got %v", got)
		}
		if err := env.Err(); err == nil || !strings.Contains(err.Error(), key) {
			t.Fatalf("empty should record error, got %v", err)
		}
	})

	t.Run("int and int64 and float64", func(t *testing.T) {
		const (
			kInt    = "GOFRAMEWORK_T01_TYPE_INT"
			kInt64  = "GOFRAMEWORK_T01_TYPE_INT64"
			kFloat  = "GOFRAMEWORK_T01_TYPE_FLOAT"
			kBadInt = "GOFRAMEWORK_T01_TYPE_BAD_INT"
			kBadI64 = "GOFRAMEWORK_T01_TYPE_BAD_INT64"
			kBadFlt = "GOFRAMEWORK_T01_TYPE_BAD_FLOAT"
		)
		unsetEnv(t, kInt, kInt64, kFloat, kBadInt, kBadI64, kBadFlt)
		t.Setenv(kInt, "42")
		t.Setenv(kInt64, "9223372036854775807")
		t.Setenv(kFloat, "3.25")
		t.Setenv(kBadInt, "4x")
		t.Setenv(kBadI64, "4x")
		t.Setenv(kBadFlt, "3.2.5")

		env := missingEnv(t)
		if got := env.Int(kInt, 7); got != 42 {
			t.Fatalf("Int: got %d", got)
		}
		if got := env.Int64(kInt64, 0); got != 9223372036854775807 {
			t.Fatalf("Int64: got %d", got)
		}
		if got := env.Float64(kFloat, 0); got != 3.25 {
			t.Fatalf("Float64: got %v", got)
		}
		if got := env.Int(kBadInt, 7); got != 7 {
			t.Fatalf("invalid Int should return fallback, got %d", got)
		}
		if got := env.Int64(kBadI64, 8); got != 8 {
			t.Fatalf("invalid Int64 should return fallback, got %d", got)
		}
		if got := env.Float64(kBadFlt, 1.5); got != 1.5 {
			t.Fatalf("invalid Float64 should return fallback, got %v", got)
		}
		err := env.Err()
		if err == nil {
			t.Fatal("expected errors")
		}
		for _, key := range []string{kBadInt, kBadI64, kBadFlt} {
			if !strings.Contains(err.Error(), key) {
				t.Fatalf("error missing %s: %v", key, err)
			}
		}
		for _, value := range []string{"4x", "3.2.5"} {
			if strings.Contains(err.Error(), value) {
				t.Fatalf("error leaked value %q: %v", value, err)
			}
		}

		t.Setenv(kInt, "")
		empty := missingEnv(t)
		if got := empty.Int(kInt, 9); got != 9 {
			t.Fatalf("empty Int should return fallback, got %d", got)
		}
		if err := empty.Err(); err == nil || !strings.Contains(err.Error(), kInt) {
			t.Fatalf("empty int should record error, got %v", err)
		}

		missing := missingEnv(t)
		if got := missing.Int("GOFRAMEWORK_T01_TYPE_ABSENT", 12); got != 12 {
			t.Fatalf("missing Int: got %d", got)
		}
		if got := missing.Int64("GOFRAMEWORK_T01_TYPE_ABSENT", 13); got != 13 {
			t.Fatalf("missing Int64: got %d", got)
		}
		if got := missing.Float64("GOFRAMEWORK_T01_TYPE_ABSENT", 2.5); got != 2.5 {
			t.Fatalf("missing Float64: got %v", got)
		}
		if err := missing.Err(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("duration", func(t *testing.T) {
		const (
			kDur   = "GOFRAMEWORK_T01_TYPE_DURATION"
			kBad   = "GOFRAMEWORK_T01_TYPE_BAD_DURATION"
			kEmpty = "GOFRAMEWORK_T01_TYPE_EMPTY_DURATION"
			kMiss  = "GOFRAMEWORK_T01_TYPE_MISSING_DURATION"
		)
		unsetEnv(t, kDur, kBad, kEmpty, kMiss)
		t.Setenv(kDur, "2m30s")
		t.Setenv(kBad, "10")
		t.Setenv(kEmpty, "")

		env := missingEnv(t)
		if got := env.Duration(kDur, 0); got != 150*time.Second {
			t.Fatalf("Duration: got %v", got)
		}
		if got := env.Duration(kBad, time.Second); got != time.Second {
			t.Fatalf("invalid Duration should return fallback, got %v", got)
		}
		if got := env.Duration(kEmpty, 2*time.Second); got != 2*time.Second {
			t.Fatalf("empty Duration should return fallback, got %v", got)
		}
		if got := env.Duration(kMiss, 3*time.Second); got != 3*time.Second {
			t.Fatalf("missing Duration: got %v", got)
		}
		err := env.Err()
		if err == nil {
			t.Fatal("expected errors")
		}
		for _, key := range []string{kBad, kEmpty} {
			if !strings.Contains(err.Error(), key) {
				t.Fatalf("error missing %s: %v", key, err)
			}
		}
	})

	t.Run("list", func(t *testing.T) {
		const key = "GOFRAMEWORK_T01_TYPE_LIST"
		unsetEnv(t, key)
		env := missingEnv(t)
		if got := env.List(key); len(got) != 0 {
			t.Fatalf("missing list should be empty, got %#v", got)
		}

		t.Setenv(key, " a, b ,, c , ")
		env = missingEnv(t)
		got := env.List(key)
		want := []string{"a", "b", "c"}
		if len(got) != len(want) {
			t.Fatalf("got %#v, want %#v", got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("got %#v, want %#v", got, want)
			}
		}

		t.Setenv(key, "")
		env = missingEnv(t)
		if got := env.List(key); len(got) != 0 {
			t.Fatalf("empty list should be empty, got %#v", got)
		}
		if err := env.Err(); err != nil {
			t.Fatalf("List should not record errors: %v", err)
		}
	})

	t.Run("require", func(t *testing.T) {
		const key = "GOFRAMEWORK_T01_TYPE_REQUIRE"
		unsetEnv(t, key)
		env := missingEnv(t)
		if got := env.Require(key); got != "" {
			t.Fatalf("missing Require should return empty, got %q", got)
		}
		if err := env.Err(); err == nil || !strings.Contains(err.Error(), key) {
			t.Fatalf("missing Require should record error, got %v", err)
		}

		t.Setenv(key, "")
		env = missingEnv(t)
		if got := env.Require(key); got != "" {
			t.Fatalf("empty Require should return empty, got %q", got)
		}
		if err := env.Err(); err == nil || !strings.Contains(err.Error(), key) {
			t.Fatalf("empty Require should record error, got %v", err)
		}

		t.Setenv(key, "required-value")
		env = missingEnv(t)
		if got := env.Require(key); got != "required-value" {
			t.Fatalf("Require: got %q", got)
		}
		if err := env.Err(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})
}

func TestEnvErrors(t *testing.T) {
	const (
		kInt      = "GOFRAMEWORK_T01_ERR_INT"
		kBool     = "GOFRAMEWORK_T01_ERR_BOOL"
		kDuration = "GOFRAMEWORK_T01_ERR_DURATION"
		kFloat    = "GOFRAMEWORK_T01_ERR_FLOAT"
		kRequire  = "GOFRAMEWORK_T01_ERR_REQUIRE"
	)
	unsetEnv(t, kInt, kBool, kDuration, kFloat, kRequire)
	t.Setenv(kInt, "int-secret-token")
	t.Setenv(kBool, "bool-secret-token")
	t.Setenv(kDuration, "duration-secret-token")
	t.Setenv(kFloat, "float-secret-token")

	env := missingEnv(t)
	if got := env.Int(kInt, 1); got != 1 {
		t.Fatalf("invalid int fallback: got %d", got)
	}
	if got := env.Bool(kBool, false); got != false {
		t.Fatalf("invalid bool fallback: got %v", got)
	}
	if got := env.Duration(kDuration, time.Second); got != time.Second {
		t.Fatalf("invalid duration fallback: got %v", got)
	}
	if got := env.Float64(kFloat, 2.5); got != 2.5 {
		t.Fatalf("invalid float fallback: got %v", got)
	}
	if got := env.Require(kRequire); got != "" {
		t.Fatalf("missing require: got %q", got)
	}

	err := env.Err()
	if err == nil {
		t.Fatal("expected aggregated error")
	}
	msg := err.Error()
	for _, key := range []string{kInt, kBool, kDuration, kFloat, kRequire} {
		if !strings.Contains(msg, key) {
			t.Fatalf("aggregated error missing %s: %s", key, msg)
		}
	}
	for _, secret := range []string{"int-secret-token", "bool-secret-token", "duration-secret-token", "float-secret-token"} {
		if strings.Contains(msg, secret) {
			t.Fatalf("error leaked value %q: %s", secret, msg)
		}
	}

	// Repeated checks must not accumulate duplicate problems.
	_ = env.Int(kInt, 1)
	_ = env.Bool(kBool, false)
	_ = env.Duration(kDuration, time.Second)
	_ = env.Float64(kFloat, 2.5)
	_ = env.Require(kRequire)
	again := env.Err()
	if again == nil {
		t.Fatal("expected aggregated error")
	}
	if again.Error() != msg {
		t.Fatalf("repeated checks changed error:\nbefore: %s\nafter:  %s", msg, again.Error())
	}
	if count := strings.Count(again.Error(), kInt); count != 1 {
		t.Fatalf("duplicate error for %s: count=%d msg=%s", kInt, count, again.Error())
	}

	// Underlying parse errors stay reachable through errors.Is/As while the
	// printed message still omits values.
	if !errors.Is(err, strconv.ErrSyntax) {
		t.Fatal("errors.Is(err, strconv.ErrSyntax) = false")
	}
	var numErr *strconv.NumError
	if !errors.As(err, &numErr) {
		t.Fatal("errors.As(err, *strconv.NumError) = false")
	}

	if clean := missingEnv(t); clean.Err() != nil {
		t.Fatalf("fresh env should have no errors: %v", clean.Err())
	}
}

func TestEnvFile(t *testing.T) {
	t.Run("parses syntax", func(t *testing.T) {
		const prefix = "GOFRAMEWORK_T01_FILE_"
		keys := []string{
			prefix + "EXPORTED",
			prefix + "SINGLE",
			prefix + "DOUBLE",
			prefix + "ESCAPED",
			prefix + "INLINE",
			prefix + "TAGS",
			prefix + "CRLF",
		}
		unsetEnv(t, keys...)

		content := "# leading comment\n" +
			"\n" +
			"export " + prefix + "EXPORTED=exported-value\n" +
			prefix + "SINGLE='single value'\n" +
			prefix + "DOUBLE=\"line\\nbreak\"\n" +
			prefix + "ESCAPED=\"say \\\"hi\\\" now\"\n" +
			prefix + "INLINE=inline-value # trailing comment\n" +
			prefix + "TAGS=web, api, ,extra\n" +
			prefix + "CRLF=crlf\r\n"
		path := writeTestFile(t, t.TempDir(), "test.env", content)

		env := NewEnv(path)
		if err := env.Err(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		checks := map[string]string{
			prefix + "EXPORTED": "exported-value",
			prefix + "SINGLE":   "single value",
			prefix + "DOUBLE":   "line\nbreak",
			prefix + "ESCAPED":  `say "hi" now`,
			prefix + "INLINE":   "inline-value",
			prefix + "CRLF":     "crlf",
		}
		for key, want := range checks {
			if got := env.String(key, ""); got != want {
				t.Fatalf("%s: got %q, want %q", key, got, want)
			}
		}
		tags := env.List(prefix + "TAGS")
		wantTags := []string{"web", "api", "extra"}
		if len(tags) != len(wantTags) {
			t.Fatalf("TAGS: got %#v, want %#v", tags, wantTags)
		}
		for i := range wantTags {
			if tags[i] != wantTags[i] {
				t.Fatalf("TAGS: got %#v, want %#v", tags, wantTags)
			}
		}
	})

	t.Run("syntax error reports file and line", func(t *testing.T) {
		const keptKey = "GOFRAMEWORK_T01_FILE_KEPT"
		unsetEnv(t, keptKey)

		dir := t.TempDir()
		good := writeTestFile(t, dir, "good.env", keptKey+"=kept\n")
		bad := writeTestFile(t, dir, "bad.env", "\n\nBAD$KEY=super-secret-file-value\n")

		env := NewEnv(good, bad)
		if got := env.String(keptKey, ""); got != "kept" {
			t.Fatalf("valid file should still load: got %q", got)
		}
		err := env.Err()
		if err == nil {
			t.Fatal("expected parse error")
		}
		msg := err.Error()
		if !strings.Contains(msg, bad+":3:") {
			t.Fatalf("error should contain file:line, got %s", msg)
		}
		if strings.Contains(msg, "super-secret-file-value") {
			t.Fatalf("error leaked file value: %s", msg)
		}
	})

	t.Run("multiline quoted value does not shift error line", func(t *testing.T) {
		content := "GOFRAMEWORK_T01_FILE_MULTI=\"line1\nline2\"\nBAD$KEY=super-secret-multiline-value\n"
		path := writeTestFile(t, t.TempDir(), "multi.env", content)

		err := NewEnv(path).Err()
		if err == nil {
			t.Fatal("expected parse error")
		}
		msg := err.Error()
		if !strings.Contains(msg, path+":3:") {
			t.Fatalf("error should point at line 3, got %s", msg)
		}
		if strings.Contains(msg, "super-secret-multiline-value") {
			t.Fatalf("error leaked file value: %s", msg)
		}
	})

	t.Run("missing file ignored", func(t *testing.T) {
		env := NewEnv(filepath.Join(t.TempDir(), "missing.env"))
		if err := env.Err(); err != nil {
			t.Fatalf("missing file should be ignored: %v", err)
		}
	})

	t.Run("default .env", func(t *testing.T) {
		const key = "GOFRAMEWORK_T01_FILE_DEFAULT"
		unsetEnv(t, key)
		t.Chdir(t.TempDir())
		writeTestFile(t, ".", ".env", key+"=default-value\n")
		env := NewEnv()
		if got := env.String(key, ""); got != "default-value" {
			t.Fatalf("got %q", got)
		}
		if err := env.Err(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})
}

func TestApp(t *testing.T) {
	const (
		kName     = "APP_NAME"
		kEnv      = "APP_ENV"
		kDebug    = "APP_DEBUG"
		kTimezone = "APP_TIMEZONE"
		kLocale   = "APP_LOCALE"
		kFallback = "APP_FALLBACK_LOCALE"
	)
	appKeys := []string{kName, kEnv, kDebug, kTimezone, kLocale, kFallback}

	t.Run("defaults", func(t *testing.T) {
		unsetEnv(t, appKeys...)
		env := missingEnv(t)
		app := AppFromEnv(env)
		want := App{
			Name:           "app",
			Env:            "production",
			Debug:          false,
			Timezone:       "Asia/Shanghai",
			Locale:         "zh-CN",
			FallbackLocale: "en",
		}
		if app != want {
			t.Fatalf("got %+v, want %+v", app, want)
		}
		if err := env.Err(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("explicit values", func(t *testing.T) {
		unsetEnv(t, appKeys...)
		t.Setenv(kName, "my-app")
		t.Setenv(kEnv, "local")
		t.Setenv(kDebug, "true")
		t.Setenv(kTimezone, "UTC")
		t.Setenv(kLocale, "en")
		t.Setenv(kFallback, "zh-CN")

		env := missingEnv(t)
		app := AppFromEnv(env)
		want := App{
			Name:           "my-app",
			Env:            "local",
			Debug:          true,
			Timezone:       "UTC",
			Locale:         "en",
			FallbackLocale: "zh-CN",
		}
		if app != want {
			t.Fatalf("got %+v, want %+v", app, want)
		}
		if err := env.Err(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("PRC normalized", func(t *testing.T) {
		unsetEnv(t, appKeys...)
		t.Setenv(kTimezone, "PRC")

		env := missingEnv(t)
		app := AppFromEnv(env)
		if app.Timezone != "Asia/Shanghai" {
			t.Fatalf("PRC should normalize to Asia/Shanghai, got %q", app.Timezone)
		}
		if err := env.Err(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("empty values fall back to defaults", func(t *testing.T) {
		unsetEnv(t, appKeys...)
		t.Setenv(kEnv, "")
		t.Setenv(kTimezone, "")
		t.Setenv(kLocale, "")
		t.Setenv(kFallback, "")

		env := missingEnv(t)
		app := AppFromEnv(env)
		if app.Env != "production" {
			t.Fatalf("empty APP_ENV should fall back to production, got %q", app.Env)
		}
		if app.Timezone != "Asia/Shanghai" {
			t.Fatalf("empty APP_TIMEZONE should fall back to Asia/Shanghai, got %q", app.Timezone)
		}
		if app.Locale != "zh-CN" {
			t.Fatalf("empty APP_LOCALE should fall back to zh-CN, got %q", app.Locale)
		}
		if app.FallbackLocale != "en" {
			t.Fatalf("empty APP_FALLBACK_LOCALE should fall back to en, got %q", app.FallbackLocale)
		}
		if err := env.Err(); err != nil {
			t.Fatalf("empty string values should not be errors: %v", err)
		}
	})

	t.Run("invalid timezone recorded without value", func(t *testing.T) {
		const badTimezone = "Secret/Not_A_Zone"
		unsetEnv(t, appKeys...)
		t.Setenv(kTimezone, badTimezone)

		env := missingEnv(t)
		app := AppFromEnv(env)
		if app.Timezone != "Asia/Shanghai" {
			t.Fatalf("invalid timezone should fall back to Asia/Shanghai, got %q", app.Timezone)
		}
		err := env.Err()
		if err == nil {
			t.Fatal("expected invalid timezone error")
		}
		msg := err.Error()
		if !strings.Contains(msg, kTimezone) {
			t.Fatalf("error should contain %s: %s", kTimezone, msg)
		}
		if strings.Contains(msg, badTimezone) {
			t.Fatalf("error leaked timezone value: %s", msg)
		}

		// Repeated reads keep the same single error.
		AppFromEnv(env)
		again := env.Err()
		if again == nil || again.Error() != msg {
			t.Fatalf("repeated calls changed error:\nbefore: %s\nafter:  %v", msg, again)
		}
		if count := strings.Count(again.Error(), kTimezone); count != 1 {
			t.Fatalf("duplicate error for %s: count=%d msg=%s", kTimezone, count, again.Error())
		}
	})

	t.Run("grouped env reports full timezone key", func(t *testing.T) {
		const prefix = "MY_"
		unsetEnv(t, prefix+kTimezone)
		t.Setenv(prefix+kTimezone, "Invalid/Zone")

		env := missingEnv(t)
		AppFromEnv(env.Group(prefix))
		err := env.Err()
		if err == nil {
			t.Fatal("expected invalid timezone error")
		}
		msg := err.Error()
		if !strings.Contains(msg, prefix+kTimezone) {
			t.Fatalf("error should use full key %s%s: %s", prefix, kTimezone, msg)
		}
	})

	t.Run("invalid debug aggregates with timezone", func(t *testing.T) {
		const badDebug = "not-a-bool-secret"
		unsetEnv(t, appKeys...)
		t.Setenv(kDebug, badDebug)
		t.Setenv(kTimezone, "Invalid/Zone")

		env := missingEnv(t)
		app := AppFromEnv(env)
		if app.Debug {
			t.Fatal("invalid APP_DEBUG should fall back to false")
		}
		err := env.Err()
		if err == nil {
			t.Fatal("expected aggregated error")
		}
		msg := err.Error()
		for _, key := range []string{kDebug, kTimezone} {
			if !strings.Contains(msg, key) {
				t.Fatalf("error should contain %s: %s", key, msg)
			}
		}
		for _, leaked := range []string{badDebug, "Invalid/Zone"} {
			if strings.Contains(msg, leaked) {
				t.Fatalf("error leaked value %q: %s", leaked, msg)
			}
		}
	})
}

func TestEnvHas(t *testing.T) {
	const (
		kReal    = "GOFRAMEWORK_T01_HAS_REAL"
		kEmpty   = "GOFRAMEWORK_T01_HAS_EMPTY"
		kFile    = "GOFRAMEWORK_T01_HAS_FILE"
		kMissing = "GOFRAMEWORK_T01_HAS_MISSING"
		kPrefix  = "GOFRAMEWORK_T01_HAS_PREFIXED_ONE"
		kOther   = "GOFRAMEWORK_T01_OTHER"
	)
	unsetEnv(t, kReal, kEmpty, kFile, kMissing, kPrefix, kOther)
	t.Setenv(kReal, "real")
	t.Setenv(kEmpty, "")
	t.Setenv(kPrefix, "")

	dir := t.TempDir()
	envFile := writeTestFile(t, dir, "test.env",
		kFile+"=from-file\n"+
			"GOFRAMEWORK_T01_HAS_FILE_PREFIXED=from-file\n")
	env := NewEnv(envFile)

	if !env.Has(kReal) {
		t.Fatal("Has(real env key) = false")
	}
	if !env.Has(kEmpty) {
		t.Fatal("Has(explicit empty env key) = false")
	}
	if !env.Has(kFile) {
		t.Fatal("Has(file key) = false")
	}
	if env.Has(kMissing) {
		t.Fatal("Has(missing key) = true")
	}
	if !env.HasPrefix("GOFRAMEWORK_T01_HAS_") {
		t.Fatal("HasPrefix = false, want true")
	}
	if !env.HasPrefix("GOFRAMEWORK_T01_HAS_FILE_") {
		t.Fatal("HasPrefix(file-only key) = false")
	}
	if env.HasPrefix("GOFRAMEWORK_T01_HAS_MISSING") {
		t.Fatal("HasPrefix(missing) = true")
	}
	if !env.Group("GOFRAMEWORK_T01_HAS_").Has("REAL") {
		t.Fatal("Group.Has = false")
	}
	if !env.Group("GOFRAMEWORK_T01_HAS_").HasPrefix("FILE_") {
		t.Fatal("Group.HasPrefix = false")
	}
	if err := env.Err(); err != nil {
		t.Fatalf("Has/HasPrefix modified env.Err: %v", err)
	}

	t.Setenv("GOFRAMEWORK_T01_HAS_INVALID", "not-an-int")
	invalid := missingEnv(t)
	invalid.Int("GOFRAMEWORK_T01_HAS_INVALID", 0)
	if err := invalid.Err(); err == nil {
		t.Fatal("Int should record the invalid value")
	}
	if !invalid.Has("GOFRAMEWORK_T01_HAS_INVALID") {
		t.Fatal("Has should inspect presence without parsing")
	}
}

func TestGroup(t *testing.T) {
	const (
		prefix      = "GOFRAMEWORK_T01_GRP_"
		kAddr       = prefix + "ADDR"
		kPort       = prefix + "PORT"
		kReal       = prefix + "REAL"
		kRootOnly   = "GOFRAMEWORK_T01_ROOT_ADDR"
		kNestedHost = prefix + "NEST_HOST"
	)
	unsetEnv(t, kAddr, kPort, kReal, kRootOnly, kNestedHost, "ADDR")
	t.Setenv(kAddr, "127.0.0.1:9000")
	t.Setenv(kPort, "not-a-port-secret")
	t.Setenv(kReal, "real-value")
	t.Setenv(kRootOnly, "root-value")

	file := writeTestFile(t, t.TempDir(), ".env",
		kAddr+"=file-addr\n"+
			kReal+"=file-value\n"+
			kNestedHost+"=nested-file-value\n")
	env := NewEnv(file)
	group := env.Group(prefix)

	if got := group.String("ADDR", "default"); got != "127.0.0.1:9000" {
		t.Fatalf("group should read prefixed real env: got %q", got)
	}
	if got := group.String("REAL", ""); got != "real-value" {
		t.Fatalf("real env should win inside group: got %q", got)
	}
	if got := group.String("MISSING", "fallback"); got != "fallback" {
		t.Fatalf("unset group key should use fallback: got %q", got)
	}
	if got := group.Int("PORT", 8080); got != 8080 {
		t.Fatalf("invalid group int should return fallback: got %d", got)
	}
	if got := group.Int("PORT", 8080); got != 8080 {
		t.Fatalf("invalid group int should return fallback again: got %d", got)
	}

	err := env.Err()
	if err == nil {
		t.Fatal("group error should surface on root Err")
	}
	msg := err.Error()
	if !strings.Contains(msg, kPort) {
		t.Fatalf("error should use full key %s: %s", kPort, msg)
	}
	if strings.Contains(msg, "not-a-port-secret") {
		t.Fatalf("error leaked value: %s", msg)
	}
	if count := strings.Count(msg, kPort); count != 1 {
		t.Fatalf("duplicate group error for %s: count=%d msg=%s", kPort, count, msg)
	}

	// Empty prefix is the same view as the root.
	if env.Group("") != env {
		t.Fatal(`Group("") should return the original Env`)
	}
	if got := env.Group("").String(kAddr, ""); got != "127.0.0.1:9000" {
		t.Fatalf("empty prefix should read root key: got %q", got)
	}

	// Nested groups concatenate prefixes.
	if got := env.Group(prefix).Group("NEST_").String("HOST", ""); got != "nested-file-value" {
		t.Fatalf("nested group: got %q", got)
	}

	// Grouping must not modify the root Env.
	if got := env.String("ADDR", "root-fallback"); got != "root-fallback" {
		t.Fatalf("root Env should not see prefixed key: got %q", got)
	}
	if got := env.String(kRootOnly, ""); got != "root-value" {
		t.Fatalf("root key should remain readable: got %q", got)
	}
}
