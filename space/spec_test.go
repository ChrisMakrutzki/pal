package space

import (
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
