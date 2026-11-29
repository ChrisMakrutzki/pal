// Package theme is the colours of pal's screens, and of other tools that import it: the terminal's own (its default
// foreground and ANSI palette), so they match whatever theme the terminal runs.
package theme

import (
	"os"
	"sync"

	"github.com/charmbracelet/lipgloss"
	"github.com/lucasb-eyer/go-colorful"
	"github.com/muesli/termenv"
)

var (
	Text   lipgloss.TerminalColor = lipgloss.NoColor{} // the terminal's default foreground
	Muted                         = lipgloss.Color("8")
	Red                           = lipgloss.Color("1")
	Green                         = lipgloss.Color("2")
	Yellow                        = lipgloss.Color("3")
	Accent                        = lipgloss.Color("12")
	Purple                        = lipgloss.Color("5")
)

var (
	Cyan   = lipgloss.Color("6")
	Orange = lipgloss.Color("11")
)

var (
	askOnce sync.Once
	bg, fg  colorful.Color
	known   bool // the terminal said what its colours are
)

// ask asks the terminal for its background and foreground, once.
func ask() {
	askOnce.Do(func() {
		out := termenv.NewOutput(os.Stdout)
		bgC, fgC := out.BackgroundColor(), out.ForegroundColor()
		if bgC == nil || fgC == nil {
			return
		}
		bg, fg = termenv.ConvertToRGB(bgC), termenv.ConvertToRGB(fgC)
		known = bg != (colorful.Color{}) || fg != (colorful.Color{})
	})
}

// Select is the background of a selected row: the terminal's background, a little toward its foreground. It asks
// the terminal for both the first time, so call it before a bubbletea program takes over the input.
func Select() lipgloss.TerminalColor {
	ask()
	if !known {
		return lipgloss.AdaptiveColor{Light: "#E4E4E4", Dark: "#303030"} // when the terminal doesn't say
	}
	return lipgloss.Color(bg.BlendRgb(fg, 0.12).Hex())
}

// Tint is the terminal's background, t of the way toward the colour hex: the wash behind an added or removed line.
// Like Select, call it before a bubbletea program takes over the input.
func Tint(hex string, t float64) lipgloss.TerminalColor {
	ask()
	to, _ := colorful.Hex(hex)
	if !known {
		light, _ := colorful.Hex("#FFFFFF")
		dark, _ := colorful.Hex("#1E1E1E")
		return lipgloss.AdaptiveColor{Light: light.BlendRgb(to, t).Hex(), Dark: dark.BlendRgb(to, t).Hex()}
	}
	return lipgloss.Color(bg.BlendRgb(to, t).Hex())
}
