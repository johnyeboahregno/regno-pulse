// Command testsshd is a development SSH server for trying Regno Pulse's remote features
// without installing OpenSSH: public-key login for one key, commands run with sh, and SFTP.
// It is not part of releases.
//
//	go run ./internal/devtools/testsshd -addr 127.0.0.1:2222 -dir /tmp/sshd
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/johnyeboahregno/regno-pulse/internal/testutil"
	"golang.org/x/crypto/ssh"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:2222", "listen address")
	dir := flag.String("dir", "testsshd", "folder for the host key and the client key")
	flag.Parse()
	os.MkdirAll(*dir, 0o700)
	host := loadOrMake(filepath.Join(*dir, "host_key"))
	client := loadOrMake(filepath.Join(*dir, "client_key"))
	d, err := testutil.StartSSHD(*addr, host, client.PublicKey())
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("listening on %s\nhost key %s\nclient key %s\n", d.Addr, ssh.FingerprintSHA256(host.PublicKey()), filepath.Join(*dir, "client_key"))
	select {}
}

func loadOrMake(p string) ssh.Signer {
	if b, err := os.ReadFile(p); err == nil {
		if s, err := ssh.ParsePrivateKey(b); err == nil {
			return s
		}
	}
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	block, _ := ssh.MarshalPrivateKey(priv, "")
	os.WriteFile(p, pem.EncodeToMemory(block), 0o600)
	s, _ := ssh.NewSignerFromKey(priv)
	return s
}
