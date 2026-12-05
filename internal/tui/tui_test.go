package tui

import (
	"context"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/johnyeboahregno/regno-pulse/internal/core"
	"github.com/johnyeboahregno/regno-pulse/internal/modeltest"
)

type fakeTarget struct{ snap *core.Snapshot }

func (f *fakeTarget) Name() string                                     { return "local" }
func (f *fakeTarget) Snapshot(context.Context) (*core.Snapshot, error) { return f.snap, nil }
func (f *fakeTarget) SetHermesHome(string)                             {}
func (f *fakeTarget) Close() error                                     { return nil }
func (f *fakeTarget) RunAction(_ context.Context, _ string, w io.Writer) error {
	io.WriteString(w, "doctor says hello\nERROR something\n")
	return nil
}
func (f *fakeTarget) ReadLog(context.Context, core.LogSource, int) ([]string, error) {
	return []string{"2026-12-05 10:00:00 INFO started", "2026-12-05 10:00:01 ERROR model failed to load"}, nil
}
func (f *fakeTarget) RunTests(context.Context, modeltest.Request, io.Writer) (*modeltest.Result, error) {
	return &modeltest.Result{}, nil
}

func fakeSnap() *core.Snapshot {
	s := &core.Snapshot{Schema: 1, Target: "local", Taken: time.Now(),
		Host: core.Host{Hostname: "testbox", Platform: "Ubuntu 26.04", Arch: "arm64", RAMTotal: 16 << 30, RAMFree: 8 << 30}}
	s.Components = []*core.Component{{ID: "hermes", Plugin: "hermes", Kind: core.KindHarness, Name: "Hermes", Installed: true, Running: true, Version: "v0.23.6",
		Logs:    []core.LogSource{{ID: "hermes:agent.log", Component: "hermes", Name: "agent.log", Path: "/x/agent.log"}},
		Actions: []core.Action{{ID: "hermes:doctor", Component: "hermes", Name: "hermes doctor", Description: "checks"}}}}
	s.Endpoints = []*core.Endpoint{{Root: "http://127.0.0.1:8080", Engine: "llamacpp", Ready: true, State: "Ready", Context: 65536, Loaded: []string{"qwen3-4b"}}}
	s.Checks = []core.Check{
		{Level: core.OK, Component: "hermes", Name: "Hermes folder", Detail: "/home/x/.hermes"},
		{Level: core.Warn, Component: "hermes", Name: "Hermes context window", Detail: "small", Advice: "give it more"},
	}
	s.Finish()
	return s
}

type ui struct {
	t      *testing.T
	app    *App
	sim    tcell.SimulationScreen
	cancel context.CancelFunc
	done   chan error
}

func start(t *testing.T) *ui {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("APPDATA", filepath.Join(home, "AppData"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	sim := tcell.NewSimulationScreen("UTF-8")
	ready := make(chan *App, 1)
	testScreen = sim
	testReady = func(a *App) {
		sim.SetSize(140, 40) // after tview's Init, which resets the size
		ready <- a
	}
	t.Cleanup(func() { testScreen, testReady = nil, nil })
	ctx, cancel := context.WithCancel(context.Background())
	u := &ui{t: t, sim: sim, cancel: cancel, done: make(chan error, 1)}
	go func() { u.done <- Run(ctx, &fakeTarget{snap: fakeSnap()}) }()
	u.app = <-ready
	t.Cleanup(func() {
		cancel()
		select {
		case <-u.done:
		case <-time.After(3 * time.Second):
			t.Error("dashboard did not stop")
		}
	})
	u.wait("Hermes context window")
	return u
}

// text reads the screen on the UI goroutine, where drawing happens, so the two never overlap.
func (u *ui) text() string {
	var cells []tcell.SimCell
	var w, h int
	done := make(chan struct{})
	u.app.app.QueueUpdate(func() {
		c, ww, hh := u.sim.GetContents()
		cells = make([]tcell.SimCell, len(c))
		for i := range c {
			cells[i] = tcell.SimCell{Runes: append([]rune(nil), c[i].Runes...)}
		}
		w, h = ww, hh
		close(done)
	})
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		return ""
	}
	var b strings.Builder
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r := cells[y*w+x].Runes
			if len(r) == 0 {
				b.WriteByte(' ')
			} else {
				b.WriteRune(r[0])
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func (u *ui) wait(want string) {
	u.t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(u.text(), want) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	u.t.Fatalf("screen never showed %q:\n%s", want, u.text())
}

func (u *ui) keys(s string) {
	for _, r := range s {
		u.sim.InjectKey(tcell.KeyRune, r, tcell.ModNone)
		time.Sleep(15 * time.Millisecond)
	}
}

func (u *ui) key(k tcell.Key) {
	u.sim.InjectKey(k, 0, tcell.ModNone)
	time.Sleep(30 * time.Millisecond)
}

func TestChecksWorstFirstAndDescribe(t *testing.T) {
	u := start(t)
	scr := u.text()
	if strings.Index(scr, "Hermes context window") > strings.Index(scr, "Hermes folder") {
		t.Fatalf("warnings should come before OK:\n%s", scr)
	}
	u.wait("Checks(local)[2]")
	u.key(tcell.KeyEnter)
	u.wait("What to do")
	u.wait("give it more")
	u.key(tcell.KeyEscape)
	u.wait("Checks(local)[2]")
}

func TestCommandsFilterAndCrumbs(t *testing.T) {
	u := start(t)
	u.keys(":serv")
	u.key(tcell.KeyTab)
	u.key(tcell.KeyEnter)
	u.wait("Servers(local)[1]")
	u.wait("qwen3-4b")
	u.keys("2")
	u.wait("Components(local)[1]")
	u.keys("/zzz")
	u.key(tcell.KeyEnter)
	u.wait("Nothing matches the filter")
	u.key(tcell.KeyEscape)
	u.wait("v0.23.6")
	u.key(tcell.KeyEnter) // describe Hermes
	u.wait("Component(Hermes)")
	u.wait("<components>")
	u.wait("<describe>")
}

func TestLogsAndActions(t *testing.T) {
	u := start(t)
	u.keys("7")
	u.wait("Logs(local)[1]")
	u.key(tcell.KeyEnter)
	u.wait("model failed to load")
	u.keys("s") // problems only hides the INFO line
	u.wait("[problems only]")
	if strings.Contains(u.text(), "INFO started") {
		t.Fatal("problems only still shows INFO lines")
	}
	u.keys(":actions")
	u.key(tcell.KeyEnter)
	u.wait("hermes doctor")
	u.key(tcell.KeyEnter)
	u.wait("doctor says hello")
	u.wait("[done]")
}

func TestHostsView(t *testing.T) {
	u := start(t)
	u.keys(":hosts")
	u.key(tcell.KeyEnter)
	u.wait("Hosts(fleet)[1]")
	u.wait("* ok") // local is the current machine
	u.wait("No other machines yet")
}
