package pal

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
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
