package tui

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/johnyeboahregno/regno-pulse/internal/core"
	"github.com/johnyeboahregno/regno-pulse/internal/modeltest"
	"github.com/rivo/tview"
)

func compName(s *core.Snapshot, id string) string {
	if c := s.Component(id); c != nil {
		return c.Name
	}
	switch id {
	case "host":
		return "System"
	case "modeltest":
		return "Model test"
	}
	return id
}

// ---- checks ----

func newChecks(a *App) *tableView {
	t := newTable(a, "Checks", []string{"LEVEL", "COMPONENT", "CHECK", "DETAIL"}, func(s *core.Snapshot) []row {
		var rows []row
		idx := make([]int, len(s.Checks))
		for i := range idx {
			idx[i] = i
		}
		sort.SliceStable(idx, func(i, j int) bool { return s.Checks[idx[i]].Level > s.Checks[idx[j]].Level })
		for _, i := range idx {
			c := s.Checks[i]
			rows = append(rows, row{key: c.Component + "/" + c.Name, cells: []string{c.Level.String(), compName(s, c.Component), c.Name, c.Detail},
				color: levelColor(c.Level), ref: c})
		}
		return rows
	})
	t.scope = a.t.Name()
	t.hints = [][2]string{{"enter", "Describe"}, {"1-9", "Views"}}
	t.empty = "No checks yet"
	t.enter = func(r *row) {
		c := r.ref.(core.Check)
		v := newText(a, "describe", "Check", c.Name)
		lines := []string{
			kv("Level", c.Level.String()), kv("Component", compName(a.snap, c.Component)), kv("Check", c.Name), "",
			heading("What was found"), tag(levelColor(c.Level)) + tview.Escape(c.Detail),
		}
		if c.Advice != "" {
			lines = append(lines, "", heading("What to do"), tag(cValue)+tview.Escape(c.Advice))
		}
		v.set(lines)
		a.push(v)
	}
	return t
}

// ---- components ----

func newComponents(a *App, kind core.Kind) *tableView {
	t := newTable(a, "Components", []string{"KIND", "NAME", "STATE", "VERSION", "RESULT", "SUMMARY"}, func(s *core.Snapshot) []row {
		var rows []row
		for _, c := range s.Components {
			if kind != "" && c.Kind != kind {
				continue
			}
			state := "installed"
			if c.Running {
				state = "running"
			} else if !c.Installed {
				state = "found"
			}
			col := levelColor(c.Worst)
			if c.Worst == core.OK {
				col = cRow
			}
			rows = append(rows, row{key: c.ID, cells: []string{string(c.Kind), c.Name, state, c.Version, c.Worst.String(), c.Summary}, color: col, ref: c})
		}
		return rows
	})
	t.scope = a.t.Name()
	t.hints = [][2]string{{"enter", "Describe"}, {"c", "Its checks"}, {"l", "Its logs"}, {"a", "Its actions"}}
	t.empty = "No harnesses or engines found"
	t.enter = func(r *row) { a.push(describeComponent(a, r.ref.(*core.Component).ID)) }
	t.keys['l'] = func(r *row) { a.push(newLogs(a, r.ref.(*core.Component).ID)) }
	t.keys['a'] = func(r *row) { a.push(newActions(a, r.ref.(*core.Component).ID)) }
	t.keys['c'] = func(r *row) {
		v := newChecks(a)
		v.scope = r.ref.(*core.Component).Name
		v.filter = ""
		id := r.ref.(*core.Component).ID
		inner := v.build
		v.build = func(s *core.Snapshot) []row {
			var out []row
			for _, x := range inner(s) {
				if x.ref.(core.Check).Component == id {
					out = append(out, x)
				}
			}
			return out
		}
		v.crumb = "checks"
		a.push(v)
	}
	return t
}

