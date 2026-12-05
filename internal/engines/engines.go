package engines

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/johnyeboahregno/regno-pulse/internal/core"
	"github.com/johnyeboahregno/regno-pulse/internal/plugin"
	"github.com/johnyeboahregno/regno-pulse/internal/sysinfo"
)

// engine is one inference engine; the differences between engines are in its fields.
type engine struct {
	id, name    string
	ports       []uint32
	classify    func(base string, argv []string) (string, bool)
	exe         func(env *sysinfo.Env) string
	versionArgs []string
	settings    func(env *sysinfo.Env, procs []*core.Process) []core.KV
	logs        func(env *sysinfo.Env, procs []*core.Process) []core.LogSource
	startHint   func(env *sysinfo.Env) string
}

func init() {
	for _, e := range []*engine{ollama(), llamacpp(), lmstudio(), vllm(), generic()} {
		plugin.Register(e)
	}
}

func (e *engine) ID() string      { return e.id }
func (e *engine) Name() string    { return e.name }
func (e *engine) Kind() core.Kind { return core.KindEngine }

func (e *engine) Classify(name string, argv []string) (string, bool) {
	if e.classify == nil {
		return "", false
	}
	base := strings.ToLower(strings.TrimSuffix(filepath.Base(name), ".exe"))
	if len(argv) > 0 {
		if b := strings.ToLower(strings.TrimSuffix(filepath.Base(argv[0]), ".exe")); b != "" {
			base = b
		}
	}
	return e.classify(base, argv)
}

func (e *engine) Want(ctx context.Context, env *sysinfo.Env, w *plugin.Wants) {
	for _, p := range e.ports {
		w.Add(fmt.Sprintf("http://127.0.0.1:%d", p), "default "+e.name+" port", "")
	}
	for _, p := range env.Processes {
		if p.Component == e.id {
			for _, port := range p.Ports {
				w.Add(fmt.Sprintf("http://127.0.0.1:%d", port), e.name+" process (PID "+fmt.Sprint(p.PID)+")", "")
			}
		}
	}
}

var (
	versionMu    sync.Mutex
	versionCache = map[string]string{}
)

func (e *engine) version(ctx context.Context, env *sysinfo.Env, exe string) string {
	if exe == "" || e.versionArgs == nil {
		return ""
	}
	versionMu.Lock()
	v, ok := versionCache[exe]
	versionMu.Unlock()
	if ok {
		return v
	}
	out, _, err := env.Run(ctx, 8*time.Second, nil, exe, e.versionArgs...)
	if err == nil {
		for _, l := range strings.Split(out, "\n") {
			if strings.Contains(strings.ToLower(l), "version") || regexp.MustCompile(`\d+\.\d+`).MatchString(l) {
				v = strings.TrimSpace(l)
				break
			}
		}
	}
	versionMu.Lock()
	versionCache[exe] = v
	versionMu.Unlock()
	return v
}

func (e *engine) Discover(ctx context.Context, env *sysinfo.Env, snap *core.Snapshot) []*core.Component {
	var procs []*core.Process
	for _, p := range snap.Processes {
		if p.Component == e.id {
			procs = append(procs, p)
		}
	}
	var eps []*core.Endpoint
	for _, ep := range snap.Endpoints {
		if ep.Engine == e.id {
			eps = append(eps, ep)
		}
	}
	exe := ""
	if e.exe != nil {
		exe = e.exe(env)
	}
	if exe == "" && len(procs) > 0 {
		exe = procs[0].Exe
	}
	if exe == "" && len(procs) == 0 && len(eps) == 0 {
		return nil
	}
	c := &core.Component{ID: e.id, Plugin: e.id, Kind: core.KindEngine, Name: e.name, Installed: exe != "", Exe: exe}
	for _, ep := range eps {
		c.Endpoints = append(c.Endpoints, ep.Root)
		if ep.Ready {
			c.Running = true
		}
		if c.Version == "" && ep.Version != "" {
			c.Version = ep.Version
		}
	}
	if len(procs) > 0 {
		c.Running = true
	}
	if c.Version == "" {
		c.Version = e.version(ctx, env, exe)
	}
	if e.settings != nil {
		c.Settings = e.settings(env, procs)
	}
	if e.logs != nil {
		for _, l := range e.logs(env, procs) {
			l.Component = e.id
			if l.ID == "" {
				l.ID = e.id + ":" + l.Name
			}
			c.Logs = append(c.Logs, l)
		}
	}
	var loaded []string
	for _, m := range snap.Models {
		if m.Engine == e.id && m.Loaded {
			loaded = append(loaded, m.Name)
		}
	}
	switch {
	case len(loaded) > 0:
		c.Summary = "loaded: " + strings.Join(loaded, ", ")
	case c.Running:
		c.Summary = "running, no model loaded"
	default:
		c.Summary = "installed, not running"
	}
	return []*core.Component{c}
}

