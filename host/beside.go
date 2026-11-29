package host

import (
	"fmt"
	"strings"

	"github.com/ChrisMakrutzki/pal/host/internal/kit"
)

// Besides shows a program where the person sees it while they talk to the agent pal runs for: in a pane next to
// the agent's where the app can split one (WithBeside), else in a tab of the space. It closes when the program ends.
type Besides interface {
	Beside(label, dir string, argv []string) error
}

// BesideFor is where h shows a program beside this terminal; the plain terminal, and an app without tabs to run
// things in, have no such place.
func BesideFor(h Host) (Besides, error) {
	if w, ok := h.(WithBeside); ok {
		return w.Beside(), nil
	}
	if !IsApp(h) {
		return nil, fmt.Errorf("no terminal app to show it in")
	}
	w, ok := h.(WithTerminals)
	if !ok {
		return nil, fmt.Errorf("%s has no place to show it in", h.Name())
	}
	return tabBeside{w.Terminals()}, nil
}

// tabBeside runs the program in a tab of the space, which closes with it where the app can do that.
type tabBeside struct{ t Terminals }

func (b tabBeside) Beside(label, dir string, argv []string) error {
	parts := make([]string, len(argv))
	for i, a := range argv {
		parts[i] = kit.ShellQuote(a)
	}
	return b.t.RunInTab(label, dir, strings.Join(parts, " "), true)
}
