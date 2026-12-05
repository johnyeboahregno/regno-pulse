// Package hutil has helpers shared by harness plugins.
package hutil

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/johnyeboahregno/regno-pulse/internal/core"
	"github.com/johnyeboahregno/regno-pulse/internal/sysinfo"
)

// Checking is the version text while "--version" is still running.
const Checking = "checking version..."

// Wait is how long Version waits for an answer before returning Checking. The dashboard keeps
// it short (it refreshes anyway); one-shot reports wait longer so they are complete.
var Wait = 3 * time.Second

var (
	mu    sync.Mutex
	cache = map[string]string{}
)

// Version runs "<exe> <args>" once in the background (some tools take many seconds to start)
// and returns Checking until it has answered. Failures come back as "error: ...".
func Version(ctx context.Context, env *sysinfo.Env, exe string, extraEnv []string, args ...string) string {
	if exe == "" {
		return ""
	}
	key := exe + " " + strings.Join(args, " ")
	mu.Lock()
	v, ok := cache[key]
	if !ok {
		cache[key] = Checking
	}
	mu.Unlock()
	if ok {
		return v
	}
	done := make(chan string, 1)
	go func() {
		out, code, err := env.Run(context.Background(), 60*time.Second, extraEnv, exe, args...)
		first := sysinfo.FirstLine(out)
		res := strings.TrimSpace(first)
		switch {
		case err == context.DeadlineExceeded:
			res = "error: no answer to --version after 60 s"
		case err != nil && code <= 0:
			res = "error: does not start: " + err.Error()
		case code != 0:
			res = fmt.Sprintf("error: exits with code %d: %s", code, first)
		}
		mu.Lock()
		cache[key] = res
		mu.Unlock()
		done <- res
	}()
	// Most tools answer quickly; wait a little so the first snapshot usually has it.
	select {
	case r := <-done:
		return r
	case <-time.After(Wait):
		return Checking
	}
}

// Stream runs a command and copies its output, line by line with ANSI codes and secrets removed.
func Stream(cmd *exec.Cmd, out io.Writer) error {
	pr, pw := io.Pipe()
	cmd.Stdout, cmd.Stderr = pw, pw
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan struct{})
	go func() {
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		for sc.Scan() {
			fmt.Fprintln(out, core.Scrub(core.StripANSI(sc.Text())))
		}
		close(done)
	}()
	err := cmd.Wait()
	pw.Close()
	<-done
	return err
}
