package validation

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/go-playground/validator/v10"
	"github.com/yekern/gin-simple-framework/i18n"
)

func newValidator(t *testing.T, opts ...Option) *Validator {
	t.Helper()
	v, err := New(opts...)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return v
}

func fieldErrors(t *testing.T, err error) *Errors {
	t.Helper()
	var verrs *Errors
	if !errors.As(err, &verrs) {
		t.Fatalf("expected *Errors, got %T: %v", err, err)
	}
	return verrs
}

func errorByField(t *testing.T, err error, field string) FieldError {
	t.Helper()
	verrs := fieldErrors(t, err)
	for _, f := range verrs.Fields {
		if f.Field == field {
			return f
		}
	}
	t.Fatalf("no error for field %q in %v", field, verrs.Fields)
	return FieldError{}
}

func TestRules(t *testing.T) {
	v := newValidator(t)

	t.Run("binding tag and json field names", func(t *testing.T) {
		type address struct {
			City string `json:"city" binding:"required"`
		}
		type item struct {
			Name string `json:"name" binding:"required"`
		}
		type req struct {
			Email        string  `json:"email" binding:"required,email"`
			WithOptions  string  `json:"name,omitempty" binding:"required"`
			NoJSON       string  `binding:"required"`
			DashJSON     string  `json:"-" binding:"required"`
			Address      address `json:"address"`
			Items        []item  `json:"items" binding:"dive"`
			OnlyValidate string  `validate:"required"`
		}

		err := v.Validate(context.Background(), &req{
			Items: []item{{}, {}},
		})
		verrs := fieldErrors(t, err)
		fields := make(map[string]FieldError, len(verrs.Fields))
		for _, f := range verrs.Fields {
			fields[f.Field] = f
		}
		for _, want := range []string{"email", "name", "NoJSON", "DashJSON", "address.city", "items[0].name", "items[1].name"} {
			if _, ok := fields[want]; !ok {
				t.Fatalf("missing error for %q; got fields %v", want, verrs.Fields)
			}
		}
		if _, ok := fields["OnlyValidate"]; ok {
			t.Fatalf("validate tag must be ignored, got error %+v", fields["OnlyValidate"])
		}
		if got := fields["address.city"].Rule; got != "required" {
			t.Fatalf("address.city rule = %q, want required", got)
		}
	})

	t.Run("mobile rule", func(t *testing.T) {
		type req struct {
			Mobile string `json:"mobile" binding:"mobile"`
		}
		valid := []string{"13800138000", "15912345678", "19900000000"}
		invalid := []string{"", "12345", "12800138000", "1380013800", "138001380000", "23800138000", "1380013800a"}
		for _, s := range valid {
			if err := v.Validate(context.Background(), &req{Mobile: s}); err != nil {
				t.Fatalf("mobile %q should pass: %v", s, err)
			}
		}
		for _, s := range invalid {
			err := v.Validate(context.Background(), &req{Mobile: s})
			f := errorByField(t, err, "mobile")
			if f.Rule != "mobile" {
				t.Fatalf("mobile %q rule = %q", s, f.Rule)
			}
		}
	})

	t.Run("id_card rule", func(t *testing.T) {
		type req struct {
			IDCard string `json:"id_card" binding:"id_card"`
		}
		valid := []string{"11010519491231002X", "11010519491231002x"}
		invalid := []string{
			"",
			"11010519491231002",   // 17 chars
			"11010519491231002XX", // 19 chars
			"110105194912310021",  // wrong check digit
			"1101051949123100AX",  // non-digit body
			"11010519491331002X",  // month 13
			"11010519490230002X",  // Feb 30
			"11010518991231002X",  // before 1900
			"11010529991231002X",  // future date
		}
		for _, s := range valid {
			if err := v.Validate(context.Background(), &req{IDCard: s}); err != nil {
				t.Fatalf("id_card %q should pass: %v", s, err)
			}
		}
		for _, s := range invalid {
			err := v.Validate(context.Background(), &req{IDCard: s})
			f := errorByField(t, err, "id_card")
			if f.Rule != "id_card" {
				t.Fatalf("id_card %q rule = %q", s, f.Rule)
			}
		}
	})
}

