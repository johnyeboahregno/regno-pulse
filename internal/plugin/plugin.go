// Package plugin defines what a harness or engine plugin implements, and keeps the registry.
// To add support for a new tool, write a package that implements Plugin and call Register
// from its init function (see PLUGINS.md).
package plugin

import (
	"context"
	"io"
	"sort"
	"sync"

	"github.com/johnyeboahregno/regno-pulse/internal/core"
	"github.com/johnyeboahregno/regno-pulse/internal/sysinfo"
)

// Plugin knows one harness or engine.
type Plugin interface {
	ID() string
	Name() string
	Kind() core.Kind
	// Classify says whether a running process belongs to this plugin, and its role.
	Classify(name string, argv []string) (role string, ok bool)
	// Want adds the model-server addresses this plugin knows about (default ports, URLs in
	// its settings) before they are probed. It may also remember settings for Discover.
	Want(ctx context.Context, env *sysinfo.Env, w *Wants)
	// Discover finds installs and running instances, after endpoints are probed.
	Discover(ctx context.Context, env *sysinfo.Env, snap *core.Snapshot) []*core.Component
	// Check judges a component found by Discover. It may look at the whole snapshot.
	Check(ctx context.Context, env *sysinfo.Env, snap *core.Snapshot, c *core.Component) []core.Check
}

// ActionRunner is implemented by plugins with actions (core.Action on their components).
type ActionRunner interface {
	RunAction(ctx context.Context, env *sysinfo.Env, snap *core.Snapshot, c *core.Component, id string, out io.Writer) error
}

// Wants collects endpoints to probe.
type Wants struct {
	mu   sync.Mutex
	list []*core.Endpoint
	// Private settings plugins found in Want, keyed by plugin id, for their Discover.
	Notes map[string]any
}

// Add asks for an endpoint to be probed. Only local addresses are probed.
func (w *Wants) Add(url, source, key string) {
	if !core.IsLocalURL(url) {
		return
	}
	root := core.URLRoot(url)
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, e := range w.list {
		if e.Root == root {
			if !contains(e.Sources, source) {
				e.Sources = append(e.Sources, source)
			}
			if e.APIKey() == "" && key != "" {
				e.SetAPIKey(key)
			}
			return
		}
	}
	e := &core.Endpoint{Root: root, Sources: []string{source}}
	e.SetAPIKey(key)
	w.list = append(w.list, e)
}

// Note stores a plugin's private findings for Discover.
func (w *Wants) Note(plugin string, v any) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.Notes == nil {
		w.Notes = map[string]any{}
	}
	w.Notes[plugin] = v
}

// Endpoints returns everything asked for.
func (w *Wants) Endpoints() []*core.Endpoint { return w.list }

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

var (
	regMu    sync.Mutex
	registry = map[string]Plugin{}
)

// Register adds a plugin. Call it from init.
func Register(p Plugin) {
	regMu.Lock()
	defer regMu.Unlock()
	registry[p.ID()] = p
}

// All returns plugins in a stable order: engines first (harness checks look at them), then harnesses.
func All() []Plugin {
	regMu.Lock()
	defer regMu.Unlock()
	var out []Plugin
	for _, p := range registry {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Kind() != out[j].Kind() {
			return out[i].Kind() == core.KindEngine
		}
		return out[i].ID() < out[j].ID()
	})
	return out
}

// Get returns a plugin by id.
func Get(id string) Plugin {
	regMu.Lock()
	defer regMu.Unlock()
	return registry[id]
}

// Classify asks every plugin about a process. A plugin that panics on an odd process is skipped.
func Classify(name string, argv []string) (string, string, bool) {
	for _, p := range All() {
		if role, ok := classifyOne(p, name, argv); ok {
			return role, p.ID(), true
		}
	}
	return "", "", false
}

func classifyOne(p Plugin, name string, argv []string) (role string, ok bool) {
	defer func() {
		if recover() != nil {
			role, ok = "", false
		}
	}()
	return p.Classify(name, argv)
}
