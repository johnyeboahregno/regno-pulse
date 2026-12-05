// Package collect takes a snapshot of this machine: host facts, processes, model servers,
// every plugin's components, and all checks.
package collect

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/johnyeboahregno/regno-pulse/internal/core"
	"github.com/johnyeboahregno/regno-pulse/internal/engines"
	"github.com/johnyeboahregno/regno-pulse/internal/plugin"
	"github.com/johnyeboahregno/regno-pulse/internal/sysinfo"
)

const gb = 1 << 30

// Collector keeps what is needed between snapshots (for CPU use).
type Collector struct {
	mu       sync.Mutex
	Options  Options
	prev     []*core.Process
	prevTime time.Time
	lastEnv  *sysinfo.Env
	lastSnap *core.Snapshot
}

// Options from the command line or the interface.
type Options struct {
	HermesHome string // folder picked for Hermes, "" for automatic
}

// New returns a collector.
func New(o Options) *Collector { return &Collector{Options: o} }

// Last returns the latest snapshot and its environment (for actions and logs).
func (c *Collector) Last() (*core.Snapshot, *sysinfo.Env) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lastSnap, c.lastEnv
}

// Collect takes one snapshot.
func (c *Collector) Collect(ctx context.Context) *core.Snapshot {
	start := time.Now()
	env := sysinfo.New()
	c.mu.Lock()
	env.HermesHome = c.Options.HermesHome
	prev, prevTime := c.prev, c.prevTime
	c.mu.Unlock()
	elapsed := time.Duration(0)
	if !prevTime.IsZero() {
		elapsed = start.Sub(prevTime)
	}
	snap := &core.Snapshot{Schema: core.SchemaVersion, Tool: core.AppName + " " + core.Version, Target: "local", Taken: start}

	env.Scan(ctx, plugin.Classify, prev, elapsed)
	snap.Processes = env.Processes
	sort.Slice(snap.Processes, func(i, j int) bool { return snap.Processes[i].RSS > snap.Processes[j].RSS })

	// 1. Every plugin says which addresses to probe; 2. probe them all at once.
	w := &plugin.Wants{}
	plugins := plugin.All()
	for _, p := range plugins {
		safe(snap, p.ID()+" (settings)", func() { p.Want(ctx, env, w) })
	}
	snap.Endpoints = w.Endpoints()
	snap.Models = engines.ProbeAll(ctx, env, snap.Endpoints)
	sort.Slice(snap.Endpoints, func(i, j int) bool {
		a, b := snap.Endpoints[i], snap.Endpoints[j]
		if a.Ready != b.Ready {
			return a.Ready
		}
		return a.Root < b.Root
	})

	// 3. Host facts and checks (the disk checked is the one Hermes or the home folder is on).
	snap.Host = env.HostInfo(ctx, env.HermesHome)
	host := &core.Component{ID: "host", Plugin: "host", Kind: core.KindHost, Name: "This machine", Installed: true, Running: true,
		Summary: fmt.Sprintf("%s, %s, %s RAM", snap.Host.Platform, snap.Host.Arch, core.Size(snap.Host.RAMTotal))}
	snap.Components = append(snap.Components, host)
	snap.Checks = append(snap.Checks, hostChecks(snap)...)

	// 4. Plugins find their components (engines first), then judge them.
	for _, p := range plugins {
		safe(snap, p.ID(), func() { snap.Components = append(snap.Components, p.Discover(ctx, env, snap)...) })
	}
	for _, comp := range snap.Components {
		if comp.Kind == core.KindHost {
			continue
		}
		p := plugin.Get(comp.Plugin)
		if p == nil {
			continue
		}
		safe(snap, comp.ID+" (checks)", func() { snap.Checks = append(snap.Checks, p.Check(ctx, env, snap, comp)...) })
	}
	snap.Checks = append(snap.Checks, crossChecks(snap)...)
	snap.Finish()
	snap.DurationMS = time.Since(start).Milliseconds()

	c.mu.Lock()
	c.prev, c.prevTime, c.lastEnv, c.lastSnap = snap.Processes, start, env, snap
	c.mu.Unlock()
	return snap
}

// safe runs a plugin step; a crash in one plugin becomes an error line, not a dead program.
func safe(snap *core.Snapshot, what string, f func()) {
	defer func() {
		if r := recover(); r != nil {
			snap.Errors = append(snap.Errors, fmt.Sprintf("%s: %v", what, r))
		}
	}()
	f()
}

