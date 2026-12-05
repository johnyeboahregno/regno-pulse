package tui

import (
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/johnyeboahregno/regno-pulse/internal/core"
	"github.com/rivo/tview"
)

// row is one table line. key keeps the cursor on the same thing across refreshes.
type row struct {
	key   string
	cells []string
	color tcell.Color
	ref   any
}

type keyFunc func(r *row)

// tableView is a framed, filterable table.
type tableView struct {
	a      *App
	name   string
	crumb  string
	scope  string
	cols   []string
	build  func(s *core.Snapshot) []row
	enter  keyFunc
	keys   map[rune]keyFunc
	hints  [][2]string
	empty  string
	table  *tview.Table
	all    []row
	shown  []row
	filter string
}

func newTable(a *App, name string, cols []string, build func(*core.Snapshot) []row) *tableView {
	t := &tableView{a: a, name: name, crumb: strings.ToLower(name), cols: cols, build: build, keys: map[rune]keyFunc{}}
	t.table = tview.NewTable().SetFixed(1, 0).SetSelectable(true, false).SetSeparator(' ')
	t.table.SetSelectedStyle(tcell.StyleDefault.Background(cTitle).Foreground(cBlack).Bold(true))
	t.table.SetBorder(true).SetBorderColor(cBorder).SetBorderPadding(0, 0, 1, 1)
	t.table.SetSelectedFunc(func(r, _ int) {
		if t.enter != nil && r >= 1 && r-1 < len(t.shown) {
			t.enter(&t.shown[r-1])
		}
	})
	t.render()
	return t
}

func (t *tableView) Crumb() string            { return t.crumb }
func (t *tableView) Prim() tview.Primitive    { return t.table }
func (t *tableView) Hints() [][2]string       { return t.hints }
func (t *tableView) Filter() string           { return t.filter }
func (t *tableView) Close()                   {}
func (t *tableView) SetFilter(f string)       { t.filter = f; t.render() }
func (t *tableView) Refresh(s *core.Snapshot) { t.all = t.build(s); t.render() }

func (t *tableView) Key(ev *tcell.EventKey) *tcell.EventKey {
	if ev.Key() == tcell.KeyRune {
		if f, ok := t.keys[ev.Rune()]; ok {
			if r := t.selected(); r != nil {
				f(r)
			}
			return nil
		}
	}
	return ev
}

func (t *tableView) selected() *row {
	r, _ := t.table.GetSelection()
	if r >= 1 && r-1 < len(t.shown) {
		return &t.shown[r-1]
	}
	return nil
}

func (t *tableView) render() {
	var keep string
	if r := t.selected(); r != nil {
		keep = r.key
	}
	match := matcher(t.filter)
	t.shown = t.shown[:0]
	for _, r := range t.all {
		if match(strings.Join(r.cells, " ")) {
			t.shown = append(t.shown, r)
		}
	}
	t.table.Clear()
	for c, h := range t.cols {
		t.table.SetCell(0, c, tview.NewTableCell(h).SetTextColor(cHeader).SetAttributes(tcell.AttrBold).SetSelectable(false).
			SetExpansion(expansion(h)))
	}
	sel := 1
	for i, r := range t.shown {
		col := r.color
		if col == 0 {
			col = cRow
		}
		for c, v := range r.cells {
			cell := tview.NewTableCell(tview.Escape(v)).SetTextColor(col).SetExpansion(expansion(t.cols[min(c, len(t.cols)-1)])).
				SetMaxWidth(maxWidth(t.cols[min(c, len(t.cols)-1)]))
			t.table.SetCell(i+1, c, cell)
		}
		if r.key == keep {
			sel = i + 1
		}
	}
	if len(t.shown) == 0 {
		msg := t.empty
		if t.a.loading {
			msg = "Collecting..."
		} else if t.filter != "" {
			msg = "Nothing matches the filter (esc clears it)"
		}
		t.table.SetCell(1, 0, tview.NewTableCell(msg).SetTextColor(cDim).SetSelectable(false))
	} else {
		t.table.Select(sel, 0)
	}
	t.table.SetTitle(title(t.name, t.scope, len(t.shown), t.filter, ""))
}

// The last, wide column takes the spare width; long text columns are capped.
func expansion(col string) int {
	switch col {
	case "DETAIL", "SUMMARY", "COMMAND", "WHERE", "DESCRIPTION", "LOADED":
		return 1
	}
	return 0
}

func maxWidth(col string) int {
	switch col {
	case "CHECK", "NAME", "ROLE", "MODEL":
		return 40
	case "VERSION", "STATE":
		return 34
	}
	return 0
}
