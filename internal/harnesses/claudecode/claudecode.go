// Package claudecode knows Claude Code (Anthropic's coding agent): install, version,
// settings, MCP servers, hooks, sign-in and a local model it may be pointed at.
package claudecode

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/johnyeboahregno/regno-pulse/internal/core"
	"github.com/johnyeboahregno/regno-pulse/internal/engines"
	"github.com/johnyeboahregno/regno-pulse/internal/harnesses/hutil"
	"github.com/johnyeboahregno/regno-pulse/internal/plugin"
	"github.com/johnyeboahregno/regno-pulse/internal/sysinfo"
)

const id = "claudecode"

type claude struct{}

func init() { plugin.Register(claude{}) }

func (claude) ID() string      { return id }
func (claude) Name() string    { return "Claude Code" }
func (claude) Kind() core.Kind { return core.KindHarness }

func (claude) Classify(name string, argv []string) (string, bool) {
	base := strings.ToLower(strings.TrimSuffix(filepath.Base(name), ".exe"))
	j := strings.Join(argv, " ")
	if base == "claude" || strings.Contains(j, "@anthropic-ai/claude-code") || strings.Contains(j, "claude-code/cli") {
		if strings.Contains(j, " daemon") || strings.Contains(j, "--daemon") {
			return "Claude Code daemon", true
		}
		return "Claude Code", true
	}
	return "", false
}

type state struct {
	Dir, Settings, GlobalConfig string
	SettingsOK                  bool
	SettingsErr                 string
	settings                    map[string]any
	global                      map[string]any
	Env                         map[string]string
	Exe                         string
}

func configDir(env *sysinfo.Env) string {
	if v := os.Getenv("CLAUDE_CONFIG_DIR"); v != "" {
		return v
	}
	return env.Path(".claude")
}

func load(env *sysinfo.Env) *state {
	s := &state{Dir: configDir(env), Env: map[string]string{}}
	s.Settings = filepath.Join(s.Dir, "settings.json")
	s.GlobalConfig = env.Path(".claude.json")
	if b, err := os.ReadFile(s.Settings); err == nil {
		if err := json.Unmarshal(b, &s.settings); err != nil {
			s.SettingsErr = err.Error()
		} else {
			s.SettingsOK = true
			if m, ok := s.settings["env"].(map[string]any); ok {
				for k, v := range m {
					s.Env[k] = fmt.Sprint(v)
				}
			}
		}
	}
	if b, err := os.ReadFile(s.GlobalConfig); err == nil {
		_ = json.Unmarshal(b, &s.global)
	}
	s.Exe = env.Which("claude", env.Path(".local", "bin", "claude"), env.Path(".local", "bin", "claude.exe"), env.Path(".claude", "local", "claude"))
	return s
}

// baseURL is where Claude Code sends requests if it is pointed at another server.
func (s *state) baseURL() string {
	if v := s.Env["ANTHROPIC_BASE_URL"]; v != "" {
		return v
	}
	return os.Getenv("ANTHROPIC_BASE_URL")
}

func (claude) Want(ctx context.Context, env *sysinfo.Env, w *plugin.Wants) {
	s := load(env)
	w.Note(id, s)
	if u := s.baseURL(); u != "" {
		w.Add(u, "Claude Code ANTHROPIC_BASE_URL", s.Env["ANTHROPIC_AUTH_TOKEN"])
	}
}

