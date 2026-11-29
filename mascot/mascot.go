// Package mascot is pal's mascot, a small box bot, for the few moments a person at a terminal sees it. Callers
// decide when that is: never for an agent, a pipe or --json output. Its colours are the terminal's own (package
// theme).
package mascot

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/ChrisMakrutzki/pal/theme"
)

// Mood is what the bot's eyes show.
type Mood int

const (
	Idle    Mood = iota // pal at rest: its version, its help
	Happy               // something went well
	Waiting             // nothing to show yet
)

// face is the inside of the bot's box for a mood, three cells wide.
func (m Mood) face() string {
	switch m {
	case Happy:
		return "^ᴗ^"
	case Waiting:
		return "•_•"
	}
	return "•ᴗ•"
}

// eyes is the colour of the face for a mood.
func (m Mood) eyes() lipgloss.TerminalColor {
	switch m {
	case Happy:
		return theme.Green
	case Waiting:
		return theme.Yellow
	}
	return theme.Text
}

var (
	box     = lipgloss.NewStyle().Foreground(theme.Purple)
	message = lipgloss.NewStyle().Foreground(theme.Muted)
)

// The bot's lines: its top, its face between two sides, and its bottom with two legs.
const (
	top    = "╭─────╮"
	bottom = "╰─┬─┬─╯"
)

func faceLine(m Mood, right string) string {
	return box.Render("│ ") + lipgloss.NewStyle().Foreground(m.eyes()).Render(m.face()) + box.Render(" "+right)
}

// Body is the bot alone, three lines of the same width.
func Body(m Mood) string {
	return strings.Join([]string{box.Render(top), faceLine(m, "│"), box.Render(bottom)}, "\n")
}

// Say is the bot with text in a message box beside it, joined to its side. text is one line; it is not wrapped.
func Say(m Mood, text string) string {
	text = strings.ReplaceAll(text, "\n", " ")
	bar := strings.Repeat("─", ansi.StringWidth(text)+2)
	return strings.Join([]string{
		box.Render(top) + " " + message.Render("╭"+bar+"╮"),
		faceLine(m, "├") + message.Render("─┤ ") + text + message.Render(" │"),
		box.Render(bottom) + " " + message.Render("╰"+bar+"╯"),
	}, "\n")
}