func (e *engine) Check(ctx context.Context, env *sysinfo.Env, snap *core.Snapshot, c *core.Component) []core.Check {
	var out []core.Check
	add := func(l core.Level, name, detail, advice string) {
		out = append(out, core.Check{Level: l, Component: c.ID, Name: name, Detail: detail, Advice: advice})
	}
	if len(c.Endpoints) == 0 {
		if c.Running {
			add(core.Fail, e.name, "The program is running, but no server answers on its ports",
				"It may still be starting, or it crashed while loading a model. See its log.")
		} else {
			hint := "Start it when you need it."
			if e.startHint != nil {
				hint = e.startHint(env)
			}
			add(core.Info, e.name, "Installed, not running", hint)
		}
		return out
	}
	for _, root := range c.Endpoints {
		ep := snap.Endpoint(root)
		switch {
		case ep.NeedsKey:
			add(core.Warn, e.name, ep.State+" ("+root+")", "Checks that need the model cannot run. The harness using it has the key in its settings.")
		case ep.Ready:
			d := fmt.Sprintf("%s at %s is ready", e.name, root)
			if len(ep.Loaded) > 0 {
				d += "; loaded: " + strings.Join(ep.Loaded, ", ")
			}
			if ep.Context > 0 {
				d += fmt.Sprintf("; context %d", ep.Context)
			}
			add(core.OK, e.name, d, "")
			if ep.Context > 0 && ep.Context < 8192 && len(ep.Loaded) > 0 {
				add(core.Warn, "Context window", fmt.Sprintf("%s gives only %d tokens", root, ep.Context),
					"Coding agents need 32K-64K. Raise the context in "+e.name+" (see HELP.md).")
			}
		case strings.HasPrefix(ep.State, "Loading"):
			add(core.Warn, e.name, root+" is still loading the model", "Wait a minute. If it never finishes, the machine may be short of memory (see Memory).")
		default:
			add(core.Warn, e.name, root+": "+ep.State, "")
		}
	}
	// Models only partly in GPU memory run much slower.
	for _, m := range snap.Models {
		if m.Engine != e.id || !m.Loaded || m.VRAM <= 0 || m.Size <= 0 || m.VRAM >= m.Size {
			continue
		}
		pct := float64(m.VRAM) / float64(m.Size) * 100
		add(core.Warn, "Model placement", fmt.Sprintf("%s is only %.0f%% in GPU memory; the rest runs on the CPU", m.Name, pct),
			"It will be slow. Use a smaller model or quantisation, a smaller context, or close programs using the GPU.")
	}
	return out
}

// ---------------------------------------------------------------------------- engines