func (claude) Discover(ctx context.Context, env *sysinfo.Env, snap *core.Snapshot) []*core.Component {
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
	c := &core.Component{ID: id, Plugin: id, Kind: core.KindHarness, Name: "Claude Code", Installed: s.Exe != "", Running: running,
		Exe: s.Exe, Home: s.Dir, Private: map[string]any{"state": s}}
	c.Version = strings.TrimSuffix(hutil.Version(ctx, env, s.Exe, nil, "--version"), " (Claude Code)")
	model := "default model"
	if m, ok := s.settings["model"].(string); ok && m != "" {
		model = m
	}
	if v := s.Env["ANTHROPIC_MODEL"]; v != "" {
		model = v
	}
	where := "Anthropic"
	if u := s.baseURL(); u != "" {
		where = core.URLRoot(u)
		c.Endpoints = append(c.Endpoints, core.URLRoot(u))
	} else if s.Env["CLAUDE_CODE_USE_BEDROCK"] == "1" {
		where = "Amazon Bedrock"
	} else if s.Env["CLAUDE_CODE_USE_VERTEX"] == "1" {
		where = "Google Vertex AI"
	}
	c.Summary = model + " via " + where
	for _, k := range sortedKeys(s.settings) {
		switch v := s.settings[k].(type) {
		case string, bool, float64:
			c.Settings = append(c.Settings, core.KV{Key: k, Value: core.Mask(k, fmt.Sprint(v))})
		}
	}
	for _, k := range sortedKeys2(s.Env) {
		c.Settings = append(c.Settings, core.KV{Key: "env." + k, Value: core.Mask(k, s.Env[k])})
	}
	if p, ok := s.settings["permissions"].(map[string]any); ok {
		if m, ok := p["defaultMode"].(string); ok {
			c.Settings = append(c.Settings, core.KV{Key: "permissions.defaultMode", Value: m})
		}
	}
	if h, ok := s.settings["hooks"].(map[string]any); ok {
		c.Details = append(c.Details, core.KV{Key: "Hooks", Value: strings.Join(sortedKeys(h), ", ")})
	}
	if pl, ok := s.settings["enabledPlugins"].(map[string]any); ok {
		c.Details = append(c.Details, core.KV{Key: "Plugins enabled", Value: fmt.Sprint(len(pl))})
	}
	if v, ok := s.global["installMethod"].(string); ok {
		c.Details = append(c.Details, core.KV{Key: "Install method", Value: v})
	}
	if v, ok := s.global["autoUpdates"].(bool); ok {
		c.Details = append(c.Details, core.KV{Key: "Auto-updates", Value: fmt.Sprint(v)})
	}
	servers := mcpServers(s)
	c.Details = append(c.Details, core.KV{Key: "MCP servers", Value: fmt.Sprint(len(servers))})
	c.Details = append(c.Details, core.KV{Key: "Settings file", Value: s.Settings})
	for _, f := range []string{"daemon.log"} {
		c.Logs = append(c.Logs, engines.FileLog(filepath.Join(s.Dir, f), "Claude Code "+f)...)
	}
	c.Logs = append(c.Logs, engines.FilesIn(filepath.Join(s.Dir, "debug"), `\.(txt|log)$`, "Claude Code debug ")...)
	if len(c.Logs) > 6 {
		c.Logs = c.Logs[:6]
	}
	for i := range c.Logs {
		c.Logs[i].Component, c.Logs[i].ID = id, id+":"+c.Logs[i].Name
	}
	if s.Exe != "" {
		c.Actions = []core.Action{{ID: "claudecode:mcp", Component: id, Name: "claude mcp list",
			Description: "Claude Code lists its MCP servers and tries to connect to each (it starts them briefly)."}}
	}
	return []*core.Component{c}
}

type mcp struct {
	Name, Scope, Type, Command, URL string
}

func mcpServers(s *state) []mcp {
	var out []mcp
	read := func(m map[string]any, scope string) {
		names := sortedKeys(m)
		for _, n := range names {
			v, _ := m[n].(map[string]any)
			e := mcp{Name: n, Scope: scope}
			e.Type, _ = v["type"].(string)
			e.Command, _ = v["command"].(string)
			e.URL, _ = v["url"].(string)
			out = append(out, e)
		}
	}
	if m, ok := s.global["mcpServers"].(map[string]any); ok {
		read(m, "user")
	}
	if projects, ok := s.global["projects"].(map[string]any); ok {
		for path, pv := range projects {
			if p, ok := pv.(map[string]any); ok {
				if m, ok := p["mcpServers"].(map[string]any); ok {
					read(m, "project "+path)
				}
			}
		}
	}
	return out
}

