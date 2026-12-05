// Package tui is the Regno Pulse dashboard: a keyboard-driven terminal interface with a
// header, framed tables, a ":" command box, "/" filters, breadcrumbs and live logs.
package tui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/johnyeboahregno/regno-pulse/internal/core"
	"github.com/johnyeboahregno/regno-pulse/internal/modeltest"
	"github.com/johnyeboahregno/regno-pulse/internal/remote"
	"github.com/johnyeboahregno/regno-pulse/internal/report"
	"github.com/johnyeboahregno/regno-pulse/internal/settings"
	"github.com/johnyeboahregno/regno-pulse/internal/target"
	"github.com/rivo/tview"
)

// view is one screen in the stack.
type view interface {
	Crumb() string
	Prim() tview.Primitive
	Refresh(s *core.Snapshot) // on the UI goroutine
	Hints() [][2]string
	Key(ev *tcell.EventKey) *tcell.EventKey
	Filter() string
	SetFilter(f string)
	Close()
}

// App is the running dashboard.
type App struct {
	ctx     context.Context
	app     *tview.Application
	t       target.Target
	snap    *core.Snapshot
	cpu     float64
	loading bool

	root       *tview.Flex
	header     *tview.Box
	prompt     *tview.InputField
	promptBox  *tview.Flex
	promptOn   bool
	promptKind rune
	pages      *tview.Pages
	bottom     *tview.Box
	stack      []view
	flashMsg   string
	flashCol   tcell.Color
	flashTil   time.Time

	refreshNow chan struct{}
	loopStop   context.CancelFunc
	targets    map[string]target.Target // every machine opened, by name (remote ones are closed at exit)
	hosts      []remote.Host
	fleetMu    sync.Mutex
	fleet      map[string]*fleetEntry
	hostsView  *tableView
	mu         sync.Mutex
	results    []*modeltest.Result
	seq        int
}

// testScreen replaces the terminal in tests; testReady is then called with the app.
var (
	testScreen tcell.Screen
	testReady  func(*App)
)

// Commands for the ":" box, in the order Tab offers them.
var commands = []string{"checks", "components", "servers", "models", "tests", "procs", "logs", "actions", "system", "hosts", "host", "help", "report", "hermes", "quit"}

var aliases = map[string]string{"chk": "checks", "comp": "components", "co": "components", "srv": "servers", "svc": "servers", "mo": "models",
	"proc": "procs", "ps": "procs", "log": "logs", "act": "actions", "sys": "system", "q": "quit", "q!": "quit", "exit": "quit", "h": "help", "?": "help"}

