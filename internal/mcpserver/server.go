// Package mcpserver offers vmup's core over the Model Context Protocol, so that
// AI assistants can manage VMs on the user's behalf.
//
// Reading is free. Whatever costs money or destroys something first answers with
// a dry run, and goes ahead only when called again with confirm set.
package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/vindhyadatascience/vmup/internal/core"
)

const instructions = `vmup manages the user's Google Cloud VMs, the tunnels to them, and their data disks.

Start with status. If a tool says the user is not logged in, ask the user to run the command it names; you cannot log in for them.

Tools that cost money or destroy something return a dry run, with "dry_run": true, and change nothing until you call them again with confirm: true. Show the user the dry run and get their agreement first. Never set confirm on your own initiative.

Creating, starting or destroying a VM takes minutes. If a call times out, the work may still be going on: check with status rather than repeating it.

VMs are not reachable from the internet. A service on a VM is reached at the local URL of its tunnel.`

// Server is an MCP server over a Core.
type Server struct {
	*mcp.Server
	core  *core.Core
	calls sync.WaitGroup
}

// New returns a server driving c. It uses c's dependencies but sets Events and
// Confirm itself, separately for each call.
func New(c *core.Core, version string) *Server {
	s := &Server{
		Server: mcp.NewServer(&mcp.Implementation{Name: "vmup", Title: "vmup", Version: version},
			&mcp.ServerOptions{Instructions: instructions}),
		core: c,
	}
	s.addStatusTools()
	s.addVMTools()
	s.addTunnelTools()
	s.addDiskTools()
	s.addCatalogTools()
	return s
}

// Run serves the client on the other end of t until it disconnects or ctx ends,
// and then waits for operations that must not be cut short.
func (s *Server) Run(ctx context.Context, t mcp.Transport) error {
	err := s.Server.Run(ctx, t)
	s.calls.Wait()
	if ctx.Err() != nil {
		return nil // asked to stop
	}
	return err
}

// kind says what a tool does to the world, for its annotations.
type kind int

const (
	reads    kind = iota // changes nothing
	changes              // changes something, losing nothing
	destroys             // may lose data or running work
)

func tool(name, title, description string, k kind) *mcp.Tool {
	destructive := k == destroys
	return &mcp.Tool{Name: name, Title: title, Description: description,
		Annotations: &mcp.ToolAnnotations{Title: title, ReadOnlyHint: k == reads, DestructiveHint: &destructive}}
}

// call is one tool call in progress. Its Core reports to the client that made
// the call.
type call struct {
	*core.Core
	req     *mcp.CallToolRequest
	ctx     context.Context
	secrets []string // hidden from everything sent to the client

	// All below are used only from Events, which core serialises, and after
	// the operation has ended.
	progress    float64
	lastReplace time.Time
	output      []string // the last lines a tool wrote
}

// maxOutput is how many lines of a failed tool's output go into the error.
const maxOutput = 20

// add registers a tool. A result of nil with an error becomes a tool error.
func add[In any](s *Server, t *mcp.Tool, run func(context.Context, *call, In) (any, error)) {
	mcp.AddTool(s.Server, t, func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
		s.calls.Add(1)
		defer s.calls.Done()
		c := s.newCall(ctx, req)
		// Without gcloud everything else would fail with a misleading error.
		if t.Name != "doctor" {
			if err := c.CheckGCloud(); err != nil {
				return nil, nil, err
			}
		}
		out, err := run(ctx, c, in)
		if err != nil {
			return nil, nil, c.explain(err)
		}
		return nil, out, nil
	})
}

func (s *Server) newCall(ctx context.Context, req *mcp.CallToolRequest) *call {
	c := &call{req: req, ctx: ctx}
	c.Core = &core.Core{
		GCloud: s.core.GCloud, Terraform: s.core.Terraform, Tunnels: s.core.Tunnels,
		FrontEnd: s.core.FrontEnd, SSHTimeout: s.core.SSHTimeout,
		Events: c.event,
	}
	return c
}

