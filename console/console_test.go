package console

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/yekern/gin-simple-framework/logging"
)

type funcCommand struct {
	name string
	desc string
	run  func(ctx context.Context, c *Context) error
}

func (c *funcCommand) Name() string        { return c.name }
func (c *funcCommand) Description() string { return c.desc }
func (c *funcCommand) Run(ctx context.Context, cc *Context) error {
	if c.run == nil {
		return nil
	}
	return c.run(ctx, cc)
}

func newTestApp() (*Application, *bytes.Buffer, *bytes.Buffer, *bytes.Buffer) {
	in := &bytes.Buffer{}
	out := &bytes.Buffer{}
	errBuf := &bytes.Buffer{}
	app := New("testapp", "1.0.0", nil)
	app.SetIO(in, out, errBuf)
	return app, in, out, errBuf
}

func TestRegister(t *testing.T) {
	t.Run("new defaults", func(t *testing.T) {
		app := New("", "", nil)
		out := &bytes.Buffer{}
		app.SetIO(nil, out, nil)
		if err := app.Execute(context.Background(), []string{"--version"}); err != nil {
			t.Fatalf("execute --version: %v", err)
		}
		if got := out.String(); got != "app dev\n" {
			t.Fatalf("version output = %q, want %q", got, "app dev\n")
		}
	})

	t.Run("accepts valid commands", func(t *testing.T) {
		app, _, _, _ := newTestApp()
		if err := app.Register(
			&funcCommand{name: "greet"},
			&funcCommand{name: "db:migrate"},
			&funcCommand{name: "queue_work"},
			&funcCommand{name: "a-b"},
		); err != nil {
			t.Fatalf("register valid commands: %v", err)
		}
		for _, name := range []string{"greet", "db:migrate", "queue_work", "a-b"} {
			if _, ok := app.commands[name]; !ok {
				t.Fatalf("command %q not registered", name)
			}
		}
	})

	t.Run("rejects invalid batch atomically", func(t *testing.T) {
		cases := []struct {
			name string
			cmds []Command
		}{
			{name: "nil", cmds: []Command{nil}},
			{name: "empty name", cmds: []Command{&funcCommand{name: ""}}},
			{name: "uppercase", cmds: []Command{&funcCommand{name: "Bad"}}},
			{name: "space", cmds: []Command{&funcCommand{name: "bad name"}}},
			{name: "illegal char", cmds: []Command{&funcCommand{name: "bad!"}}},
			{name: "leading dash", cmds: []Command{&funcCommand{name: "-bad"}}},
			{name: "reserved help", cmds: []Command{&funcCommand{name: "help"}}},
			{name: "reserved list", cmds: []Command{&funcCommand{name: "list"}}},
			{name: "duplicate in batch", cmds: []Command{&funcCommand{name: "dup"}, &funcCommand{name: "dup"}}},
			{name: "valid then invalid", cmds: []Command{&funcCommand{name: "valid"}, nil}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				app, _, _, _ := newTestApp()
				if err := app.Register(tc.cmds...); err == nil {
					t.Fatalf("Register(%s) expected error", tc.name)
				}
				if len(app.commands) != 0 {
					t.Fatalf("batch partially registered: %v", app.commands)
				}
			})
		}
	})

	t.Run("duplicate against existing", func(t *testing.T) {
		app, _, _, _ := newTestApp()
		if err := app.Register(&funcCommand{name: "one"}); err != nil {
			t.Fatal(err)
		}
		if err := app.Register(&funcCommand{name: "one"}); err == nil {
			t.Fatal("expected duplicate error")
		}
	})
}

