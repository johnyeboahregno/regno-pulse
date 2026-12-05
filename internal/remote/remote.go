package remote

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/johnyeboahregno/regno-pulse/internal/core"
	"github.com/johnyeboahregno/regno-pulse/internal/modeltest"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// Remote is another machine, reached over SSH. Regno Pulse is copied to a temporary folder
// there on first use and deleted by Close.
type Remote struct {
	h      Host
	mu     sync.Mutex
	client *ssh.Client
	goos   string
	goarch string
	dir    string // temporary folder on the machine
	bin    string // the program there
	hermes string
	// Binary, when set, is the program to copy (tests); otherwise BinaryFor finds it.
	Binary  string
	lastErr string // stderr of the last run, for error messages
}

// New returns a remote target (it connects on first use).
func New(h Host) *Remote { return &Remote{h: h, hermes: h.Hermes} }

func (r *Remote) Name() string { return r.h.Name }

// Host is the SSH host.
func (r *Remote) Host() Host { return r.h }

// Platform is "linux/arm64" etc. once connected.
func (r *Remote) Platform() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.goos == "" {
		return ""
	}
	return r.goos + "/" + r.goarch
}

func (r *Remote) SetHermesHome(folder string) {
	r.mu.Lock()
	r.hermes = folder
	r.mu.Unlock()
}

// ensure connects, finds the platform and uploads the program.
func (r *Remote) ensure(ctx context.Context) (*ssh.Client, string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.client != nil && r.bin != "" {
		return r.client, r.bin, nil
	}
	if r.client == nil {
		c, err := Dial(ctx, r.h)
		if err != nil {
			return nil, "", err
		}
		r.client = c
	}
	if err := r.detect(ctx); err != nil {
		return nil, "", err
	}
	local := r.Binary
	if local == "" {
		var err error
		if local, err = BinaryFor(ctx, r.goos, r.goarch); err != nil {
			return nil, "", err
		}
	}
	if err := r.upload(ctx, local); err != nil {
		return nil, "", fmt.Errorf("copying Regno Pulse to %s: %v", r.h.Name, err)
	}
	return r.client, r.bin, nil
}

func (r *Remote) output(ctx context.Context, cmd string) (string, int, error) {
	var out, errb bytes.Buffer
	code, err := run(ctx, r.client, cmd, &out, &errb)
	if err != nil {
		return "", code, err
	}
	if code != 0 {
		return out.String(), code, fmt.Errorf("%q exited with %d: %s", cmd, code, strings.TrimSpace(errb.String()))
	}
	return out.String(), 0, nil
}

func (r *Remote) detect(ctx context.Context) error {
	if out, _, err := r.output(ctx, "uname -sm"); err == nil {
		f := strings.Fields(strings.ToLower(out))
		if len(f) == 2 {
			r.goos = map[string]string{"linux": "linux", "darwin": "darwin"}[f[0]]
			r.goarch = map[string]string{"x86_64": "amd64", "amd64": "amd64", "aarch64": "arm64", "arm64": "arm64"}[f[1]]
			if r.goos == "" || r.goarch == "" {
				return fmt.Errorf("%s runs %s, which Regno Pulse does not support", r.h.Name, strings.TrimSpace(out))
			}
			return nil
		}
	}
	out, _, err := r.output(ctx, `powershell -NoProfile -Command "$env:PROCESSOR_ARCHITECTURE"`)
	if err != nil {
		return fmt.Errorf("cannot tell what system %s runs (neither uname nor PowerShell answered)", r.h.Name)
	}
	r.goos = "windows"
	switch strings.ToUpper(strings.TrimSpace(out)) {
	case "ARM64":
		r.goarch = "arm64"
	case "AMD64", "X86":
		r.goarch = "amd64"
	default:
		return fmt.Errorf("%s runs Windows on %s, which Regno Pulse does not support", r.h.Name, strings.TrimSpace(out))
	}
	return nil
}