// uninterrupted returns a context that outlives the client's interest in the
// call. Cancelling kills terraform outright, before it can record what it has
// created, which would leave resources running that nobody knows of; and many
// clients cancel a call merely because it takes long.
func uninterrupted(ctx context.Context) context.Context { return context.WithoutCancel(ctx) }

// event passes an event on to the client.
func (c *call) event(e core.Event) {
	text := c.redact(e.String())
	level := mcp.LoggingLevel("info")
	switch e := e.(type) {
	case core.Output:
		if e.Replace {
			// A progress meter redraws itself many times a second.
			if time.Since(c.lastReplace) < time.Second {
				return
			}
			c.lastReplace = time.Now()
		}
		level = "debug"
		if strings.TrimSpace(text) != "" && !e.Replace {
			if c.output = append(c.output, text); len(c.output) > maxOutput {
				c.output = c.output[1:]
			}
		}
	case core.Warning, core.TunnelFailed:
		level = "warning"
	}
	if strings.TrimSpace(text) == "" {
		return
	}
	// A client that has gone away is no reason to stop the operation.
	if token := c.req.Params.GetProgressToken(); token != nil {
		c.progress++
		_ = c.req.Session.NotifyProgress(c.ctx, &mcp.ProgressNotificationParams{
			ProgressToken: token, Progress: c.progress, Message: text})
	}
	_ = c.req.Session.Log(c.ctx, &mcp.LoggingMessageParams{Level: level, Logger: "vmup", Data: text})
}

// hide keeps a secret out of what the client is told. Terraform's output, for
// one, quotes the VM's startup script, which sets the password.
func (c *call) hide(secret string) {
	if secret != "" {
		c.secrets = append(c.secrets, secret)
	}
}

func (c *call) redact(text string) string {
	for _, s := range c.secrets {
		text = strings.ReplaceAll(text, s, "(hidden)")
	}
	return text
}

// explain adds the end of a failed tool's output to an error, which by itself
// often says no more than "exit status 1".
func (c *call) explain(err error) error {
	text := c.redact(err.Error())
	if len(c.output) > 0 {
		text += "\n\nLast output:\n" + strings.Join(c.output, "\n")
	}
	return errors.New(text)
}

// dryRun is what a tool returns in place of doing something the user has not
// agreed to.
type dryRun struct {
	DryRun  bool   `json:"dry_run"`
	Action  string `json:"action"`
	Summary string `json:"summary"`
	Plan    any    `json:"plan,omitempty"`
	Next    string `json:"next"`
}

const confirmNext = "Nothing was changed. Show this to the user, and call the tool again with confirm: true only once they agree."

// confirmed runs op, answering core's question with answer. If the answer was no
// it returns the dry run plan makes of the question instead of op's error.
func (c *call) confirmed(answer func(core.Question) bool, op func() (any, error), plan func(core.Question) (any, error)) (any, error) {
	var asked *core.Question
	c.Confirm = func(q core.Question) bool {
		if answer(q) {
			return true
		}
		asked = &q
		return false
	}
	out, err := op()
	var declined *core.DeclinedError
	if asked == nil || !errors.As(err, &declined) {
		return out, err
	}
	d := dryRun{DryRun: true, Action: string(asked.Action), Summary: asked.Text, Next: confirmNext}
	if d.Plan, err = plan(*asked); err != nil {
		return nil, err
	}
	return d, nil
}

func always(yes bool) func(core.Question) bool {
	return func(core.Question) bool { return yes }
}

// done is the result of an operation with nothing more to report.
type done struct {
	Done string `json:"done"`
}

func didf(format string, args ...any) done { return done{fmt.Sprintf(format, args...)} }

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// isLocalPath reports whether path means the same whatever directory the server
// runs in, which the client does not know.
func isLocalPath(path string) bool {
	path = strings.TrimSpace(path)
	return path == "~" || strings.HasPrefix(path, "~/") || filepath.IsAbs(path)
}
