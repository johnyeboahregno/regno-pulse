package tui

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/johnyeboahregno/regno-pulse/internal/core"
	"github.com/rivo/tview"
)

// textView shows lines (already coloured with tags); the filter keeps matching lines.
type textView struct {
	a       *App
	crumb   string
	name    string
	scope   string
	tv      *tview.TextView
	lines   []string // with tags
	plain   []string // without tags, for filtering
	filter  string
	hints   [][2]string
	keys    map[rune]func()
	extra   func() string // extra title text
	rebuild func(s *core.Snapshot) []string
	close   func()
}

func newText(a *App, crumb, name, scope string) *textView {
	v := &textView{a: a, crumb: crumb, name: name, scope: scope, keys: map[rune]func(){}}
	v.tv = tview.NewTextView().SetDynamicColors(true).SetScrollable(true).SetWrap(true).SetWordWrap(true)
	v.tv.SetBorder(true).SetBorderColor(cBorder).SetBorderPadding(0, 0, 1, 1)
	v.tv.SetTextColor(cText)
	return v
}

func (v *textView) Crumb() string         { return v.crumb }
func (v *textView) Prim() tview.Primitive { return v.tv }
func (v *textView) Hints() [][2]string    { return v.hints }
func (v *textView) Filter() string        { return v.filter }
func (v *textView) SetFilter(f string)    { v.filter = f; v.render() }
func (v *textView) Close() {
	if v.close != nil {
		v.close()
	}
}

func (v *textView) Refresh(s *core.Snapshot) {
	if v.rebuild != nil {
		v.set(v.rebuild(s))
	}
}

func (v *textView) Key(ev *tcell.EventKey) *tcell.EventKey {
	if ev.Key() == tcell.KeyRune {
		if f, ok := v.keys[ev.Rune()]; ok {
			f()
			return nil
		}
	}
	return ev
}

func (v *textView) set(lines []string) {
	v.lines = lines
	v.plain = make([]string, len(lines))
	for i, l := range lines {
		v.plain[i] = stripTags(l)
	}
	v.render()
}

func (v *textView) render() {
	match := matcher(v.filter)
	var b strings.Builder
	n := 0
	for i, l := range v.lines {
		if match(v.plain[i]) {
			b.WriteString(l)
			b.WriteByte('\n')
			n++
		}
	}
	row, col := v.tv.GetScrollOffset()
	v.tv.SetText(b.String())
	v.tv.ScrollTo(row, col)
	extra := ""
	if v.extra != nil {
		extra = v.extra()
	}
	count := -1
	if v.filter != "" {
		count = n
	}
	v.tv.SetTitle(title(v.name, v.scope, count, v.filter, extra))
}