func TestValidate(t *testing.T) {
	v := newValidator(t)

	t.Run("valid returns nil", func(t *testing.T) {
		type req struct {
			Name  string `json:"name" binding:"required"`
			Email string `json:"email" binding:"required,email"`
			Age   int    `json:"age" binding:"gte=18,lte=120"`
		}
		if err := v.Validate(context.Background(), &req{Name: "Tom", Email: "tom@example.com", Age: 20}); err != nil {
			t.Fatalf("valid should pass: %v", err)
		}
	})

	t.Run("error fields and formatting", func(t *testing.T) {
		type req struct {
			Name   string `json:"name" binding:"required"`
			Email  string `json:"email" binding:"required,email"`
			Age    int    `json:"age" binding:"gte=18,lte=120"`
			Choice string `json:"choice" binding:"oneof=a b"`
		}
		err := v.Validate(context.Background(), &req{Email: "not-an-email", Age: 16, Choice: "c"})
		verrs := fieldErrors(t, err)
		if len(verrs.Fields) != 4 {
			t.Fatalf("got %d fields, want 4: %+v", len(verrs.Fields), verrs.Fields)
		}
		if verrs.Fields[0].Field != "name" || verrs.Fields[1].Field != "email" ||
			verrs.Fields[2].Field != "age" || verrs.Fields[3].Field != "choice" {
			t.Fatalf("field order = %+v", verrs.Fields)
		}
		if verrs.Fields[0].Rule != "required" || verrs.Fields[0].Param != "" || verrs.Fields[0].Message != "不能为空" {
			t.Fatalf("name error = %+v", verrs.Fields[0])
		}
		if verrs.Fields[1].Rule != "email" || verrs.Fields[1].Message != "邮箱格式不正确" {
			t.Fatalf("email error = %+v", verrs.Fields[1])
		}
		if verrs.Fields[2].Rule != "gte" || verrs.Fields[2].Param != "18" || verrs.Fields[2].Message != "必须大于等于 18" {
			t.Fatalf("age error = %+v", verrs.Fields[2])
		}
		if verrs.Fields[3].Rule != "oneof" || verrs.Fields[3].Param != "a b" || verrs.Fields[3].Message != "必须是 a b 之一" {
			t.Fatalf("choice error = %+v", verrs.Fields[3])
		}
		want := "name: 不能为空; email: 邮箱格式不正确; age: 必须大于等于 18; choice: 必须是 a b 之一"
		if got := err.Error(); got != want {
			t.Fatalf("Error() = %q, want %q", got, want)
		}
		// repeated calls keep the same order
		if got := fieldErrors(t, err).Error(); got != want {
			t.Fatalf("repeated Error() = %q, want %q", got, want)
		}
	})

	t.Run("Struct returns raw ValidationErrors", func(t *testing.T) {
		type req struct {
			Name string `json:"name" binding:"required"`
		}
		raw := v.Struct(&req{})
		var verrs validator.ValidationErrors
		if !errors.As(raw, &verrs) {
			t.Fatalf("Struct should return validator.ValidationErrors, got %T", raw)
		}
		if len(verrs) != 1 || verrs[0].Tag() != "required" || verrs[0].Field() != "name" {
			t.Fatalf("unexpected raw errors: %v", verrs)
		}
	})

	t.Run("Errors translates raw and existing errors", func(t *testing.T) {
		type req struct {
			Name string `json:"name" binding:"required"`
		}
		raw := v.Struct(&req{})
		ctx := i18n.WithLocale(context.Background(), "en")
		verrs, ok := v.Errors(ctx, raw)
		if !ok || verrs == nil || verrs.Fields[0].Message != "is required" {
			t.Fatalf("Errors = %+v, %v", verrs, ok)
		}
		same, ok := v.Errors(context.Background(), verrs)
		if !ok || same != verrs {
			t.Fatalf("Errors on *Errors should return it unchanged")
		}
		if got, ok := v.Errors(ctx, errors.New("other")); ok || got != nil {
			t.Fatalf("non-validation error should return (nil, false), got %v, %v", got, ok)
		}
		if got, ok := v.Errors(ctx, nil); ok || got != nil {
			t.Fatalf("nil error should return (nil, false), got %v, %v", got, ok)
		}
	})

	t.Run("invalid usage returns plain error", func(t *testing.T) {
		ctx := context.Background()
		var verrs *Errors
		for _, value := range []any{nil, "not-a-struct", 42} {
			err := v.Validate(ctx, value)
			if err == nil {
				t.Fatalf("Validate(%#v) should error", value)
			}
			if errors.As(err, &verrs) {
				t.Fatalf("Validate(%#v) returned *Errors: %v", value, err)
			}
			var ive *validator.InvalidValidationError
			if !errors.As(err, &ive) {
				t.Fatalf("Validate(%#v) should wrap InvalidValidationError, got %T: %v", value, err, err)
			}
		}
		type badTag struct {
			Name string `json:"name" binding:"this_tag_does_not_exist"`
		}
		err := v.Validate(ctx, &badTag{Name: "x"})
		if err == nil {
			t.Fatal("bad binding tag should error")
		}
		if errors.As(err, &verrs) {
			t.Fatalf("bad binding tag should not return *Errors: %v", err)
		}
		var ive *validator.InvalidValidationError
		if !errors.As(err, &ive) {
			t.Fatalf("bad binding tag should return InvalidValidationError, got %T: %v", err, err)
		}
	})
}