func (claude) Check(ctx context.Context, env *sysinfo.Env, snap *core.Snapshot, c *core.Component) []core.Check {
	s := c.Private["state"].(*state)
	var out []core.Check
	add := func(l core.Level, name, detail, advice string) {
		out = append(out, core.Check{Level: l, Component: id, Name: name, Detail: detail, Advice: advice})
	}
	switch {
	case s.Exe == "":
		add(core.Warn, "Claude Code program", "claude not found on PATH or in ~/.local/bin", "Reinstall Claude Code, or add its folder to PATH.")
	case c.Version == hutil.Checking:
		add(core.Info, "Claude Code program", s.Exe+" - checking version...", "")
	case strings.HasPrefix(c.Version, "error:"):
		add(core.Fail, "Claude Code program", s.Exe+" - "+c.Version, "Claude Code fails to start. Reinstall it.")
	default:
		add(core.OK, "Claude Code program", s.Exe+" - "+c.Version, "")
	}
	if s.SettingsErr != "" {
		add(core.Fail, "Claude Code settings", "settings.json is not valid JSON: "+s.SettingsErr, "Claude Code ignores broken settings. Fix the file ("+s.Settings+").")
	} else if s.SettingsOK {
		add(core.OK, "Claude Code settings", "settings.json is valid", "")
	}
	signedIn := sysinfo.Exists(filepath.Join(s.Dir, ".credentials.json")) || s.global["oauthAccount"] != nil ||
		os.Getenv("ANTHROPIC_API_KEY") != "" || s.Env["ANTHROPIC_API_KEY"] != "" || s.Env["ANTHROPIC_AUTH_TOKEN"] != "" ||
		s.Env["CLAUDE_CODE_USE_BEDROCK"] == "1" || s.Env["CLAUDE_CODE_USE_VERTEX"] == "1"
	if signedIn {
		add(core.OK, "Claude Code sign-in", "Credentials present (not shown)", "")
	} else if s.Exe != "" {
		add(core.Warn, "Claude Code sign-in", "No sign-in or API key found", "Run claude and sign in, or set ANTHROPIC_API_KEY.")
	}
	if u := s.baseURL(); u != "" && core.IsLocalURL(u) {
		ep := snap.Endpoint(core.URLRoot(u))
		if ep != nil && ep.Ready {
			add(core.OK, "Claude Code model server", fmt.Sprintf("ANTHROPIC_BASE_URL %s answers (%s)", ep.Root, ep.Engine), "")
		} else {
			state := "not answering"
			if ep != nil {
				state = ep.State
			}
			add(core.Fail, "Claude Code model server", "ANTHROPIC_BASE_URL points to "+core.URLRoot(u)+", which is "+state,
				"Start that server, or remove ANTHROPIC_BASE_URL from settings.json to use Anthropic directly.")
		}
	}
	var missing []string
	servers := mcpServers(s)
	for _, m := range servers {
		if m.Command == "" {
			continue
		}
		cmd := m.Command
		if filepath.IsAbs(cmd) {
			if !sysinfo.Exists(cmd) {
				missing = append(missing, m.Name+" ("+cmd+")")
			}
		} else if _, err := exec.LookPath(cmd); err != nil {
			missing = append(missing, m.Name+" ("+cmd+")")
		}
	}
	switch {
	case len(missing) > 0:
		add(core.Warn, "Claude Code MCP servers", "Command not found for: "+strings.Join(missing, ", "),
			"Those MCP servers cannot start. Install the program, or fix the command in ~/.claude.json (claude mcp list shows their state).")
	case len(servers) > 0:
		add(core.OK, "Claude Code MCP servers", fmt.Sprintf("%d configured; their commands exist", len(servers)), "")
	}
	return out
}

// RunAction runs "claude mcp list".
func (claude) RunAction(ctx context.Context, env *sysinfo.Env, snap *core.Snapshot, c *core.Component, action string, out io.Writer) error {
	s := c.Private["state"].(*state)
	if action != "claudecode:mcp" {
		return fmt.Errorf("unknown action %s", action)
	}
	cmd := exec.CommandContext(ctx, s.Exe, "mcp", "list")
	cmd.Env = append(os.Environ(), "NO_COLOR=1", "TERM=dumb")
	return hutil.Stream(cmd, out)
}

func sortedKeys(m map[string]any) []string {
	var k []string
	for x := range m {
		k = append(k, x)
	}
	sort.Strings(k)
	return k
}

func sortedKeys2(m map[string]string) []string {
	var k []string
	for x := range m {
		k = append(k, x)
	}
	sort.Strings(k)
	return k
}
