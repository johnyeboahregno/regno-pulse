// Package target is where diagnostics run: this machine, or another one over SSH.
// The interface works the same for both.
package target

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"time"

	"github.com/johnyeboahregno/regno-pulse/internal/collect"
	"github.com/johnyeboahregno/regno-pulse/internal/core"
	"github.com/johnyeboahregno/regno-pulse/internal/modeltest"
	"github.com/johnyeboahregno/regno-pulse/internal/plugin"
)

// Target is a machine to diagnose.
type Target interface {
	Name() string
	Snapshot(ctx context.Context) (*core.Snapshot, error)
	ReadLog(ctx context.Context, src core.LogSource, lines int) ([]string, error)
	RunAction(ctx context.Context, actionID string, out io.Writer) error
	RunTests(ctx context.Context, req modeltest.Request, out io.Writer) (*modeltest.Result, error)
	SetHermesHome(folder string)
	Close() error
}

// Local is this machine.
type Local struct {
	c *collect.Collector
}

// NewLocal returns the local target.
func NewLocal(o collect.Options) *Local { return &Local{c: collect.New(o)} }

func (l *Local) Name() string { return "local" }

func (l *Local) SetHermesHome(folder string) { l.c.Options.HermesHome = folder }

func (l *Local) Snapshot(ctx context.Context) (*core.Snapshot, error) { return l.c.Collect(ctx), nil }

func (l *Local) Close() error { return nil }

// ReadLog reads the last lines of a log file, or runs its command (journalctl, docker logs).
func (l *Local) ReadLog(ctx context.Context, src core.LogSource, lines int) ([]string, error) {
	return ReadLogLocal(ctx, src, lines)
}

// ReadLogLocal is used by the local target and by "regno-pulse logs" on remote machines.
func ReadLogLocal(ctx context.Context, src core.LogSource, lines int) ([]string, error) {
	if src.Path != "" {
		out, err := core.TailFile(src.Path, lines)
		for i := range out {
			out[i] = core.Scrub(out[i])
		}
		return out, err
	}
	if len(src.Command) == 0 {
		return nil, fmt.Errorf("nothing to read")
	}
	args := append([]string(nil), src.Command[1:]...)
	switch src.Command[0] {
	case "journalctl":
		args = append(args, "-n", strconv.Itoa(lines))
	case "docker":
		args = append([]string{"logs", "--tail", strconv.Itoa(lines)}, args[1:]...)
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, src.Command[0], args...)
	b, err := cmd.CombinedOutput()
	text := core.StripANSI(string(b))
	var out []string
	for _, s := range splitLines(text) {
		out = append(out, core.Scrub(s))
	}
	if len(out) > lines {
		out = out[len(out)-lines:]
	}
	if err != nil && len(out) == 0 {
		return nil, err
	}
	return out, nil
}

func splitLines(s string) []string {
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	if start < len(s) {
		out = append(out, s[start:])
	}
	return out
}

// RunAction runs a plugin action (hermes doctor, claude mcp list, ...).
func (l *Local) RunAction(ctx context.Context, actionID string, out io.Writer) error {
	snap, env := l.c.Last()
	if snap == nil {
		snap = l.c.Collect(ctx)
		_, env = l.c.Last()
	}
	for _, c := range snap.Components {
		for _, a := range c.Actions {
			if a.ID != actionID {
				continue
			}
			p, ok := plugin.Get(c.Plugin).(plugin.ActionRunner)
			if !ok {
				return fmt.Errorf("%s has no actions", c.Name)
			}
			return p.RunAction(ctx, env, snap, c, actionID, out)
		}
	}
	return fmt.Errorf("unknown action %q", actionID)
}

// RunTests runs model health tests against an endpoint on this machine.
func (l *Local) RunTests(ctx context.Context, req modeltest.Request, out io.Writer) (*modeltest.Result, error) {
	snap, env := l.c.Last()
	if snap == nil {
		snap = l.c.Collect(ctx)
		_, env = l.c.Last()
	}
	ep := snap.Endpoint(req.Endpoint)
	if ep == nil {
		return nil, fmt.Errorf("no model server at %s", req.Endpoint)
	}
	return modeltest.Run(ctx, env, ep, req, out)
}