func describeComponent(a *App, id string) *textView {
	v := newText(a, "describe", "Component", id)
	v.rebuild = func(s *core.Snapshot) []string {
		c := s.Component(id)
		if c == nil {
			return []string{tag(cWarn) + "This component is no longer found."}
		}
		v.scope = c.Name
		state := "installed, not running"
		if c.Running {
			state = "running"
		}
		lines := []string{kv("Name", c.Name), kv("Kind", string(c.Kind)), kv("State", state)}
		for _, p := range [][2]string{{"Version", c.Version}, {"Program", c.Exe}, {"Settings folder", c.Home}, {"Summary", c.Summary}} {
			if p[1] != "" {
				lines = append(lines, kv(p[0], p[1]))
			}
		}
		if len(c.Endpoints) > 0 {
			lines = append(lines, kv("Model servers", strings.Join(c.Endpoints, ", ")))
		}
		if len(c.Settings) > 0 {
			lines = append(lines, "", heading("Settings (secrets hidden)"))
			for _, x := range c.Settings {
				lines = append(lines, "  "+kv(x.Key, x.Value))
			}
		}
		if len(c.Details) > 0 {
			lines = append(lines, "", heading("Details"))
			for _, x := range c.Details {
				lines = append(lines, "  "+kv(x.Key, x.Value))
			}
		}
		lines = append(lines, "", heading("Checks"))
		for _, ch := range s.Checks {
			if ch.Component == id {
				lines = append(lines, "  "+tag(levelColor(ch.Level))+tview.Escape(fmt.Sprintf("[%-4s] %s: %s", ch.Level, ch.Name, ch.Detail)))
				if ch.Advice != "" {
					lines = append(lines, "         "+tag(cDim)+tview.Escape("What to do: "+ch.Advice))
				}
			}
		}
		if len(c.Logs) > 0 {
			lines = append(lines, "", heading("Logs (l to open)"))
			for _, l := range c.Logs {
				where := l.Path
				if where == "" {
					where = strings.Join(l.Command, " ")
				}
				lines = append(lines, "  "+kv(l.Name, where))
			}
		}
		if len(c.Actions) > 0 {
			lines = append(lines, "", heading("Actions (a to run)"))
			for _, x := range c.Actions {
				lines = append(lines, "  "+kv(x.Name, x.Description))
			}
		}
		return lines
	}
	v.hints = [][2]string{{"l", "Logs"}, {"a", "Actions"}}
	v.keys['l'] = func() { a.push(newLogs(a, id)) }
	v.keys['a'] = func() { a.push(newActions(a, id)) }
	return v
}

// ---- model servers ----

func newServers(a *App) *tableView {
	t := newTable(a, "Servers", []string{"ADDRESS", "ENGINE", "STATE", "CONTEXT", "OWNER", "LOADED"}, func(s *core.Snapshot) []row {
		var rows []row
		for _, e := range s.Endpoints {
			col := cDim
			switch {
			case e.Ready:
				col = cOK
			case e.Engine != "":
				col = cWarn
			}
			ctx := ""
			if e.Context > 0 {
				ctx = fmt.Sprint(e.Context)
			}
			owner := e.Owner
			if e.OwnerPID > 0 {
				owner += fmt.Sprintf(" (%d)", e.OwnerPID)
			}
			rows = append(rows, row{key: e.Root, cells: []string{e.Root, orDash(e.Engine), e.State, ctx, owner, strings.Join(e.Loaded, ", ")}, color: col, ref: e})
		}
		return rows
	})
	t.scope = a.t.Name()
	t.hints = [][2]string{{"enter", "Describe"}, {"t", "Test model (all)"}, {"s", "Speed test"}, {"m", "Its models"}}
	t.empty = "No model server addresses known"
	t.enter = func(r *row) { a.push(describeServer(a, r.ref.(*core.Endpoint).Root)) }
	t.keys['t'] = func(r *row) { a.runTests(r.ref.(*core.Endpoint).Root, "", nil) }
	t.keys['s'] = func(r *row) { a.runTests(r.ref.(*core.Endpoint).Root, "", []string{modeltest.Speed}) }
	t.keys['m'] = func(r *row) {
		v := newModels(a)
		v.filter = r.ref.(*core.Endpoint).Root
		v.render()
		a.push(v)
	}
	return t
}

