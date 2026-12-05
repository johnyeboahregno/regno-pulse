package remote

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"
)

// KnownHostsPath is the known_hosts file used (the same one ssh uses).
func KnownHostsPath() string { return filepath.Join(home(), ".ssh", "known_hosts") }

// HostKeyError means the machine's key is not trusted: it is unknown, or it has changed.
type HostKeyError struct {
	Host        string
	Fingerprint string
	Changed     bool
}

func (e *HostKeyError) Error() string {
	if e.Changed {
		return fmt.Sprintf("the SSH key of %s has CHANGED (now %s). This can mean someone is intercepting the connection. "+
			"If the machine was reinstalled, remove its old line from %s and connect again", e.Host, e.Fingerprint, KnownHostsPath())
	}
	return fmt.Sprintf("%s is not a known host (key %s). Check the fingerprint, then trust it with: regno-pulse hosts trust %s",
		e.Host, e.Fingerprint, e.Host)
}

// hostKeyCallback checks keys strictly against known_hosts; nothing is ever accepted silently.
func hostKeyCallback(name string) ssh.HostKeyCallback {
	check, err := knownhosts.New(KnownHostsPath())
	return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		fp := ssh.FingerprintSHA256(key)
		if err != nil { // no known_hosts file yet: every host is unknown
			return &HostKeyError{Host: name, Fingerprint: fp}
		}
		cerr := check(hostname, remote, key)
		var ke *knownhosts.KeyError
		if errors.As(cerr, &ke) {
			return &HostKeyError{Host: name, Fingerprint: fp, Changed: len(ke.Want) > 0}
		}
		return cerr
	}
}

// authMethods: ssh-agent first, then the host's key or the usual key files.
func authMethods(h Host) (methods []ssh.AuthMethod, notes []string) {
	if sock := os.Getenv("SSH_AUTH_SOCK"); sock != "" && runtime.GOOS != "windows" {
		if c, err := net.Dial("unix", sock); err == nil {
			methods = append(methods, ssh.PublicKeysCallback(agent.NewClient(c).Signers))
		}
	}
	files := []string{h.Key}
	if h.Key == "" {
		files = []string{filepath.Join(home(), ".ssh", "id_ed25519"), filepath.Join(home(), ".ssh", "id_ecdsa"), filepath.Join(home(), ".ssh", "id_rsa")}
	}
	var signers []ssh.Signer
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			if h.Key != "" {
				notes = append(notes, "cannot read key "+f)
			}
			continue
		}
		s, err := ssh.ParsePrivateKey(b)
		var pm *ssh.PassphraseMissingError
		switch {
		case errors.As(err, &pm):
			notes = append(notes, f+" has a passphrase: add it to ssh-agent (ssh-add) to use it")
		case err != nil:
			notes = append(notes, f+": "+err.Error())
		default:
			signers = append(signers, s)
		}
	}
	if len(signers) > 0 {
		methods = append(methods, ssh.PublicKeys(signers...))
	}
	return methods, notes
}

// Dial connects to the host.
func Dial(ctx context.Context, h Host) (*ssh.Client, error) {
	methods, notes := authMethods(h)
	if len(methods) == 0 {
		msg := "no SSH key to log in with (start ssh-agent, or set key: in hosts.yaml)"
		if len(notes) > 0 {
			msg += ": " + notes[0]
		}
		return nil, errors.New(msg)
	}
	cfg := &ssh.ClientConfig{User: h.Login(), Auth: methods, HostKeyCallback: hostKeyCallback(h.Name), Timeout: 10 * time.Second}
	d := net.Dialer{Timeout: 10 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", h.Addr())
	if err != nil {
		return nil, fmt.Errorf("cannot reach %s: %v", h.Addr(), err)
	}
	c, chans, reqs, err := ssh.NewClientConn(conn, h.Addr(), cfg)
	if err != nil {
		conn.Close()
		var hk *HostKeyError
		if errors.As(err, &hk) {
			return nil, hk
		}
		if len(notes) > 0 {
			return nil, fmt.Errorf("SSH login to %s@%s failed: %v (%s)", h.Login(), h.Addr(), err, notes[0])
		}
		return nil, fmt.Errorf("SSH login to %s@%s failed: %v", h.Login(), h.Addr(), err)
	}
	return ssh.NewClient(c, chans, reqs), nil
}

// HostKey fetches the key a host presents, without logging in, so it can be shown and trusted.
func HostKey(ctx context.Context, h Host) (ssh.PublicKey, error) {
	var got ssh.PublicKey
	stop := errors.New("got key")
	cfg := &ssh.ClientConfig{User: h.Login(), Timeout: 10 * time.Second,
		HostKeyCallback: func(_ string, _ net.Addr, k ssh.PublicKey) error { got = k; return stop }}
	d := net.Dialer{Timeout: 10 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", h.Addr())
	if err != nil {
		return nil, fmt.Errorf("cannot reach %s: %v", h.Addr(), err)
	}
	defer conn.Close()
	_, _, _, err = ssh.NewClientConn(conn, h.Addr(), cfg)
	if got == nil {
		return nil, fmt.Errorf("no host key from %s: %v", h.Addr(), err)
	}
	return got, nil
}

// Trust adds the key to known_hosts.
func Trust(h Host, key ssh.PublicKey) error {
	p := KnownHostsPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	line := knownhosts.Line([]string{knownhosts.Normalize(h.Addr())}, key)
	old, _ := os.ReadFile(p)
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if len(old) > 0 && !bytes.HasSuffix(old, []byte("\n")) {
		f.WriteString("\n")
	}
	_, err = f.WriteString(line + "\n")
	return err
}
