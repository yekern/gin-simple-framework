package validation

import (
	"strings"

	"github.com/go-playground/validator/v10"
)

var zhMessages = map[string]string{
	"required": "不能为空",
	"email":    "邮箱格式不正确",
	"min":      "长度不能少于 :min",
	"max":      "长度不能超过 :max",
	"len":      "长度必须为 :len",
	"oneof":    "必须是 :param 之一",
	"gt":       "必须大于 :param",
	"gte":      "必须大于等于 :param",
	"lt":       "必须小于 :param",
	"lte":      "必须小于等于 :param",
	"numeric":  "必须是数字",
	"url":      "URL 格式不正确",
	"uuid":     "UUID 格式不正确",
	"mobile":   "手机号格式不正确",
	"id_card":  "身份证号格式不正确",
	"invalid":  "格式不正确",
}

var enMessages = map[string]string{
	"required": "is required",
	"email":    "must be a valid email address",
	"min":      "must be at least :min characters",
	"max":      "must be at most :max characters",
	"len":      "must be exactly :len characters",
	"oneof":    "must be one of :param",
	"gt":       "must be greater than :param",
	"gte":      "must be greater than or equal to :param",
	"lt":       "must be less than :param",
	"lte":      "must be less than or equal to :param",
	"numeric":  "must be a number",
	"url":      "must be a valid URL",
	"uuid":     "must be a valid UUID",
	"mobile":   "must be a valid mobile number",
	"id_card":  "must be a valid ID card number",
	"invalid":  "is invalid",
}

func builtinMessages(locale string) map[string]string {
	normalized := strings.ToLower(strings.ReplaceAll(locale, "_", "-"))
	if normalized == "zh" || strings.HasPrefix(normalized, "zh-") {
		return zhMessages
	}
	return enMessages
}

// translateFieldError builds one FieldError for locale, using the message
// lookup order: translator custom -> translator rule -> built-in table ->
// custom fallbackMessage -> generic invalid.
func (v *Validator) translateFieldError(locale string, fe validator.FieldError) FieldError {
	field := fieldPath(fe)
	rule := fe.Tag()
	param := fe.Param()

	attribute := field
	if v.translator != nil {
		if name, ok := v.translator.Lookup(locale, "validation.attributes."+field); ok {
			attribute = name
		}
	}

	template := v.messageTemplate(locale, field, rule)
	params := map[string]string{
		"attribute": attribute,
		"param":     param,
	}
	if param != "" {
		params[rule] = param
	}
	return FieldError{
		Field:   field,
		Rule:    rule,
		Param:   param,
		Message: replacePlaceholders(template, params),
	}
}

func (v *Validator) messageTemplate(locale, field, rule string) string {
	table := builtinMessages(locale)
	if v.translator != nil {
		if message, ok := v.translator.Lookup(locale, "validation.custom."+field+"."+rule); ok {
			return message
		}
		if message, ok := v.translator.Lookup(locale, "validation."+rule); ok {
			return message
		}
	}
	if message, ok := table[rule]; ok {
		return message
	}
	v.mu.RLock()
	fallback, ok := v.fallbackMessages[rule]
	v.mu.RUnlock()
	if ok && fallback != "" {
		return fallback
	}
	return table["invalid"]
}

// replacePlaceholders substitutes :name placeholders in a single pass, reading
// each name whole so longer names win, and never rescanning substituted values.
func replacePlaceholders(template string, params map[string]string) string {
	if len(params) == 0 {
		return template
	}
	var b strings.Builder
	b.Grow(len(template))
	for i := 0; i < len(template); {
		if template[i] != ':' {
			b.WriteByte(template[i])
			i++
			continue
		}
		if i+1 >= len(template) || !isPlaceholderStart(template[i+1]) {
			b.WriteByte(template[i])
			i++
			continue
		}
		j := i + 1
		for j < len(template) && isPlaceholderPart(template[j]) {
			j++
		}
		name := template[i+1 : j]
		if value, ok := params[name]; ok {
			b.WriteString(value)
		} else {
			b.WriteString(template[i:j])
		}
		i = j
	}
	return b.String()
}

func isPlaceholderStart(c byte) bool {
	return c == '_' || ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z')
}

func isPlaceholderPart(c byte) bool {
	return isPlaceholderStart(c) || ('0' <= c && c <= '9')
}