func describeServer(a *App, root string) *textView {
	v := newText(a, "describe", "Server", root)
	v.rebuild = func(s *core.Snapshot) []string {
		e := s.Endpoint(root)
		if e == nil {
			return []string{tag(cWarn) + "This address is no longer known."}
		}
		lines := []string{kv("Address", e.Root), kv("Engine", orDash(e.Engine)), kv("State", e.State)}
		for _, p := range [][2]string{{"Version", e.Version}, {"Owner", e.Owner}, {"Loaded", strings.Join(e.Loaded, ", ")}, {"Detail", e.Detail}} {
			if p[1] != "" {
				lines = append(lines, kv(p[0], p[1]))
			}
		}
		if e.Context > 0 {
			lines = append(lines, kv("Context", fmt.Sprint(e.Context)+" tokens"))
		}
		if e.NeedsKey {
			lines = append(lines, kv("API key", "needed"))
		}
		lines = append(lines, "", heading("Found through"))
		for _, src := range e.Sources {
			lines = append(lines, "  "+tag(cVal)+tview.Escape(src))
		}
		var ms []string
		for _, m := range s.Models {
			if m.Endpoint == root {
				ms = append(ms, m.Name)
			}
		}
		if len(ms) > 0 {
			lines = append(lines, "", heading("Models"))
			for _, m := range ms {
				lines = append(lines, "  "+tag(cVal)+tview.Escape(m))
			}
		}
		return lines
	}
	v.hints = [][2]string{{"t", "Test model (all)"}, {"s", "Speed test"}}
	v.keys['t'] = func() { a.runTests(root, "", nil) }
	v.keys['s'] = func() { a.runTests(root, "", []string{modeltest.Speed}) }
	return v
}

// ---- models ----

func newModels(a *App) *tableView {
	t := newTable(a, "Models", []string{"NAME", "ENGINE", "LOADED", "SIZE", "CONTEXT", "PARAMS", "QUANT", "TESTED", "SERVER"}, func(s *core.Snapshot) []row {
		var rows []row
		ms := append([]core.Model(nil), s.Models...)
		sort.SliceStable(ms, func(i, j int) bool { return ms[i].Loaded && !ms[j].Loaded })
		for _, m := range ms {
			loaded, col := "", cRow
			if m.Loaded {
				loaded, col = "yes", cOK
			}
			size, ctx := "", ""
			if m.Size > 0 {
				size = core.Size(uint64(m.Size))
			}
			if m.Context > 0 {
				ctx = fmt.Sprint(m.Context)
			}
			tested := ""
			if r := a.lastResult(m.Endpoint, m.Name); r != nil {
				tested = r.Worst().String()
				col = levelColor(r.Worst())
			}
			rows = append(rows, row{key: m.Endpoint + "|" + m.Name, cells: []string{m.Name, m.Engine, loaded, size, ctx, m.Params, m.Quant, tested, m.Endpoint},
				color: col, ref: m})
		}
		return rows
	})
	t.scope = a.t.Name()
	t.hints = [][2]string{{"t", "Test this model"}, {"s", "Speed test"}, {"enter", "Test results"}}
	t.empty = "No models listed by any running engine"
	t.keys['t'] = func(r *row) { m := r.ref.(core.Model); a.runTests(m.Endpoint, m.Name, nil) }
	t.keys['s'] = func(r *row) { m := r.ref.(core.Model); a.runTests(m.Endpoint, m.Name, []string{modeltest.Speed}) }
	t.enter = func(r *row) {
		m := r.ref.(core.Model)
		if res := a.lastResult(m.Endpoint, m.Name); res != nil {
			a.push(describeResult(a, res))
		} else {
			a.flash("Not tested yet: press t to test "+m.Name, cRow)
		}
	}
	return t
}

