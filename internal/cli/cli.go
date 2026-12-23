// Package cli is vmup's scriptable command line: subcommands over core. A
// command's result goes to stdout, as text or, with --json, as one JSON object;
// progress, questions and error messages go to stderr.
package cli

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strings"

	"github.com/vindhyadatascience/vmup/internal/core"
	"github.com/vindhyadatascience/vmup/internal/terminal"
)

// Exit codes. Scripts rely on them, so they must not change.
const (
	exitOK       = 0
	exitError    = 1
	exitUsage    = 2 // the command line, or a value in it, is not valid
	exitDeclined = 3 // it needed a confirmation and did not get one
	exitBusy     = 4 // another vmup is changing the same VM or disk
)

// app runs one command.
type app struct {
	newCore func() *core.Core

	in       io.Reader
	out, err io.Writer
	// interactive means there is a person to ask, on in and err.
	interactive bool

	runSession   func(*exec.Cmd) error // runs a command that takes over the terminal
	openTerminal func(ctx context.Context, id string, cmd *exec.Cmd) (terminal.Terminal, error)

	unanswered bool // a question was refused for want of anyone to answer it
}

// runFunc carries out a command. Along with an error, a non-zero result says
// how far the command got.
type runFunc func(ctx context.Context, c *core.Core, args []string) (result, error)

// result is what a command prints: data with --json, text otherwise.
type result struct {
	data any
	text func(w io.Writer)
}

type command struct {
	name     string // "vm create"
	args     string // "NAME", for the usage line
	min, max int    // how many arguments
	short    string // one line for the list of commands
	long     string // more for the command's own help; optional
	asks     bool   // it may ask for confirmation, so it has --yes
	offline  bool   // it does not need the gcloud CLI
	// setup defines the command's flags and returns what runs it.
	setup func(a *app, fs *flag.FlagSet) runFunc
}

// commands lists every command, in the order help shows them.
func commands() []command {
	return slices.Concat(overviewCommands, vmCommands, sshCommands, tunnelCommands, diskCommands, transferCommands, settingsCommands)
}

// usageError is a command line that makes no sense.
type usageError struct {
	msg string
	cmd string // the command whose help explains it, or ""
}

func (e *usageError) Error() string { return e.msg }

// run runs the command line args and returns the exit code.
func (a *app) run(ctx context.Context, args []string) int {
	if len(args) > 0 && args[0] == "help" {
		args = append(slices.Clone(args[1:]), "--help")
	}
	// The flags may turn out not to parse, and that error is to be JSON too.
	asJSON := slices.Contains(args, "--json") || slices.Contains(args, "-json")

	cmd, rest, help, err := find(args)
	if err != nil {
		return a.fail(err, result{}, asJSON)
	}
	if cmd == nil {
		fmt.Fprint(a.out, help)
		return exitOK
	}

	fs := flag.NewFlagSet(cmd.name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.BoolVar(&asJSON, "json", asJSON, "print the result as JSON")
	var yes bool
	if cmd.asks {
		fs.BoolVar(&yes, "yes", false, "go ahead without asking for confirmation")
		short(fs, "y", "yes")
	}
	runCommand := cmd.setup(a, fs)

	pos, err := parse(fs, rest)
	switch {
	case errors.Is(err, flag.ErrHelp):
		fmt.Fprint(a.out, commandHelp(cmd, fs))
		return exitOK
	case err != nil:
		return a.fail(&usageError{err.Error(), cmd.name}, result{}, asJSON)
	case len(pos) < cmd.min:
		return a.fail(&usageError{"missing argument: expected " + cmd.args, cmd.name}, result{}, asJSON)
	case len(pos) > cmd.max:
		return a.fail(&usageError{fmt.Sprintf("unexpected argument %q", pos[cmd.max]), cmd.name}, result{}, asJSON)
	}

	c := a.newCore()
	c.Events = a.progress
	c.Confirm = func(q core.Question) bool { return yes || a.ask(ctx, c, q) }
	if !cmd.offline {
		if err := c.CheckGCloud(); err != nil {
			return a.fail(err, result{}, asJSON)
		}
	}
	res, err := runCommand(ctx, c, pos)
	var session *sessionError
	if errors.As(err, &session) {
		return session.code
	}
	if err != nil {
		return a.fail(err, res, asJSON)
	}
	if asJSON {
		a.printJSON(res.data)
	} else {
		res.text(a.out)
	}
	return exitOK
}

// find returns the command args name and the arguments left for it, or no
// command and the help that args ask for.
func find(args []string) (cmd *command, rest []string, help string, err error) {
	isHelp := func(s string) bool { return s == "--help" || s == "-h" || s == "-help" }
	if len(args) == 0 || isHelp(args[0]) {
		return nil, nil, overallHelp(), nil
	}
	var group []command
	for _, c := range commands() {
		words := strings.Fields(c.name)
		if len(args) >= len(words) && slices.Equal(args[:len(words)], words) {
			return &c, args[len(words):], "", nil
		}
		if words[0] == args[0] {
			group = append(group, c)
		}
	}
	switch {
	case group == nil:
		return nil, nil, "", &usageError{msg: fmt.Sprintf("unknown command %q", args[0])}
	case len(args) == 1 || (strings.HasPrefix(args[1], "-") && !isHelp(args[1])):
		return nil, nil, "", &usageError{fmt.Sprintf("%q needs a subcommand", args[0]), args[0]}
	case isHelp(args[1]):
		return nil, nil, groupHelp(args[0], group), nil
	}
	return nil, nil, "", &usageError{fmt.Sprintf("unknown command %q", args[0]+" "+args[1]), args[0]}
}

// parse parses flags wherever they stand among the positional arguments, which
// it returns. After "--" everything is positional.
func parse(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		rest := fs.Args()
		if n := len(args) - len(rest); n > 0 && args[n-1] == "--" {
			return append(pos, rest...), nil
		}
		if len(rest) == 0 {
			return pos, nil
		}
		pos, args = append(pos, rest[0]), rest[1:]
	}
}