// Run opens the dashboard and returns when it is closed.
func Run(ctx context.Context, t target.Target) error {
	tview.Styles.PrimitiveBackgroundColor = tcell.ColorDefault
	tview.Styles.ContrastBackgroundColor = tcell.ColorDefault
	tview.Styles.BorderColor = cBorder
	tview.Styles.TitleColor = cTitle
	tview.Styles.PrimaryTextColor = cText
	b := &tview.Borders
	b.HorizontalFocus, b.VerticalFocus = b.Horizontal, b.Vertical
	b.TopLeftFocus, b.TopRightFocus, b.BottomLeftFocus, b.BottomRightFocus = b.TopLeft, b.TopRight, b.BottomLeft, b.BottomRight

	a := &App{ctx: ctx, app: tview.NewApplication(), t: t, loading: true, refreshNow: make(chan struct{}, 1),
		targets: map[string]target.Target{t.Name(): t}, fleet: map[string]*fleetEntry{}}
	a.hosts, _ = remote.LoadHosts()
	a.header = tview.NewBox()
	a.header.SetDrawFunc(a.drawHeader)
	a.bottom = tview.NewBox()
	a.bottom.SetDrawFunc(a.drawBottom)
	a.pages = tview.NewPages()

	a.prompt = tview.NewInputField().SetFieldBackgroundColor(tcell.ColorDefault).SetFieldTextColor(cValue).
		SetLabelColor(cTitle)
	// Tab completes a command; the rest of the suggestion shows in grey after the cursor.
	a.prompt.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		if ev.Key() == tcell.KeyTab {
			if c := a.complete(a.prompt.GetText()); len(c) > 0 {
				a.prompt.SetText(c[0] + " ")
			}
			return nil
		}
		return ev
	})
	a.prompt.SetChangedFunc(func(text string) {
		if a.promptKind == '/' {
			a.top().SetFilter(text)
		}
	})
	a.prompt.SetDoneFunc(a.promptDone)
	a.promptBox = tview.NewFlex().AddItem(a.prompt, 0, 1, true)
	a.promptBox.SetBorder(true).SetBorderColor(cBorder)

	a.root = tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(a.header, 7, 0, false).
		AddItem(a.promptBox, 0, 0, false).
		AddItem(a.pages, 0, 1, true).
		AddItem(a.bottom, 2, 0, false)

	a.push(newChecks(a))
	a.app.SetInputCapture(a.keys)
	a.app.SetAfterDrawFunc(a.drawSuggestion)
	a.app.SetRoot(a.root, true)
	if testScreen != nil {
		a.app.SetScreen(testScreen)
		if testReady != nil {
			testReady(a)
		}
	}

	a.startLoop()
	go func() {
		<-ctx.Done()
		a.app.Stop()
	}()
	err := a.app.Run()
	for _, v := range a.stack {
		v.Close()
	}
	for _, t := range a.targets {
		t.Close() // deletes Regno Pulse from remote machines
	}
	return err
}

// ---- data ----

// startLoop collects from the current machine until the machine changes or the app stops.
func (a *App) startLoop() {
	if a.loopStop != nil {
		a.loopStop()
	}
	ctx, cancel := context.WithCancel(a.ctx)
	a.loopStop = cancel
	go a.collectLoop(ctx, a.t)
}

func (a *App) collectLoop(ctx context.Context, t target.Target) {
	every := 5 * time.Second
	if t.Name() != "local" {
		every = 20 * time.Second // over SSH each look runs the program on the machine
	}
	for {
		s, err := t.Snapshot(ctx)
		if ctx.Err() != nil {
			return
		}
		a.setFleet(t.Name(), s, err)
		a.app.QueueUpdateDraw(func() {
			if a.t != t {
				return
			}
			a.loading = false
			if err != nil {
				a.flash("Could not collect from "+t.Name()+": "+err.Error(), cErr)
				return
			}
			a.snap = s
			a.cpu = s.Host.CPUPercent
			for _, v := range a.stack {
				v.Refresh(s)
			}
		})
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		case <-a.refreshNow:
		}
	}
}

func (a *App) refresh() {
	select {
	case a.refreshNow <- struct{}{}:
	default:
	}
}

// ---- view stack ----

func (a *App) top() view { return a.stack[len(a.stack)-1] }

func (a *App) push(v view) {
	a.seq++
	name := fmt.Sprintf("v%d", a.seq)
	a.stack = append(a.stack, v)
	a.pages.AddAndSwitchToPage(name, v.Prim(), true)
	if a.snap != nil {
		v.Refresh(a.snap)
	}
	a.app.SetFocus(v.Prim())
}

// replace swaps the whole stack for one top-level view (":" commands).
func (a *App) replace(v view) {
	for _, old := range a.stack {
		old.Close()
	}
	if v != view(a.hostsView) {
		a.hostsView = nil
	}
	a.stack = nil
	for _, n := range a.pages.GetPageNames(false) {
		a.pages.RemovePage(n)
	}
	a.push(v)
}

func (a *App) pop() {
	if len(a.stack) <= 1 {
		return
	}
	v := a.top()
	v.Close()
	a.stack = a.stack[:len(a.stack)-1]
	names := a.pages.GetPageNames(false)
	sort.Slice(names, func(i, j int) bool { return pageNum(names[i]) < pageNum(names[j]) })
	if len(names) > 0 {
		a.pages.RemovePage(names[len(names)-1])
		names = names[:len(names)-1]
	}
	if len(names) > 0 {
		a.pages.SwitchToPage(names[len(names)-1])
	}
	a.app.SetFocus(a.top().Prim())
}

