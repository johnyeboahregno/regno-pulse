// Command regno-pulse diagnoses AI harnesses, inference engines, models and the machines
// they run on: this one, or others over SSH.
package main

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/johnyeboahregno/regno-pulse/internal/collect"
	"github.com/johnyeboahregno/regno-pulse/internal/core"
	"github.com/johnyeboahregno/regno-pulse/internal/harnesses/hutil"
	"github.com/johnyeboahregno/regno-pulse/internal/modeltest"
	"github.com/johnyeboahregno/regno-pulse/internal/remote"
	"github.com/johnyeboahregno/regno-pulse/internal/report"
	"github.com/johnyeboahregno/regno-pulse/internal/settings"
	"github.com/johnyeboahregno/regno-pulse/internal/target"
	"github.com/johnyeboahregno/regno-pulse/internal/tui"
	"golang.org/x/crypto/ssh"

	// Plugins register themselves.
	_ "github.com/johnyeboahregno/regno-pulse/internal/engines"
	_ "github.com/johnyeboahregno/regno-pulse/internal/harnesses/claudecode"
	_ "github.com/johnyeboahregno/regno-pulse/internal/harnesses/codex"
	_ "github.com/johnyeboahregno/regno-pulse/internal/harnesses/hermes"
	_ "github.com/johnyeboahregno/regno-pulse/internal/harnesses/openwebui"
)

const usage = `Regno Pulse - diagnostics for AI harnesses, engines, models and machines

Usage:
  regno-pulse [flags]                   open the dashboard (default)
  regno-pulse report [flags]            print a text report to paste into a message
  regno-pulse json [flags]              print everything as JSON (schema %d)
  regno-pulse logs [flags] [name]       list logs, or print the last lines of one
  regno-pulse action [flags] <id>       run an action (e.g. hermes:doctor); "action" alone lists them
  regno-pulse test [flags] <endpoint>   run model health tests (speed, json, tools, context)
  regno-pulse fleet [--json]            check every machine in the hosts list, one line each
  regno-pulse hosts                     list the machines Pulse can reach over SSH
  regno-pulse hosts init                create the hosts list with an example
  regno-pulse hosts trust <name>        show a machine's SSH key and add it to known_hosts
  regno-pulse version                   print the version

Flags:
  --host <name>       run on another machine over SSH (a hosts.yaml or ~/.ssh/config name,
                      or user@address). Nothing stays installed there.
  --hermes <folder>   the Hermes folder, if it is not found by itself
  --lines <n>         log lines to print (logs; default 200)
  --model <name>      model to test (test; default: the loaded one)
  --tests <list>      tests to run, comma separated (test; default: all)
  --contexts <list>   context sizes in tokens for the context test (default 8192,32768,65536)
  --json              test, fleet: print the result as JSON

Exit codes: report, json, test and fleet give the worst result: 0 fine or info, 1 warning,
2 problem. 3 means Regno Pulse itself could not do what was asked.
`