// orCurrentProject returns project or, if it is empty, gcloud's current one.
func orCurrentProject(ctx context.Context, c *core.Core, project string) (string, error) {
	if project == "" {
		project = c.GCloud.Project(ctx)
	}
	if project == "" {
		return "", &core.InvalidConfigError{Field: "project ID", Reason: "gcloud has no current project, so pass --project"}
	}
	return project, nil
}

// short makes the one-letter flag letter mean the same as the flag long. Its
// usage text, the long name, is how commandHelp knows.
func short(fs *flag.FlagSet, letter, long string) {
	fs.Var(fs.Lookup(long).Value, letter, long)
}

func overallHelp() string {
	var b strings.Builder
	b.WriteString(`vmup launches and manages Google Cloud VMs.

Usage:
  vmup                      Open the interactive interface
  vmup <command> [flags]    Run one command and exit
  vmup mcp                  Serve AI assistants over MCP (see 'vmup mcp --help')
  vmup update               Install the latest release (see 'vmup update --help')
  vmup --version            Print the version and exit

Commands:
`)
	writeCommands(&b, commands())
	b.WriteString(`
Every command takes --json and --help. Commands that cost money or destroy
something ask first; without a terminal to ask on they need --yes.

Exit codes: 0 success, 1 error, 2 invalid command line, 3 not confirmed,
4 busy (another vmup is changing the same VM or disk).
`)
	return b.String()
}

func groupHelp(name string, cmds []command) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Usage:\n  vmup %s <command> [flags]\n\nCommands:\n", name)
	writeCommands(&b, cmds)
	fmt.Fprintf(&b, "\nRun 'vmup %s <command> --help' for more about one.\n", name)
	return b.String()
}

func writeCommands(w io.Writer, cmds []command) {
	rows := make([][]string, len(cmds))
	for i, c := range cmds {
		rows[i] = []string{"  " + strings.TrimSpace(c.name+" "+c.args), c.short}
	}
	table(w, rows...)
}

func commandHelp(cmd *command, fs *flag.FlagSet) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s.\n", cmd.short)
	if cmd.long != "" {
		fmt.Fprintf(&b, "\n%s\n", cmd.long)
	}
	fmt.Fprintf(&b, "\nUsage:\n  %s\n\nFlags:\n", strings.Join(strings.Fields("vmup "+cmd.name+" "+cmd.args+" [flags]"), " "))
	letters := map[string]string{}
	fs.VisitAll(func(f *flag.Flag) {
		if len(f.Name) == 1 {
			letters[f.Usage] = "-" + f.Name + ", "
		}
	})
	var rows [][]string
	fs.VisitAll(func(f *flag.Flag) {
		if len(f.Name) == 1 {
			return
		}
		value, usage := flag.UnquoteUsage(f)
		if f.DefValue != "" && f.DefValue != "false" && f.DefValue != "0" {
			usage += " (default " + f.DefValue + ")"
		}
		rows = append(rows, []string{strings.TrimRight("  "+letters[f.Name]+"--"+f.Name+" "+value, " "), usage})
	})
	table(&b, rows...)
	return b.String()
}

