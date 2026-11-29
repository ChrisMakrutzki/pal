package prompt

import (
	"encoding/json"
	"os"

	"github.com/ChrisMakrutzki/pal/core"
)

const recentMax = 30

func recentPath() string { return core.StatePath("pal", "recent.json") }

// Recent is the lines run from the prompt, the latest first.
func Recent() []string {
	var l []string
	if b, err := os.ReadFile(recentPath()); err == nil {
		_ = json.Unmarshal(b, &l)
	}
	return l
}

// Remember puts line first in the recent lines.
func Remember(line string) {
	l := []string{line}
	for _, x := range Recent() {
		if x != line && len(l) < recentMax {
			l = append(l, x)
		}
	}
	_ = core.WriteJSON(recentPath(), l)
}