func main() {
	// A crash must not look like a result (Go exits with 2 on a panic, which means "problem").
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(os.Stderr, "regno-pulse: crashed: %v\n%s", r, debug.Stack())
			os.Exit(3)
		}
	}()
	args := os.Args[1:]
	cmd := "tui"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	fs.Usage = func() { fmt.Fprintf(os.Stderr, usage, core.SchemaVersion) }
	hermes := fs.String("hermes", "", "")
	fs.StringVar(hermes, "home", "", "")
	host := fs.String("host", "", "")
	lines := fs.Int("lines", 200, "")
	model := fs.String("model", "", "")
	tests := fs.String("tests", "", "")
	contexts := fs.String("contexts", "", "")
	asJSON := fs.Bool("json", false, "")
	source := fs.String("source-b64", "", "") // internal: a log source, for remote log reading
	showVersion := fs.Bool("version", false, "")
	// Accept flags before and after names: "logs errors.log --lines 5".
	var rest []string
	for {
		_ = fs.Parse(args)
		args = fs.Args()
		if len(args) == 0 {
			break
		}
		rest = append(rest, args[0])
		args = args[1:]
	}

	if *showVersion || cmd == "version" || cmd == "--version" {
		fmt.Printf("%s %s (%s)\n", core.AppName, core.Version, core.Date)
		return
	}
	if cmd == "help" || cmd == "-h" || cmd == "--help" {
		fs.Usage()
		return
	}

	if cmd != "tui" {
		hutil.Wait = 45 * time.Second
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	if cmd == "hosts" {
		hostsCmd(ctx, rest)
		return
	}
	if cmd == "fleet" {
		os.Exit(fleet(ctx, *asJSON))
	}

	// Where to run: this machine, or another over SSH.
	var t target.Target
	if *host != "" && *host != "local" {
		h := remote.FindHost(*host)
		if *hermes != "" {
			h.Hermes = *hermes
		}
		t = remote.New(h)
	} else {
		if *hermes == "" {
			*hermes = settings.Load().HermesHome
		}
		t = target.NewLocal(collect.Options{HermesHome: *hermes})
	}
	defer t.Close()
	failT := func(err error) { t.Close(); fail(err) }

	snapshot := func() *core.Snapshot {
		s, err := t.Snapshot(ctx)
		if err != nil {
			failT(err)
		}
		return s
	}

	switch cmd {
	case "tui":
		if err := tui.Run(ctx, t); err != nil {
			failT(err)
		}
	case "report":
		s := snapshot()
		fmt.Print(report.Text(s, ""))
		exit(t, exitCode(s.Worst()))
	case "json", "collect":
		s := snapshot()
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(s)
		exit(t, exitCode(s.Worst()))
	case "logs":
		if *source != "" { // read one known source directly (used over SSH)
			var src core.LogSource
			b, err := base64.StdEncoding.DecodeString(*source)
			if err != nil || json.Unmarshal(b, &src) != nil {
				failT(errors.New("bad --source-b64"))
			}
			out, err := t.ReadLog(ctx, src, *lines)
			if err != nil {
				failT(err)
			}
			fmt.Println(strings.Join(out, "\n"))
			return
		}
		s := snapshot()
		if len(rest) == 0 {
			for _, l := range s.Logs {
				where := l.Path
				if where == "" {
					where = strings.Join(l.Command, " ")
				}
				fmt.Printf("%-40s %s\n", l.ID, where)
			}
			return
		}
		src, ok := findLog(s, rest[0])
		if !ok {
			failT(fmt.Errorf("no log called %q; run \"regno-pulse logs\" to list them", rest[0]))
		}
		out, err := t.ReadLog(ctx, src, *lines)
		if err != nil {
			failT(err)
		}
		fmt.Println(strings.Join(out, "\n"))
	case "action":
		s := snapshot()
		if len(rest) == 0 {
			for _, a := range s.Actions {
				fmt.Printf("%-24s %s\n", a.ID, a.Name)
			}
			return
		}
		if err := t.RunAction(ctx, rest[0], os.Stdout); err != nil {
			failT(err)
		}
	case "test":
		if len(rest) == 0 {
			failT(fmt.Errorf("say which model server to test, e.g. regno-pulse test http://127.0.0.1:8080"))
		}
		req := modeltest.Request{Endpoint: core.URLRoot(rest[0]), Model: *model}
		if *tests != "" {
			req.Tests = strings.Split(*tests, ",")
		}
		for _, c := range strings.Split(*contexts, ",") {
			var n int
			if _, err := fmt.Sscan(strings.TrimSpace(c), &n); err == nil && n > 0 {
				req.Contexts = append(req.Contexts, n)
			}
		}
		// With --json, progress goes to stderr and the result to stdout.
		progress := io.Writer(os.Stdout)
		if *asJSON {
			progress = os.Stderr
		}
		if _, ok := t.(*target.Local); ok {
			snapshot()
		}
		start := time.Now()
		res, err := t.RunTests(ctx, req, progress)
		if err != nil {
			failT(err)
		}
		if *asJSON {
			_ = json.NewEncoder(os.Stdout).Encode(res)
		} else {
			fmt.Printf("Done in %s. Result: %s\n", time.Since(start).Round(time.Second), res.Worst())
		}
		exit(t, exitCode(res.Worst()))
	default:
		fs.Usage()
		exit(t, 3)
	}
}