// ---- model tests ----

func (a *App) runTests(root, model string, tests []string) {
	if a.snap == nil {
		return
	}
	e := a.snap.Endpoint(root)
	if e == nil || !e.Ready {
		a.flash(root+" is not ready, so its model cannot be tested", cWarn)
		return
	}
	req := modeltest.Request{Endpoint: root, Model: model, Tests: tests}
	scope := root
	if model != "" {
		scope = model
	}
	var res *modeltest.Result
	v := newOutput(a, "test", "Test", scope, func(ctx context.Context, w io.Writer) error {
		var err error
		res, err = a.t.RunTests(ctx, req, w)
		return err
	}, func(err error) {
		if res != nil && len(res.Checks) > 0 {
			a.mu.Lock()
			a.results = append(a.results, res)
			a.mu.Unlock()
			a.flash(fmt.Sprintf("Test of %s finished: %s", res.Model, res.Worst()), levelColor(res.Worst()))
		}
	})
	a.push(v)
}

func (a *App) lastResult(root, model string) *modeltest.Result {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := len(a.results) - 1; i >= 0; i-- {
		r := a.results[i]
		if r.Endpoint == root && (r.Model == model || strings.TrimSuffix(r.Model, ":latest") == strings.TrimSuffix(model, ":latest")) {
			return r
		}
	}
	return nil
}

func resultCell(r *modeltest.Result, prefix string) string {
	w := core.Level(-1)
	for _, c := range r.Checks {
		if strings.HasPrefix(c.Name, prefix) && c.Level > w {
			w = c.Level
		}
	}
	if w < 0 {
		return "-"
	}
	return w.String()
}

func testSummary(r *modeltest.Result) string {
	s := fmt.Sprintf("%s %s on %s: %s", r.Started.Format("15:04"), r.Model, r.Endpoint, r.Worst())
	for _, c := range r.Checks {
		s += fmt.Sprintf("\n  [%-4s] %s: %s", c.Level, c.Name, c.Detail)
	}
	return s
}

func newTests(a *App) *tableView {
	t := newTable(a, "Tests", []string{"TIME", "MODEL", "SERVER", "SPEED", "JSON", "TOOLS", "CONTEXT", "RESULT"}, func(s *core.Snapshot) []row {
		a.mu.Lock()
		defer a.mu.Unlock()
		var rows []row
		for i := len(a.results) - 1; i >= 0; i-- {
			r := a.results[i]
			speed := resultCell(r, "Speed")
			if r.WriteTokPerS > 0 {
				speed = fmt.Sprintf("%.1f tok/s", r.WriteTokPerS)
			}
			ctx := resultCell(r, "Context")
			if r.MaxContextOK > 0 {
				ctx = fmt.Sprintf("%dK ok", r.MaxContextOK/1024)
			}
			rows = append(rows, row{key: fmt.Sprint(r.Started.UnixNano()), cells: []string{r.Started.Format("15:04:05"), r.Model, r.Endpoint, speed,
				resultCell(r, "JSON"), resultCell(r, "Tool"), ctx, r.Worst().String()}, color: levelColor(r.Worst()), ref: r})
		}
		return rows
	})
	t.scope = a.t.Name()
	t.hints = [][2]string{{"enter", "Results"}}
	t.empty = "No tests run yet. Open :servers or :models and press t (tests load the model and take a few minutes)."
	t.enter = func(r *row) { a.push(describeResult(a, r.ref.(*modeltest.Result))) }
	return t
}

