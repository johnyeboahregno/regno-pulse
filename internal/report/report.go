// Package report writes a snapshot as plain text, for pasting into a message.
package report

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/johnyeboahregno/regno-pulse/internal/core"
)

// Text formats a snapshot. extra is appended (e.g. action output), already scrubbed.
func Text(s *core.Snapshot, extra string) string {
	var b strings.Builder
	w := func(f string, a ...any) { fmt.Fprintf(&b, f+"\n", a...) }
	w("%s %s (%s) - report for %s (%s), %s", core.AppName, core.Version, core.Date, s.Host.Hostname, s.Target, s.Taken.Format("2006-01-02 15:04:05"))
	w("API keys and passwords are hidden. Folder paths and log lines are included.")
	w("")
	_, verdict := s.Verdict()
	w("Verdict: %s", verdict)
	w("")
	w("== Checks ==")
	comps := map[string]string{}
	for _, c := range s.Components {
		comps[c.ID] = c.Name
	}
	checks := append([]core.Check(nil), s.Checks...)
	sort.SliceStable(checks, func(i, j int) bool { return checks[i].Level > checks[j].Level })
	for _, c := range checks {
		w("[%-4s] %s / %s: %s", c.Level, comps[c.Component], c.Name, c.Detail)
		if c.Advice != "" {
			w("       What to do: %s", c.Advice)
		}
	}
	w("")
	w("== Components ==")
	for _, c := range s.Components {
		state := "installed"
		if c.Running {
			state = "running"
		} else if !c.Installed {
			state = "found"
		}
		w("%-12s %-26s %-9s %s  %s", c.Kind, c.Name, state, c.Version, c.Summary)
		for _, kv := range c.Settings {
			w("    %s: %s", kv.Key, kv.Value)
		}
		for _, kv := range c.Details {
			w("    %s: %s", kv.Key, kv.Value)
		}
	}
	w("")
	w("== Model servers ==")
	for _, e := range s.Endpoints {
		w("%-24s %-10s %s%s", e.Root, orDash(e.Engine), e.State, opt("; loaded: ", strings.Join(e.Loaded, ", ")))
		if e.Context > 0 {
			w("    context: %d", e.Context)
		}
		if e.Detail != "" {
			w("    %s", e.Detail)
		}
		w("    found through: %s", strings.Join(e.Sources, "; "))
	}
	if len(s.Models) > 0 {
		w("")
		w("== Models ==")
		ms := append([]core.Model(nil), s.Models...)
		sort.Slice(ms, func(i, j int) bool { return ms[i].Loaded && !ms[j].Loaded })
		for _, m := range ms {
			loaded := ""
			if m.Loaded {
				loaded = "loaded"
			}
			w("%-32s %-9s %-7s %-9s ctx %-6s %s", m.Name, m.Engine, loaded, sizeOrDash(m.Size), ctxOrDash(m.Context), strings.TrimSpace(m.Params+" "+m.Quant))
		}
	}
	w("")
	w("== Processes ==")
	if len(s.Processes) == 0 {
		w("(none related to AI running)")
	}
	for _, p := range s.Processes {
		w("%7d %-28s %9s cpu %5.1f%% ports %-12s age %s", p.PID, p.Role, core.Size(p.RSS), p.CPU, ports(p.Ports), core.Age(time.Since(p.Started)))
		cmd := p.Cmdline
		if len(cmd) > 300 {
			cmd = cmd[:300] + "..."
		}
		w("        %s", cmd)
	}
	h := s.Host
	w("")
	w("== System ==")
	wsl := ""
	if h.WSL {
		wsl = " in WSL"
	}
	w("Host: %s (%s), user %s", h.Hostname, h.Platform+wsl, h.User)
	w("Kernel: %s; uptime %s", h.Kernel, core.Age(h.Uptime))
	w("Processor: %s [%s], %d cores, %.0f%% busy", h.CPU, h.Arch, h.Cores, h.CPUPercent)
	w("Memory: %s available of %s; swap %s free of %s", core.Size(h.RAMFree), core.Size(h.RAMTotal), core.Size(h.SwapFree), core.Size(h.SwapTotal))
	w("Disk: %s free of %s (%s)", core.Size(h.DiskFree), core.Size(h.DiskTotal), h.DiskPath)
	for _, g := range h.GPUs {
		w("GPU: %s %s %s", g.Name, sizeIf(g.VRAMTotal), g.Driver)
	}
	if len(h.Proxy) > 0 {
		var p []string
		for k, v := range h.Proxy {
			p = append(p, k+"="+v)
		}
		sort.Strings(p)
		w("Proxy: %s", strings.Join(p, ", "))
	}
	w("")
	w("== Logs ==")
	for _, l := range s.Logs {
		where := l.Path
		if where == "" {
			where = strings.Join(l.Command, " ")
		}
		w("%s / %s: %s", comps[l.Component], l.Name, where)
	}
	if len(s.Errors) > 0 {
		w("")
		w("== Errors while checking ==")
		for _, e := range s.Errors {
			w("%s", e)
		}
	}
	if extra != "" {
		w("")
		w("%s", core.Scrub(extra))
	}
	return b.String()
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func opt(prefix, s string) string {
	if s == "" {
		return ""
	}
	return prefix + s
}

func ports(p []uint32) string {
	if len(p) == 0 {
		return "-"
	}
	var s []string
	for _, x := range p {
		s = append(s, fmt.Sprint(x))
	}
	return strings.Join(s, ",")
}

func sizeOrDash(n int64) string {
	if n <= 0 {
		return "-"
	}
	return core.Size(uint64(n))
}

func sizeIf(n uint64) string {
	if n == 0 {
		return ""
	}
	return "(" + core.Size(n) + ")"
}

func ctxOrDash(n int) string {
	if n <= 0 {
		return "-"
	}
	return fmt.Sprint(n)
}
