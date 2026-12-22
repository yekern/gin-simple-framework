package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/yekern/gin-simple-framework/validation"
)

const (
	codeSuccess          = 0
	codeBadRequest       = 40000
	codePayloadTooLarge  = 41300
	codeValidationFailed = 42200
	codeTimeout          = 50400
	codeInternal         = 50000
)

const (
	successMsg         = "success"
	badRequestMsg      = "请求参数格式错误"
	payloadTooLargeMsg = "请求体过大"
	timeoutMsg         = "请求超时"
	internalErrorMsg   = "系统内部错误"
)

// BizError is a business error whose Code and Msg are returned to the client
// as-is. Ordinary errors are treated as unknown internal failures.
type BizError struct {
	Code  int
	Msg   string
	Cause error
}

// NewBizError creates a BizError with code and msg.
func NewBizError(code int, msg string) *BizError {
	return &BizError{Code: code, Msg: msg}
}

// Error returns Msg, falling back to the cause or a generic description.
func (e *BizError) Error() string {
	if e == nil {
		return "<nil>"
	}
	if e.Msg != "" {
		return e.Msg
	}
	if e.Cause != nil {
		return e.Cause.Error()
	}
	return fmt.Sprintf("biz error %d", e.Code)
}

// Unwrap returns Cause so errors.Is/errors.As can inspect it.
func (e *BizError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

type failure struct {
	code     int
	msg      string
	logError error
	logLevel slog.Level
}

func classifyFailure(ctx context.Context, err error, debug bool) failure {
	if err == nil {
		return failure{code: codeInternal, msg: internalErrorMsg, logLevel: slog.LevelError}
	}

	var maxBytesErr *http.MaxBytesError
	if errors.As(err, &maxBytesErr) {
		return failure{code: codePayloadTooLarge, msg: payloadTooLargeMsg, logError: err, logLevel: slog.LevelWarn}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return failure{code: codeTimeout, msg: timeoutMsg, logError: err, logLevel: slog.LevelError}
	}
	if verrs, ok := validation.Translate(ctx, err); ok {
		return failure{code: codeValidationFailed, msg: verrs.Error(), logError: err, logLevel: slog.LevelWarn}
	}
	if isBindingFormatError(err) {
		return failure{code: codeBadRequest, msg: badRequestMsg, logError: err, logLevel: slog.LevelWarn}
	}

	var bizErr *BizError
	if errors.As(err, &bizErr) {
		logError := err
		if bizErr.Cause != nil {
			logError = bizErr.Cause
		}
		level := slog.LevelWarn
		if bizErr.Code >= 50000 {
			level = slog.LevelError
		}
		return failure{code: bizErr.Code, msg: bizErr.Msg, logError: logError, logLevel: level}
	}

	msg := internalErrorMsg
	if debug {
		msg = err.Error()
	}
	return failure{code: codeInternal, msg: msg, logError: err, logLevel: slog.LevelError}
}

func isBindingFormatError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	var syntaxErr *json.SyntaxError
	var typeErr *json.UnmarshalTypeError
	var numErr *strconv.NumError
	var timeErr *time.ParseError
	var escapeErr *url.EscapeError
	return errors.As(err, &syntaxErr) ||
		errors.As(err, &typeErr) ||
		errors.As(err, &numErr) ||
		errors.As(err, &timeErr) ||
		errors.As(err, &escapeErr)
}