func TestHelp(t *testing.T) {
	app, _, out, errBuf := newTestApp()
	var ran []string
	if err := app.Register(
		&funcCommand{name: "zeta", desc: "last one"},
		&funcCommand{name: "alpha", desc: "first one"},
		&funcCommand{name: "empty", desc: ""},
	); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"alpha", "empty", "zeta"} {
		name := name
		if err := app.Register(&funcCommand{name: name + "-ran", run: func(context.Context, *Context) error {
			ran = append(ran, name)
			return nil
		}}); err != nil {
			t.Fatal(err)
		}
	}

	reset := func() {
		out.Reset()
		errBuf.Reset()
	}

	for _, args := range [][]string{
		nil,
		{},
		{"-h"},
		{"--help"},
		{"-help"},
		{"help"},
		{"list"},
	} {
		reset()
		if err := app.Execute(context.Background(), args); err != nil {
			t.Fatalf("Execute(%v) error: %v", args, err)
		}
		got := out.String()
		for _, want := range []string{
			"Usage: testapp <command> [flags] [args]",
			"Commands:",
			"alpha",
			"empty",
			"zeta",
			"help",
			"list",
			"first one",
			"last one",
			"Run 'testapp help <command>' for details.",
		} {
			if !strings.Contains(got, want) {
				t.Fatalf("Execute(%v) output missing %q:\n%s", args, want, got)
			}
		}
		order := []string{"alpha", "empty", "help", "list", "zeta"}
		last := -1
		for _, name := range order {
			idx := strings.Index(got, "  "+name)
			if idx <= last {
				t.Fatalf("Execute(%v) command order wrong at %q:\n%s", args, name, got)
			}
			last = idx
		}
	}

	t.Run("version", func(t *testing.T) {
		for _, arg := range []string{"--version", "-version"} {
			reset()
			if err := app.Execute(context.Background(), []string{arg}); err != nil {
				t.Fatalf("Execute(%s): %v", arg, err)
			}
			if got := out.String(); got != "testapp 1.0.0\n" {
				t.Fatalf("version output = %q", got)
			}
			if errBuf.Len() != 0 {
				t.Fatalf("unexpected stderr %q", errBuf.String())
			}
		}
	})

	t.Run("command help", func(t *testing.T) {
		reset()
		app2, _, out2, _ := newTestApp()
		if err := app2.Register(&funcCommand{name: "greet", desc: "says hello"},
			&funcCommand{name: "plain", desc: "no flags"}); err != nil {
			t.Fatal(err)
		}
		// help works even when followed by a command name.
		if err := app.Execute(context.Background(), []string{"help"}); err != nil {
			t.Fatal(err)
		}

		out2.Reset()
		if err := app2.Execute(context.Background(), []string{"help", "greet"}); err != nil {
			t.Fatalf("help greet: %v", err)
		}
		got := out2.String()
		for _, want := range []string{
			"Usage: testapp greet [flags] [args]",
			"says hello",
			"Flags:",
			"无",
			"Use -h/--help to show this help.",
		} {
			if !strings.Contains(got, want) {
				t.Fatalf("help greet missing %q:\n%s", want, got)
			}
		}

		out2.Reset()
		if err := app2.Execute(context.Background(), []string{"help", "plain"}); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out2.String(), "无") {
			t.Fatalf("plain help missing 无:\n%s", out2.String())
		}
	})

	t.Run("unknown help", func(t *testing.T) {
		reset()
		err := app.Execute(context.Background(), []string{"help", "missing"})
		var ue *UsageError
		if !errors.As(err, &ue) {
			t.Fatalf("expected UsageError, got %v", err)
		}
		code := app.Run(context.Background(), []string{"help", "missing"})
		if code != 2 {
			t.Fatalf("exit code = %d, want 2", code)
		}
		if !strings.Contains(errBuf.String(), "unknown command") {
			t.Fatalf("stderr = %q", errBuf.String())
		}

		reset()
		if err := app.Execute(context.Background(), []string{"help", "a", "b"}); err == nil {
			t.Fatal("expected UsageError for too many help args")
		}
	})

	t.Run("unknown command does not execute", func(t *testing.T) {
		reset()
		ran = nil
		err := app.Execute(context.Background(), []string{"nope"})
		var ue *UsageError
		if !errors.As(err, &ue) {
			t.Fatalf("expected UsageError, got %v", err)
		}
		if len(ran) != 0 {
			t.Fatalf("unexpected commands ran: %v", ran)
		}
		code := app.Run(context.Background(), []string{"nope"})
		if code != 2 {
			t.Fatalf("exit code = %d, want 2", code)
		}
		got := errBuf.String()
		for _, want := range []string{
			`error: unknown command "nope"`,
			"Usage: testapp <command> [flags] [args]",
			"Run 'testapp list' to see available commands.",
		} {
			if !strings.Contains(got, want) {
				t.Fatalf("stderr missing %q:\n%s", want, got)
			}
		}
	})
}

