package console

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/yekern/gin-simple-framework/logging"
)

// Command is one CLI command; one command lives in one file.
type Command interface {
	Name() string
	Description() string
	Run(ctx context.Context, c *Context) error
}

// Flagged is optionally implemented by commands that define flags.
type Flagged interface {
	Flags(fs *flag.FlagSet)
}

var commandNameRe = regexp.MustCompile(`^[a-z][a-z0-9:_-]*$`)

// Application holds registered commands and IO; one process usually runs one command.
type Application struct {
	name     string
	version  string
	logger   *slog.Logger
	commands map[string]Command
	in       io.Reader
	out      io.Writer
	err      io.Writer
}

// New builds an Application. Empty name becomes "app", empty version "dev",
// nil logger falls back to slog.Default().
func New(name, version string, logger *slog.Logger) *Application {
	if name == "" {
		name = "app"
	}
	if version == "" {
		version = "dev"
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Application{
		name:     name,
		version:  version,
		logger:   logger,
		commands: make(map[string]Command),
		in:       os.Stdin,
		out:      os.Stdout,
		err:      os.Stderr,
	}
}

// SetIO replaces the application streams; nil arguments keep the os defaults.
func (a *Application) SetIO(in io.Reader, out, err io.Writer) {
	if in == nil {
		in = os.Stdin
	}
	if out == nil {
		out = os.Stdout
	}
	if err == nil {
		err = os.Stderr
	}
	a.in, a.out, a.err = in, out, err
}

// Register validates the whole batch first, then adds all commands or none.
func (a *Application) Register(commands ...Command) error {
	seen := make(map[string]struct{}, len(commands))
	for _, cmd := range commands {
		if cmd == nil {
			return errors.New("console: cannot register nil command")
		}
		name := cmd.Name()
		if name == "" {
			return errors.New("console: command name cannot be empty")
		}
		if !commandNameRe.MatchString(name) {
			return fmt.Errorf("console: invalid command name %q", name)
		}
		if name == "help" || name == "list" {
			return fmt.Errorf("console: command name %q is reserved", name)
		}
		if _, ok := a.commands[name]; ok {
			return fmt.Errorf("console: duplicate command %q", name)
		}
		if _, ok := seen[name]; ok {
			return fmt.Errorf("console: duplicate command %q", name)
		}
		seen[name] = struct{}{}
	}
	for _, cmd := range commands {
		a.commands[cmd.Name()] = cmd
	}
	return nil
}

// Execute runs the built-ins or the named command and returns the raw error.
func (a *Application) Execute(ctx context.Context, args []string) error {
	if len(args) == 0 || isHelpArg(args[0]) {
		a.writeAppHelp(a.out)
		return nil
	}
	switch args[0] {
	case "-version", "--version":
		fmt.Fprintf(a.out, "%s %s\n", a.name, a.version)
		return nil
	case "list":
		a.writeAppHelp(a.out)
		return nil
	case "help":
		return a.executeHelp(args[1:])
	}

	name := args[0]
	cmd, ok := a.commands[name]
	if !ok {
		return &UsageError{Msg: fmt.Sprintf("unknown command %q", name)}
	}

	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	if f, ok := cmd.(Flagged); ok {
		f.Flags(fs)
	}
	if err := fs.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			a.writeCommandHelp(a.out, cmd, true)
			return nil
		}
		return &UsageError{Command: name, Msg: err.Error()}
	}

	c := &Context{args: fs.Args(), in: a.in, out: a.out, err: a.err}
	cmdCtx := logging.Into(ctx, a.logger.With("component", "console", "command", name))
	if err := cmd.Run(cmdCtx, c); err != nil {
		var ue *UsageError
		if errors.As(err, &ue) && ue.Command == "" {
			ue.Command = name
		}
		return err
	}
	return nil
}

// Run executes the command, prints errors once, and maps them to an exit code.
func (a *Application) Run(ctx context.Context, args []string) int {
	err := a.Execute(ctx, args)
	if err == nil {
		return 0
	}
	var exitErr *ExitError
	if errors.As(err, &exitErr) {
		if exitErr.Err != nil {
			fmt.Fprintf(a.err, "error: %v\n", exitErr.Err)
		}
		return exitErr.Code
	}
	if errors.Is(err, context.Canceled) {
		return 130
	}
	var usageErr *UsageError
	if errors.As(err, &usageErr) {
		fmt.Fprintf(a.err, "error: %s\n", usageErr.Error())
		if cmd, ok := a.commands[usageErr.Command]; ok && usageErr.Command != "" {
			a.writeCommandHelp(a.err, cmd, false)
		} else {
			a.writeAppUsage(a.err)
		}
		return 2
	}
	fmt.Fprintf(a.err, "error: %v\n", err)
	return 1
}

func (a *Application) executeHelp(args []string) error {
	switch len(args) {
	case 0:
		a.writeAppHelp(a.out)
		return nil
	case 1:
		cmd, ok := a.commands[args[0]]
		if !ok {
			return &UsageError{Msg: fmt.Sprintf("unknown command %q", args[0])}
		}
		a.writeCommandHelp(a.out, cmd, true)
		return nil
	default:
		return &UsageError{Msg: "help accepts at most one command"}
	}
}

func isHelpArg(arg string) bool {
	return arg == "-h" || arg == "-help" || arg == "--help"
}

func (a *Application) writeAppHelp(w io.Writer) {
	fmt.Fprintf(w, "Usage: %s <command> [flags] [args]\n\nCommands:\n", a.name)
	type entry struct{ name, desc string }
	entries := []entry{
		{name: "help", desc: "显示命令列表或某个命令帮助"},
		{name: "list", desc: "列出全部命令"},
	}
	for name, cmd := range a.commands {
		entries = append(entries, entry{name: name, desc: cmd.Description()})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].name < entries[j].name })
	width := 0
	for _, e := range entries {
		if n := utf8.RuneCountInString(e.name); n > width {
			width = n
		}
	}
	for _, e := range entries {
		if e.desc == "" {
			fmt.Fprintf(w, "  %s\n", e.name)
			continue
		}
		pad := width - utf8.RuneCountInString(e.name)
		fmt.Fprintf(w, "  %s%s  %s\n", e.name, strings.Repeat(" ", pad), e.desc)
	}
	fmt.Fprintf(w, "\nRun '%s help <command>' for details.\n", a.name)
}

func (a *Application) writeAppUsage(w io.Writer) {
	fmt.Fprintf(w, "Usage: %s <command> [flags] [args]\n", a.name)
	fmt.Fprintf(w, "Run '%s list' to see available commands.\n", a.name)
}

func (a *Application) writeCommandHelp(w io.Writer, cmd Command, full bool) {
	fmt.Fprintf(w, "Usage: %s %s [flags] [args]\n", a.name, cmd.Name())
	if full && cmd.Description() != "" {
		fmt.Fprintln(w, cmd.Description())
	}
	fmt.Fprintln(w, "Flags:")
	fs := flag.NewFlagSet(cmd.Name(), flag.ContinueOnError)
	fs.SetOutput(w)
	fs.Usage = func() {}
	if f, ok := cmd.(Flagged); ok {
		f.Flags(fs)
	}
	count := 0
	fs.VisitAll(func(*flag.Flag) { count++ })
	if count == 0 {
		fmt.Fprintln(w, "无")
	} else {
		fs.PrintDefaults()
	}
	if full {
		fmt.Fprintln(w, "Use -h/--help to show this help.")
	}
}