func pageNum(n string) int {
	var x int
	fmt.Sscanf(n, "v%d", &x)
	return x
}

// ---- keys and the prompt ----

func (a *App) keys(ev *tcell.EventKey) *tcell.EventKey {
	if a.promptOn {
		return ev
	}
	switch ev.Key() {
	case tcell.KeyCtrlR:
		a.refresh()
		a.flash("Refreshing...", cRow)
		return nil
	case tcell.KeyEscape:
		if a.top().Filter() != "" {
			a.top().SetFilter("")
			return nil
		}
		a.pop()
		return nil
	case tcell.KeyRune:
		switch ev.Rune() {
		case ':':
			a.openPrompt(':')
			return nil
		case '/':
			a.openPrompt('/')
			return nil
		case '?':
			a.push(newHelp(a))
			return nil
		}
	}
	if ev = a.top().Key(ev); ev == nil {
		return nil
	}
	if ev.Key() == tcell.KeyRune && ev.Rune() >= '1' && ev.Rune() <= '9' {
		if i := int(ev.Rune() - '1'); i < 9 {
			a.command(commands[i])
			return nil
		}
	}
	return ev
}

func (a *App) openPrompt(kind rune) {
	a.promptKind = kind
	a.promptOn = true
	a.prompt.SetLabel(string(kind) + "> ")
	if kind == '/' {
		a.prompt.SetText(a.top().Filter())
	} else {
		a.prompt.SetText("")
	}
	a.root.ResizeItem(a.promptBox, 3, 0)
	a.app.SetFocus(a.prompt)
}

func (a *App) closePrompt() {
	a.promptOn = false
	a.root.ResizeItem(a.promptBox, 0, 0)
	a.app.SetFocus(a.top().Prim())
}

func (a *App) promptDone(key tcell.Key) {
	text := strings.TrimSpace(a.prompt.GetText())
	kind := a.promptKind
	a.closePrompt()
	switch {
	case key == tcell.KeyEscape && kind == '/':
		a.top().SetFilter("")
	case key == tcell.KeyEnter && kind == ':':
		a.command(text)
	}
}

func (a *App) complete(text string) []string {
	if a.promptKind != ':' || text == "" || strings.Contains(text, " ") {
		return nil
	}
	var out []string
	for _, c := range commands {
		if strings.HasPrefix(c, strings.ToLower(text)) && c != text {
			out = append(out, c)
		}
	}
	return out
}

func (a *App) command(text string) {
	f := strings.Fields(text)
	if len(f) == 0 {
		return
	}
	cmd := strings.ToLower(f[0])
	if al, ok := aliases[cmd]; ok {
		cmd = al
	}
	arg := strings.TrimSpace(strings.TrimPrefix(text, f[0]))
	switch cmd {
	case "checks":
		a.replace(newChecks(a))
	case "components":
		a.replace(newComponents(a, ""))
	case "servers":
		a.replace(newServers(a))
	case "models":
		a.replace(newModels(a))
	case "tests":
		a.replace(newTests(a))
	case "procs":
		a.replace(newProcs(a))
	case "logs":
		a.replace(newLogs(a, arg))
	case "actions":
		a.replace(newActions(a, ""))
	case "system":
		a.replace(newSystem(a))
	case "hosts":
		a.replace(newHosts(a))
	case "host":
		if arg == "" {
			a.replace(newHosts(a))
		} else {
			a.switchTo(arg)
		}
	case "help":
		a.push(newHelp(a))
	case "report":
		a.saveReport()
	case "hermes":
		a.setHermes(arg)
	case "quit":
		a.app.Stop()
	default:
		a.flash("Unknown command: "+text+" (press ? for help)", cWarn)
	}
}

