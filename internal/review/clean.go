package review

import (
	"strings"
	"unicode/utf8"

	"github.com/mattn/go-runewidth"
)

// What a viewer shows comes from files an agent wrote, so it may hold anything. clean makes a line safe to draw:
// tabs become spaces up to the next stop, and control characters become visible stand-ins, so none moves the cursor
// or starts an escape sequence in the person's terminal.

// clean is line with its tabs expanded and its control characters (C0, DEL, C1) shown as symbols: ␍ for a carriage
// return, ␛ for an escape, and so on.
func clean(line string) string {
	if !needsClean(line) {
		return line
	}
	var b strings.Builder
	col := 0
	for _, r := range line {
		switch {
		case r == '\t':
			n := tabWidth - col%tabWidth
			b.WriteString(strings.Repeat(" ", n))
			col += n
			continue
		case r < 0x20:
			r = 0x2400 + r // the Control Pictures block: ␀ … ␟
		case r == 0x7f:
			r = '␡'
		case r >= 0x80 && r < 0xa0:
			r = '�'
		}
		b.WriteRune(r)
		col += runewidth.RuneWidth(r)
	}
	return b.String()
}

// needsClean reports whether line holds a tab, a control character or bytes that are no UTF-8 (shown as �).
func needsClean(line string) bool {
	if !utf8.ValidString(line) {
		return true
	}
	for _, r := range line {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) {
			return true
		}
	}
	return false
}
