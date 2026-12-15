package space

import (
	"reflect"
	"slices"
	"strings"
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

// In a sandboxed worktree the agent and the tabs' commands run through container exec; shells stay on the host.
func TestSpecSandboxed(t *testing.T) {
	f := setup(t, withSandbox+"[[tabs]]\nname = \"test\"\ncommand = \"npm test\"\n[[tabs]]\nname = \"sh\"\n", "", "")
	t.Setenv("TERM", "xterm-256color")
	s, err := spec(f.w, Options{Agent: []string{"claude", "--model", "X"}, Task: "do it"})
	if err != nil {
		t.Fatal(err)
	}
	box := []string{"container", "exec", "-i", "-t", "-e", "TERM=xterm-256color", "--workdir", f.worktree, "pal-repo-repo.feat"}
	if want := append(box, "claude", "--model", "X"); !reflect.DeepEqual(s.Agent, want) {
		t.Errorf("Agent = %q, want %q", s.Agent, want)
	}
	wantTest := core.ShellJoin(append(box, "sh", "-c", core.MainExports(f.main)+" && npm test"))
	if len(s.Tabs) != 3 || s.Tabs[0].Name != "claude" || s.Tabs[0].Command != "" || s.Tabs[1].Command != wantTest || s.Tabs[2].Command != "" {
		t.Errorf("Tabs = %q, want claude, then test running %q, then a shell", s.Tabs, wantTest)
	}
	cmd, err := s.FirstCommand()
	if prefix := strings.Join(box, " ") + ` claude --model X "$(cat `; err != nil || !strings.HasPrefix(cmd, prefix) || !strings.HasSuffix(cmd, `.md)"`) {
		t.Errorf("FirstCommand = %q, %v; want %s<task file>)\"", cmd, err, prefix)
	}

	// a --command first tab is wrapped too
	s, err = spec(f.w, Options{Command: "board --watch"})
	if want := core.ShellJoin(append(box, "sh", "-c", "board --watch")); err != nil || s.Tabs[0].Name != "board" || s.Tabs[0].Command != want {
		t.Errorf("command tab = %+v, %v; want %q", s.Tabs[0], err, want)
	}
}

// An agent in a sandbox whose env lists a git identity name pal's environment lacks would commit as someone else:
// spec refuses it. Without an agent, it doesn't.
func TestSpecSandboxIdentity(t *testing.T) {
	f := setup(t, withSandbox+"env = [\"GIT_AUTHOR_NAME\", \"GIT_AUTHOR_EMAIL\"]\n", "", "")
	t.Setenv("GIT_AUTHOR_EMAIL", "a@b")
	t.Setenv("GIT_AUTHOR_NAME", "")
	if _, err := spec(f.w, Options{Agent: []string{"claude"}}); err == nil || !strings.Contains(err.Error(), "GIT_AUTHOR_NAME") ||
		strings.Contains(err.Error(), "GIT_AUTHOR_EMAIL") {
		t.Errorf("agent: %v, want an error naming GIT_AUTHOR_NAME", err)
	}
	if _, err := spec(f.w, Options{}); err != nil {
		t.Errorf("no agent: %v", err)
	}
	t.Setenv("GIT_AUTHOR_NAME", "Jane")
	if s, err := spec(f.w, Options{Agent: []string{"claude"}}); err != nil || !slices.Contains(s.Agent, "--env-file") {
		t.Errorf("set: %q %v", s.Agent, err)
	}
}