// progress shows an event on stderr.
func (a *app) progress(e core.Event) {
	end := "\n"
	if o, ok := e.(core.Output); ok && o.Replace {
		if !a.interactive {
			return
		}
		end = "\r"
	}
	fmt.Fprint(a.err, e.String()+end)
}

// ask puts a question to the user. Only an explicit yes counts as one.
func (a *app) ask(ctx context.Context, c *core.Core, q core.Question) bool {
	if !a.interactive {
		a.unanswered = true
		fmt.Fprintln(a.err, q.Text)
		return false
	}
	describePlan(ctx, a.err, c, q)
	fmt.Fprintf(a.err, "%s [y/N] ", q.Text)

	// Reading cannot be cancelled, so an interrupt leaves it behind.
	type reply struct {
		line string
		err  error
	}
	ch := make(chan reply, 1)
	go func() {
		line, err := bufio.NewReader(a.in).ReadString('\n')
		ch <- reply{line, err}
	}()
	select {
	case <-ctx.Done():
		fmt.Fprintln(a.err)
		return false
	case r := <-ch:
		answer := strings.ToLower(strings.TrimSpace(r.line))
		if r.err != nil && answer == "" {
			a.unanswered = true
			fmt.Fprintln(a.err)
		}
		return answer == "y" || answer == "yes"
	}
}

// errorJSON is the "error" member of what a failed command prints with --json.
type errorJSON struct {
	Kind    string       `json:"kind"`
	Message string       `json:"message"`
	Holder  *core.Holder `json:"holder,omitempty"` // for "busy": who is changing it
}

// fail reports err, with what the command did get done, and returns the exit
// code for it.
func (a *app) fail(err error, res result, asJSON bool) int {
	kind, code := classify(err)
	msg := err.Error()
	var usage *usageError
	switch {
	case kind == "interrupted":
		msg = "interrupted"
	case kind == "declined" && a.unanswered:
		msg += " (pass --yes to go ahead without being asked)"
	}
	if asJSON {
		out := struct {
			Error  errorJSON `json:"error"`
			Result any       `json:"result,omitempty"`
		}{errorJSON{Kind: kind, Message: msg}, res.data}
		var busy *core.BusyError
		if errors.As(err, &busy) && busy.Holder.PID != 0 {
			out.Error.Holder = &busy.Holder
		}
		a.printJSON(out)
	} else if res.text != nil {
		res.text(a.out)
	}
	fmt.Fprintf(a.err, "Error: %s\n", msg)
	if errors.As(err, &usage) {
		fmt.Fprintf(a.err, "Run '%s --help' for usage.\n", strings.TrimSpace("vmup "+usage.cmd))
	}
	return code
}

// existsError means vm create was given the name of a VM there already is.
type existsError struct{ vm string }

func (e *existsError) Error() string {
	return fmt.Sprintf("vmup already manages a VM '%s'", e.vm)
}

// classify returns the error's kind, which is part of the JSON output and must
// not change, and its exit code.
func classify(err error) (kind string, code int) {
	is := func(target any) bool { return errors.As(err, target) }
	switch {
	case errors.Is(err, context.Canceled):
		return "interrupted", exitError
	case is(new(*usageError)):
		return "usage", exitUsage
	case is(new(*core.InvalidConfigError)):
		return "invalid", exitUsage
	case is(new(*core.DeclinedError)):
		return "declined", exitDeclined
	case is(new(*core.BusyError)):
		return "busy", exitBusy
	case is(new(*core.NotFoundError)):
		return "not_found", exitError
	case is(new(*existsError)), is(new(*core.DiskExistsError)):
		return "exists", exitError
	case is(new(*core.DiskAttachedError)):
		return "attached", exitError
	case is(new(*core.NotRunningError)):
		return "not_running", exitError
	case is(new(*core.AuthError)):
		return "not_logged_in", exitError
	case is(new(*core.NotInstalledError)):
		return "gcloud_missing", exitError
	case is(new(*core.SSHError)):
		return "ssh", exitError
	case is(new(*core.TerraformError)):
		return "terraform", exitError
	}
	return "error", exitError
}
