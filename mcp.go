package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/vindhyadatascience/vmup/internal/core"
	"github.com/vindhyadatascience/vmup/internal/mcpserver"
)

const mcpUsage = `Usage:
  vmup mcp                             Serve AI assistants over MCP on stdin and stdout.
                                       The assistant starts this itself.
  vmup mcp install [client]            Print how to set up a client, or all of them
  vmup mcp install <client> --write    Set the client up

Clients: `

// runMCP runs 'vmup mcp' and returns the exit code.
func runMCP(args []string, stdout, stderr io.Writer) int {
	var ids []string
	for _, c := range mcpserver.Clients {
		ids = append(ids, c.ID)
	}
	usage := mcpUsage + strings.Join(ids, ", ") + "\n"
	misuse := func(format string, a ...any) int {
		fmt.Fprintf(stderr, "Error: "+format+"\n\n%s", append(a, usage)...)
		return 2
	}

	if len(args) == 0 {
		return serveMCP(stderr)
	}
	switch args[0] {
	case "-h", "--help", "help":
		fmt.Fprint(stdout, usage)
		return 0
	case "install":
	default:
		return misuse("unknown command %q", "mcp "+args[0])
	}

	flags := flag.NewFlagSet("vmup mcp install", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	write := flags.Bool("write", false, "")
	var names []string
	// Take --write before or after the client.
	for rest := args[1:]; ; {
		if err := flags.Parse(rest); errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(stdout, usage)
			return 0
		} else if err != nil {
			return misuse("%v", err)
		}
		if flags.NArg() == 0 {
			break
		}
		names = append(names, flags.Arg(0))
		rest = flags.Args()[1:]
	}
	if len(names) > 1 {
		return misuse("name one client at a time")
	}
	clients := mcpserver.Clients
	if len(names) == 1 {
		c, ok := mcpserver.FindClient(names[0])
		if !ok {
			return misuse("unknown client %q", names[0])
		}
		clients = []mcpserver.Client{c}
	} else if *write {
		return misuse("--write needs the client to set up")
	}

	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintf(stderr, "Error: %v\n", err)
		return 1
	}
	for i, c := range clients {
		text, err := "", error(nil)
		if *write {
			if text, err = c.Write(exe); err == nil {
				text += "\nRestart " + c.Name + " to use vmup from it.\n"
			}
		} else {
			text, err = c.Instructions(exe)
		}
		if err != nil {
			fmt.Fprintf(stderr, "Error: %v\n", err)
			return 1
		}
		if i > 0 {
			fmt.Fprintln(stdout)
		}
		fmt.Fprint(stdout, text)
	}
	return 0
}

func serveMCP(stderr io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// gcloud may be missing: the server starts anyway, so that the assistant can
	// tell the user.
	if err := mcpserver.New(core.New("mcp"), version).Run(ctx, &mcp.StdioTransport{}); err != nil {
		fmt.Fprintf(stderr, "Error: %v\n", err)
		return 1
	}
	return 0
}