func describeResult(a *App, r *modeltest.Result) *textView {
	v := newText(a, "describe", "Test", r.Model)
	lines := []string{kv("Model", r.Model), kv("Server", r.Endpoint), kv("When", r.Started.Format("2006-01-02 15:04:05")), kv("Result", r.Worst().String())}
	if r.FirstTokenMS > 0 {
		lines = append(lines, kv("First word after", fmt.Sprintf("%.1f s", float64(r.FirstTokenMS)/1000)))
	}
	if r.WriteTokPerS > 0 {
		lines = append(lines, kv("Writing speed", fmt.Sprintf("%.1f tokens/s", r.WriteTokPerS)))
	}
	if r.ReadTokPerS > 0 {
		lines = append(lines, kv("Reading speed", fmt.Sprintf("%.0f tokens/s", r.ReadTokPerS)))
	}
	if r.MaxContextOK > 0 {
		lines = append(lines, kv("Usable context", fmt.Sprintf("at least %d tokens", r.MaxContextOK)))
	}
	lines = append(lines, "", heading("Tests"))
	for _, c := range r.Checks {
		lines = append(lines, "  "+tag(levelColor(c.Level))+tview.Escape(fmt.Sprintf("[%-4s] %s: %s", c.Level, c.Name, c.Detail)))
		if c.Advice != "" {
			lines = append(lines, "         "+tag(cDim)+tview.Escape("What to do: "+c.Advice))
		}
	}
	v.set(lines)
	return v
}

// ---- processes ----

func newProcs(a *App) *tableView {
	t := newTable(a, "Procs", []string{"PID", "ROLE", "MEM", "CPU%", "PORTS", "AGE", "COMMAND"}, func(s *core.Snapshot) []row {
		var rows []row
		for _, p := range s.Processes {
			var ports []string
			for _, x := range p.Ports {
				ports = append(ports, fmt.Sprint(x))
			}
			rows = append(rows, row{key: fmt.Sprint(p.PID), cells: []string{fmt.Sprint(p.PID), p.Role, core.Size(p.RSS), fmt.Sprintf("%.1f", p.CPU),
				strings.Join(ports, ","), core.Age(time.Since(p.Started)), p.Cmdline}, ref: p})
		}
		return rows
	})
	t.scope = a.t.Name()
	t.hints = [][2]string{{"enter", "Describe"}}
	t.empty = "Nothing AI-related is running"
	t.enter = func(r *row) {
		p := r.ref.(*core.Process)
		v := newText(a, "describe", "Proc", fmt.Sprint(p.PID))
		var ports []string
		for _, x := range p.Ports {
			ports = append(ports, fmt.Sprint(x))
		}
		v.set([]string{kv("PID", fmt.Sprint(p.PID)), kv("Parent", fmt.Sprint(p.PPID)), kv("Role", p.Role), kv("Program", p.Exe), kv("User", p.User),
			kv("Memory", core.Size(p.RSS)), kv("CPU", fmt.Sprintf("%.1f%%", p.CPU)), kv("Listening on", orDash(strings.Join(ports, ", "))),
			kv("Started", p.Started.Format("2006-01-02 15:04:05")+" ("+core.Age(time.Since(p.Started))+" ago)"), "", heading("Command line"),
			tag(cVal) + tview.Escape(p.Cmdline)})
		a.push(v)
	}
	return t
}

// ---- logs ----

func newLogs(a *App, component string) *tableView {
	t := newTable(a, "Logs", []string{"COMPONENT", "NAME", "SIZE", "CHANGED", "WHERE"}, func(s *core.Snapshot) []row {
		var rows []row
		for _, l := range s.Logs {
			if component != "" && l.Component != component {
				continue
			}
			size, age := "", ""
			if l.Size > 0 {
				size = core.Size(uint64(l.Size))
			}
			if !l.Modified.IsZero() {
				age = core.Age(time.Since(l.Modified)) + " ago"
			}
			where := l.Path
			if where == "" {
				where = strings.Join(l.Command, " ")
			}
			col := cRow
			if !l.Modified.IsZero() && time.Since(l.Modified) < 10*time.Minute {
				col = cOK
			}
			rows = append(rows, row{key: l.ID, cells: []string{compName(s, l.Component), l.Name, size, age, where}, color: col, ref: l})
		}
		return rows
	})
	t.scope = a.t.Name()
	if component != "" {
		t.scope = component
	}
	t.hints = [][2]string{{"enter", "Open (live)"}}
	t.empty = "No logs found"
	t.enter = func(r *row) { a.push(newLogView(a, r.ref.(core.LogSource))) }
	return t
}

