package host

import (
	"strings"
	"testing"
)

func TestFirstCommand(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	s := Spec{Name: "x", Tabs: []Tab{{Name: "shell", Command: "ls"}}}
	if c, _ := s.FirstCommand(); c != "ls" {
		t.Errorf("no agent: %q", c)
	}
	s.Agent = []string{"claude"}
	if c, _ := s.FirstCommand(); c != "claude" {
		t.Errorf("agent: %q", c)
	}
	s.Task = "do it"
	if c, _ := s.FirstCommand(); !strings.HasPrefix(c, `claude "$(cat `) {
		t.Errorf("task: %q", c)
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