func TestRegister(t *testing.T) {
	isDigits := func(fl validator.FieldLevel) bool {
		s := fl.Field().String()
		if s == "" {
			return false
		}
		for i := range len(s) {
			if s[i] < '0' || s[i] > '9' {
				return false
			}
		}
		return true
	}
	hasPrefix := func(fl validator.FieldLevel) bool {
		return strings.HasPrefix(fl.Field().String(), fl.Param())
	}

	t.Run("register and validate custom rule", func(t *testing.T) {
		v := newValidator(t)
		if err := v.Register("digits_only", isDigits, "只能包含数字"); err != nil {
			t.Fatalf("Register: %v", err)
		}
		type req struct {
			Code string `json:"code" binding:"digits_only"`
		}
		if err := v.Validate(context.Background(), &req{Code: "123"}); err != nil {
			t.Fatalf("valid code should pass: %v", err)
		}
		err := v.Validate(context.Background(), &req{Code: "12a"})
		f := errorByField(t, err, "code")
		if f.Rule != "digits_only" || f.Message != "只能包含数字" {
			t.Fatalf("custom error = %+v", f)
		}
	})

	t.Run("custom rule with parameter", func(t *testing.T) {
		v := newValidator(t)
		if err := v.Register("has_prefix", hasPrefix, ":attribute 必须以 :param 开头"); err != nil {
			t.Fatalf("Register: %v", err)
		}
		type req struct {
			Code string `json:"code" binding:"has_prefix=ab"`
		}
		if err := v.Validate(context.Background(), &req{Code: "abc"}); err != nil {
			t.Fatalf("valid prefix should pass: %v", err)
		}
		err := v.Validate(context.Background(), &req{Code: "xyz"})
		f := errorByField(t, err, "code")
		if f.Rule != "has_prefix" || f.Param != "ab" || f.Message != "code 必须以 ab 开头" {
			t.Fatalf("custom param error = %+v", f)
		}
	})

	t.Run("register errors", func(t *testing.T) {
		v := newValidator(t)
		if err := v.Register("digits_only", isDigits, ""); err != nil {
			t.Fatalf("first Register: %v", err)
		}
		cases := []struct {
			name string
			tag  string
			fn   validator.Func
		}{
			{"empty tag", "", isDigits},
			{"uppercase start", "Digits", isDigits},
			{"digit start", "1digit", isDigits},
			{"hyphen", "digits-only", isDigits},
			{"space", "digits only", isDigits},
			{"nil fn", "new_rule", nil},
			{"duplicate custom", "digits_only", isDigits},
			{"builtin required", "required", isDigits},
			{"builtin email", "email", isDigits},
			{"builtin mobile", "mobile", isDigits},
			{"builtin id_card", "id_card", isDigits},
			{"builtin alpha", "alpha", isDigits},
			{"builtin diver", "dive", isDigits},
		}
		for _, tc := range cases {
			if err := v.Register(tc.tag, tc.fn, "x"); err == nil {
				t.Fatalf("%s: Register(%q) should error", tc.name, tc.tag)
			}
		}
	})

	t.Run("message lookup order for custom rules", func(t *testing.T) {
		type req struct {
			Code string `json:"code" binding:"digits_only"`
		}
		// Translator custom key wins.
		tr, err := i18n.New("zh-CN", "en")
		if err != nil {
			t.Fatalf("i18n.New: %v", err)
		}
		if err := tr.Add("zh-CN", "validation.custom.code.digits_only", "custom-field"); err != nil {
			t.Fatalf("tr.Add: %v", err)
		}
		if err := tr.Add("zh-CN", "validation.digits_only", "custom-rule"); err != nil {
			t.Fatalf("tr.Add: %v", err)
		}
		v := newValidator(t, WithTranslator(tr))
		if err := v.Register("digits_only", isDigits, "fallback"); err != nil {
			t.Fatalf("Register: %v", err)
		}
		if got := errorByField(t, v.Validate(context.Background(), &req{Code: "x"}), "code").Message; got != "custom-field" {
			t.Fatalf("custom key message = %q", got)
		}

		// Rule-level translator key wins over fallback.
		tr2, _ := i18n.New("zh-CN", "en")
		_ = tr2.Add("zh-CN", "validation.digits_only", "custom-rule")
		v2 := newValidator(t, WithTranslator(tr2))
		_ = v2.Register("digits_only", isDigits, "fallback")
		if got := errorByField(t, v2.Validate(context.Background(), &req{Code: "x"}), "code").Message; got != "custom-rule" {
			t.Fatalf("rule message = %q", got)
		}

		// Fallback message when Translator has no key.
		tr3, _ := i18n.New("zh-CN", "en")
		v3 := newValidator(t, WithTranslator(tr3))
		_ = v3.Register("digits_only", isDigits, "fallback")
		if got := errorByField(t, v3.Validate(context.Background(), &req{Code: "x"}), "code").Message; got != "fallback" {
			t.Fatalf("fallback message = %q", got)
		}

		// No fallback message -> generic invalid.
		v4 := newValidator(t)
		_ = v4.Register("digits_only", isDigits, "")
		if got := errorByField(t, v4.Validate(context.Background(), &req{Code: "x"}), "code").Message; got != "格式不正确" {
			t.Fatalf("generic message = %q", got)
		}
	})
}