// ---- actions ----

func newActions(a *App, component string) *tableView {
	t := newTable(a, "Actions", []string{"COMPONENT", "NAME", "DESCRIPTION"}, func(s *core.Snapshot) []row {
		var rows []row
		for _, x := range s.Actions {
			if component != "" && x.Component != component {
				continue
			}
			rows = append(rows, row{key: x.ID, cells: []string{compName(s, x.Component), x.Name, x.Description}, ref: x})
		}
		return rows
	})
	t.scope = a.t.Name()
	if component != "" {
		t.scope = component
	}
	t.hints = [][2]string{{"enter", "Run"}}
	t.empty = "No actions for what was found"
	t.enter = func(r *row) {
		x := r.ref.(core.Action)
		a.push(newOutput(a, "action", "Action", x.Name, func(ctx context.Context, w io.Writer) error {
			return a.t.RunAction(ctx, x.ID, w)
		}, func(err error) {
			if err == nil {
				a.flash(x.Name+" finished", cOK)
			} else {
				a.flash(x.Name+" failed: "+err.Error(), cErr)
			}
		}))
	}
	return t
}

// ---- system ----

func newSystem(a *App) *textView {
	v := newText(a, "system", "System", a.t.Name())
	v.rebuild = func(s *core.Snapshot) []string {
		h := s.Host
		plat := h.Platform
		if h.WSL {
			plat += " (in WSL)"
		}
		ramUsed := 0.0
		if h.RAMTotal > 0 {
			ramUsed = 100 * (1 - float64(h.RAMFree)/float64(h.RAMTotal))
		}
		lines := []string{kv("Host", h.Hostname), kv("User", h.User), kv("System", plat), kv("Kernel", h.Kernel), kv("Uptime", core.Age(h.Uptime)), "",
			heading("Processor"), kv("Model", h.CPU), kv("Architecture", h.Arch), kv("Cores", fmt.Sprint(h.Cores)), kv("Busy", fmt.Sprintf("%.0f%%", h.CPUPercent))}
		if h.Load != "" {
			lines = append(lines, kv("Load", h.Load))
		}
		lines = append(lines, "", heading("Memory"),
			kv("RAM", fmt.Sprintf("%s available of %s (%.0f%% used)", core.Size(h.RAMFree), core.Size(h.RAMTotal), ramUsed)),
			kv("Swap", fmt.Sprintf("%s free of %s", core.Size(h.SwapFree), core.Size(h.SwapTotal))), "",
			heading("Disk"), kv(h.DiskPath, fmt.Sprintf("%s free of %s", core.Size(h.DiskFree), core.Size(h.DiskTotal))), "", heading("Graphics"))
		if len(h.GPUs) == 0 {
			lines = append(lines, tag(cDim)+"No GPU found (models run on the processor)")
		}
		for _, g := range h.GPUs {
			d := g.Name
			if g.VRAMTotal > 0 {
				d += fmt.Sprintf(", %s memory", core.Size(g.VRAMTotal))
				if g.VRAMUsed > 0 {
					d += fmt.Sprintf(" (%s used)", core.Size(g.VRAMUsed))
				}
			}
			if g.Driver != "" {
				d += ", driver " + g.Driver
			}
			lines = append(lines, kv(g.Source, d))
		}
		if len(h.Proxy) > 0 {
			lines = append(lines, "", heading("Proxy"))
			var keys []string
			for k := range h.Proxy {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				lines = append(lines, kv(k, h.Proxy[k]))
			}
		}
		lines = append(lines, "", heading("System checks"))
		for _, c := range s.Checks {
			if c.Component == "host" {
				lines = append(lines, tag(levelColor(c.Level))+tview.Escape(fmt.Sprintf("[%-4s] %s: %s", c.Level, c.Name, c.Detail)))
			}
		}
		if len(s.Errors) > 0 {
			lines = append(lines, "", heading("Errors while checking"))
			for _, e := range s.Errors {
				lines = append(lines, tag(cErr)+tview.Escape(e))
			}
		}
		return lines
	}
	return v
}