func hostChecks(s *core.Snapshot) []core.Check {
	h := s.Host
	var out []core.Check
	add := func(l core.Level, name, detail, advice string) {
		out = append(out, core.Check{Level: l, Component: "host", Name: name, Detail: detail, Advice: advice})
	}
	var engineRSS uint64
	for _, p := range s.Processes {
		if strings.HasPrefix(p.Role, "Model ") {
			engineRSS += p.RSS
		}
	}
	free := float64(h.RAMFree) / gb
	mem := fmt.Sprintf("%.1f GB available of %.1f GB", free, float64(h.RAMTotal)/gb)
	if engineRSS > 0 {
		mem += "; model servers use " + core.Size(engineRSS)
	}
	switch {
	case h.RAMTotal == 0:
	case free < 1:
		add(core.Fail, "Memory", mem, "The machine is nearly out of memory: close other programs, or use a smaller model.")
	case free < 2.5:
		add(core.Warn, "Memory", mem, "Memory is tight: a model may load slowly or fail. Close large programs (browsers, games).")
	default:
		add(core.OK, "Memory", mem, "")
	}
	if h.SwapTotal > 0 {
		used := float64(h.SwapTotal-h.SwapFree) / float64(h.SwapTotal)
		if used > 0.5 && h.SwapTotal-h.SwapFree > gb {
			add(core.Warn, "Swap", fmt.Sprintf("%.0f%% of %s swap in use", used*100, core.Size(h.SwapTotal)),
				"The machine is short of memory and paging to disk; models will be very slow.")
		}
	}
	if h.DiskTotal > 0 {
		d := fmt.Sprintf("%.1f GB free on %s", float64(h.DiskFree)/gb, h.DiskPath)
		switch {
		case h.DiskFree < gb:
			add(core.Fail, "Disk space", d, "Free some space: models and logs need room.")
		case h.DiskFree < 5*gb:
			add(core.Warn, "Disk space", d, "Low: model downloads may fail.")
		default:
			add(core.OK, "Disk space", d, "")
		}
	}
	if len(h.GPUs) == 0 {
		add(core.Info, "GPU", "No GPU found (NVIDIA, AMD, Apple or Windows)", "Models run on the CPU: use small ones (1B-8B) and expect a few tokens per second.")
	} else {
		var names []string
		for _, g := range h.GPUs {
			n := g.Name
			if g.VRAMTotal > 0 {
				n += " (" + core.Size(g.VRAMTotal) + ")"
			}
			names = append(names, n)
		}
		add(core.OK, "GPU", strings.Join(names, "; "), "")
	}
	// A proxy without an exception for localhost can swallow requests to local model servers.
	proxy, noProxy := "", ""
	for k, v := range h.Proxy {
		lk := strings.ToLower(k)
		if lk == "no_proxy" {
			noProxy += "," + v
		} else {
			proxy = v
		}
	}
	if proxy != "" {
		if !strings.Contains(noProxy, "localhost") && !strings.Contains(noProxy, "127.0.0.1") {
			add(core.Warn, "Proxy", "A proxy is set ("+proxy+") with no exception for localhost",
				"Some tools send requests for 127.0.0.1 through it and never reach the local model. Add NO_PROXY=localhost,127.0.0.1.")
		} else {
			add(core.OK, "Proxy", "Proxy set, with localhost excepted", "")
		}
	}
	return out
}

func crossChecks(s *core.Snapshot) []core.Check {
	var out []core.Check
	holders := map[string][]string{}
	for _, m := range s.Models {
		if m.Loaded && m.Engine != "openai" {
			holders[m.Engine] = append(holders[m.Engine], m.Name)
		}
	}
	if len(holders) > 1 {
		var parts []string
		for e, ms := range holders {
			parts = append(parts, e+": "+strings.Join(ms, ", "))
		}
		sort.Strings(parts)
		out = append(out, core.Check{Level: core.Warn, Component: "host", Name: "Engines competing",
			Detail: "Several engines hold models in memory at once (" + strings.Join(parts, "; ") + ")",
			Advice: "They share RAM and GPU memory. Stop the ones your harnesses do not use."})
	}
	return out
}
