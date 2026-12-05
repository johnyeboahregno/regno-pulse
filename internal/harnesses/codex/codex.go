// Package codex knows the Codex CLI (OpenAI's coding agent): install, version, config.toml,
// which provider and model it uses, MCP servers and sign-in.
package codex

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/johnyeboahregno/regno-pulse/internal/core"
	"github.com/johnyeboahregno/regno-pulse/internal/engines"
	"github.com/johnyeboahregno/regno-pulse/internal/harnesses/hutil"
	"github.com/johnyeboahregno/regno-pulse/internal/plugin"
	"github.com/johnyeboahregno/regno-pulse/internal/sysinfo"
)

const id = "codex"

type codex struct{}

func init() { plugin.Register(codex{}) }

func (codex) ID() string      { return id }
func (codex) Name() string    { return "Codex CLI" }
func (codex) Kind() core.Kind { return core.KindHarness }

func (codex) Classify(name string, argv []string) (string, bool) {
	base := strings.ToLower(strings.TrimSuffix(filepath.Base(name), ".exe"))
	j := strings.Join(argv, " ")
	if base == "codex" || strings.Contains(j, "@openai/codex") {
		if strings.Contains(j, "app-server") {
			return "Codex app server", true
		}
		return "Codex CLI", true
	}
	return "", false
}

type config struct {
	Model          string                    `toml:"model"`
	ModelProvider  string                    `toml:"model_provider"`
	Profile        string                    `toml:"profile"`
	ApprovalPolicy string                    `toml:"approval_policy"`
	SandboxMode    string                    `toml:"sandbox_mode"`
	Providers      map[string]provider       `toml:"model_providers"`
	MCP            map[string]mcpServer      `toml:"mcp_servers"`
	Profiles       map[string]map[string]any `toml:"profiles"`
}

type provider struct {
	Name    string `toml:"name"`
	BaseURL string `toml:"base_url"`
	EnvKey  string `toml:"env_key"`
	WireAPI string `toml:"wire_api"`
}

type mcpServer struct {
	Command string `toml:"command"`
	URL     string `toml:"url"`
}

type state struct {
	Dir, File, Exe string
	OK             bool
	Err            string
	Cfg            config
}

func load(env *sysinfo.Env) *state {
	s := &state{Dir: os.Getenv("CODEX_HOME")}
	if s.Dir == "" {
		s.Dir = env.Path(".codex")
	}
	s.File = filepath.Join(s.Dir, "config.toml")
	if b, err := os.ReadFile(s.File); err == nil {
		if _, err := toml.Decode(string(b), &s.Cfg); err != nil {
			s.Err = err.Error()
		} else {
			s.OK = true
		}
	}
	s.Exe = env.Which("codex", env.Path(".local", "bin", "codex"))
	return s
}

// provider returns the provider id in use and where it sends requests.
func (s *state) provider() (string, string) {
	p := s.Cfg.ModelProvider
	if p == "" {
		p = "openai"
	}
	if pr, ok := s.Cfg.Providers[p]; ok && pr.BaseURL != "" {
		return p, pr.BaseURL
	}
	switch p {
	case "oss", "ollama":
		return p, "http://127.0.0.1:11434/v1"
	case "lmstudio":
		return p, "http://127.0.0.1:1234/v1"
	}
	return p, ""
}

func (codex) Want(ctx context.Context, env *sysinfo.Env, w *plugin.Wants) {
	s := load(env)
	if _, u := s.provider(); u != "" {
		w.Add(u, "Codex config.toml provider", "")
	}
}

func (codex) Discover(ctx context.Context, env *sysinfo.Env, snap *core.Snapshot) []*core.Component {
	s := load(env)
	running := false
	for _, p := range snap.Processes {
		if p.Component == id {
			running = true
		}
	}
	if s.Exe == "" && !sysinfo.IsDir(s.Dir) && !running {
		return nil
	}
	c := &core.Component{ID: id, Plugin: id, Kind: core.KindHarness, Name: "Codex CLI", Installed: s.Exe != "", Running: running,
		Exe: s.Exe, Home: s.Dir, Private: map[string]any{"state": s}}
	c.Version = strings.TrimPrefix(hutil.Version(ctx, env, s.Exe, nil, "--version"), "codex-cli ")
	p, u := s.provider()
	model := s.Cfg.Model
	if model == "" {
		model = "default model"
	}
	where := p
	if u != "" {
		where += " at " + core.URLRoot(u)
		if core.IsLocalURL(u) {
			c.Endpoints = append(c.Endpoints, core.URLRoot(u))
		}
	}
	c.Summary = model + " via " + where
	for _, kv := range [][2]string{{"model", s.Cfg.Model}, {"model_provider", s.Cfg.ModelProvider}, {"profile", s.Cfg.Profile},
		{"approval_policy", s.Cfg.ApprovalPolicy}, {"sandbox_mode", s.Cfg.SandboxMode}} {
		if kv[1] != "" {
			c.Settings = append(c.Settings, core.KV{Key: kv[0], Value: kv[1]})
		}
	}
	for _, n := range sortedKeys(s.Cfg.Providers) {
		pr := s.Cfg.Providers[n]
		c.Settings = append(c.Settings, core.KV{Key: "model_providers." + n, Value: strings.TrimSpace(pr.BaseURL + " " + pr.WireAPI)})
	}
	c.Details = append(c.Details, core.KV{Key: "MCP servers", Value: fmt.Sprint(len(s.Cfg.MCP))}, core.KV{Key: "Profiles", Value: fmt.Sprint(len(s.Cfg.Profiles))},
		core.KV{Key: "Settings file", Value: s.File})
	c.Logs = append(c.Logs, engines.FilesIn(filepath.Join(s.Dir, "log"), `\.log$`, "Codex ")...)
	for i := range c.Logs {
		c.Logs[i].Component, c.Logs[i].ID = id, id+":"+c.Logs[i].Name
	}
	return []*core.Component{c}
}