func (r *Remote) upload(ctx context.Context, local string) error {
	var dir string
	if r.goos == "windows" {
		out, _, err := r.output(ctx, `powershell -NoProfile -Command "$d = Join-Path $env:TEMP ('regno-pulse-' + [guid]::NewGuid().ToString('N').Substring(0,10)); New-Item -ItemType Directory $d | Out-Null; $d"`)
		if err != nil {
			return err
		}
		dir = strings.TrimSpace(out)
	} else {
		out, _, err := r.output(ctx, "mktemp -d /tmp/regno-pulse.XXXXXXXXXX")
		if err != nil {
			return err
		}
		dir = strings.TrimSpace(out)
	}
	if dir == "" {
		return errors.New("no temporary folder")
	}
	r.dir = dir
	name := "regno-pulse"
	if r.goos == "windows" {
		name += ".exe"
	}
	target := dir + "/" + name
	sftpPath := target
	if r.goos == "windows" {
		target = dir + `\` + name
		sftpPath = "/" + strings.ReplaceAll(target, `\`, "/") // C:\x -> /C:/x
	}
	sc, err := sftp.NewClient(r.client)
	if err != nil {
		return fmt.Errorf("SFTP is not available: %v", err)
	}
	defer sc.Close()
	src, err := os.Open(local)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := sc.Create(sftpPath)
	if err != nil {
		return err
	}
	if _, err := io.Copy(dst, src); err != nil {
		dst.Close()
		return err
	}
	if err := dst.Close(); err != nil {
		return err
	}
	if r.goos != "windows" {
		if err := sc.Chmod(sftpPath, 0o700); err != nil {
			return err
		}
	}
	r.bin = target
	return nil
}

// quote makes one argument safe for the remote shell.
func (r *Remote) quote(s string) string {
	if r.goos == "windows" {
		return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func (r *Remote) command(bin string, args ...string) string {
	parts := []string{r.quote(bin)}
	for _, a := range args {
		parts = append(parts, r.quote(a))
	}
	r.mu.Lock()
	if r.hermes != "" {
		parts = append(parts, r.quote("--hermes"), r.quote(r.hermes))
	}
	r.mu.Unlock()
	return strings.Join(parts, " ")
}

// pulse runs Regno Pulse on the machine. Exit codes 0-2 are results, not failures.
// If the program has gone (a cleaned temp folder), it is copied again once.
func (r *Remote) pulse(ctx context.Context, stdout, stderr io.Writer, args ...string) (int, error) {
	for attempt := 0; ; attempt++ {
		c, bin, err := r.ensure(ctx)
		if err != nil {
			return -1, err
		}
		var errb bytes.Buffer
		w := io.Writer(&errb)
		if stderr != nil {
			w = io.MultiWriter(&errb, stderr)
		}
		code, err := run(ctx, c, r.command(bin, args...), stdout, w)
		r.mu.Lock()
		r.lastErr = core.Scrub(strings.TrimSpace(errb.String()))
		r.mu.Unlock()
		if err != nil {
			r.drop()
			if attempt == 0 && ctx.Err() == nil {
				continue
			}
			return code, err
		}
		// Regno Pulse's own errors start with "regno-pulse:"; anything else saying "not found"
		// is the shell: the program has gone.
		missing := code != 0 && notFound(errb.String()) && !strings.HasPrefix(strings.TrimSpace(errb.String()), "regno-pulse:")
		if missing && attempt == 0 {
			r.mu.Lock()
			r.bin = "" // the program has gone: copy it again
			r.mu.Unlock()
			continue
		}
		if code > 2 || code < 0 || missing {
			msg := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(errb.String()), "regno-pulse:"))
			return code, fmt.Errorf("on %s: %s", r.h.Name, core.Scrub(msg))
		}
		return code, nil
	}
}

func notFound(s string) bool {
	s = strings.ToLower(s)
	return strings.Contains(s, "not found") || strings.Contains(s, "no such file") || strings.Contains(s, "is not recognized")
}

func (r *Remote) stderrNote() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	e := r.lastErr
	if e == "" {
		return ""
	}
	if len(e) > 2000 {
		e = e[:2000] + "..."
	}
	return " - it said: " + e
}

// drop forgets a broken connection.
func (r *Remote) drop() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.client != nil {
		r.client.Close()
	}
	r.client, r.bin = nil, ""
}

func (r *Remote) Snapshot(ctx context.Context) (*core.Snapshot, error) {
	var out bytes.Buffer
	if _, err := r.pulse(ctx, &out, nil, "collect", "--json"); err != nil {
		return nil, err
	}
	var s core.Snapshot
	if err := json.Unmarshal(out.Bytes(), &s); err != nil {
		return nil, fmt.Errorf("unreadable answer from %s: %v%s", r.h.Name, err, r.stderrNote())
	}
	if s.Schema != core.SchemaVersion {
		return nil, fmt.Errorf("%s answered with schema %d, this program reads %d", r.h.Name, s.Schema, core.SchemaVersion)
	}
	s.Target = r.h.Name
	return &s, nil
}

func (r *Remote) ReadLog(ctx context.Context, src core.LogSource, lines int) ([]string, error) {
	var out bytes.Buffer
	// Pass the source itself so the machine reads it straight away, without collecting first.
	b, _ := json.Marshal(src)
	if _, err := r.pulse(ctx, &out, nil, "logs", "--source-b64", base64.StdEncoding.EncodeToString(b), "--lines", strconv.Itoa(lines)); err != nil {
		return nil, err
	}
	text := strings.TrimRight(strings.ReplaceAll(out.String(), "\r\n", "\n"), "\n")
	if text == "" {
		return nil, nil
	}
	return strings.Split(text, "\n"), nil
}

func (r *Remote) RunAction(ctx context.Context, actionID string, out io.Writer) error {
	_, err := r.pulse(ctx, out, out, "action", actionID)
	return err
}

func (r *Remote) RunTests(ctx context.Context, req modeltest.Request, out io.Writer) (*modeltest.Result, error) {
	args := []string{"test", req.Endpoint, "--json"}
	if req.Model != "" {
		args = append(args, "--model", req.Model)
	}
	if len(req.Tests) > 0 {
		args = append(args, "--tests", strings.Join(req.Tests, ","))
	}
	if len(req.Contexts) > 0 {
		var cs []string
		for _, c := range req.Contexts {
			cs = append(cs, strconv.Itoa(c))
		}
		args = append(args, "--contexts", strings.Join(cs, ","))
	}
	var stdout bytes.Buffer
	if _, err := r.pulse(ctx, &stdout, out, args...); err != nil {
		return nil, err
	}
	var res modeltest.Result
	if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
		return nil, fmt.Errorf("unreadable test result from %s: %v%s", r.h.Name, err, r.stderrNote())
	}
	return &res, nil
}

// Close deletes the program from the machine and disconnects.
func (r *Remote) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.client == nil {
		return nil
	}
	if r.dir != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		cmd := "rm -rf " + r.quote(r.dir)
		if r.goos == "windows" {
			cmd = `cmd /c rmdir /s /q ` + r.quote(r.dir)
		}
		_, _ = run(ctx, r.client, cmd, io.Discard, io.Discard)
		cancel()
	}
	err := r.client.Close()
	r.client, r.bin, r.dir = nil, "", ""
	return err
}

// run runs one command; the exit code comes back with a nil error.
func run(ctx context.Context, c *ssh.Client, cmd string, stdout, stderr io.Writer) (int, error) {
	s, err := c.NewSession()
	if err != nil {
		return -1, err
	}
	defer s.Close()
	s.Stdout, s.Stderr = stdout, stderr
	done := make(chan error, 1)
	go func() { done <- s.Run(cmd) }()
	select {
	case <-ctx.Done():
		_ = s.Signal(ssh.SIGTERM)
		s.Close()
		return -1, ctx.Err()
	case err := <-done:
		var ee *ssh.ExitError
		if errors.As(err, &ee) {
			return ee.ExitStatus(), nil
		}
		if err != nil {
			return -1, err
		}
		return 0, nil
	}
}
