package remote

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/johnyeboahregno/regno-pulse/internal/core"
	"github.com/johnyeboahregno/regno-pulse/internal/testutil"
	"golang.org/x/crypto/ssh"
)

// setup builds Regno Pulse, starts a test SSH server and gives HOME a key for it.
func setup(t *testing.T) (*testutil.SSHD, Host, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the test SSH server runs commands with sh")
	}
	bin := filepath.Join(t.TempDir(), "regno-pulse")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/regno-pulse").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("APPDATA", filepath.Join(home, "AppData"))
	t.Setenv("SSH_AUTH_SOCK", "")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))

	_, hostPriv, _ := ed25519.GenerateKey(rand.Reader)
	hostSigner, _ := ssh.NewSignerFromKey(hostPriv)
	clientPub, clientPriv, _ := ed25519.GenerateKey(rand.Reader)
	sshPub, _ := ssh.NewPublicKey(clientPub)
	block, err := ssh.MarshalPrivateKey(clientPriv, "")
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(home, ".ssh"), 0o700)
	os.WriteFile(filepath.Join(home, ".ssh", "id_ed25519"), pem.EncodeToMemory(block), 0o600)

	d, err := testutil.StartSSHD("127.0.0.1:0", hostSigner, sshPub)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d, Host{Name: "box", Address: d.Addr}, bin
}

func TestRemoteEndToEnd(t *testing.T) {
	d, h, bin := setup(t)
	ctx := context.Background()

	// An unknown host is refused, with its fingerprint.
	r := New(h)
	r.Binary = bin
	_, err := r.Snapshot(ctx)
	var hk *HostKeyError
	if !errors.As(err, &hk) || hk.Changed || hk.Fingerprint != ssh.FingerprintSHA256(d.HostKey) {
		t.Fatalf("want unknown-host error with fingerprint, got %v", err)
	}

	// Trusted, it works.
	key, err := HostKey(ctx, h)
	if err != nil {
		t.Fatal(err)
	}
	if err := Trust(h, key); err != nil {
		t.Fatal(err)
	}
	r = New(h)
	r.Binary = bin
	s, err := r.Snapshot(ctx)
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if s.Target != "box" || s.Schema != core.SchemaVersion || s.Host.Hostname == "" {
		t.Fatalf("snapshot: target %q schema %d host %q", s.Target, s.Schema, s.Host.Hostname)
	}
	if r.Platform() != runtime.GOOS+"/"+runtime.GOARCH {
		t.Errorf("platform %q", r.Platform())
	}

	// Logs are read on the machine.
	logf := filepath.Join(t.TempDir(), "x.log")
	os.WriteFile(logf, []byte("one\ntwo\nthree token=supersecretvalue\n"), 0o644)
	lines, err := r.ReadLog(ctx, core.LogSource{ID: "x", Path: logf}, 2)
	if err != nil || len(lines) != 2 || lines[0] != "two" || strings.Contains(lines[1], "supersecretvalue") {
		t.Fatalf("log: %q %v", lines, err)
	}

	// The program is copied once and deleted at the end.
	var dir string
	uploads := 0
	for _, c := range d.Commands() {
		if strings.HasPrefix(c, "mktemp") {
			uploads++
		}
	}
	if uploads != 1 {
		t.Errorf("copied %d times, want 1", uploads)
	}
	dir = r.dir
	if _, err := os.Stat(filepath.Join(dir, "regno-pulse")); err != nil {
		t.Fatalf("program not in %s: %v", dir, err)
	}
	r.Close()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("%s still there after Close", dir)
	}
}

func TestRemoteReuploadsWhenDeleted(t *testing.T) {
	_, h, bin := setup(t)
	ctx := context.Background()
	key, _ := HostKey(ctx, h)
	Trust(h, key)
	r := New(h)
	r.Binary = bin
	defer r.Close()
	if _, err := r.Snapshot(ctx); err != nil {
		t.Fatal(err)
	}
	os.RemoveAll(r.dir) // as if /tmp was cleaned
	if _, err := r.Snapshot(ctx); err != nil {
		t.Fatalf("second snapshot after the program was deleted: %v", err)
	}
}

func TestChangedHostKeyRefused(t *testing.T) {
	_, h, bin := setup(t)
	_, otherPriv, _ := ed25519.GenerateKey(rand.Reader)
	other, _ := ssh.NewSignerFromKey(otherPriv)
	Trust(h, other.PublicKey()) // known_hosts has a different key for this address
	r := New(h)
	r.Binary = bin
	_, err := r.Snapshot(context.Background())
	var hk *HostKeyError
	if !errors.As(err, &hk) || !hk.Changed {
		t.Fatalf("want changed-key error, got %v", err)
	}
}

func TestHostsFileAndSSHConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("APPDATA", filepath.Join(home, "AppData"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	os.MkdirAll(filepath.Dir(HostsPath()), 0o755)
	os.WriteFile(HostsPath(), []byte("hosts:\n  - name: studio\n    address: 10.0.0.5:2222\n    user: john\n    key: ~/.ssh/k\n"), 0o644)
	os.MkdirAll(filepath.Join(home, ".ssh"), 0o700)
	os.WriteFile(filepath.Join(home, ".ssh", "config"), []byte("Host pi\n  HostName 10.0.0.9\n  User pi\nHost *\n  ServerAliveInterval 30\nHost studio\n  HostName ignored\n"), 0o644)
	hosts, err := LoadHosts()
	if err != nil {
		t.Fatal(err)
	}
	if len(hosts) != 2 {
		t.Fatalf("want studio and pi, got %+v", hosts)
	}
	if hosts[0].Name != "studio" || hosts[0].Addr() != "10.0.0.5:2222" || hosts[0].Login() != "john" || hosts[0].Key != filepath.Join(home, ".ssh", "k") {
		t.Errorf("studio: %+v", hosts[0])
	}
	if hosts[1].Name != "pi" || hosts[1].Addr() != "10.0.0.9:22" || hosts[1].User != "pi" {
		t.Errorf("pi: %+v", hosts[1])
	}
	if h := FindHost("me@10.1.1.1"); h.User != "me" || h.Addr() != "10.1.1.1:22" {
		t.Errorf("user@address: %+v", h)
	}
}
