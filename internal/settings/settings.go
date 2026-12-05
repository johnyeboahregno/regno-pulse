// Package settings remembers a few choices between runs (the Hermes folder).
package settings

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/johnyeboahregno/regno-pulse/internal/core"
)

// Settings saved in <config dir>/regno-pulse/settings.json.
type Settings struct {
	HermesHome string `json:"hermesHome,omitempty"`
}

// Path of the settings file.
func Path() string { return filepath.Join(core.ConfigDir(), "settings.json") }

// Load reads the settings; missing or broken files give empty settings.
func Load() Settings {
	var s Settings
	if b, err := os.ReadFile(Path()); err == nil {
		_ = json.Unmarshal(b, &s)
	}
	return s
}

// Save writes the settings.
func Save(s Settings) error {
	p := Path()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(s, "", "  ")
	return os.WriteFile(p, b, 0o644)
}
