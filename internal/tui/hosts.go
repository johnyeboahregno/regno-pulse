package tui

import (
	"context"
	"strings"
	"time"

	"github.com/johnyeboahregno/regno-pulse/internal/core"
	"github.com/johnyeboahregno/regno-pulse/internal/remote"
	"github.com/johnyeboahregno/regno-pulse/internal/target"
)

// fleetEntry is the last look at one machine.
type fleetEntry struct {
	snap     *core.Snapshot
	err      error
	at       time.Time
	checking bool
}

func (a *App) setFleet(name string, s *core.Snapshot, err error) {
	a.fleetMu.Lock()
	e := a.fleet[name]
	if e == nil {
		e = &fleetEntry{}
		a.fleet[name] = e
	}
	if s != nil || err != nil {
		e.snap, e.err, e.at = s, err, time.Now()
	}
	e.checking = false
	a.fleetMu.Unlock()
	a.app.QueueUpdateDraw(func() {
		if a.hostsView != nil {
			a.hostsView.Refresh(a.snap)
		}
	})
}

// targetFor returns the machine with this name, opening it if needed.
func (a *App) targetFor(name string) target.Target {
	if t, ok := a.targets[name]; ok {
		return t
	}
	h := remote.FindHost(name)
	for _, x := range a.hosts {
		if x.Name == name {
			h = x
		}
	}
	t := remote.New(h)
	a.targets[name] = t
	return t
}

// switchTo makes another machine the one every view shows.
func (a *App) switchTo(name string) {
	if name == a.t.Name() {
		a.replace(newChecks(a))
		return
	}
	t := a.targetFor(name)
	a.t = t
	a.snap = nil
	a.loading = true
	a.replace(newChecks(a))
	a.startLoop()
	a.flash("Now showing "+name+(map[bool]string{true: " (connecting over SSH...)", false: ""}[name != "local"]), cRow)
}

// checkFleet looks at every machine not seen in the last minute (in the background).
func (a *App) checkFleet(force bool) {
	names := []string{"local"}
	for _, h := range a.hosts {
		names = append(names, h.Name)
	}
	for _, n := range names {
		if n == a.t.Name() {
			continue // its own loop keeps it fresh
		}
		a.fleetMu.Lock()
		e := a.fleet[n]
		if e == nil {
			e = &fleetEntry{}
			a.fleet[n] = e
		}
		busy := e.checking || (!force && time.Since(e.at) < time.Minute)
		if !busy {
			e.checking = true
		}
		a.fleetMu.Unlock()
		if busy {
			continue
		}
		t := a.targetFor(n)
		go func(n string, t target.Target) {
			ctx, cancel := context.WithTimeout(a.ctx, 3*time.Minute)
			defer cancel()
			s, err := t.Snapshot(ctx)
			a.setFleet(n, s, err)
		}(n, t)
	}
}

func newHosts(a *App) *tableView {
	t := newTable(a, "Hosts", []string{"MACHINE", "STATUS", "RESULT", "SYSTEM", "RUNNING", "ENGINES", "GPU", "CHECKED"}, func(_ *core.Snapshot) []row {
		names := []string{"local"}
		addr := map[string]string{"local": "this machine"}
		for _, h := range a.hosts {
			names = append(names, h.Name)
			addr[h.Name] = h.Login() + "@" + h.Addr()
		}
		a.fleetMu.Lock()
		defer a.fleetMu.Unlock()
		var rows []row
		for _, n := range names {
			e := a.fleet[n]
			status, result, sys, run, eng, gpu, at := "not checked", "", "", "", "", "", ""
			col := cDim
			switch {
			case e == nil:
			case e.checking && e.snap == nil && e.err == nil:
				status = "checking..."
			case e.err != nil:
				status, col = "error: "+e.err.Error(), cErr
			case e.snap != nil:
				s := e.snap
				status = "ok"
				result = s.Worst().String()
				col = levelColor(s.Worst())
				sys = s.Host.Platform + " " + s.Host.Arch
				run = running(s)
				var es []string
				for _, ep := range s.Endpoints {
					if ep.Ready && ep.Engine != "openwebui" {
						es = append(es, ep.Engine)
					}
				}
				eng = orDash(strings.Join(es, ", "))
				if len(s.Host.GPUs) > 0 {
					gpu = s.Host.GPUs[0].Name
				}
				at = core.Age(time.Since(e.at)) + " ago"
				if e.checking {
					at += " (checking)"
				}
			}
			if n == a.t.Name() {
				status = "* " + status
			}
			rows = append(rows, row{key: n, cells: []string{n, status, result, sys, run, eng, gpu, at}, color: col, ref: n})
			_ = addr
		}
		return rows
	})
	t.scope = "fleet"
	t.hints = [][2]string{{"enter", "Show this machine"}, {"r", "Check again"}, {"d", "Describe"}}
	t.empty = "No machines"
	t.enter = func(r *row) { a.switchTo(r.ref.(string)) }
	t.keys['r'] = func(r *row) { a.checkFleet(true); a.flash("Checking every machine again...", cRow) }
	t.keys['d'] = func(r *row) { a.push(describeHost(a, r.ref.(string))) }
	a.hostsView = t
	t.Refresh(nil)
	a.checkFleet(false)
	if len(a.hosts) == 0 {
		t.empty = ""
		a.flash("No other machines yet: add Host entries to ~/.ssh/config, or run \"regno-pulse hosts init\"", cWarn)
	}
	return t
}

func describeHost(a *App, name string) *textView {
	v := newText(a, "describe", "Host", name)
	lines := []string{kv("Name", name)}
	for _, h := range a.hosts {
		if h.Name == name {
			lines = append(lines, kv("Address", h.Addr()), kv("User", h.Login()), kv("From", h.Source))
			if h.Key != "" {
				lines = append(lines, kv("Key", h.Key))
			}
			if h.Hermes != "" {
				lines = append(lines, kv("Hermes folder", h.Hermes))
			}
		}
	}
	if r, ok := a.targets[name].(*remote.Remote); ok && r.Platform() != "" {
		lines = append(lines, kv("System", r.Platform()))
	}
	a.fleetMu.Lock()
	if e := a.fleet[name]; e != nil {
		if e.err != nil {
			lines = append(lines, "", heading("Last error"), tag(cErr)+escape(e.err.Error()))
		}
		if e.snap != nil {
			_, verdict := e.snap.Verdict()
			lines = append(lines, "", heading("Verdict"), tag(levelColor(e.snap.Worst()))+escape(verdict))
		}
	}
	a.fleetMu.Unlock()
	v.set(lines)
	return v
}

func running(s *core.Snapshot) string {
	var r []string
	for _, c := range s.Components {
		if c.Running && c.Kind != core.KindHost {
			r = append(r, c.Name)
		}
	}
	return orDash(strings.Join(r, ", "))
}
