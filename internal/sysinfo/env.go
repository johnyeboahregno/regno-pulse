// Package sysinfo hides the operating system: processes, ports, host facts, commands, HTTP.
// Plugins use only this, so they work the same on Windows, Linux and macOS.
package sysinfo

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/johnyeboahregno/regno-pulse/internal/core"
)

// Env is what plugins see of the machine for one collection.
type Env struct {
	OS        string // windows, linux, darwin
	Home      string // the user's home folder
	WSL       bool
	Processes []*core.Process  // AI-related processes, classified
	PortOwner map[uint32]int32 // listening TCP port -> PID (0 when it belongs to another user)
	Names     map[int32]string // PID -> program name, for every process
	client    *http.Client
	// Options from the command line.
	HermesHome string
}

// New prepares an Env (processes are filled in by Scan).
func New() *Env {
	home, _ := os.UserHomeDir()
	e := &Env{OS: runtime.GOOS, Home: home, WSL: IsWSL(), PortOwner: map[uint32]int32{}, Names: map[int32]string{}}
	e.client = &http.Client{Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true, ResponseHeaderTimeout: 0}}
	return e
}

// IsWSL says whether this is Linux running inside Windows.
func IsWSL() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	b, _ := os.ReadFile("/proc/version")
	return bytes.Contains(bytes.ToLower(b), []byte("microsoft"))
}

// Getenv is os.Getenv (here so tests can see what plugins use).
func (e *Env) Getenv(k string) string { return os.Getenv(k) }

// Path joins a path under the user's home folder.
func (e *Env) Path(parts ...string) string {
	return filepath.Join(append([]string{e.Home}, parts...)...)
}

// LocalAppData is %LOCALAPPDATA% on Windows, "" elsewhere.
func (e *Env) LocalAppData() string {
	if e.OS != "windows" {
		return ""
	}
	if v := os.Getenv("LOCALAPPDATA"); v != "" {
		return v
	}
	return filepath.Join(e.Home, "AppData", "Local")
}

// Exists reports whether a path exists.
func Exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// IsDir reports whether a path is a folder.
func IsDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

// Which finds a program on PATH, also trying Windows extensions.
func (e *Env) Which(name string, extra ...string) string {
	for _, p := range extra {
		if p != "" && Exists(p) {
			return p
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	return ""
}

// Run runs a program and returns its combined output (ANSI stripped). It never uses a shell.
func (e *Env) Run(ctx context.Context, timeout time.Duration, env []string, name string, args ...string) (string, int, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), append([]string{"NO_COLOR=1", "TERM=dumb", "PYTHONUTF8=1"}, env...)...)
	cmd.Stdin = nil
	hideWindow(cmd)
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	err := cmd.Run()
	code := 0
	if cmd.ProcessState != nil {
		code = cmd.ProcessState.ExitCode()
	}
	if ctx.Err() == context.DeadlineExceeded {
		return core.StripANSI(buf.String()), -1, ctx.Err()
	}
	return core.StripANSI(buf.String()), code, err
}

// FirstLine of some text, trimmed.
func FirstLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(l); t != "" {
			return t
		}
	}
	return ""
}

// HTTPResult is the answer to one HTTP request. Status 0 means nothing answered.
type HTTPResult struct {
	Status int
	Body   []byte
	Err    string
}

// JSON decodes the body into v and reports success.
func (r HTTPResult) JSON(v any) bool {
	return r.Status >= 200 && r.Status < 300 && json.Unmarshal(r.Body, v) == nil
}

// HTTP sends a request straight (never through a proxy). body nil means GET.
func (e *Env) HTTP(ctx context.Context, url, key string, timeout time.Duration, body any) HTTPResult {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	method := http.MethodGet
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, method, url, rd)
	if err != nil {
		return HTTPResult{Err: err.Error()}
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := e.client.Do(req)
	if err != nil {
		msg := err.Error()
		if strings.Contains(msg, "refused") {
			msg = "connection refused"
		} else if ctx.Err() == context.DeadlineExceeded {
			msg = "no answer within " + timeout.String()
		}
		return HTTPResult{Err: msg}
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	return HTTPResult{Status: resp.StatusCode, Body: b}
}