type flagCommand struct {
	times  int
	upper  bool
	help   bool
	ran    bool
	args   []string
	arg0   string
	arg1   string
	negArg string
	narg   int
}

func (c *flagCommand) Name() string        { return "flagcmd" }
func (c *flagCommand) Description() string { return "flag test command" }

func (c *flagCommand) Flags(fs *flag.FlagSet) {
	fs.IntVar(&c.times, "times", 1, "重复次数")
	fs.BoolVar(&c.upper, "upper", false, "转成大写")
}

func (c *flagCommand) Run(_ context.Context, cc *Context) error {
	c.ran = true
	c.args = cc.Args()
	c.arg0 = cc.Arg(0)
	c.arg1 = cc.Arg(1)
	c.negArg = cc.Arg(-1)
	c.narg = cc.NArg()
	return nil
}

func TestFlags(t *testing.T) {
	app, _, out, errBuf := newTestApp()
	cmd := &flagCommand{}
	if err := app.Register(cmd); err != nil {
		t.Fatal(err)
	}

	t.Run("parses flags and positional args", func(t *testing.T) {
		cmd.ran = false
		if err := app.Execute(context.Background(), []string{"flagcmd", "--times", "2", "--upper", "tom"}); err != nil {
			t.Fatalf("execute: %v", err)
		}
		if !cmd.ran || cmd.times != 2 || !cmd.upper {
			t.Fatalf("cmd = %+v", cmd)
		}
		if cmd.narg != 1 || cmd.arg0 != "tom" || cmd.arg1 != "" || cmd.negArg != "" {
			t.Fatalf("args not parsed correctly: %+v", cmd)
		}
		if len(cmd.args) != 1 || cmd.args[0] != "tom" {
			t.Fatalf("Args() = %v", cmd.args)
		}
	})

	t.Run("repeated execute resets defaults", func(t *testing.T) {
		if err := app.Execute(context.Background(), []string{"flagcmd", "--times", "5", "--upper"}); err != nil {
			t.Fatal(err)
		}
		if err := app.Execute(context.Background(), []string{"flagcmd"}); err != nil {
			t.Fatal(err)
		}
		if cmd.times != 1 || cmd.upper {
			t.Fatalf("flags not reset: times=%d upper=%v", cmd.times, cmd.upper)
		}
		if cmd.narg != 0 || cmd.arg0 != "" {
			t.Fatalf("args not reset: %+v", cmd)
		}
	})

	t.Run("flags after positional are positional", func(t *testing.T) {
		if err := app.Execute(context.Background(), []string{"flagcmd", "tom", "--times", "5"}); err != nil {
			t.Fatal(err)
		}
		if cmd.times != 1 {
			t.Fatalf("times = %d, want 1", cmd.times)
		}
		if cmd.narg != 3 || cmd.args[1] != "--times" || cmd.args[2] != "5" {
			t.Fatalf("args = %v", cmd.args)
		}
	})

	for _, helpArg := range []string{"-h", "-help", "--help"} {
		t.Run("command help "+helpArg, func(t *testing.T) {
			out.Reset()
			errBuf.Reset()
			cmd.ran = false
			if err := app.Execute(context.Background(), []string{"flagcmd", helpArg}); err != nil {
				t.Fatalf("execute: %v", err)
			}
			if cmd.ran {
				t.Fatal("command should not run for help")
			}
			got := out.String()
			for _, want := range []string{
				"Usage: testapp flagcmd [flags] [args]",
				"flag test command",
				"Flags:",
				"-times int",
				"重复次数 (default 1)",
				"-upper",
				"转成大写",
				"Use -h/--help to show this help.",
			} {
				if !strings.Contains(got, want) {
					t.Fatalf("help output missing %q:\n%s", want, got)
				}
			}
			if errBuf.Len() != 0 {
				t.Fatalf("stderr = %q", errBuf.String())
			}
		})
	}

	t.Run("unknown flag", func(t *testing.T) {
		out.Reset()
		errBuf.Reset()
		cmd.ran = false
		err := app.Execute(context.Background(), []string{"flagcmd", "--bogus"})
		var ue *UsageError
		if !errors.As(err, &ue) {
			t.Fatalf("expected UsageError, got %v", err)
		}
		if ue.Command != "flagcmd" {
			t.Fatalf("UsageError.Command = %q", ue.Command)
		}
		if cmd.ran {
			t.Fatal("command ran after flag parse failure")
		}
		code := app.Run(context.Background(), []string{"flagcmd", "--bogus"})
		if code != 2 {
			t.Fatalf("exit code = %d, want 2", code)
		}
		got := errBuf.String()
		if !strings.Contains(got, "flag provided but not defined") {
			t.Fatalf("stderr missing flag error:\n%s", got)
		}
		if !strings.Contains(got, "Usage: testapp flagcmd [flags] [args]") || !strings.Contains(got, "Flags:") {
			t.Fatalf("stderr missing command usage:\n%s", got)
		}
	})

	t.Run("invalid flag value", func(t *testing.T) {
		err := app.Execute(context.Background(), []string{"flagcmd", "-times", "abc"})
		var ue *UsageError
		if !errors.As(err, &ue) {
			t.Fatalf("expected UsageError, got %v", err)
		}
		if app.Run(context.Background(), []string{"flagcmd", "-times", "abc"}) != 2 {
			t.Fatal("expected exit 2")
		}
	})

	t.Run("unflagged command help", func(t *testing.T) {
		app2, _, out2, _ := newTestApp()
		ran := false
		if err := app2.Register(&funcCommand{name: "plain", desc: "plain command", run: func(context.Context, *Context) error {
			ran = true
			return nil
		}}); err != nil {
			t.Fatal(err)
		}
		if err := app2.Execute(context.Background(), []string{"plain", "-h"}); err != nil {
			t.Fatal(err)
		}
		if ran {
			t.Fatal("plain command should not run")
		}
		if got := out2.String(); !strings.Contains(got, "Flags:\n无\n") {
			t.Fatalf("plain help output:\n%s", got)
		}
	})

	t.Run("custom help flag is parsed by command", func(t *testing.T) {
		c := &customHelpFlag{}
		app2, _, _, _ := newTestApp()
		if err := app2.Register(c); err != nil {
			t.Fatal(err)
		}
		if err := app2.Execute(context.Background(), []string{"custom", "--help"}); err != nil {
			t.Fatal(err)
		}
		if !c.ran || !c.help {
			t.Fatalf("custom help flag not handled by command: %+v", c)
		}
	})
}