func stripTags(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '[' {
			if j := strings.IndexByte(s[i:], ']'); j > 0 && j < 12 && (s[i+1] == '#' || s[i+1] == '-' || s[i+1] == ':') {
				i += j
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return strings.ReplaceAll(b.String(), "[]", "]")
}

// kv formats "key: value" in the describe colours.
func kv(k, v string) string {
	return tag(cKey) + tview.Escape(k) + ": " + tag(cVal) + tview.Escape(v)
}

func heading(s string) string { return tag(cTitle) + "[::b]" + tview.Escape(s) + "[::-]" }

// ---- live log ----

type logView struct {
	*textView
	src     core.LogSource
	n       int
	follow  bool
	paused  bool
	problem bool
	wrap    bool
	raw     []string
	err     string
	cancel  context.CancelFunc
}

func newLogView(a *App, src core.LogSource) *logView {
	v := &logView{textView: newText(a, "log", "Log", src.Name), src: src, n: 500, follow: true}
	v.tv.SetWrap(false)
	v.hints = [][2]string{{"p", "Pause/resume"}, {"s", "Problems only"}, {"w", "Wrap lines"}, {"+/-", "More/fewer lines"}, {"g/G", "Top/bottom"}}
	v.extra = func() string {
		var e []string
		if v.paused {
			e = append(e, "[paused]")
		}
		if v.problem {
			e = append(e, "[problems only]")
		}
		e = append(e, fmt.Sprintf("[last %d lines]", v.n))
		return strings.Join(e, " ")
	}
	v.keys['p'] = func() { v.paused = !v.paused; v.render() }
	v.keys['s'] = func() { v.problem = !v.problem; v.show() }
	v.keys['w'] = func() { v.wrapToggle() }
	v.keys['+'] = func() { v.n = min(v.n*2, 20000); v.poke() }
	v.keys['-'] = func() { v.n = max(v.n/2, 50); v.poke() }
	v.keys['g'] = func() { v.follow = false; v.tv.ScrollToBeginning() }
	v.keys['G'] = func() { v.follow = true; v.tv.ScrollToEnd() }
	ctx, cancel := context.WithCancel(a.ctx)
	v.cancel = cancel
	v.close = cancel
	go v.loop(ctx)
	return v
}

func (v *logView) wrapToggle() {
	v.wrap = !v.wrap
	v.tv.SetWrap(v.wrap)
}

func (v *logView) poke() { v.render() }

func (v *logView) loop(ctx context.Context) {
	for {
		if !v.paused {
			n := v.n
			lines, err := v.a.t.ReadLog(ctx, v.src, n)
			if ctx.Err() != nil {
				return
			}
			v.a.app.QueueUpdateDraw(func() {
				v.raw = lines
				v.err = ""
				if err != nil {
					v.err = err.Error()
				}
				v.show()
			})
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}

func (v *logView) show() {
	var out []string
	if v.err != "" {
		out = append(out, tag(cErr)+tview.Escape("Cannot read this log: "+v.err))
	}
	for _, l := range v.raw {
		if v.problem && !core.LogProblem.MatchString(l) {
			continue
		}
		out = append(out, colourLog(l))
	}
	if len(out) == 0 {
		out = append(out, tag(cDim)+"(empty)")
	}
	v.set(out)
	if v.follow {
		v.tv.ScrollToEnd()
	}
}

func colourLog(l string) string {
	col := logColor(l)
	if m := core.LogStamp.FindStringIndex(l); m != nil && m[0] == 0 {
		return tag(cDim) + tview.Escape(l[:m[1]]) + tag(col) + tview.Escape(l[m[1]:])
	}
	return tag(col) + tview.Escape(l)
}

// ---- streamed output (actions, tests) ----

type outputView struct {
	*textView
	mu     sync.Mutex
	buf    []string
	part   string
	state  string
	cancel context.CancelFunc
}

// newOutput runs fn in the background and shows what it writes.
func newOutput(a *App, crumb, name, scope string, fn func(ctx context.Context, w io.Writer) error, done func(err error)) *outputView {
	v := &outputView{textView: newText(a, crumb, name, scope), state: "[running - esc stops it]"}
	v.extra = func() string { return v.state }
	v.hints = [][2]string{{"esc", "Stop and go back"}, {"g/G", "Top/bottom"}}
	v.keys['g'] = func() { v.tv.ScrollToBeginning() }
	v.keys['G'] = func() { v.tv.ScrollToEnd() }
	ctx, cancel := context.WithCancel(a.ctx)
	v.cancel = cancel
	v.close = cancel
	go func() {
		err := fn(ctx, v)
		a.app.QueueUpdateDraw(func() {
			v.mu.Lock()
			if v.part != "" {
				v.buf = append(v.buf, v.part)
				v.part = ""
			}
			v.mu.Unlock()
			switch {
			case ctx.Err() != nil:
				v.state = "[stopped]"
			case err != nil:
				v.state = "[failed]"
				v.mu.Lock()
				v.buf = append(v.buf, "Error: "+err.Error())
				v.mu.Unlock()
			default:
				v.state = "[done]"
			}
			v.flush()
			if done != nil {
				done(err)
			}
		})
	}()
	return v
}

// Write receives output from the running action (any goroutine).
func (v *outputView) Write(p []byte) (int, error) {
	v.mu.Lock()
	text := v.part + core.StripANSI(string(p))
	parts := strings.Split(text, "\n")
	v.part = parts[len(parts)-1]
	for _, l := range parts[:len(parts)-1] {
		v.buf = append(v.buf, core.Scrub(l))
	}
	v.mu.Unlock()
	v.a.app.QueueUpdateDraw(v.flush)
	return len(p), nil
}

func (v *outputView) flush() {
	v.mu.Lock()
	lines := make([]string, len(v.buf))
	for i, l := range v.buf {
		lines[i] = colourLog(l)
	}
	if v.part != "" {
		lines = append(lines, colourLog(core.Scrub(v.part)))
	}
	v.mu.Unlock()
	v.set(lines)
	v.tv.ScrollToEnd()
}
