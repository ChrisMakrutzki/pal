package host

import (
	"errors"
	"strings"
	"testing"
)

func TestFirstCommand(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	s := Spec{Name: "🔒 x", Dir: "/w/x", Tabs: []Tab{{Name: "shell", Command: "ls"}}}
	if c, _ := s.FirstCommand(); c != "ls" {
		t.Errorf("no agent: %q", c)
	}
	s.Agent = []string{"claude"}
	if c, _ := s.FirstCommand(); c != "claude" {
		t.Errorf("agent: %q", c)
	}
	s.Task = "do it"
	c, _ := s.FirstCommand()
	if !strings.HasPrefix(c, `claude "$(cat `) {
		t.Errorf("task: %q", c)
	}
	// The task file is named after the space's folder, not its shown name, which can carry a mark.
	if !strings.Contains(c, "/x-") || strings.Contains(c, "🔒") {
		t.Errorf("task file: %q", c)
	}
}

func TestTerminalsForNone(t *testing.T) {
	if n, ok := TerminalsFor(None{}, true).(*NoneTerminals); !ok || !n.Foreground {
		t.Errorf("none: %#v", n)
	}
}

func TestRunOnNeedsAnApp(t *testing.T) {
	if _, err := RunOn(None{}, "box", []string{"pal"}); err == nil || !strings.Contains(err.Error(), "no terminal app to reach box") {
		t.Errorf("err %v", err)
	}
}

// spaced is an app whose worktrees have spaces it can run tabs in.
type spaced struct {
	None
	id  string
	err error
}

type spaceTerminals struct{ NoneTerminals }

func (s spaced) Find(string) (string, error) { return s.id, s.err }
func (spaced) Terminals() Terminals          { return &NoneTerminals{} }
func (spaced) TerminalsIn(space string) Terminals {
	return &spaceTerminals{NoneTerminals{Foreground: space == "sp2"}}
}

// unspaced is an app that finds spaces but can only run tabs in its own.
type unspaced struct{ spaced }

func (unspaced) TerminalsIn() {}

func TestTerminalsAtUsesTheWorktreesSpace(t *testing.T) {
	if s, ok := TerminalsAt(spaced{id: "sp2"}, "/w", false).(*spaceTerminals); !ok || !s.Foreground {
		t.Errorf("found: %#v", s)
	}
	if _, ok := TerminalsAt(spaced{}, "/w", false).(*NoneTerminals); !ok {
		t.Error("not found: not TerminalsFor")
	}
	if _, ok := TerminalsAt(spaced{id: "sp2", err: errors.New("ls failed")}, "/w", false).(*NoneTerminals); !ok {
		t.Error("Find failed: not TerminalsFor")
	}
	if _, ok := TerminalsAt(unspaced{spaced{id: "sp2"}}, "/w", false).(*NoneTerminals); !ok {
		t.Error("no TerminalsIn: not TerminalsFor")
	}
	if n, ok := TerminalsAt(None{}, "/w", true).(*NoneTerminals); !ok || !n.Foreground {
		t.Errorf("none: %#v", n)
	}
}