func ollama() *engine {
	return &engine{
		id: "ollama", name: "Ollama", ports: []uint32{11434},
		classify: func(base string, argv []string) (string, bool) {
			if base != "ollama" && base != "ollama app" && base != "ollama-app" {
				return "", false
			}
			if len(argv) > 1 && argv[1] == "runner" {
				return "Model runner (Ollama)", true
			}
			if len(argv) > 1 && argv[1] == "serve" {
				return "Model server (Ollama)", true
			}
			if base != "ollama" {
				return "Ollama app", true
			}
			return "", false
		},
		exe: func(env *sysinfo.Env) string {
			return env.Which("ollama", filepath.Join(env.LocalAppData(), "Programs", "Ollama", "ollama.exe"))
		},
		versionArgs: []string{"--version"},
		settings: func(env *sysinfo.Env, _ []*core.Process) []core.KV {
			var kv []core.KV
			for _, k := range []string{"OLLAMA_HOST", "OLLAMA_MODELS", "OLLAMA_CONTEXT_LENGTH", "OLLAMA_FLASH_ATTENTION", "OLLAMA_KV_CACHE_TYPE", "OLLAMA_KEEP_ALIVE", "OLLAMA_NUM_PARALLEL"} {
				if v := os.Getenv(k); v != "" {
					kv = append(kv, core.KV{Key: k + " (this shell)", Value: v})
				}
			}
			return kv
		},
		logs: func(env *sysinfo.Env, _ []*core.Process) []core.LogSource {
			var out []core.LogSource
			dirs := []string{env.Path(".ollama", "logs")}
			if env.OS == "windows" {
				dirs = append([]string{filepath.Join(env.LocalAppData(), "Ollama")}, dirs...)
			}
			for _, d := range dirs {
				out = append(out, filesIn(d, `^(server|app)(-\d+)?\.log$`, "")...)
			}
			out = append(out, journal("ollama.service")...)
			return out
		},
		startHint: func(env *sysinfo.Env) string {
			if env.OS == "linux" {
				return `Start it with "sudo systemctl start ollama", or "ollama serve" in a terminal.`
			}
			return "Start the Ollama app."
		},
	}
}

func llamacpp() *engine {
	return &engine{
		id: "llamacpp", name: "llama.cpp", ports: []uint32{8080},
		classify: func(base string, _ []string) (string, bool) {
			if strings.HasPrefix(base, "llama-server") {
				return "Model server (llama.cpp)", true
			}
			return "", false
		},
		exe:         func(env *sysinfo.Env) string { return env.Which("llama-server") },
		versionArgs: []string{"--version"},
		settings: func(env *sysinfo.Env, procs []*core.Process) []core.KV {
			var kv []core.KV
			for _, p := range procs {
				for _, f := range []struct{ flags, label string }{
					{"-m --model", "model file"}, {"-c --ctx-size", "context"}, {"--port", "port"}, {"-ngl --n-gpu-layers --gpu-layers", "GPU layers"},
					{"-fa --flash-attn", "flash attention"}, {"-ctk --cache-type-k", "KV cache type"}, {"--models-dir", "models folder"}, {"--log-file", "log file"}} {
					if v := flagValue(p.Cmdline, strings.Fields(f.flags)); v != "" {
						kv = append(kv, core.KV{Key: fmt.Sprintf("PID %d %s", p.PID, f.label), Value: v})
					}
				}
			}
			return kv
		},
		logs: func(env *sysinfo.Env, procs []*core.Process) []core.LogSource {
			var out []core.LogSource
			for _, p := range procs {
				if f := flagValue(p.Cmdline, []string{"--log-file"}); f != "" {
					out = append(out, fileLog(f, "llama-server --log-file (PID "+fmt.Sprint(p.PID)+")")...)
				}
			}
			out = append(out, journal("llama-server.service")...)
			return out
		},
		startHint: func(env *sysinfo.Env) string { return "Usually its harness starts it (for Hermes: hermes model)." },
	}
}

func lmstudio() *engine {
	return &engine{
		id: "lmstudio", name: "LM Studio", ports: []uint32{1234},
		classify: func(base string, _ []string) (string, bool) {
			switch base {
			case "lm studio", "lm-studio", "lmstudio":
				return "LM Studio app", true
			case "lms":
				return "LM Studio CLI", true
			}
			return "", false
		},
		exe: func(env *sysinfo.Env) string {
			return env.Which("lms", env.Path(".lmstudio", "bin", "lms"), env.Path(".lmstudio", "bin", "lms.exe"))
		},
		versionArgs: []string{"version"},
		logs: func(env *sysinfo.Env, _ []*core.Process) []core.LogSource {
			var out []core.LogSource
			base := env.Path(".lmstudio", "server-logs")
			months, _ := os.ReadDir(base)
			for i := len(months) - 1; i >= 0 && len(out) < 3; i-- {
				out = append(out, filesIn(filepath.Join(base, months[i].Name()), `\.log$`, "")...)
			}
			if len(out) > 3 {
				out = out[:3]
			}
			return out
		},
		startHint: func(env *sysinfo.Env) string {
			return `Open LM Studio and start its server (Developer tab), or run "lms server start".`
		},
	}
}