func TestMessages(t *testing.T) {
	t.Run("built-in zh-CN and en messages", func(t *testing.T) {
		type req struct {
			Required string `json:"required" binding:"required"`
			Email    string `json:"email" binding:"email"`
			Min      string `json:"min" binding:"min=3"`
			Max      string `json:"max" binding:"max=2"`
			Len      string `json:"len" binding:"len=4"`
			Oneof    string `json:"oneof" binding:"oneof=cat dog"`
			Gt       int    `json:"gt" binding:"gt=5"`
			Gte      int    `json:"gte" binding:"gte=5"`
			Lt       int    `json:"lt" binding:"lt=5"`
			Lte      int    `json:"lte" binding:"lte=5"`
			Numeric  string `json:"numeric" binding:"numeric"`
			URL      string `json:"url" binding:"url"`
			UUID     string `json:"uuid" binding:"uuid"`
			Mobile   string `json:"mobile" binding:"mobile"`
			IDCard   string `json:"id_card" binding:"id_card"`
			Alpha    string `json:"alpha" binding:"alpha"`
		}
		bad := &req{
			Email:   "bad",
			Min:     "ab",
			Max:     "abc",
			Len:     "ab",
			Oneof:   "bird",
			Gt:      1,
			Gte:     1,
			Lt:      10,
			Lte:     10,
			Numeric: "x",
			URL:     "not a url",
			UUID:    "bad",
			Mobile:  "123",
			IDCard:  "123",
			Alpha:   "123",
		}

		zh := newValidator(t)
		err := zh.Validate(context.Background(), bad)
		fields := make(map[string]FieldError)
		for _, f := range fieldErrors(t, err).Fields {
			fields[f.Field] = f
		}
		zhWant := map[string]string{
			"required": "不能为空",
			"email":    "邮箱格式不正确",
			"min":      "长度不能少于 3",
			"max":      "长度不能超过 2",
			"len":      "长度必须为 4",
			"oneof":    "必须是 cat dog 之一",
			"gt":       "必须大于 5",
			"gte":      "必须大于等于 5",
			"lt":       "必须小于 5",
			"lte":      "必须小于等于 5",
			"numeric":  "必须是数字",
			"url":      "URL 格式不正确",
			"uuid":     "UUID 格式不正确",
			"mobile":   "手机号格式不正确",
			"id_card":  "身份证号格式不正确",
			"alpha":    "格式不正确",
		}
		for field, want := range zhWant {
			f, ok := fields[field]
			if !ok {
				t.Fatalf("missing zh field %q; got %+v", field, fields)
			}
			if f.Message != want {
				t.Fatalf("zh %s message = %q, want %q", field, f.Message, want)
			}
		}

		en := newValidator(t, WithDefaultLocale("en"))
		err = en.Validate(context.Background(), bad)
		fields = make(map[string]FieldError)
		for _, f := range fieldErrors(t, err).Fields {
			fields[f.Field] = f
		}
		enWant := map[string]string{
			"required": "is required",
			"email":    "must be a valid email address",
			"min":      "must be at least 3 characters",
			"max":      "must be at most 2 characters",
			"len":      "must be exactly 4 characters",
			"oneof":    "must be one of cat dog",
			"gt":       "must be greater than 5",
			"gte":      "must be greater than or equal to 5",
			"lt":       "must be less than 5",
			"lte":      "must be less than or equal to 5",
			"numeric":  "must be a number",
			"url":      "must be a valid URL",
			"uuid":     "must be a valid UUID",
			"mobile":   "must be a valid mobile number",
			"id_card":  "must be a valid ID card number",
			"alpha":    "is invalid",
		}
		for field, want := range enWant {
			f, ok := fields[field]
			if !ok {
				t.Fatalf("missing en field %q; got %+v", field, fields)
			}
			if f.Message != want {
				t.Fatalf("en %s message = %q, want %q", field, f.Message, want)
			}
		}
	})

	t.Run("translator priority and placeholders", func(t *testing.T) {
		tr, err := i18n.New("zh-CN", "en")
		if err != nil {
			t.Fatalf("i18n.New: %v", err)
		}
		for key, msg := range map[string]string{
			"validation.custom.email.email": "自定义邮箱",
			"validation.email":              "通用邮箱",
			"validation.required":           ":attribute 不能为空",
			"validation.min":                ":attribute 至少 :min 位 (:param)",
			"validation.attributes.email":   "邮箱地址",
			"validation.attributes.mobile":  "手机号",
			"validation.attributes.name":    "名字",
		} {
			if err := tr.Add("zh-CN", key, msg); err != nil {
				t.Fatalf("tr.Add(%s): %v", key, err)
			}
		}
		type req struct {
			Name   string `json:"name" binding:"required"`
			Email  string `json:"email" binding:"email"`
			Mobile string `json:"mobile" binding:"required,mobile"`
			Code   string `json:"code" binding:"min=3"`
		}
		v := newValidator(t, WithTranslator(tr), WithDefaultLocale("zh-CN"))
		err = v.Validate(context.Background(), &req{Email: "bad", Mobile: "123", Code: "ab"})
		fields := map[string]FieldError{}
		for _, f := range fieldErrors(t, err).Fields {
			fields[f.Field] = f
		}
		if got := fields["email"].Message; got != "自定义邮箱" {
			t.Fatalf("custom priority message = %q", got)
		}
		if got := fields["name"].Message; got != "名字 不能为空" {
			t.Fatalf("required attribute message = %q", got)
		}
		if got := fields["mobile"].Message; got != "手机号格式不正确" {
			t.Fatalf("built-in mobile message should win over required: %q", got)
		}
		if got := fields["code"].Message; got != "code 至少 3 位 (3)" {
			t.Fatalf("min placeholders message = %q", got)
		}
	})

	t.Run("translator missing keys fall back to built-in", func(t *testing.T) {
		tr, _ := i18n.New("zh-CN", "en")
		v := newValidator(t, WithTranslator(tr), WithDefaultLocale("zh-CN"))
		type req struct {
			Name string `json:"name" binding:"required"`
		}
		err := v.Validate(context.Background(), &req{})
		if got := errorByField(t, err, "name").Message; got != "不能为空" {
			t.Fatalf("empty translator should fall back to built-in, got %q", got)
		}
	})

	t.Run("nested field attribute lookup", func(t *testing.T) {
		tr, _ := i18n.New("zh-CN", "en")
		if err := tr.Add("zh-CN", "validation.attributes.address.city", "城市"); err != nil {
			t.Fatalf("tr.Add: %v", err)
		}
		if err := tr.Add("zh-CN", "validation.required", ":attribute 不能为空"); err != nil {
			t.Fatalf("tr.Add: %v", err)
		}
		type address struct {
			City string `json:"city" binding:"required"`
		}
		type req struct {
			Address address `json:"address"`
		}
		v := newValidator(t, WithTranslator(tr))
		err := v.Validate(context.Background(), &req{})
		f := errorByField(t, err, "address.city")
		if f.Message != "城市 不能为空" {
			t.Fatalf("nested attribute message = %q", f.Message)
		}
	})
}

