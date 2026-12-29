package pal

import (
	"testing"

	"github.com/ChrisMakrutzki/pal/claude"
	"github.com/ChrisMakrutzki/pal/host"
)

// noTyping is a Rex that fails the test when anything is typed into it.
type noTyping struct{ t *testing.T }

func (noTyping) Name() string                            { return "Test" }
func (noTyping) Foregrounds() ([]host.Foreground, error) { return nil, nil }
func (a noTyping) TypeLine(terminal, line string) error {
	a.t.Errorf("typed %q into %s", line, terminal)
	return nil
}

// The dry run lists, without --force, current claudes as current; with it, idle current ones as restart (forced) and
// every busy one as skipped.
func TestClaudeStates(t *testing.T) {
	app := noTyping{t}
	ins := []claude.Instance{
		{App: app, Name: "a", Status: "idle", Version: "2.0.0"},
		{App: app, Name: "b", Status: "busy", Version: "2.0.0"},
		{App: app, Name: "c", Status: "idle", Version: "1.0.0"},
		{App: app, Name: "d", Status: "busy", Version: "1.0.0"},
	}
	for force, want := range map[bool][]string{
		false: {"current", "current", "restart", "skip (busy)"},
		true:  {"restart (forced)", "skip (busy)", "restart", "skip (busy)"},
	} {
		l := claudeStates(ins, "2.0.0", force)
		if len(l) != len(want) {
			t.Fatalf("force=%v: %+v", force, l)
		}
		for i, s := range l {
			if s.Action != want[i] || s.Instance != "Test: "+ins[i].Name {
				t.Errorf("force=%v %s: %+v, want %q", force, ins[i].Name, s, want[i])
			}
		}
	}
}