func (a *App) setHermes(dir string) {
	if dir == "" {
		a.flash("Say which folder, e.g. :hermes ~/.hermes", cWarn)
		return
	}
	if strings.HasPrefix(dir, "~") {
		h, _ := os.UserHomeDir()
		dir = filepath.Join(h, dir[1:])
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		a.flash("Not a folder: "+dir, cErr)
		return
	}
	a.t.SetHermesHome(dir)
	s := settings.Load()
	s.HermesHome = dir
	if err := settings.Save(s); err != nil {
		a.flash("Using "+dir+" (could not remember it: "+err.Error()+")", cWarn)
	} else {
		a.flash("Hermes folder set to "+dir+"; it will be remembered", cOK)
	}
	a.refresh()
}

func (a *App) saveReport() {
	if a.snap == nil {
		a.flash("Still collecting; try again in a moment", cWarn)
		return
	}
	var extra string
	a.mu.Lock()
	for _, r := range a.results {
		extra += testSummary(r) + "\n"
	}
	a.mu.Unlock()
	if extra != "" {
		extra = "== Model tests ==\n" + extra
	}
	text := report.Text(a.snap, extra)
	home, _ := os.UserHomeDir()
	p := filepath.Join(home, "regno-pulse-report-"+time.Now().Format("20060102-150405")+".txt")
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		a.flash("Could not save the report: "+err.Error(), cErr)
		return
	}
	if how := copyToClipboard(text); how != "" {
		a.flash("Report saved to "+p+" and copied ("+how+")", cOK)
	} else {
		a.flash("Report saved to "+p, cOK)
	}
}

// ---- drawing ----

func (a *App) flash(msg string, c tcell.Color) {
	a.flashMsg, a.flashCol, a.flashTil = msg, c, time.Now().Add(8*time.Second)
}

func (a *App) drawHeader(screen tcell.Screen, x, y, w, h int) (int, int, int, int) {
	s := a.snap
	host, harn, eng, mem := "...", "...", "...", "..."
	if s != nil {
		host = s.Host.Hostname + " (" + s.Host.Platform
		if s.Host.WSL {
			host += ", WSL"
		}
		host += ", " + s.Host.Arch + ")"
		var hs, es []string
		for _, c := range s.Components {
			if c.Kind == core.KindHarness {
				n := c.Name
				if c.Running {
					n += "*"
				}
				hs = append(hs, n)
			}
		}
		for _, e := range s.Endpoints {
			if e.Ready && e.Engine != "openwebui" {
				es = append(es, e.Engine+" "+strings.TrimPrefix(e.Root, "http://127.0.0.1"))
			}
		}
		harn, eng = orNone(strings.Join(hs, ", ")), orNone(strings.Join(es, ", "))
		if s.Host.RAMTotal > 0 {
			used := 100 * (1 - float64(s.Host.RAMFree)/float64(s.Host.RAMTotal))
			mem = fmt.Sprintf("%.0f%% / %.0f%% (%s free)", a.cpu, used, core.Size(s.Host.RAMFree))
		}
	}
	info := [][2]string{{"Target:", a.t.Name()}, {"Host:", host}, {"Harnesses:", harn}, {"Engines:", eng}, {"CPU/MEM:", mem},
		{"Rev:", "v" + core.Version}}
	logoW := len(logo[0])
	infoW := min(64, max(36, w-logoW-40))
	for i, kv := range info {
		tview.Print(screen, tag(cLabel)+kv[0], x+1, y+i, 11, tview.AlignLeft, cLabel)
		col := cValue
		if kv[0] == "Engines:" && s != nil {
			if kv[1] == "none" {
				col = cWarn
			} else {
				col = cOK
			}
		}
		tview.Print(screen, tview.Escape(clip(kv[1], infoW-12)), x+12, y+i, infoW-12, tview.AlignLeft, col)
	}
	hints := append(a.top().Hints(), [2]string{"?", "Help"}, [2]string{":", "Command"}, [2]string{"/", "Filter"}, [2]string{"esc", "Back"},
		[2]string{"ctrl-r", "Refresh"}, [2]string{"ctrl-c", "Quit"})
	hx := x + infoW + 2
	colW := 16
	for _, hk := range hints {
		colW = max(colW, min(30, len(hk[0])+len(hk[1])+5))
	}
	showLogo := w-(hx-x)-logoW-2 >= colW
	avail := w - (hx - x) - 1
	if showLogo {
		avail = w - (hx - x) - logoW - 2
	}
	ncols := max(1, avail/colW)
	for i, hk := range hints {
		if i >= 6*ncols {
			break
		}
		cx, cy := hx+(i/6)*colW, y+i%6
		room := avail - (cx - hx)
		if room <= 0 {
			continue
		}
		text := tag(cHintKey) + "<" + tview.Escape(hk[0]) + ">" + tag(cHint) + " " + tview.Escape(clip(hk[1], colW-len(hk[0])-4))
		tview.Print(screen, text, cx, cy, room, tview.AlignLeft, cHint)
	}
	if showLogo {
		for i, l := range logo {
			tview.Print(screen, tview.Escape(l), x+w-logoW-1, y+i, logoW, tview.AlignLeft, cLogo)
		}
	}
	return x, y, w, h
}

