package pal

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ChrisMakrutzki/pal/core"
	"github.com/ChrisMakrutzki/pal/host"
	"github.com/ChrisMakrutzki/pal/host/sandbox"
)

func TestFilterAgents(t *testing.T) {
	l := AgentList{
		{ID: "1", Label: "Review PR", Dir: "/a/b"},
		{ID: "2", Label: "build", Dir: "/a/b/c"},
		{ID: "3", Label: "review docs", Dir: "/a/bc"},
		{ID: "4", Label: "no dir"},
		{ID: "5", Label: "REVIEW", Dir: "/x"},
	}
	ids := func(l AgentList) string {
		var s []string
		for _, a := range l {
			s = append(s, a.ID)
		}
		return strings.Join(s, " ")
	}
	for _, tc := range []struct{ dir, label, want string }{
		{"", "", "1 2 3 4 5"},
		{"/a/b", "", "1 2"},
		{"/a/b/", "", "1 2"},
		{"/a/b/c", "", "2"},
		{"/", "", "1 2 3 5"},
		{"", "review", "1 3 5"},
		{"/a/b", "Review", "1"},
		{"/nowhere", "", ""},
	} {
		if got := ids(filterAgents(l, tc.dir, tc.label)); got != tc.want {
			t.Errorf("filterAgents(%q, %q) = %q, want %q", tc.dir, tc.label, got, tc.want)
		}
	}
	if b, _ := json.Marshal(filterAgents(l, "/nowhere", "")); string(b) != "[]" {
		t.Errorf("no match: %s", b)
	}
}

// placesFake is an app whose places are ps.
type placesFake struct {
	host.None
	ps placeList
}

func (f *placesFake) Places() host.Places { return &f.ps }

type placeList []host.Place

func (l *placeList) Places() ([]host.Place, error) { return *l, nil }
func (l *placeList) Jump(string) error             { return nil }

