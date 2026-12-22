package console

import (
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

// Context is the per-invocation runtime handed to Command.Run.
type Context struct {
	args     []string
	in       io.Reader
	out, err io.Writer
}

func (c *Context) Args() []string { return c.args }

func (c *Context) NArg() int { return len(c.args) }

// Arg returns the i-th positional argument, or "" when out of range.
func (c *Context) Arg(i int) string {
	if i < 0 || i >= len(c.args) {
		return ""
	}
	return c.args[i]
}

func (c *Context) Stdin() io.Reader  { return c.in }
func (c *Context) Stdout() io.Writer { return c.out }
func (c *Context) Stderr() io.Writer { return c.err }

func (c *Context) Line(args ...any) { fmt.Fprintln(c.out, args...) }

func (c *Context) Linef(format string, args ...any) {
	fmt.Fprintln(c.out, fmt.Sprintf(format, args...))
}

func (c *Context) Error(args ...any) { fmt.Fprintln(c.err, args...) }

func (c *Context) Errorf(format string, args ...any) {
	fmt.Fprintln(c.err, fmt.Sprintf(format, args...))
}

// Table writes headers and rows left-aligned with two spaces between columns.
// Extra row cells beyond headers are ignored; missing cells are empty strings.
func (c *Context) Table(headers []string, rows [][]string) {
	if len(headers) == 0 {
		return
	}
	widths := make([]int, len(headers))
	for i, h := range headers {
		widths[i] = utf8.RuneCountInString(h)
	}
	for _, row := range rows {
		for i := 0; i < len(headers) && i < len(row); i++ {
			if n := utf8.RuneCountInString(row[i]); n > widths[i] {
				widths[i] = n
			}
		}
	}
	writeRow := func(cells []string) {
		parts := make([]string, len(headers))
		for i := range headers {
			cell := ""
			if i < len(cells) {
				cell = cells[i]
			}
			pad := widths[i] - utf8.RuneCountInString(cell)
			if pad < 0 {
				pad = 0
			}
			parts[i] = cell + strings.Repeat(" ", pad)
		}
		fmt.Fprintln(c.out, strings.Join(parts, "  "))
	}
	writeRow(headers)
	for _, row := range rows {
		writeRow(row)
	}
}