func (a *App) drawSuggestion(screen tcell.Screen) {
	if !a.promptOn || a.promptKind != ':' {
		return
	}
	text := a.prompt.GetText()
	c := a.complete(text)
	if len(c) == 0 {
		return
	}
	x, y, w, _ := a.prompt.GetInnerRect()
	x += len([]rune(a.prompt.GetLabel())) + len([]rune(text))
	tview.Print(screen, tview.Escape(c[0][len(text):]), x, y, w, tview.AlignLeft, cDim)
}

func (a *App) drawBottom(screen tcell.Screen, x, y, w, h int) (int, int, int, int) {
	cx := x
	for i, v := range a.stack {
		st := tcell.StyleDefault.Background(cCrumb).Foreground(cBlack).Bold(true)
		if i == len(a.stack)-1 {
			st = st.Background(cCrumbOn)
		}
		label := " <" + v.Crumb() + "> "
		for _, r := range label {
			if cx >= x+w {
				break
			}
			screen.SetContent(cx, y, r, nil, st)
			cx++
		}
		cx++
	}
	msg, col := "", cRow
	switch {
	case time.Now().Before(a.flashTil):
		msg, col = a.flashMsg, a.flashCol
	case a.loading:
		msg = "Collecting... (the first look takes a few seconds)"
	case a.snap != nil:
		var l core.Level
		l, msg = a.snap.Verdict()
		col = levelColor(l)
		msg += "  [" + a.snap.Taken.Format("15:04:05") + "]"
	}
	tview.Print(screen, tview.Escape(msg), x+1, y+1, w-2, tview.AlignLeft, col)
	return x, y, w, h
}

// ---- helpers ----

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

func clip(s string, n int) string {
	if n <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	if n <= 3 {
		return string(r[:n])
	}
	return string(r[:n-3]) + "..."
}

// matcher turns a filter into a case-insensitive test; a bad regex is used as plain text.
func matcher(f string) func(string) bool {
	if f == "" {
		return func(string) bool { return true }
	}
	if re, err := regexp.Compile("(?i)" + f); err == nil {
		return re.MatchString
	}
	low := strings.ToLower(f)
	return func(s string) bool { return strings.Contains(strings.ToLower(s), low) }
}

// title builds a framed title: Name(scope)[count] </filter>.
func title(name, scope string, count int, filter string, extra string) string {
	t := " " + tag(cTitle) + name
	if scope != "" {
		t += "(" + tag(cCount) + tview.Escape(scope) + tag(cTitle) + ")"
	}
	if count >= 0 {
		t += tag(cValue) + tview.Escape(fmt.Sprintf("[%d]", count)) + tag(cTitle)
	}
	if filter != "" {
		t += " " + tag(cFilter) + tview.Escape("</"+filter+">")
	}
	if extra != "" {
		t += " " + tag(cWarn) + tview.Escape(extra)
	}
	return t + " "
}