func TestI18n(t *testing.T) {
	type req struct {
		Name   string `json:"name" binding:"required"`
		Mobile string `json:"mobile" binding:"mobile"`
	}

	t.Run("no translator defaults to zh-CN", func(t *testing.T) {
		v := newValidator(t)
		err := v.Validate(context.Background(), &req{})
		if got := errorByField(t, err, "name").Message; got != "不能为空" {
			t.Fatalf("default message = %q", got)
		}
	})

	t.Run("translator default locale is used without WithDefaultLocale", func(t *testing.T) {
		tr, err := i18n.New("en", "zh-CN")
		if err != nil {
			t.Fatalf("i18n.New: %v", err)
		}
		v := newValidator(t, WithTranslator(tr))
		err = v.Validate(context.Background(), &req{})
		if got := errorByField(t, err, "name").Message; got != "is required" {
			t.Fatalf("translator default locale message = %q", got)
		}
	})

	t.Run("context locale overrides defaults", func(t *testing.T) {
		tr, _ := i18n.New("zh-CN", "en")
		v := newValidator(t, WithTranslator(tr))
		err := v.Validate(i18n.WithLocale(context.Background(), "en"), &req{Mobile: "123"})
		if got := errorByField(t, err, "mobile").Message; got != "must be a valid mobile number" {
			t.Fatalf("ctx en message = %q", got)
		}
		err = v.Validate(i18n.WithLocale(context.Background(), "zh-CN"), &req{Mobile: "123"})
		if got := errorByField(t, err, "mobile").Message; got != "手机号格式不正确" {
			t.Fatalf("ctx zh-CN message = %q", got)
		}
	})

	t.Run("WithDefaultLocale overrides translator default", func(t *testing.T) {
		tr, _ := i18n.New("zh-CN", "en")
		v := newValidator(t, WithTranslator(tr), WithDefaultLocale("en"))
		err := v.Validate(context.Background(), &req{})
		if got := errorByField(t, err, "name").Message; got != "is required" {
			t.Fatalf("WithDefaultLocale en message = %q", got)
		}
	})

	t.Run("empty WithDefaultLocale means zh-CN", func(t *testing.T) {
		tr, _ := i18n.New("en", "zh-CN")
		v := newValidator(t, WithTranslator(tr), WithDefaultLocale(""))
		err := v.Validate(context.Background(), &req{})
		if got := errorByField(t, err, "name").Message; got != "不能为空" {
			t.Fatalf("empty WithDefaultLocale message = %q", got)
		}
	})

	t.Run("translator fallback locale is honored", func(t *testing.T) {
		tr, _ := i18n.New("zh-CN", "en")
		if err := tr.Add("en", "validation.required", ":attribute is required"); err != nil {
			t.Fatalf("tr.Add: %v", err)
		}
		if err := tr.Add("en", "validation.attributes.name", "name field"); err != nil {
			t.Fatalf("tr.Add: %v", err)
		}
		v := newValidator(t, WithTranslator(tr))
		// zh-CN has no validation.required; Translator falls back to en.
		err := v.Validate(context.Background(), &req{})
		if got := errorByField(t, err, "name").Message; got != "name field is required" {
			t.Fatalf("translator fallback message = %q", got)
		}
	})

	t.Run("nil translator option is ignored", func(t *testing.T) {
		v := newValidator(t, WithTranslator(nil))
		err := v.Validate(context.Background(), &req{})
		if got := errorByField(t, err, "name").Message; got != "不能为空" {
			t.Fatalf("nil translator message = %q", got)
		}
	})

	t.Run("wrapped validation errors still translate", func(t *testing.T) {
		v := newValidator(t)
		raw := v.Struct(&req{})
		err := fmt.Errorf("bind failed: %w", raw)
		verrs, ok := v.Errors(i18n.WithLocale(context.Background(), "en"), err)
		if !ok || verrs.Fields[0].Message != "is required" {
			t.Fatalf("wrapped errors = %+v, %v", verrs, ok)
		}
	})
}

