// Package plugins_test checks every registered plugin against odd processes.
package plugins_test

import (
	"testing"

	_ "github.com/johnyeboahregno/regno-pulse/internal/engines"
	_ "github.com/johnyeboahregno/regno-pulse/internal/harnesses/claudecode"
	_ "github.com/johnyeboahregno/regno-pulse/internal/harnesses/codex"
	_ "github.com/johnyeboahregno/regno-pulse/internal/harnesses/hermes"
	_ "github.com/johnyeboahregno/regno-pulse/internal/harnesses/openwebui"
	"github.com/johnyeboahregno/regno-pulse/internal/plugin"
)

func TestClassifyOddProcesses(t *testing.T) {
	cases := []struct {
		name string
		argv []string
	}{
		{"", nil},
		{"launchd", nil},       // macOS: command line not readable
		{"hermes", []string{}}, // name only
		{"x", []string{""}},    // empty first argument
		{"python3", []string{"python3"}},
		{"node", []string{"node", ""}},
	}
	for _, p := range plugin.All() {
		for _, c := range cases {
			func() {
				defer func() {
					if r := recover(); r != nil {
						t.Errorf("%s.Classify(%q, %q) panicked: %v", p.ID(), c.name, c.argv, r)
					}
				}()
				p.Classify(c.name, c.argv)
			}()
		}
	}
}

func TestClassifyKnownProcesses(t *testing.T) {
	for _, c := range []struct {
		name string
		argv []string
		want string
	}{
		{"ollama", []string{"/usr/local/bin/ollama", "serve"}, "ollama"},
		{"llama-server", []string{"llama-server", "-m", "m.gguf", "--port", "8080"}, "llamacpp"},
		{"hermes", []string{"/home/u/.local/bin/hermes"}, "hermes"},
		{"python3", []string{"python3", "-m", "hermes_cli.main", "gateway"}, "hermes"},
		{"claude", []string{"claude", "--resume", "x"}, "claudecode"},
		{"codex", []string{"codex"}, "codex"},
	} {
		_, id, ok := plugin.Classify(c.name, c.argv)
		if !ok || id != c.want {
			t.Errorf("Classify(%q, %q) = %q %v, want %q", c.name, c.argv, id, ok, c.want)
		}
	}
}
