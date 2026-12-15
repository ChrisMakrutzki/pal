package space

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/ChrisMakrutzki/pal/core"
)

func TestSpecFirstTab(t *testing.T) {
	w := core.Worktree{Path: t.TempDir()}
	cases := []struct {
		o         Options
		name, cmd string
	}{
		{Options{}, "shell", ""},
		{Options{Command: "/usr/local/bin/board --watch"}, "board", "/usr/local/bin/board --watch"},
		{Options{Agent: []string{"claude"}, Command: "ignored"}, "claude", ""},
	}
	for _, c := range cases {
		s, err := spec(w, c.o)
		if err != nil {
			t.Fatal(err)
		}
		if s.Tabs[0].Name != c.name || s.Tabs[0].Command != c.cmd {
			t.Errorf("%+v: got %+v", c.o, s.Tabs[0])
		}
	}
}

// A table pal no longer reads changes nothing: the agent and the tabs' commands are as without it, and the name has
// no mark.
func TestSpecLegacyTable(t *testing.T) {
	f := setup(t, legacyConfig)
	s, err := spec(f.w, Options{Agent: []string{"claude", "--model", "X"}, Task: "do it"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"claude", "--model", "X"}; !reflect.DeepEqual(s.Agent, want) {
		t.Errorf("Agent = %q, want %q", s.Agent, want)
	}
	if want := withMain(f.main, "npm test"); len(s.Tabs) != 2 || s.Tabs[1].Name != "test" || s.Tabs[1].Command != want {
		t.Errorf("Tabs = %q, want claude, then test running %q", s.Tabs, want)
	}
	if s.Name != filepath.Base(f.worktree) {
		t.Errorf("Name = %q, want %q", s.Name, filepath.Base(f.worktree))
	}
}
