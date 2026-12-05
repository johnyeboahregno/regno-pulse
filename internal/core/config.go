package core

import (
	"os"
	"path/filepath"
	"runtime"
)

// ConfigDir is where Regno Pulse keeps its settings and hosts list:
// %AppData%\\regno-pulse on Windows, $XDG_CONFIG_HOME/regno-pulse or ~/.config/regno-pulse elsewhere
// (macOS included, like most command-line tools).
func ConfigDir() string {
	if runtime.GOOS == "windows" {
		if d := os.Getenv("APPDATA"); d != "" {
			return filepath.Join(d, "regno-pulse")
		}
	}
	if d := os.Getenv("XDG_CONFIG_HOME"); d != "" {
		return filepath.Join(d, "regno-pulse")
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".config", "regno-pulse")
}