func vllm() *engine {
	return &engine{
		id: "vllm", name: "vLLM", ports: []uint32{8000},
		classify: func(base string, argv []string) (string, bool) {
			j := strings.Join(argv, " ")
			if base == "vllm" || strings.Contains(j, "vllm.entrypoints") || (strings.HasPrefix(base, "python") && strings.Contains(j, " vllm ")) {
				return "Model server (vLLM)", true
			}
			return "", false
		},
		exe:         func(env *sysinfo.Env) string { return env.Which("vllm") },
		versionArgs: []string{"--version"},
		settings: func(env *sysinfo.Env, procs []*core.Process) []core.KV {
			var kv []core.KV
			for _, p := range procs {
				for _, f := range []string{"--max-model-len", "--gpu-memory-utilization", "--port", "--tensor-parallel-size", "--quantization"} {
					if v := flagValue(p.Cmdline, []string{f}); v != "" {
						kv = append(kv, core.KV{Key: fmt.Sprintf("PID %d %s", p.PID, f), Value: v})
					}
				}
			}
			return kv
		},
		logs: func(env *sysinfo.Env, _ []*core.Process) []core.LogSource { return journal("vllm.service") },
	}
}

func generic() *engine {
	return &engine{id: "openai", name: "OpenAI-compatible server"}
}

// ---------------------------------------------------------------------------- helpers

// flagValue finds a command-line flag's value: "--port 8080" or "--port=8080".
func flagValue(cmdline string, flags []string) string {
	f := strings.Fields(cmdline)
	for i, a := range f {
		for _, fl := range flags {
			if a == fl && i+1 < len(f) {
				return f[i+1]
			}
			if strings.HasPrefix(a, fl+"=") {
				return strings.TrimPrefix(a, fl+"=")
			}
		}
	}
	return ""
}

// FileLog describes one log file if it exists.
func fileLog(path, name string) []core.LogSource {
	st, err := os.Stat(path)
	if err != nil || st.IsDir() {
		return nil
	}
	return []core.LogSource{{Name: name, Path: path, Size: st.Size(), Modified: st.ModTime()}}
}

// FileLog is exported for harness plugins.
func FileLog(path, name string) []core.LogSource { return fileLog(path, name) }

// filesIn lists matching log files in a folder, newest first.
func filesIn(dir, pattern, prefix string) []core.LogSource {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	re := regexp.MustCompile(pattern)
	var out []core.LogSource
	for _, en := range entries {
		if en.IsDir() || !re.MatchString(en.Name()) {
			continue
		}
		out = append(out, fileLog(filepath.Join(dir, en.Name()), prefix+en.Name())...)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Modified.After(out[j].Modified) })
	return out
}

// FilesIn is exported for harness plugins.
func FilesIn(dir, pattern, prefix string) []core.LogSource { return filesIn(dir, pattern, prefix) }

// journal offers a systemd unit's journal as a log, if the unit exists.
func journal(unit string) []core.LogSource {
	if _, err := os.Stat("/proc"); err != nil {
		return nil
	}
	for _, user := range []bool{false, true} {
		dirs := []string{"/etc/systemd/system", "/lib/systemd/system", "/usr/lib/systemd/system"}
		if user {
			home, _ := os.UserHomeDir()
			dirs = []string{filepath.Join(home, ".config/systemd/user"), "/etc/systemd/user", "/usr/lib/systemd/user"}
		}
		for _, d := range dirs {
			if sysinfo.Exists(filepath.Join(d, unit)) {
				cmd := []string{"journalctl", "--no-pager", "-o", "short-iso", "-u", unit}
				name := "journal (" + unit + ")"
				if user {
					cmd = append(cmd[:1], append([]string{"--user"}, cmd[1:]...)...)
					name = "journal (" + unit + ", user)"
				}
				return []core.LogSource{{Name: name, Command: cmd}}
			}
		}
	}
	return nil
}