// agent list reports claude_dir for an agent in a sandboxed space only, and a config that can't be read doesn't fail
// the list.
func TestAgentListClaudeDir(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	f := &placesFake{}
	boxed := repoCtx(t, f, withSandbox)
	git(t, boxed.Main, "commit", "-q", "--allow-empty", "-m", "base")
	wt := boxed.Main + ".feat"
	git(t, boxed.Main, "worktree", "add", "-q", "-b", "feat", wt)
	sub := filepath.Join(wt, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	plain := repoCtx(t, f, "")
	broken := repoCtx(t, f, "not = = toml\n")
	f.ps = placeList{
		{ID: "1", Agent: "claude", Dir: sub},
		{ID: "2", Agent: "claude", Dir: plain.Main},
		{ID: "3", Agent: "claude", Dir: t.TempDir()},
		{ID: "4", Agent: "claude"},
		{ID: "5", Agent: "claude", Dir: broken.Main},
		{ID: "6", Agent: "codex", Dir: wt},
	}
	res, err := agentList(boxed, &Step{vals: Values{Named: map[string]string{}}})
	if err != nil {
		t.Fatal(err)
	}
	want := sandbox.ClaudeDir(core.SandboxName(boxed.Main, wt))
	l := res.(AgentList)
	if len(l) != len(f.ps) {
		t.Fatalf("list %+v", l)
	}
	for i, a := range l {
		w := ""
		if a.ID == "1" || a.ID == "6" {
			w = want
		}
		if a.ID != f.ps[i].ID || a.ClaudeDir != w {
			t.Errorf("agent %s: claude dir %q, want %q", a.ID, a.ClaudeDir, w)
		}
		if b, _ := json.Marshal(a); strings.Contains(string(b), `"claude_dir"`) != (w != "") {
			t.Errorf("agent %s: JSON %s", a.ID, b)
		}
	}
}

// agent list reads each space's sandbox config once, however many folders of it the agents are in.
func TestAgentListReadsEachSpaceConfigOnce(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	f := &placesFake{}
	boxed := repoCtx(t, f, withSandbox)
	git(t, boxed.Main, "commit", "-q", "--allow-empty", "-m", "base")
	wt := boxed.Main + ".feat"
	git(t, boxed.Main, "worktree", "add", "-q", "-b", "feat", wt)
	broken := repoCtx(t, f, "not = = toml\n")
	sub, brokenSub := filepath.Join(wt, "sub"), filepath.Join(broken.Main, "sub")
	for _, d := range []string{sub, brokenSub} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	calls := map[string]int{}
	t.Cleanup(func() { claudeDirOf = sandbox.ClaudeDirOf })
	claudeDirOf = func(main, worktree string) (string, error) {
		calls[worktree]++
		return sandbox.ClaudeDirOf(main, worktree)
	}
	f.ps = placeList{
		{ID: "1", Agent: "claude", Dir: wt},
		{ID: "2", Agent: "claude", Dir: sub},
		{ID: "3", Agent: "codex", Dir: sub},
		{ID: "4", Agent: "claude", Dir: broken.Main},
		{ID: "5", Agent: "claude", Dir: brokenSub},
	}
	res, err := agentList(boxed, &Step{vals: Values{Named: map[string]string{}}})
	if err != nil {
		t.Fatal(err)
	}
	want := sandbox.ClaudeDir(core.SandboxName(boxed.Main, wt))
	l := res.(AgentList)
	if len(l) != len(f.ps) {
		t.Fatalf("list %+v", l)
	}
	for _, a := range l {
		w := ""
		if a.ID <= "3" {
			w = want
		}
		if a.ClaudeDir != w {
			t.Errorf("agent %s: claude dir %q, want %q", a.ID, a.ClaudeDir, w)
		}
	}
	if len(calls) != 2 {
		t.Errorf("config reads %v, want one for each of 2 spaces", calls)
	}
	for w, n := range calls {
		if n != 1 {
			t.Errorf("config of %s read %d times, want once", w, n)
		}
	}
}

// agent wait takes several ids as one value; agent list takes its filters.
func TestAgentArgsBind(t *testing.T) {
	bind := func(line string) *Step {
		t.Helper()
		c, rest, err := registry().Match(strings.Fields(line))
		if err != nil {
			t.Fatal(err)
		}
		v, err := c.Bind(rest, nil)
		if err != nil {
			t.Fatal(err)
		}
		_, s, _, err := prepare(c.Steps[0], v.Named)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	if s := bind("agent wait a1 a2 --timeout 5"); !reflect.DeepEqual(strings.Fields(s.Str("agent")), []string{"a1", "a2"}) || s.Str("timeout") != "5" {
		t.Errorf("wait a1 a2: %v", s.vals.Named)
	}
	if s := bind("agent wait a1"); s.Str("agent") != "a1" {
		t.Errorf("wait a1: %v", s.vals.Named)
	}
	if s := bind("agent list --dir x --label y"); s.Str("dir") != "x" || s.Str("label") != "y" {
		t.Errorf("list: %v", s.vals.Named)
	}
	if got := find(t, "agent wait").Usage(); got != "agent wait <agent…> [--timeout <timeout>] [--after-start] [--through-prompts]" {
		t.Errorf("usage: %s", got)
	}
}

// agent wait --through-prompts refuses several agents before polling any of them.
func TestAgentWaitThroughPromptsRefusesSeveralAgents(t *testing.T) {
	f := &appFake{agent: agentFake{statuses: []string{"working", "idle"}, sent: map[string]string{}}}
	c := ctx(t)
	c.Host = f
	res, err := agentWait(c, &Step{vals: Values{Named: map[string]string{"agent": "a1 a2", "through_prompts": "true", "timeout": "5"}}})
	if err == nil || err.Error() != "--through-prompts waits on one agent, not 2" || res != nil {
		t.Errorf("got %+v, %v", res, err)
	}
	if len(f.agent.statuses) != 2 {
		t.Errorf("polled the agents: statuses left %q", f.agent.statuses)
	}
}
