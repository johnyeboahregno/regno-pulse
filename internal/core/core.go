// Package core holds the data every part of Regno Pulse shares: the snapshot of one machine,
// its components (harnesses, engines), endpoints, checks and logs.
package core

import (
	"sort"
	"time"
)

const (
	AppName = "Regno Pulse"
	Repo    = "https://github.com/johnyeboahregno/regno-pulse"
	// SchemaVersion changes when the JSON snapshot changes incompatibly.
	SchemaVersion = 1
)

// Version and Date are set at build time with -ldflags.
var (
	Version = "0.1.0-dev"
	Date    = "2026-12-05"
)

// Level of a check. The order matters: higher is worse.
type Level int

const (
	OK Level = iota
	Info
	Warn
	Fail
)

func (l Level) String() string {
	return [...]string{"OK", "INFO", "WARN", "FAIL"}[l]
}

func (l Level) MarshalText() ([]byte, error) { return []byte(l.String()), nil }

func (l *Level) UnmarshalText(b []byte) error {
	switch string(b) {
	case "OK":
		*l = OK
	case "INFO":
		*l = Info
	case "WARN":
		*l = Warn
	default:
		*l = Fail
	}
	return nil
}

// Kind of component.
type Kind string

const (
	KindHost    Kind = "host"
	KindEngine  Kind = "engine"
	KindHarness Kind = "harness"
)

// Check is one finding: what was checked, the result, and what to do about it.
type Check struct {
	Level     Level  `json:"level"`
	Component string `json:"component"` // e.g. "host", "ollama", "hermes"
	Name      string `json:"name"`
	Detail    string `json:"detail"`
	Advice    string `json:"advice,omitempty"`
}

// KV is an ordered key/value pair for settings and details (values already masked).
type KV struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// LogSource is somewhere a log can be read from.
type LogSource struct {
	ID        string    `json:"id"`
	Component string    `json:"component"`
	Name      string    `json:"name"`
	Path      string    `json:"path,omitempty"`
	Command   []string  `json:"command,omitempty"` // e.g. journalctl -u ollama
	Size      int64     `json:"size,omitempty"`
	Modified  time.Time `json:"modified,omitempty"`
}

