package testutil

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"os/exec"
	"sync"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// SSHD is a small SSH server for tests: public-key login for one key, commands run with
// "sh -c" as the current user, and SFTP. It speaks real SSH, so the client code is tested
// end to end.
type SSHD struct {
	Addr    string
	HostKey ssh.PublicKey
	ln      net.Listener
	mu      sync.Mutex
	Cmds    []string // commands run, in order
}

// StartSSHD listens on addr ("127.0.0.1:0" for any port).
func StartSSHD(addr string, hostKey ssh.Signer, authorized ssh.PublicKey) (*SSHD, error) {
	cfg := &ssh.ServerConfig{PublicKeyCallback: func(_ ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
		if bytes.Equal(k.Marshal(), authorized.Marshal()) {
			return nil, nil
		}
		return nil, errors.New("key not authorized")
	}}
	cfg.AddHostKey(hostKey)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	d := &SSHD{Addr: ln.Addr().String(), HostKey: hostKey.PublicKey(), ln: ln}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go d.serve(c, cfg)
		}
	}()
	return d, nil
}

// Close stops listening.
func (d *SSHD) Close() error { return d.ln.Close() }

// Commands returns the commands run so far.
func (d *SSHD) Commands() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.Cmds...)
}

func (d *SSHD) serve(c net.Conn, cfg *ssh.ServerConfig) {
	_, chans, reqs, err := ssh.NewServerConn(c, cfg)
	if err != nil {
		c.Close()
		return
	}
	go ssh.DiscardRequests(reqs)
	for nc := range chans {
		if nc.ChannelType() != "session" {
			nc.Reject(ssh.UnknownChannelType, "only sessions")
			continue
		}
		ch, creqs, err := nc.Accept()
		if err != nil {
			continue
		}
		go d.session(ch, creqs)
	}
}

func (d *SSHD) session(ch ssh.Channel, reqs <-chan *ssh.Request) {
	var proc *exec.Cmd
	for req := range reqs {
		switch req.Type {
		case "exec":
			var p struct{ Value string }
			if ssh.Unmarshal(req.Payload, &p) != nil {
				req.Reply(false, nil)
				continue
			}
			req.Reply(true, nil)
			d.mu.Lock()
			d.Cmds = append(d.Cmds, p.Value)
			d.mu.Unlock()
			proc = exec.Command("sh", "-c", p.Value)
			proc.Stdout, proc.Stderr = ch, ch.Stderr()
			go func(cmd *exec.Cmd) {
				code := 0
				if err := cmd.Run(); err != nil {
					var ee *exec.ExitError
					if errors.As(err, &ee) {
						code = ee.ExitCode()
					} else {
						fmt.Fprintln(ch.Stderr(), err)
						code = 127
					}
				}
				ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{uint32(code)}))
				ch.Close()
			}(proc)
		case "subsystem":
			var p struct{ Value string }
			if ssh.Unmarshal(req.Payload, &p) != nil || p.Value != "sftp" {
				req.Reply(false, nil)
				continue
			}
			req.Reply(true, nil)
			go func() {
				srv, err := sftp.NewServer(ch)
				if err == nil {
					if err := srv.Serve(); err == io.EOF {
						srv.Close()
					}
				}
				ch.Close()
			}()
		case "signal":
			if proc != nil && proc.Process != nil {
				proc.Process.Kill()
			}
		default:
			if req.WantReply {
				req.Reply(req.Type == "env", nil)
			}
		}
	}
}
