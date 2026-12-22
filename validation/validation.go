// Package validation wraps go-playground/validator/v10 with gin's binding tag,
// json field names, built-in mobile/id_card rules, and translatable errors.
package validation

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"sync"

	"github.com/gin-gonic/gin/binding"
	"github.com/go-playground/validator/v10"
	"github.com/yekern/gin-simple-framework/i18n"
)

var customTagRe = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

var (
	activeMu sync.RWMutex
	active   *Validator
)

// Validator wraps a validator/v10 engine configured with the binding tag and
// json field names, plus message translation state.
type Validator struct {
	engine        *validator.Validate
	translator    *i18n.Translator
	defaultLocale string

	mu               sync.RWMutex
	fallbackMessages map[string]string
}

type options struct {
	translator       *i18n.Translator
	defaultLocale    string
	defaultLocaleSet bool
}

// Option configures New.
type Option func(*options)

// WithTranslator makes error messages go through t. A nil translator is
// treated as if the option were not passed.
func WithTranslator(t *i18n.Translator) Option {
	return func(o *options) {
		if t != nil {
			o.translator = t
		}
	}
}

// WithDefaultLocale sets the locale used when the context carries none. An
// empty locale means zh-CN.
func WithDefaultLocale(locale string) Option {
	return func(o *options) {
		o.defaultLocale = locale
		o.defaultLocaleSet = true
	}
}

// New creates a Validator. The engine reads the binding tag and json field
// names, and registers the mobile and id_card rules.
func New(opts ...Option) (*Validator, error) {
	var o options
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	locale := "zh-CN"
	if o.defaultLocaleSet {
		if o.defaultLocale != "" {
			locale = o.defaultLocale
		}
	} else if o.translator != nil {
		locale = o.translator.DefaultLocale()
	}

	engine := validator.New()
	engine.SetTagName("binding")
	engine.RegisterTagNameFunc(jsonFieldName)
	if err := engine.RegisterValidation("mobile", validateMobile); err != nil {
		return nil, fmt.Errorf("validation: register mobile rule: %w", err)
	}
	if err := engine.RegisterValidation("id_card", validateIDCard); err != nil {
		return nil, fmt.Errorf("validation: register id_card rule: %w", err)
	}

	return &Validator{
		engine:           engine,
		translator:       o.translator,
		defaultLocale:    locale,
		fallbackMessages: make(map[string]string),
	}, nil
}

// Register adds a custom validation rule. The tag must match
// ^[a-z][a-z0-9_]*$, must not collide with a built-in or already registered
// tag, and fn must not be nil. fallbackMessage is used when neither the
// translator nor the built-in tables provide a message for the rule.
func (v *Validator) Register(tag string, fn validator.Func, fallbackMessage string) error {
	if tag == "" {
		return errors.New("validation: tag must not be empty")
	}
	if !customTagRe.MatchString(tag) {
		return fmt.Errorf("validation: invalid tag %q: must match ^[a-z][a-z0-9_]*$", tag)
	}
	if fn == nil {
		return errors.New("validation: validation function must not be nil")
	}
	if isBuiltInTag(tag) {
		return fmt.Errorf("validation: tag %q conflicts with a built-in rule", tag)
	}

	v.mu.Lock()
	defer v.mu.Unlock()
	if _, exists := v.fallbackMessages[tag]; exists {
		return fmt.Errorf("validation: tag %q is already registered", tag)
	}
	if err := v.engine.RegisterValidation(tag, fn); err != nil {
		return fmt.Errorf("validation: register %q: %w", tag, err)
	}
	v.fallbackMessages[tag] = fallbackMessage
	return nil
}

// Validate checks value and returns nil on success, *Errors with translated
// messages on validation failure, or a plain error for invalid usage.
func (v *Validator) Validate(ctx context.Context, value any) error {
	err := v.Struct(value)
	if err == nil {
		return nil
	}
	var fieldErrs validator.ValidationErrors
	if errors.As(err, &fieldErrs) {
		if translated, ok := v.Errors(ctx, fieldErrs); ok {
			return translated
		}
	}
	return err
}

// Struct runs the validation rules without translating the errors and returns
// the raw validator/v10 result. Invalid rule definitions that make
// validator/v10 panic are reported as an InvalidValidationError instead.
func (v *Validator) Struct(value any) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("validation: invalid usage or rule definition: %w", &validator.InvalidValidationError{Type: reflect.TypeOf(value)})
		}
	}()
	return v.engine.Struct(value)
}