// Action is something the user can run on purpose (never automatically).
type Action struct {
	ID          string `json:"id"`
	Component   string `json:"component"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

// Model is a model an engine has installed or loaded.
type Model struct {
	Name     string `json:"name"`
	Engine   string `json:"engine"`
	Endpoint string `json:"endpoint"`
	Loaded   bool   `json:"loaded"`
	Size     int64  `json:"size,omitempty"`     // bytes on disk or in memory
	VRAM     int64  `json:"vram,omitempty"`     // bytes in GPU memory (Ollama)
	Context  int    `json:"context,omitempty"`  // tokens the server gives it
	Family   string `json:"family,omitempty"`   // e.g. qwen3
	Params   string `json:"params,omitempty"`   // e.g. 4B
	Quant    string `json:"quant,omitempty"`    // e.g. Q4_K_M
	FilePath string `json:"filePath,omitempty"` // llama.cpp model file
}

// Endpoint is a model server address and what answers there.
type Endpoint struct {
	Root     string   `json:"root"`   // http://127.0.0.1:11434
	Engine   string   `json:"engine"` // ollama, llamacpp, lmstudio, vllm, openwebui, openai, or "" if nothing answers
	Version  string   `json:"version,omitempty"`
	State    string   `json:"state"` // Ready, Loading the model, Not running (...), ...
	Ready    bool     `json:"ready"`
	Sources  []string `json:"sources"` // why it was probed
	Owner    string   `json:"owner,omitempty"`
	OwnerPID int32    `json:"ownerPid,omitempty"`
	Context  int      `json:"context,omitempty"`
	Loaded   []string `json:"loaded,omitempty"`
	Detail   string   `json:"detail,omitempty"`
	NeedsKey bool     `json:"needsKey,omitempty"`
	apiKey   string   // never serialised
}

func (e *Endpoint) APIKey() string     { return e.apiKey }
func (e *Endpoint) SetAPIKey(k string) { e.apiKey = k }

// Process is a running program related to AI work.
type Process struct {
	PID       int32     `json:"pid"`
	PPID      int32     `json:"ppid"`
	Name      string    `json:"name"`
	Role      string    `json:"role"`      // "Hermes", "Model server (Ollama)", ...
	Component string    `json:"component"` // plugin id
	User      string    `json:"user"`
	Exe       string    `json:"exe,omitempty"`
	Cmdline   string    `json:"cmdline"`
	RSS       uint64    `json:"rss"`
	CPU       float64   `json:"cpu"`
	Ports     []uint32  `json:"ports,omitempty"`
	Started   time.Time `json:"started"`
	cpuTime   float64
}

func (p *Process) CPUTime() float64     { return p.cpuTime }
func (p *Process) SetCPUTime(t float64) { p.cpuTime = t }

// GPU is one graphics card or accelerator.
type GPU struct {
	Name      string `json:"name"`
	Vendor    string `json:"vendor,omitempty"`
	VRAMTotal uint64 `json:"vramTotal,omitempty"`
	VRAMUsed  uint64 `json:"vramUsed,omitempty"`
	Driver    string `json:"driver,omitempty"`
	Source    string `json:"source"` // nvidia-smi, rocm-smi, wmi, system_profiler
}

// Host describes the machine.
type Host struct {
	Hostname   string            `json:"hostname"`
	OS         string            `json:"os"`       // windows, linux, darwin
	Platform   string            `json:"platform"` // "Ubuntu 26.04", "Windows 11 Pro"
	Kernel     string            `json:"kernel"`
	Arch       string            `json:"arch"`
	CPU        string            `json:"cpu"`
	Cores      int               `json:"cores"`
	RAMTotal   uint64            `json:"ramTotal"`
	RAMFree    uint64            `json:"ramFree"`
	SwapTotal  uint64            `json:"swapTotal"`
	SwapFree   uint64            `json:"swapFree"`
	DiskPath   string            `json:"diskPath"`
	DiskTotal  uint64            `json:"diskTotal"`
	DiskFree   uint64            `json:"diskFree"`
	CPUPercent float64           `json:"cpuPercent"`
	Load       string            `json:"load,omitempty"`
	Uptime     time.Duration     `json:"uptime"`
	GPUs       []GPU             `json:"gpus,omitempty"`
	WSL        bool              `json:"wsl"`
	Proxy      map[string]string `json:"proxy,omitempty"`
	User       string            `json:"user"`
}

// Component is one harness or engine found on the machine.
type Component struct {
	ID        string      `json:"id"`     // unique within the snapshot, e.g. "hermes", "ollama"
	Plugin    string      `json:"plugin"` // plugin id
	Kind      Kind        `json:"kind"`
	Name      string      `json:"name"` // display name
	Installed bool        `json:"installed"`
	Running   bool        `json:"running"`
	Version   string      `json:"version,omitempty"`
	Exe       string      `json:"exe,omitempty"`
	Home      string      `json:"home,omitempty"` // settings folder
	Summary   string      `json:"summary,omitempty"`
	Settings  []KV        `json:"settings,omitempty"`
	Details   []KV        `json:"details,omitempty"`
	Endpoints []string    `json:"endpoints,omitempty"` // roots this component serves or uses
	Logs      []LogSource `json:"logs,omitempty"`
	Actions   []Action    `json:"actions,omitempty"`
	Worst     Level       `json:"worst"`
	// Private data plugins keep between Discover and Check.
	Private map[string]any `json:"-"`
}

// Snapshot is everything known about one machine at one moment.
type Snapshot struct {
	Schema     int          `json:"schema"`
	Tool       string       `json:"tool"`
	Target     string       `json:"target"` // "local" or the SSH host name
	Taken      time.Time    `json:"taken"`
	DurationMS int64        `json:"durationMs"`
	Host       Host         `json:"host"`
	Processes  []*Process   `json:"processes"`
	Endpoints  []*Endpoint  `json:"endpoints"`
	Models     []Model      `json:"models"`
	Components []*Component `json:"components"`
	Checks     []Check      `json:"checks"`
	Logs       []LogSource  `json:"logs"`
	Actions    []Action     `json:"actions"`
	Errors     []string     `json:"errors,omitempty"`
}

// Endpoint returns the endpoint with this root, or nil.
func (s *Snapshot) Endpoint(root string) *Endpoint {
	for _, e := range s.Endpoints {
		if e.Root == root {
			return e
		}
	}
	return nil
}

// Component returns the component with this id, or nil.
func (s *Snapshot) Component(id string) *Component {
	for _, c := range s.Components {
		if c.ID == id {
			return c
		}
	}
	return nil
}

// Worst level of all checks.
func (s *Snapshot) Worst() Level {
	w := OK
	for _, c := range s.Checks {
		if c.Level > w {
			w = c.Level
		}
	}
	return w
}

// Verdict is the one-line summary shown at the bottom of the screen and top of reports.
func (s *Snapshot) Verdict() (Level, string) {
	for _, lvl := range []Level{Fail, Warn} {
		for _, c := range s.Checks {
			if c.Level == lvl {
				prefix := "Problem"
				if lvl == Warn {
					prefix = "Check"
				}
				return lvl, prefix + ": " + c.Name + " - " + c.Detail
			}
		}
	}
	running := 0
	for _, c := range s.Components {
		if c.Running {
			running++
		}
	}
	if running == 0 {
		return Info, "Nothing AI-related is running right now; everything installed looks fine."
	}
	return OK, "Everything checked looks fine."
}

// Finish sorts and links everything after collection.
func (s *Snapshot) Finish() {
	order := map[Kind]int{KindHost: 0, KindHarness: 1, KindEngine: 2}
	sort.SliceStable(s.Components, func(i, j int) bool {
		a, b := s.Components[i], s.Components[j]
		if order[a.Kind] != order[b.Kind] {
			return order[a.Kind] < order[b.Kind]
		}
		return a.Name < b.Name
	})
	s.Logs, s.Actions = nil, nil
	for _, c := range s.Components {
		c.Worst = OK
		for _, ch := range s.Checks {
			if ch.Component == c.ID && ch.Level > c.Worst {
				c.Worst = ch.Level
			}
		}
		s.Logs = append(s.Logs, c.Logs...)
		s.Actions = append(s.Actions, c.Actions...)
	}
}
