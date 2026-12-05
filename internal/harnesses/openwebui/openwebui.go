// Package openwebui knows Open WebUI: running as a program or a Docker container, its port,
// version and its log.
package openwebui

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/johnyeboahregno/regno-pulse/internal/core"
	"github.com/johnyeboahregno/regno-pulse/internal/plugin"
	"github.com/johnyeboahregno/regno-pulse/internal/sysinfo"
)

const id = "openwebui"

type owui struct{}

func init() { plugin.Register(owui{}) }

func (owui) ID() string      { return id }
func (owui) Name() string    { return "Open WebUI" }
func (owui) Kind() core.Kind { return core.KindHarness }

func (owui) Classify(name string, argv []string) (string, bool) {
	j := strings.Join(argv, " ")
	if strings.Contains(j, "open-webui") || strings.Contains(j, "open_webui") {
		return "Open WebUI", true
	}
	return "", false
}

type container struct{ Name, Image, Ports, Status string }

var (
	dockerMu   sync.Mutex
	dockerAt   time.Time
	dockerList []container
)

// containers lists Open WebUI containers (cached for 30 s: docker is slow to ask).
func containers(ctx context.Context, env *sysinfo.Env) []container {
	dockerMu.Lock()
	defer dockerMu.Unlock()
	if time.Since(dockerAt) < 30*time.Second {
		return dockerList
	}
	dockerAt = time.Now()
	dockerList = nil
	d := env.Which("docker")
	if d == "" {
		return nil
	}
	out, code, err := env.Run(ctx, 5*time.Second, nil, d, "ps", "--format", "{{.Names}}\t{{.Image}}\t{{.Ports}}\t{{.Status}}")
	if err != nil || code != 0 {
		return nil
	}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Split(line, "\t")
		if len(f) == 4 && strings.Contains(f[1], "open-webui") {
			dockerList = append(dockerList, container{f[0], f[1], f[2], f[3]})
		}
	}
	return dockerList
}

func (owui) Want(ctx context.Context, env *sysinfo.Env, w *plugin.Wants) {
	w.Add("http://127.0.0.1:3000", "default Open WebUI port (Docker)", "")
	w.Add("http://127.0.0.1:8080", "default Open WebUI port", "")
	for _, c := range containers(ctx, env) {
		for _, part := range strings.Split(c.Ports, ",") {
			// "0.0.0.0:3000->8080/tcp"
			if i := strings.Index(part, "->"); i > 0 {
				hp := part[:i]
				if j := strings.LastIndex(hp, ":"); j >= 0 {
					w.Add("http://127.0.0.1:"+hp[j+1:], "Open WebUI container "+c.Name, "")
				}
			}
		}
	}
}

func (owui) Discover(ctx context.Context, env *sysinfo.Env, snap *core.Snapshot) []*core.Component {
	var eps []string
	version := ""
	for _, ep := range snap.Endpoints {
		if ep.Engine == "openwebui" {
			eps = append(eps, ep.Root)
			if version == "" {
				version = ep.Version
			}
		}
	}
	running := len(eps) > 0
	for _, p := range snap.Processes {
		if p.Component == id {
			running = true
		}
	}
	cs := containers(ctx, env)
	if !running && len(cs) == 0 {
		return nil
	}
	c := &core.Component{ID: id, Plugin: id, Kind: core.KindHarness, Name: "Open WebUI", Installed: true, Running: running || len(cs) > 0,
		Version: version, Endpoints: eps, Private: map[string]any{"containers": cs}}
	c.Summary = "web chat"
	if len(eps) > 0 {
		c.Summary += " at " + eps[0]
	}
	for _, ct := range cs {
		c.Details = append(c.Details, core.KV{Key: "Container " + ct.Name, Value: ct.Image + " - " + ct.Status + " - " + ct.Ports})
		c.Logs = append(c.Logs, core.LogSource{ID: id + ":" + ct.Name, Component: id, Name: "Open WebUI container " + ct.Name,
			Command: []string{"docker", "logs", ct.Name}})
	}
	return []*core.Component{c}
}

func (owui) Check(ctx context.Context, env *sysinfo.Env, snap *core.Snapshot, c *core.Component) []core.Check {
	var out []core.Check
	if len(c.Endpoints) > 0 {
		d := "Running at " + strings.Join(c.Endpoints, ", ")
		if c.Version != "" {
			d += " (version " + c.Version + ")"
		}
		out = append(out, core.Check{Level: core.OK, Component: id, Name: "Open WebUI", Detail: d})
		// It is only useful with an engine behind it.
		engines := 0
		for _, ep := range snap.Endpoints {
			if ep.Ready && ep.Engine != "openwebui" {
				engines++
			}
		}
		if engines == 0 {
			out = append(out, core.Check{Level: core.Warn, Component: id, Name: "Open WebUI models",
				Detail: "No local model server is answering on this machine", Advice: "Start Ollama (or the engine Open WebUI is set to use), or check its connections in Admin > Settings > Connections."})
		}
	} else {
		out = append(out, core.Check{Level: core.Warn, Component: id, Name: "Open WebUI", Detail: "A container or process is running, but its web page does not answer",
			Advice: "It may still be starting (the first start takes minutes). Check its log."})
	}
	return out
}
