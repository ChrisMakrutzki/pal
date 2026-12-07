package theme

import (
	"regexp"
	"strconv"
	"sync"

	"github.com/lucasb-eyer/go-colorful"
)

var (
	paletteOnce sync.Once
	palette     map[int]colorful.Color // the ANSI colours the terminal reported
)

// ANSI is the terminal's ANSI colour n (0–15) as #rrggbb, or fallback when the terminal doesn't say. It asks the
// terminal for its palette the first time, so like Select call it before a bubbletea program takes over the input.
func ANSI(n int, fallback string) string {
	paletteOnce.Do(func() { palette = queryPalette() })
	if c, ok := palette[n]; ok {
		return c.Hex()
	}
	return fallback
}

// oscColour is a terminal's answer to an OSC 4 query, "ESC ] 4 ; n ; rgb:r/g/b" ended by BEL or ST, each channel 1
// to 4 hex digits.
var oscColour = regexp.MustCompile(`\x1b\]4;(\d+);rgb:([0-9a-fA-F]{1,4})/([0-9a-fA-F]{1,4})/([0-9a-fA-F]{1,4})(?:\x07|\x1b\\)`)

// parsePalette reads the OSC 4 answers in s.
func parsePalette(s string) map[int]colorful.Color {
	out := map[int]colorful.Color{}
	for _, m := range oscColour.FindAllStringSubmatch(s, -1) {
		n, _ := strconv.Atoi(m[1])
		var ch [3]float64
		for i, h := range m[2:5] {
			v, _ := strconv.ParseUint(h, 16, 16)
			ch[i] = float64(v) / float64(uint64(1)<<(4*len(h))-1)
		}
		out[n] = colorful.Color{R: ch[0], G: ch[1], B: ch[2]}
	}
	return out
}