type customHelpFlag struct {
	help bool
	ran  bool
}

func (c *customHelpFlag) Name() string { return "custom" }
func (c *customHelpFlag) Flags(fs *flag.FlagSet) {
	fs.BoolVar(&c.help, "help", false, "custom help flag")
}
func (c *customHelpFlag) Description() string { return "custom help" }
func (c *customHelpFlag) Run(context.Context, *Context) error {
	c.ran = true
	return nil
}

func TestRun(t *testing.T) {
	t.Run("output helpers", func(t *testing.T) {
		app, _, out, errBuf := newTestApp()
		if err := app.Register(&funcCommand{name: "out", run: func(_ context.Context, c *Context) error {
			c.Line("a", "b")
			c.Linef("x=%d", 1)
			c.Error("e")
			c.Errorf("y=%d", 2)
			return nil
		}}); err != nil {
			t.Fatal(err)
		}
		if code := app.Run(context.Background(), []string{"out"}); code != 0 {
			t.Fatalf("exit code = %d", code)
		}
		if out.String() != "a b\nx=1\n" {
			t.Fatalf("stdout = %q", out.String())
		}
		if errBuf.String() != "e\ny=2\n" {
			t.Fatalf("stderr = %q", errBuf.String())
		}
	})

	t.Run("table alignment", func(t *testing.T) {
		app, _, out, _ := newTestApp()
		if err := app.Register(&funcCommand{name: "table", run: func(_ context.Context, c *Context) error {
			c.Table([]string{"ID", "NAME"}, [][]string{
				{"1", "alice"},
				{"20", ""},
				{"30", "bob", "ignored"},
				{"40"},
			})
			c.Table([]string{"名字", "n"}, [][]string{{"ab", "1"}})
			return nil
		}}); err != nil {
			t.Fatal(err)
		}
		if code := app.Run(context.Background(), []string{"table"}); code != 0 {
			t.Fatalf("exit code = %d", code)
		}
		want := strings.Join([]string{
			"ID  NAME ",
			"1   alice",
			"20       ",
			"30  bob  ",
			"40       ",
			"名字  n",
			"ab  1",
			"",
		}, "\n")
		if got := out.String(); got != want {
			t.Fatalf("table output:\n%q\nwant:\n%q", got, want)
		}
	})

	t.Run("ordinary error", func(t *testing.T) {
		app, _, out, errBuf := newTestApp()
		if err := app.Register(&funcCommand{name: "boom", run: func(context.Context, *Context) error {
			return errors.New("boom")
		}}); err != nil {
			t.Fatal(err)
		}
		if code := app.Run(context.Background(), []string{"boom"}); code != 1 {
			t.Fatalf("exit code = %d, want 1", code)
		}
		if out.Len() != 0 {
			t.Fatalf("stdout = %q", out.String())
		}
		if got := errBuf.String(); got != "error: boom\n" {
			t.Fatalf("stderr = %q", got)
		}
		if strings.Count(errBuf.String(), "boom") != 1 {
			t.Fatalf("error printed more than once: %q", errBuf.String())
		}
	})

	t.Run("exit errors", func(t *testing.T) {
		app, _, _, errBuf := newTestApp()
		if err := app.Register(
			&funcCommand{name: "exit7", run: func(context.Context, *Context) error { return Exit(7) }},
			&funcCommand{name: "exitf", run: func(context.Context, *Context) error { return Exitf(4, "bad %s", "thing") }},
			&funcCommand{name: "exit0", run: func(context.Context, *Context) error { return Exit(0) }},
			&funcCommand{name: "wrapped", run: func(context.Context, *Context) error {
				return fmt.Errorf("wrap: %w", Exit(9))
			}},
		); err != nil {
			t.Fatal(err)
		}
		if code := app.Run(context.Background(), []string{"exit7"}); code != 7 {
			t.Fatalf("exit7 code = %d", code)
		}
		if errBuf.Len() != 0 {
			t.Fatalf("exit7 stderr = %q", errBuf.String())
		}
		errBuf.Reset()
		if code := app.Run(context.Background(), []string{"exitf"}); code != 4 {
			t.Fatalf("exitf code = %d", code)
		}
		if got := errBuf.String(); got != "error: bad thing\n" {
			t.Fatalf("exitf stderr = %q", got)
		}
		errBuf.Reset()
		if code := app.Run(context.Background(), []string{"exit0"}); code != 0 {
			t.Fatalf("exit0 code = %d", code)
		}
		errBuf.Reset()
		if code := app.Run(context.Background(), []string{"wrapped"}); code != 9 {
			t.Fatalf("wrapped code = %d", code)
		}
	})

	t.Run("usage error from command", func(t *testing.T) {
		app, _, out, errBuf := newTestApp()
		if err := app.Register(&funcCommand{name: "needarg", run: func(context.Context, *Context) error {
			return Usagef("missing %s", "arg")
		}}); err != nil {
			t.Fatal(err)
		}
		err := app.Execute(context.Background(), []string{"needarg"})
		var ue *UsageError
		if !errors.As(err, &ue) {
			t.Fatalf("expected UsageError, got %v", err)
		}
		if ue.Command != "needarg" {
			t.Fatalf("UsageError.Command = %q", ue.Command)
		}
		if code := app.Run(context.Background(), []string{"needarg"}); code != 2 {
			t.Fatalf("exit code = %d, want 2", code)
		}
		if out.Len() != 0 {
			t.Fatalf("stdout = %q", out.String())
		}
		got := errBuf.String()
		for _, want := range []string{
			"error: missing arg",
			"Usage: testapp needarg [flags] [args]",
			"Flags:",
		} {
			if !strings.Contains(got, want) {
				t.Fatalf("stderr missing %q:\n%s", want, got)
			}
		}
	})

	t.Run("canceled context", func(t *testing.T) {
		app, _, out, errBuf := newTestApp()
		if err := app.Register(&funcCommand{name: "cancel", run: func(ctx context.Context, _ *Context) error {
			return ctx.Err()
		}}); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if code := app.Run(ctx, []string{"cancel"}); code != 130 {
			t.Fatalf("exit code = %d, want 130", code)
		}
		if out.Len() != 0 || errBuf.Len() != 0 {
			t.Fatalf("unexpected output: out=%q err=%q", out.String(), errBuf.String())
		}

		app2, _, _, errBuf2 := newTestApp()
		if err := app2.Register(&funcCommand{name: "wrapcancel", run: func(context.Context, *Context) error {
			return fmt.Errorf("stopped: %w", context.Canceled)
		}}); err != nil {
			t.Fatal(err)
		}
		if code := app2.Run(context.Background(), []string{"wrapcancel"}); code != 130 {
			t.Fatalf("wrapped canceled exit code = %d, want 130", code)
		}
		if errBuf2.Len() != 0 {
			t.Fatalf("wrapped canceled stderr = %q", errBuf2.String())
		}
	})

	t.Run("deadline exceeded is ordinary error", func(t *testing.T) {
		app, _, _, errBuf := newTestApp()
		if err := app.Register(&funcCommand{name: "deadline", run: func(context.Context, *Context) error {
			return context.DeadlineExceeded
		}}); err != nil {
			t.Fatal(err)
		}
		if code := app.Run(context.Background(), []string{"deadline"}); code != 1 {
			t.Fatalf("exit code = %d, want 1", code)
		}
		if !strings.Contains(errBuf.String(), "error: context deadline exceeded") {
			t.Fatalf("stderr = %q", errBuf.String())
		}
	})
}

