package tui

import (
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/johnyeboahregno/regno-pulse/internal/core"
	"github.com/rivo/tview"
)

// The Regno palette (the same colours as Regno Hermes Doctor for Linux).
var (
	cText    = tcell.NewHexColor(0xd0d0d0)
	cLogo    = tcell.NewHexColor(0xff8700)
	cLabel   = tcell.NewHexColor(0xff8700)
	cValue   = tcell.NewHexColor(0xeeeeee)
	cHintKey = tcell.NewHexColor(0x0087ff)
	cHint    = tcell.NewHexColor(0x949494)
	cBorder  = tcell.NewHexColor(0x0087ff)
	cTitle   = tcell.NewHexColor(0x00ffff)
	cCount   = tcell.NewHexColor(0xff00ff)
	cFilter  = tcell.NewHexColor(0xffaf00)
	cHeader  = tcell.NewHexColor(0xeeeeee)
	cRow     = tcell.NewHexColor(0x87d7ff)
	cOK      = tcell.NewHexColor(0x5fd787)
	cWarn    = tcell.NewHexColor(0xffaf00)
	cErr     = tcell.NewHexColor(0xff5f5f)
	cDim     = tcell.NewHexColor(0x767676)
	cKey     = tcell.NewHexColor(0x5fafff)
	cVal     = tcell.NewHexColor(0xffd7af)
	cBlack   = tcell.NewHexColor(0x000000)
	cCrumb   = tcell.NewHexColor(0x0087ff)
	cCrumbOn = tcell.NewHexColor(0xff8700)
)

// tag is a tview colour tag for c.
func tag(c tcell.Color) string { return fmt.Sprintf("[#%06x]", c.Hex()) }

func levelColor(l core.Level) tcell.Color {
	switch l {
	case core.OK:
		return cOK
	case core.Warn:
		return cWarn
	case core.Fail:
		return cErr
	}
	return cRow
}

func logColor(line string) tcell.Color {
	switch core.LineLevel(line) {
	case "err":
		return cErr
	case "warn":
		return cWarn
	case "ok":
		return cOK
	case "dim":
		return cDim
	}
	return cText
}

var letters = map[rune][]string{
	'P': {" ____  ", "|  _ \\ ", "| |_) |", "|  __/ ", "|_|    "},
	'U': {" _   _ ", "| | | |", "| | | |", "| |_| |", " \\___/ "},
	'L': {" _     ", "| |    ", "| |    ", "| |___ ", "|_____|"},
	'S': {" ____  ", "/ ___| ", "\\___ \\ ", " ___) |", "|____/ "},
	'E': {" _____ ", "| ____|", "|  _|  ", "| |___ ", "|_____|"},
}

// logo is "PULSE" in block letters with "regno" under it.
var logo = func() []string {
	out := make([]string, 6)
	for _, r := range "PULSE" {
		for i, l := range letters[r] {
			out[i] += l
		}
	}
	w := len(out[0])
	sub := "r e g n o"
	out[5] = strings.Repeat(" ", (w-len(sub))/2) + sub
	out[5] += strings.Repeat(" ", w-len(out[5]))
	return out
}()

func escape(s string) string { return tview.Escape(s) }
