package console

import "fmt"

// ExitError requests a specific process exit code.
type ExitError struct {
	Code int
	Err  error
}

func (e *ExitError) Error() string {
	if e.Err != nil {
		return e.Err.Error()
	}
	return fmt.Sprintf("exit status %d", e.Code)
}

func (e *ExitError) Unwrap() error { return e.Err }

// Exit exits with code without printing anything.
func Exit(code int) error { return &ExitError{Code: code} }

// Exitf exits with code and prints the formatted message to stderr.
func Exitf(code int, format string, args ...any) error {
	return &ExitError{Code: code, Err: fmt.Errorf(format, args...)}
}

// UsageError signals a usage mistake; Run maps it to exit code 2 and prints
// the command usage (or application usage when Command is empty).
type UsageError struct {
	Command string
	Msg     string
}

func (e *UsageError) Error() string {
	if e.Msg != "" {
		return e.Msg
	}
	return "usage error"
}

// Usagef builds a UsageError. Execute fills in Command from the running command.
func Usagef(format string, args ...any) error {
	return &UsageError{Msg: fmt.Sprintf(format, args...)}
}