// ---- help ----

func newHelp(a *App) *textView {
	v := newText(a, "help", "Help", core.AppName+" "+core.Version)
	k := func(key, what string) string {
		return tag(cHintKey) + tview.Escape(fmt.Sprintf("%-14s", key)) + tag(cText) + tview.Escape(what)
	}
	v.set([]string{
		heading("Views (type : then the name; Tab completes)"),
		k(":checks   1", "Every check and its result, worst first"),
		k(":components 2", "Harnesses (Hermes, Claude Code, Codex, Open WebUI) and engines found"),
		k(":servers  3", "Model server addresses: what answers, loaded model, context"),
		k(":models   4", "Models the engines have, and test results"),
		k(":tests    5", "Model test results"),
		k(":procs    6", "Running AI-related programs"),
		k(":logs     7", "Every log found; Enter opens it live"),
		k(":actions  8", "Things you can run on purpose, e.g. hermes doctor"),
		k(":system   9", "Processor, memory, disk, GPU, proxy"),
		k(":hosts", "Every machine: this one and those in hosts.yaml / ~/.ssh/config"),
		k(":host <name>", "Show another machine (over SSH; nothing stays installed there)"),
		k(":report", "Save a text report to your home folder and copy it"),
		k(":hermes <dir>", "Use this Hermes folder (remembered)"),
		k(":quit", "Leave (or ctrl-c)"),
		"",
		heading("Keys"),
		k("up/down j/k", "Move"), k("enter", "Open or describe"), k("/", "Filter (a regular expression; esc clears)"),
		k("esc", "Back"), k("ctrl-r", "Refresh now (it also refreshes every 5 seconds)"), k("?", "This help"),
		"",
		heading("In a log"),
		k("p", "Pause or resume"), k("s", "Problems only (errors and warnings)"), k("w", "Wrap long lines"),
		k("+ / -", "More or fewer lines"), k("g / G", "Top / bottom (bottom follows new lines)"),
		"",
		heading("Model tests"),
		tag(cText) + "On :servers or :models press t for every test, or s for the speed test. Tests send real requests:",
		tag(cText) + "they load the model and can take minutes. They check speed, JSON output, tool calling (what agents need)",
		tag(cText) + "and whether the model can really use 8K, 32K and 64K tokens of context.",
		"",
		heading("Privacy"),
		tag(cText) + "API keys, tokens and passwords are hidden everywhere, including reports and logs.",
		tag(cDim) + tview.Escape(core.Repo),
	})
	return v
}

// ---- clipboard ----

func copyToClipboard(text string) string {
	var cands [][]string
	switch runtime.GOOS {
	case "windows":
		cands = [][]string{{"clip"}}
	case "darwin":
		cands = [][]string{{"pbcopy"}}
	default:
		cands = [][]string{{"wl-copy"}, {"xclip", "-selection", "clipboard"}, {"xsel", "--clipboard", "--input"}, {"clip.exe"}}
	}
	for _, c := range cands {
		if _, err := exec.LookPath(c[0]); err != nil {
			continue
		}
		cmd := exec.Command(c[0], c[1:]...)
		cmd.Stdin = strings.NewReader(text)
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		done := make(chan error, 1)
		go func() { done <- cmd.Run() }()
		select {
		case err := <-done:
			cancel()
			if err == nil {
				return c[0]
			}
		case <-ctx.Done():
			cancel()
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
		}
	}
	return ""
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