func (codex) Check(ctx context.Context, env *sysinfo.Env, snap *core.Snapshot, c *core.Component) []core.Check {
	s := c.Private["state"].(*state)
	var out []core.Check
	add := func(l core.Level, name, detail, advice string) {
		out = append(out, core.Check{Level: l, Component: id, Name: name, Detail: detail, Advice: advice})
	}
	switch {
	case s.Exe == "":
		add(core.Warn, "Codex program", "codex not found on PATH", "Reinstall it (npm install -g @openai/codex), or add its folder to PATH.")
	case c.Version == hutil.Checking:
		add(core.Info, "Codex program", s.Exe+" - checking version...", "")
	case strings.HasPrefix(c.Version, "error:"):
		add(core.Fail, "Codex program", s.Exe+" - "+c.Version, "Codex fails to start. Reinstall it.")
	default:
		add(core.OK, "Codex program", s.Exe+" - "+c.Version, "")
	}
	switch {
	case s.Err != "":
		add(core.Fail, "Codex settings", "config.toml cannot be read: "+s.Err, "Fix the TOML in "+s.File+".")
	case s.OK:
		add(core.OK, "Codex settings", "config.toml is valid", "")
	}
	p, u := s.provider()
	if u != "" && core.IsLocalURL(u) {
		ep := snap.Endpoint(core.URLRoot(u))
		if ep != nil && ep.Ready {
			d := fmt.Sprintf("provider %s at %s answers (%s)", p, ep.Root, ep.Engine)
			if s.Cfg.Model != "" && !hasModel(snap, ep.Root, s.Cfg.Model) {
				add(core.Warn, "Codex model", d+", but it has no model called "+s.Cfg.Model,
					"Pull or load that model in the engine, or change model in config.toml.")
			} else {
				add(core.OK, "Codex model server", d, "")
			}
		} else {
			add(core.Fail, "Codex model server", "provider "+p+" points to "+core.URLRoot(u)+", which is not answering", "Start that engine, or change model_provider in config.toml.")
		}
	} else if p == "openai" {
		if sysinfo.Exists(filepath.Join(s.Dir, "auth.json")) || os.Getenv("OPENAI_API_KEY") != "" {
			add(core.OK, "Codex sign-in", "Credentials present (not shown)", "")
		} else if s.Exe != "" {
			add(core.Warn, "Codex sign-in", "No sign-in or OPENAI_API_KEY found", "Run codex and sign in, or set OPENAI_API_KEY.")
		}
	} else if pr, ok := s.Cfg.Providers[p]; ok && pr.EnvKey != "" && os.Getenv(pr.EnvKey) == "" {
		add(core.Warn, "Codex sign-in", "Provider "+p+" needs "+pr.EnvKey+", which is not set in this shell", "Set it where you start codex.")
	}
	var missing []string
	for _, n := range sortedKeys(s.Cfg.MCP) {
		m := s.Cfg.MCP[n]
		if m.Command != "" {
			if _, err := exec.LookPath(m.Command); err != nil && !sysinfo.Exists(m.Command) {
				missing = append(missing, n+" ("+m.Command+")")
			}
		}
	}
	if len(missing) > 0 {
		add(core.Warn, "Codex MCP servers", "Command not found for: "+strings.Join(missing, ", "), "Install the program, or fix [mcp_servers] in config.toml.")
	} else if len(s.Cfg.MCP) > 0 {
		add(core.OK, "Codex MCP servers", fmt.Sprintf("%d configured; their commands exist", len(s.Cfg.MCP)), "")
	}
	return out
}

func hasModel(snap *core.Snapshot, root, name string) bool {
	any := false
	for _, m := range snap.Models {
		if m.Endpoint != root {
			continue
		}
		any = true
		if m.Name == name || strings.TrimSuffix(m.Name, ":latest") == name {
			return true
		}
	}
	return !any // nothing listed: do not complain
}

func sortedKeys[V any](m map[string]V) []string {
	var k []string
	for x := range m {
		k = append(k, x)
	}
	sort.Strings(k)
	return k
}