func TestContext(t *testing.T) {
	t.Run("logger and ctx propagation", func(t *testing.T) {
		var logBuf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
		app := New("testapp", "1.0.0", logger)
		out := &bytes.Buffer{}
		app.SetIO(nil, out, nil)

		type ctxKey struct{}
		var seenCtxValue any
		var fromCtx *slog.Logger
		if err := app.Register(&funcCommand{name: "logcmd", run: func(ctx context.Context, _ *Context) error {
			seenCtxValue = ctx.Value(ctxKey{})
			fromCtx = loggingFrom(ctx)
			fromCtx.Info("hello", "k", "v")
			return nil
		}}); err != nil {
			t.Fatal(err)
		}
		ctx := context.WithValue(context.Background(), ctxKey{}, "keep")
		if err := app.Execute(ctx, []string{"logcmd"}); err != nil {
			t.Fatal(err)
		}
		if seenCtxValue != "keep" {
			t.Fatalf("context value lost: %v", seenCtxValue)
		}
		if fromCtx == nil {
			t.Fatal("command context has no logger")
		}
		got := logBuf.String()
		for _, want := range []string{
			`"msg":"hello"`,
			`"component":"console"`,
			`"command":"logcmd"`,
			`"k":"v"`,
		} {
			if !strings.Contains(got, want) {
				t.Fatalf("log output missing %q: %s", want, got)
			}
		}
	})

	t.Run("SetIO routes every stream", func(t *testing.T) {
		in := strings.NewReader("stdin-data")
		out := &bytes.Buffer{}
		errBuf := &bytes.Buffer{}
		app := New("ioapp", "v1", nil)
		app.SetIO(in, out, errBuf)
		cmd := &funcCommand{name: "io", run: func(_ context.Context, c *Context) error {
			data, _ := io.ReadAll(c.Stdin())
			c.Linef("in=%s", data)
			c.Error("err-line")
			return nil
		}}
		if err := app.Register(cmd); err != nil {
			t.Fatal(err)
		}
		if code := app.Run(context.Background(), []string{"io"}); code != 0 {
			t.Fatalf("exit code = %d", code)
		}
		if out.String() != "in=stdin-data\n" {
			t.Fatalf("stdout = %q", out.String())
		}
		if errBuf.String() != "err-line\n" {
			t.Fatalf("stderr = %q", errBuf.String())
		}

		out.Reset()
		errBuf.Reset()
		if code := app.Run(context.Background(), []string{"--help"}); code != 0 {
			t.Fatalf("help exit = %d", code)
		}
		if !strings.Contains(out.String(), "ioapp") || errBuf.Len() != 0 {
			t.Fatalf("help not routed to out: out=%q err=%q", out.String(), errBuf.String())
		}

		out.Reset()
		if code := app.Run(context.Background(), []string{"nope"}); code != 2 {
			t.Fatalf("unknown exit = %d", code)
		}
		if !strings.Contains(errBuf.String(), "unknown command") || out.Len() != 0 {
			t.Fatalf("error not routed to err: out=%q err=%q", out.String(), errBuf.String())
		}
	})

	t.Run("nil SetIO restores os defaults", func(t *testing.T) {
		app := New("", "", nil)
		app.SetIO(nil, nil, nil)
		var sawDefaults bool
		if err := app.Register(&funcCommand{name: "check", run: func(_ context.Context, c *Context) error {
			sawDefaults = c.Stdin() == os.Stdin && c.Stdout() == os.Stdout && c.Stderr() == os.Stderr
			return nil
		}}); err != nil {
			t.Fatal(err)
		}
		if err := app.Execute(context.Background(), []string{"check"}); err != nil {
			t.Fatal(err)
		}
		if !sawDefaults {
			t.Fatal("nil SetIO did not restore os defaults")
		}
	})

	t.Run("command without logger output", func(t *testing.T) {
		app, _, out, _ := newTestApp()
		if err := app.Register(&funcCommand{name: "silent", run: func(_ context.Context, c *Context) error {
			c.Line("still works")
			return nil
		}}); err != nil {
			t.Fatal(err)
		}
		if code := app.Run(context.Background(), []string{"silent"}); code != 0 {
			t.Fatalf("exit code = %d", code)
		}
		if out.String() != "still works\n" {
			t.Fatalf("stdout = %q", out.String())
		}
	})

	t.Run("signal context maps to 130", func(t *testing.T) {
		app, _, out, errBuf := newTestApp()
		started := make(chan struct{})
		if err := app.Register(&funcCommand{name: "wait", run: func(ctx context.Context, _ *Context) error {
			close(started)
			<-ctx.Done()
			return ctx.Err()
		}}); err != nil {
			t.Fatal(err)
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()

		done := make(chan int, 1)
		go func() { done <- app.Run(ctx, []string{"wait"}) }()
		<-started
		if err := syscall.Kill(os.Getpid(), syscall.SIGINT); err != nil {
			t.Fatalf("send SIGINT: %v", err)
		}
		select {
		case code := <-done:
			if code != 130 {
				t.Fatalf("exit code = %d, want 130", code)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("command did not stop after signal")
		}
		if out.Len() != 0 || errBuf.Len() != 0 {
			t.Fatalf("unexpected output after signal: out=%q err=%q", out.String(), errBuf.String())
		}
	})
}

func loggingFrom(ctx context.Context) *slog.Logger {
	return logging.From(ctx)
}

func TestCommandExample(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
	app := New("app", "1.0.0", logger)
	in := &bytes.Buffer{}
	out := &bytes.Buffer{}
	errBuf := &bytes.Buffer{}
	app.SetIO(in, out, errBuf)

	if err := app.Register(&exampleGreet{}); err != nil {
		t.Fatal(err)
	}

	t.Run("default name", func(t *testing.T) {
		out.Reset()
		errBuf.Reset()
		logBuf.Reset()
		if code := app.Run(context.Background(), []string{"greet"}); code != 0 {
			t.Fatalf("exit code = %d", code)
		}
		if out.String() != "Hello, world!\n" {
			t.Fatalf("stdout = %q", out.String())
		}
		if errBuf.Len() != 0 {
			t.Fatalf("stderr = %q", errBuf.String())
		}
		if !strings.Contains(logBuf.String(), `"command":"greet"`) {
			t.Fatalf("log output missing command attr: %s", logBuf.String())
		}
	})

	t.Run("times and upper", func(t *testing.T) {
		out.Reset()
		if code := app.Run(context.Background(), []string{"greet", "--times", "2", "--upper", "tom"}); code != 0 {
			t.Fatalf("exit code = %d", code)
		}
		if out.String() != "HELLO, TOM!\nHELLO, TOM!\n" {
			t.Fatalf("stdout = %q", out.String())
		}
	})

	t.Run("extra args usage error", func(t *testing.T) {
		out.Reset()
		errBuf.Reset()
		if code := app.Run(context.Background(), []string{"greet", "a", "b"}); code != 2 {
			t.Fatalf("exit code = %d, want 2", code)
		}
		if !strings.Contains(errBuf.String(), "error: 最多接收一个名字参数") {
			t.Fatalf("stderr = %q", errBuf.String())
		}
		if !strings.Contains(errBuf.String(), "Usage: app greet [flags] [args]") {
			t.Fatalf("stderr missing usage: %q", errBuf.String())
		}
	})

	t.Run("times zero usage error", func(t *testing.T) {
		out.Reset()
		errBuf.Reset()
		if code := app.Run(context.Background(), []string{"greet", "--times", "0"}); code != 2 {
			t.Fatalf("exit code = %d, want 2", code)
		}
		got := errBuf.String()
		for _, want := range []string{
			"error: --times 必须大于 0",
			"Usage: app greet [flags] [args]",
			"-times int",
			"重复次数 (default 1)",
			"-upper",
			"转成大写",
		} {
			if !strings.Contains(got, want) {
				t.Fatalf("stderr missing %q:\n%s", want, got)
			}
		}
	})
}

type exampleGreet struct {
	times int
	upper bool
}

func (c *exampleGreet) Name() string { return "greet" }
func (c *exampleGreet) Description() string {
	return "打印问候语：greet [--times N] [--upper] [name]"
}
func (c *exampleGreet) Flags(fs *flag.FlagSet) {
	fs.IntVar(&c.times, "times", 1, "重复次数")
	fs.BoolVar(&c.upper, "upper", false, "转成大写")
}
func (c *exampleGreet) Run(ctx context.Context, cmd *Context) error {
	name := cmd.Arg(0)
	if name == "" {
		name = "world"
	}
	if cmd.NArg() > 1 {
		return Usagef("最多接收一个名字参数")
	}
	if c.times <= 0 {
		return Usagef("--times 必须大于 0")
	}
	msg := "Hello, " + name + "!"
	if c.upper {
		msg = strings.ToUpper(msg)
	}
	for range c.times {
		cmd.Line(msg)
	}
	loggingFrom(ctx).Info("greet", "name", name, "times", c.times)
	return nil
}