// Errors translates validation errors into *Errors. It accepts
// validator.ValidationErrors or an existing *Errors; any other error returns
// (nil, false).
func (v *Validator) Errors(ctx context.Context, err error) (*Errors, bool) {
	if err == nil {
		return nil, false
	}
	var existing *Errors
	if errors.As(err, &existing) {
		return existing, true
	}
	var fieldErrs validator.ValidationErrors
	if !errors.As(err, &fieldErrs) {
		return nil, false
	}
	locale := v.resolveLocale(ctx)
	out := &Errors{Fields: make([]FieldError, 0, len(fieldErrs))}
	for _, fe := range fieldErrs {
		out.Fields = append(out.Fields, v.translateFieldError(locale, fe))
	}
	return out, true
}

func (v *Validator) resolveLocale(ctx context.Context) string {
	if ctx != nil {
		if locale, ok := i18n.Locale(ctx); ok && locale != "" {
			return locale
		}
	}
	if v.defaultLocale != "" {
		return v.defaultLocale
	}
	if v.translator != nil {
		return v.translator.DefaultLocale()
	}
	return "zh-CN"
}

// Errors holds translated validation errors in validator order.
type Errors struct {
	Fields []FieldError
}

// Error joins "Field: Message" entries with "; ".
func (e *Errors) Error() string {
	if e == nil {
		return ""
	}
	var b strings.Builder
	for i, f := range e.Fields {
		if i > 0 {
			b.WriteString("; ")
		}
		b.WriteString(f.Field)
		b.WriteString(": ")
		b.WriteString(f.Message)
	}
	return b.String()
}

// FieldError describes one failed field rule.
type FieldError struct {
	Field   string // json field path: address.city, items[0].name
	Rule    string // binding rule name, e.g. required, email, mobile, min
	Param   string // rule parameter, e.g. min=8 -> "8"; empty when none
	Message string // translated message without the field prefix
}

// InstallGin installs v as gin's global binding validator and as the active
// validator used by package-level Translate. It replaces any previously
// installed validator. Call it during startup before serving requests; gin
// reads binding.Validator without synchronization. v must not be nil.
func InstallGin(v *Validator) error {
	if v == nil {
		return errors.New("validation: InstallGin requires a non-nil validator")
	}
	activeMu.Lock()
	active = v
	binding.Validator = &ginValidator{v: v}
	activeMu.Unlock()
	return nil
}

// Translate translates err with the active validator installed by InstallGin.
// When no validator has been installed, a default validator is created lazily.
// Non-validation errors return (nil, false).
func Translate(ctx context.Context, err error) (*Errors, bool) {
	v := activeOrNew()
	if v == nil {
		return nil, false
	}
	return v.Errors(ctx, err)
}

func activeOrNew() *Validator {
	activeMu.RLock()
	v := active
	activeMu.RUnlock()
	if v != nil {
		return v
	}
	activeMu.Lock()
	defer activeMu.Unlock()
	if active == nil {
		created, err := New()
		if err != nil {
			return nil
		}
		active = created
	}
	return active
}

type ginValidator struct {
	v *Validator
}

var _ binding.StructValidator = (*ginValidator)(nil)

func (g *ginValidator) ValidateStruct(obj any) error {
	if obj == nil {
		return nil
	}
	value := reflect.ValueOf(obj)
	switch value.Kind() {
	case reflect.Ptr:
		if value.IsNil() {
			return nil
		}
		return g.ValidateStruct(value.Elem().Interface())
	case reflect.Struct:
		return g.v.Struct(obj)
	case reflect.Slice, reflect.Array:
		var errs binding.SliceValidationError
		for i := range value.Len() {
			if err := g.ValidateStruct(value.Index(i).Interface()); err != nil {
				errs = append(errs, err)
			}
		}
		if len(errs) == 0 {
			return nil
		}
		return errs
	default:
		return nil
	}
}

func (g *ginValidator) Engine() any {
	return g.v.engine
}

func jsonFieldName(fld reflect.StructField) string {
	name := strings.SplitN(fld.Tag.Get("json"), ",", 2)[0]
	if name == "" || name == "-" {
		return fld.Name
	}
	return name
}

// fieldPath drops the root struct name from validator's tag-based namespace.
func fieldPath(fe validator.FieldError) string {
	ns := fe.Namespace()
	if i := strings.IndexByte(ns, '.'); i >= 0 && i+1 < len(ns) {
		return ns[i+1:]
	}
	return fe.Field()
}