func hostsCmd(ctx context.Context, rest []string) {
	sub := ""
	if len(rest) > 0 {
		sub = rest[0]
	}
	switch sub {
	case "":
		hosts, err := remote.LoadHosts()
		if err != nil {
			fail(err)
		}
		if len(hosts) == 0 {
			fmt.Printf("No machines yet. Add Host entries to ~/.ssh/config, or run \"regno-pulse hosts init\" and edit %s\n", remote.HostsPath())
			return
		}
		fmt.Printf("%-20s %-28s %-14s %s\n", "NAME", "ADDRESS", "USER", "FROM")
		for _, h := range hosts {
			fmt.Printf("%-20s %-28s %-14s %s\n", h.Name, h.Addr(), h.Login(), h.Source)
		}
	case "init":
		p := remote.HostsPath()
		if _, err := os.Stat(p); err == nil {
			fmt.Println("Already there:", p)
			return
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			fail(err)
		}
		if err := os.WriteFile(p, []byte(remote.ExampleHosts), 0o644); err != nil {
			fail(err)
		}
		fmt.Println("Created", p, "- edit it to add your machines.")
	case "trust":
		if len(rest) < 2 {
			fail(errors.New("say which machine: regno-pulse hosts trust <name>"))
		}
		h := remote.FindHost(rest[1])
		key, err := remote.HostKey(ctx, h)
		if err != nil {
			fail(err)
		}
		fmt.Printf("%s (%s) presents this %s key:\n\n  %s\n\n", h.Name, h.Addr(), key.Type(), ssh.FingerprintSHA256(key))
		fmt.Println("Check it on that machine with:  ssh-keygen -lf /etc/ssh/ssh_host_" + keyFile(key.Type()) + "_key.pub")
		fmt.Println("(Windows: ssh-keygen -lf C:\\ProgramData\\ssh\\ssh_host_" + keyFile(key.Type()) + "_key.pub)")
		fmt.Print("\nTrust it and add it to " + remote.KnownHostsPath() + "? Type yes: ")
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if strings.TrimSpace(strings.ToLower(line)) != "yes" {
			fmt.Println("Not trusted.")
			os.Exit(3)
		}
		if err := remote.Trust(h, key); err != nil {
			fail(err)
		}
		fmt.Println("Trusted.")
	default:
		fail(fmt.Errorf("unknown: hosts %s (use: hosts, hosts init, hosts trust <name>)", sub))
	}
}

func keyFile(t string) string {
	switch {
	case strings.Contains(t, "ed25519"):
		return "ed25519"
	case strings.Contains(t, "ecdsa"):
		return "ecdsa"
	}
	return "rsa"
}

// FleetRow is one machine in "regno-pulse fleet".
type FleetRow struct {
	Name     string         `json:"name"`
	Error    string         `json:"error,omitempty"`
	Snapshot *core.Snapshot `json:"snapshot,omitempty"`
}

func fleet(ctx context.Context, asJSON bool) int {
	hosts, err := remote.LoadHosts()
	if err != nil {
		fail(err)
	}
	targets := []target.Target{target.NewLocal(collect.Options{HermesHome: settings.Load().HermesHome})}
	for _, h := range hosts {
		targets = append(targets, remote.New(h))
	}
	rows := make([]FleetRow, len(targets))
	var wg sync.WaitGroup
	for i, t := range targets {
		wg.Add(1)
		go func(i int, t target.Target) {
			defer wg.Done()
			defer t.Close()
			c, cancel := context.WithTimeout(ctx, 3*time.Minute)
			defer cancel()
			s, err := t.Snapshot(c)
			rows[i] = FleetRow{Name: t.Name(), Snapshot: s}
			if err != nil {
				rows[i].Error = err.Error()
			}
		}(i, t)
	}
	wg.Wait()
	worst := 0
	for _, r := range rows {
		code := 3
		if r.Snapshot != nil {
			code = exitCode(r.Snapshot.Worst())
		}
		worst = max(worst, code)
	}
	if asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(rows)
		return worst
	}
	sort.SliceStable(rows, func(i, j int) bool { return i == 0 && j != 0 })
	fmt.Printf("%-18s %-6s %-26s %-36s %s\n", "MACHINE", "RESULT", "SYSTEM", "RUNNING", "VERDICT")
	for _, r := range rows {
		if r.Snapshot == nil {
			fmt.Printf("%-18s %-6s %s\n", r.Name, "ERROR", r.Error)
			continue
		}
		s := r.Snapshot
		_, verdict := s.Verdict()
		fmt.Printf("%-18s %-6s %-26s %-36s %s\n", r.Name, s.Worst(), clip(s.Host.Platform+" "+s.Host.Arch, 26), clip(running(s), 36), verdict)
	}
	return worst
}

func running(s *core.Snapshot) string {
	var r []string
	for _, c := range s.Components {
		if c.Running && c.Kind != core.KindHost {
			r = append(r, c.Name)
		}
	}
	if len(r) == 0 {
		return "-"
	}
	return strings.Join(r, ", ")
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n-3] + "..."
}

func findLog(s *core.Snapshot, name string) (core.LogSource, bool) {
	for _, l := range s.Logs {
		if l.ID == name {
			return l, true
		}
	}
	for _, l := range s.Logs {
		if strings.Contains(strings.ToLower(l.ID+" "+l.Name), strings.ToLower(name)) {
			return l, true
		}
	}
	return core.LogSource{}, false
}

func exitCode(l core.Level) int {
	switch l {
	case core.Fail:
		return 2
	case core.Warn:
		return 1
	}
	return 0
}

// exit closes the target (deleting the program from a remote machine) and exits.
func exit(t target.Target, code int) {
	t.Close()
	os.Exit(code)
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "regno-pulse:", err)
	os.Exit(3)
}