func TestGin(t *testing.T) {
	type req struct {
		Name string `json:"name" binding:"required"`
	}

	activeMu.Lock()
	savedActive, savedGin := active, binding.Validator
	active = nil
	activeMu.Unlock()
	t.Cleanup(func() {
		activeMu.Lock()
		active = savedActive
		binding.Validator = savedGin
		activeMu.Unlock()
	})

	t.Run("InstallGin rejects nil", func(t *testing.T) {
		if err := InstallGin(nil); err == nil {
			t.Fatal("InstallGin(nil) should error")
		}
	})

	t.Run("Translate lazily creates a default validator", func(t *testing.T) {
		source := newValidator(t)
		raw := source.Struct(&req{})
		verrs, ok := Translate(context.Background(), raw)
		if !ok || verrs == nil {
			t.Fatalf("Translate = %v, %v", verrs, ok)
		}
		if verrs.Fields[0].Message != "不能为空" {
			t.Fatalf("lazy default message = %q", verrs.Fields[0].Message)
		}
		if _, ok := Translate(context.Background(), errors.New("not validation")); ok {
			t.Fatal("Translate should reject non-validation errors")
		}
	})

	t.Run("concurrent lazy initialization", func(t *testing.T) {
		activeMu.Lock()
		active = nil
		activeMu.Unlock()
		source := newValidator(t)
		raw := source.Struct(&req{})
		errCh := make(chan error, 8)
		var wg sync.WaitGroup
		for range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				verrs, ok := Translate(context.Background(), raw)
				if !ok || len(verrs.Fields) != 1 || verrs.Fields[0].Message != "不能为空" {
					errCh <- fmt.Errorf("concurrent lazy Translate: %+v, %v", verrs, ok)
				}
			}()
		}
		wg.Wait()
		close(errCh)
		for err := range errCh {
			t.Fatal(err)
		}
	})

	t.Run("gin ShouldBindJSON uses installed validator", func(t *testing.T) {
		gin.SetMode(gin.TestMode)
		tr, err := i18n.New("zh-CN", "en")
		if err != nil {
			t.Fatalf("i18n.New: %v", err)
		}
		v := newValidator(t, WithTranslator(tr))
		usernameSafe := func(fl validator.FieldLevel) bool {
			s := fl.Field().String()
			for i := range len(s) {
				c := s[i]
				if !('a' <= c && c <= 'z') && !('A' <= c && c <= 'Z') && !('0' <= c && c <= '9') && c != '_' {
					return false
				}
			}
			return s != ""
		}
		if err := v.Register("username_safe", usernameSafe, "用户名只能包含字母、数字和下划线"); err != nil {
			t.Fatalf("Register: %v", err)
		}
		if err := InstallGin(v); err != nil {
			t.Fatalf("InstallGin: %v", err)
		}
		engine, ok := binding.Validator.Engine().(*validator.Validate)
		if !ok || engine != v.engine {
			t.Fatalf("binding.Validator.Engine() = %T, want installed engine", binding.Validator.Engine())
		}

		type createReq struct {
			Username string `json:"username" binding:"required,username_safe"`
			Email    string `json:"email" binding:"required,email"`
			Mobile   string `json:"mobile" binding:"required,mobile"`
		}
		var bindErr error
		r := gin.New()
		r.POST("/users", func(c *gin.Context) {
			var req createReq
			if err := c.ShouldBindJSON(&req); err != nil {
				bindErr = err
				c.Status(http.StatusOK)
				return
			}
			c.Status(http.StatusNoContent)
		})
		httpReq := httptest.NewRequest(http.MethodPost, "/users",
			strings.NewReader(`{"username":"bad!","email":"bad","mobile":"12345"}`))
		httpReq.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(httptest.NewRecorder(), httpReq)

		if bindErr == nil {
			t.Fatal("ShouldBindJSON should return validation errors")
		}
		var raw validator.ValidationErrors
		if !errors.As(bindErr, &raw) {
			t.Fatalf("bind error = %T, want validator.ValidationErrors", bindErr)
		}
		if len(raw) != 3 {
			t.Fatalf("got %d field errors, want 3: %v", len(raw), raw)
		}
		if raw[0].Field() != "username" || raw[0].Tag() != "username_safe" {
			t.Fatalf("first error = field %q tag %q", raw[0].Field(), raw[0].Tag())
		}
		if raw[1].Field() != "email" || raw[1].Tag() != "email" {
			t.Fatalf("second error = field %q tag %q", raw[1].Field(), raw[1].Tag())
		}
		if raw[2].Field() != "mobile" || raw[2].Tag() != "mobile" {
			t.Fatalf("third error = field %q tag %q", raw[2].Field(), raw[2].Tag())
		}

		en, ok := Translate(i18n.WithLocale(context.Background(), "en"), bindErr)
		if !ok {
			t.Fatal("Translate should accept gin validation errors")
		}
		want := "username: 用户名只能包含字母、数字和下划线; email: must be a valid email address; mobile: must be a valid mobile number"
		if en.Error() != want {
			t.Fatalf("translated = %q, want %q", en.Error(), want)
		}
		zh, ok := Translate(context.Background(), bindErr)
		if !ok || zh.Fields[1].Message != "邮箱格式不正确" {
			t.Fatalf("zh translation = %+v, %v", zh, ok)
		}
	})

	t.Run("Translate uses active validator and install replaces it", func(t *testing.T) {
		v := newValidator(t, WithDefaultLocale("en"))
		if err := InstallGin(v); err != nil {
			t.Fatalf("InstallGin: %v", err)
		}
		raw := v.Struct(&req{})
		verrs, ok := Translate(context.Background(), raw)
		if !ok || verrs.Fields[0].Message != "is required" {
			t.Fatalf("active en translation = %+v, %v", verrs, ok)
		}

		existing := &Errors{Fields: []FieldError{{Field: "x", Rule: "r", Message: "m"}}}
		same, ok := Translate(context.Background(), existing)
		if !ok || same != existing {
			t.Fatal("Translate should return an existing *Errors unchanged")
		}

		if err := InstallGin(nil); err == nil {
			t.Fatal("InstallGin(nil) should error")
		}
		verrs, ok = Translate(context.Background(), raw)
		if !ok || verrs.Fields[0].Message != "is required" {
			t.Fatalf("failed InstallGin should keep active validator: %+v, %v", verrs, ok)
		}

		zh := newValidator(t, WithDefaultLocale("zh-CN"))
		if err := InstallGin(zh); err != nil {
			t.Fatalf("InstallGin replace: %v", err)
		}
		verrs, ok = Translate(context.Background(), zh.Struct(&req{}))
		if !ok || verrs.Fields[0].Message != "不能为空" {
			t.Fatalf("replaced active translation = %+v, %v", verrs, ok)
		}
	})

	t.Run("concurrent Translate and Validate", func(t *testing.T) {
		tr, err := i18n.New("zh-CN", "en")
		if err != nil {
			t.Fatalf("i18n.New: %v", err)
		}
		v := newValidator(t, WithTranslator(tr))
		if err := InstallGin(v); err != nil {
			t.Fatalf("InstallGin: %v", err)
		}
		raw := v.Struct(&req{})
		ctx := i18n.WithLocale(context.Background(), "en")
		errCh := make(chan error, 16)
		var wg sync.WaitGroup
		for range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for range 100 {
					if verrs, ok := Translate(ctx, raw); !ok || len(verrs.Fields) != 1 || verrs.Fields[0].Message != "is required" {
						errCh <- fmt.Errorf("concurrent Translate: %+v, %v", verrs, ok)
						return
					}
					if err := v.Validate(ctx, &req{}); err == nil {
						errCh <- errors.New("concurrent Validate returned nil")
						return
					}
				}
			}()
		}
		wg.Wait()
		close(errCh)
		for err := range errCh {
			t.Fatal(err)
		}
	})
}
