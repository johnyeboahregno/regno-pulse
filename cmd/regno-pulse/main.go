// Command regno-pulse diagnoses AI harnesses, inference engines, models and the machines
// they run on.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/johnyeboahregno/regno-pulse/internal/collect"
	"github.com/johnyeboahregno/regno-pulse/internal/core"
	"github.com/johnyeboahregno/regno-pulse/internal/harnesses/hutil"
	"github.com/johnyeboahregno/regno-pulse/internal/modeltest"
	"github.com/johnyeboahregno/regno-pulse/internal/report"
	"github.com/johnyeboahregno/regno-pulse/internal/settings"
	"github.com/johnyeboahregno/regno-pulse/internal/target"
	"github.com/johnyeboahregno/regno-pulse/internal/tui"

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
  regno-pulse version                   print the version

Flags:
  --hermes <folder>   the Hermes folder, if it is not found by itself
  --lines <n>         log lines to print (logs; default 200)
  --model <name>      model to test (test; default: the loaded one)
  --tests <list>      tests to run, comma separated (test; default: all)
  --contexts <list>   context sizes in tokens for the context test (default 8192,32768,65536)

The exit code of report, json and test is the worst result: 0 OK or info, 1 warning, 2 problem.
`

func main() {
	args := os.Args[1:]
	cmd := "tui"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	fs.Usage = func() { fmt.Fprintf(os.Stderr, usage, core.SchemaVersion) }
	hermes := fs.String("hermes", "", "")
	fs.StringVar(hermes, "home", "", "")
	lines := fs.Int("lines", 200, "")
	model := fs.String("model", "", "")
	tests := fs.String("tests", "", "")
	contexts := fs.String("contexts", "", "")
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

	if cmd != "tui" {
		hutil.Wait = 45 * time.Second
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if *hermes == "" {
		*hermes = settings.Load().HermesHome
	}
	local := target.NewLocal(collect.Options{HermesHome: *hermes})

	switch cmd {
	case "tui":
		if err := tui.Run(ctx, local); err != nil {
			fail(err)
		}
	case "report":
		s, _ := local.Snapshot(ctx)
		fmt.Print(report.Text(s, ""))
		os.Exit(exitCode(s.Worst()))
	case "json", "collect":
		s, _ := local.Snapshot(ctx)
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(s)
		os.Exit(exitCode(s.Worst()))
	case "logs":
		s, _ := local.Snapshot(ctx)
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
			fail(fmt.Errorf("no log called %q; run \"regno-pulse logs\" to list them", rest[0]))
		}
		out, err := local.ReadLog(ctx, src, *lines)
		if err != nil {
			fail(err)
		}
		fmt.Println(strings.Join(out, "\n"))
	case "action":
		if len(rest) == 0 {
			s, _ := local.Snapshot(ctx)
			for _, a := range s.Actions {
				fmt.Printf("%-24s %s\n", a.ID, a.Name)
			}
			return
		}
		_, _ = local.Snapshot(ctx)
		if err := local.RunAction(ctx, rest[0], os.Stdout); err != nil {
			fail(err)
		}
	case "test":
		if len(rest) == 0 {
			fail(fmt.Errorf("say which model server to test, e.g. regno-pulse test http://127.0.0.1:8080"))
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
		_, _ = local.Snapshot(ctx)
		start := time.Now()
		res, err := local.RunTests(ctx, req, os.Stdout)
		if err != nil {
			fail(err)
		}
		fmt.Printf("Done in %s. Result: %s\n", time.Since(start).Round(time.Second), res.Worst())
		os.Exit(exitCode(res.Worst()))
	case "help", "-h", "--help":
		fs.Usage()
	default:
		fs.Usage()
		os.Exit(2)
	}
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

func fail(err error) {
	fmt.Fprintln(os.Stderr, "regno-pulse:", err)
	os.Exit(2)
}
