package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/johnyeboahregno/regno-pulse/internal/remote"
	"github.com/johnyeboahregno/regno-pulse/internal/testutil"
	"golang.org/x/crypto/ssh"
)

// TestCLIRemote drives the built program against a loopback SSH server: hosts, report --host,
// fleet --json, and that nothing is left behind on the machine.
func TestCLIRemote(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the test SSH server runs commands with sh")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "regno-pulse")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	home := filepath.Join(dir, "home")
	os.MkdirAll(filepath.Join(home, ".ssh"), 0o700)
	_, hostPriv, _ := ed25519.GenerateKey(rand.Reader)
	hostSigner, _ := ssh.NewSignerFromKey(hostPriv)
	_, clientPriv, _ := ed25519.GenerateKey(rand.Reader)
	clientSigner, _ := ssh.NewSignerFromKey(clientPriv)
	block, _ := ssh.MarshalPrivateKey(clientPriv, "")
	keyPath := filepath.Join(home, ".ssh", "pulse_test")
	os.WriteFile(keyPath, pem.EncodeToMemory(block), 0o600)
	d, err := testutil.StartSSHD("127.0.0.1:0", hostSigner, clientSigner.PublicKey())
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	env := append(os.Environ(), "HOME="+home, "USERPROFILE="+home, "APPDATA="+filepath.Join(home, "AppData"),
		"XDG_CONFIG_HOME="+filepath.Join(home, ".config"), "SSH_AUTH_SOCK=")
	pulse := func(args ...string) (string, int) {
		cmd := exec.Command(bin, args...)
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		code := 0
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		}
		return string(out), code
	}

	if out, code := pulse("hosts", "init"); code != 0 || !strings.Contains(out, "Created") {
		t.Fatalf("hosts init: %d %s", code, out)
	}
	hostsYAML := "hosts:\n  - name: box\n    address: " + d.Addr + "\n    key: " + keyPath + "\n"
	os.WriteFile(filepath.Join(home, ".config", "regno-pulse", "hosts.yaml"), []byte(hostsYAML), 0o644)
	if out, _ := pulse("hosts"); !strings.Contains(out, "box") || !strings.Contains(out, d.Addr) {
		t.Fatalf("hosts: %s", out)
	}

	// Not trusted yet: refused with the fingerprint and how to trust it; exit code 3.
	out, code := pulse("report", "--host", "box")
	if code != 3 || !strings.Contains(out, ssh.FingerprintSHA256(d.HostKey)) || !strings.Contains(out, "hosts trust box") {
		t.Fatalf("untrusted report: %d %s", code, out)
	}
	// "hosts trust" asks; anything but yes is a no.
	cmd := exec.Command(bin, "hosts", "trust", "box")
	cmd.Env, cmd.Stdin = env, strings.NewReader("no\n")
	if o, _ := cmd.CombinedOutput(); !strings.Contains(string(o), "Not trusted") {
		t.Fatalf("trust no: %s", o)
	}
	cmd = exec.Command(bin, "hosts", "trust", "box")
	cmd.Env, cmd.Stdin = env, strings.NewReader("yes\n")
	if o, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(o), "Trusted") {
		t.Fatalf("trust yes: %v %s", err, o)
	}

	out, code = pulse("report", "--host", "box")
	if code > 2 || !strings.Contains(out, "report for") || !strings.Contains(out, "(box)") {
		t.Fatalf("report --host: %d %s", code, out)
	}

	out, code = pulse("fleet", "--json")
	var rows []FleetRow
	if err := json.Unmarshal([]byte(out[strings.Index(out, "["):]), &rows); err != nil || len(rows) != 2 {
		t.Fatalf("fleet: %d %v %s", code, err, out)
	}
	for _, r := range rows {
		if r.Error != "" || r.Snapshot == nil {
			t.Errorf("fleet row %s: %s", r.Name, r.Error)
		}
	}

	// Every temporary folder made on the "machine" is gone again.
	for _, c := range d.Commands() {
		if strings.HasPrefix(c, "rm -rf '") {
			p := strings.TrimSuffix(strings.TrimPrefix(c, "rm -rf '"), "'")
			if _, err := os.Stat(p); !os.IsNotExist(err) {
				t.Errorf("%s left behind", p)
			}
		}
	}
	mk, rm := 0, 0
	for _, c := range d.Commands() {
		if strings.HasPrefix(c, "mktemp") {
			mk++
		}
		if strings.HasPrefix(c, "rm -rf") {
			rm++
		}
	}
	if mk == 0 || mk != rm {
		t.Errorf("made %d temporary folders, removed %d", mk, rm)
	}
	_ = remote.HostsPath
}
