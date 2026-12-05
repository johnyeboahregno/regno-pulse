package sysinfo

import (
	"context"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/johnyeboahregno/regno-pulse/internal/core"
	gnet "github.com/shirou/gopsutil/v4/net"
	"github.com/shirou/gopsutil/v4/process"
)

// Classifier names a process's role and the plugin it belongs to, or returns ok=false.
type Classifier func(name string, argv []string) (role, component string, ok bool)

// Scan lists processes, keeps the AI-related ones (as the classifiers decide), and maps
// listening ports to their owners. prev and elapsed give CPU use since the last scan.
func (e *Env) Scan(ctx context.Context, classify Classifier, prev []*core.Process, elapsed time.Duration) {
	e.Processes = nil
	e.PortOwner = map[uint32]int32{}
	e.Names = map[int32]string{}
	before := map[int32]*core.Process{}
	for _, p := range prev {
		before[p.PID] = p
	}
	procs, _ := process.ProcessesWithContext(ctx)
	self := int32(os.Getpid())
	for _, p := range procs {
		name, _ := p.NameWithContext(ctx)
		e.Names[p.Pid] = name
		if p.Pid == self || p.Pid == 0 {
			continue
		}
		if runtime.GOOS == "windows" && !maybeAI(name) {
			continue // reading every command line is slow on Windows
		}
		argv, _ := p.CmdlineSliceWithContext(ctx)
		role, comp, ok := classify(name, argv)
		if !ok {
			continue
		}
		cp := &core.Process{PID: p.Pid, Name: name, Role: role, Component: comp, Cmdline: core.Scrub(strings.Join(argv, " "))}
		cp.PPID, _ = p.PpidWithContext(ctx)
		cp.User, _ = p.UsernameWithContext(ctx)
		cp.Exe, _ = p.ExeWithContext(ctx)
		if mi, err := p.MemoryInfoWithContext(ctx); err == nil && mi != nil {
			cp.RSS = mi.RSS
		}
		if ct, err := p.CreateTimeWithContext(ctx); err == nil {
			cp.Started = time.UnixMilli(ct)
		}
		if t, err := p.TimesWithContext(ctx); err == nil && t != nil {
			cp.SetCPUTime(t.User + t.System)
			if b, ok := before[p.Pid]; ok && elapsed > 0 {
				cp.CPU = (cp.CPUTime() - b.CPUTime()) / elapsed.Seconds() * 100
				if cp.CPU < 0 {
					cp.CPU = 0
				}
			}
		}
		e.Processes = append(e.Processes, cp)
	}
	conns, _ := gnet.ConnectionsWithContext(ctx, "tcp")
	for _, c := range conns {
		if c.Status != "LISTEN" {
			continue
		}
		if _, seen := e.PortOwner[c.Laddr.Port]; !seen || c.Pid != 0 {
			e.PortOwner[c.Laddr.Port] = c.Pid
		}
	}
	for _, p := range e.Processes {
		for port, pid := range e.PortOwner {
			if pid == p.PID {
				p.Ports = append(p.Ports, port)
			}
		}
		sortPorts(p.Ports)
	}
}

// maybeAI is a cheap name filter so we only read command lines of likely processes
// (reading every command line is slow on Windows). Interpreters stay in: agents run in them.
func maybeAI(name string) bool {
	n := strings.ToLower(strings.TrimSuffix(strings.ToLower(name), ".exe"))
	for _, k := range []string{"python", "node", "bun", "deno", "hermes", "claude", "codex", "ollama", "llama", "vllm",
		"lms", "lm studio", "lm-studio", "open-webui", "uvicorn", "gunicorn", "docker", "pwsh", "powershell"} {
		if strings.Contains(n, k) {
			return true
		}
	}
	return false
}

func sortPorts(p []uint32) {
	for i := 1; i < len(p); i++ {
		for j := i; j > 0 && p[j] < p[j-1]; j-- {
			p[j], p[j-1] = p[j-1], p[j]
		}
	}
}

// PortOwnerName describes who listens on a port: "llama-server (PID 1234)", "a program of
// another user", or "" if nothing listens (as far as we can see).
func (e *Env) PortOwnerName(port uint32) (string, int32, bool) {
	pid, ok := e.PortOwner[port]
	if !ok {
		return "", 0, false
	}
	if pid == 0 {
		return "a program of another user", 0, true
	}
	return e.Names[pid] + " (PID " + itoa(int(pid)) + ")", pid, true
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	neg := i < 0
	if neg {
		i = -i
	}
	var b [20]byte
	n := len(b)
	for i > 0 {
		n--
		b[n] = byte('0' + i%10)
		i /= 10
	}
	if neg {
		n--
		b[n] = '-'
	}
	return string(b[n:])
}
