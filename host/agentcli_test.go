package host

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestInstalledAgents(t *testing.T) {
	defer func(f func(string) (string, error)) { lookPath = f }(lookPath)
	lookPath = func(p string) (string, error) {
		if p == "codex" || p == "pi" {
			return "/usr/local/bin/" + p, nil
		}
		return "", errors.New("not found")
	}
	if got := InstalledAgents(); !slices.Equal(got, []string{"codex", "pi"}) {
		t.Errorf("InstalledAgents() = %v, want [codex pi]", got)
	}
}

func TestAgentOf(t *testing.T) {
	for _, tc := range []struct{ name, args, want string }{
		{"claude", "claude --resume", "claude"},
		{"codex", "codex", "codex"},
		{"node", "node /opt/homebrew/bin/pi", "pi"},
		{"node", "/usr/local/bin/pi --model x", "pi"},
		{"node", "node server.js", ""},
		{"zsh", "-zsh", ""},
	} {
		if got := AgentOf(tc.name, tc.args); got != tc.want {
			t.Errorf("AgentOf(%q, %q) = %q, want %q", tc.name, tc.args, got, tc.want)
		}
	}
}

func TestAgentFlags(t *testing.T) {
	for _, tc := range []struct {
		agent, model string
		dirs         []string
		want         []string
		err          []string // what the error names
	}{
		{"claude", "sonnet", []string{"/a", "/b"}, []string{"--model", "sonnet", "--add-dir", "/a", "--add-dir", "/b"}, nil},
		{"codex", "sonnet", []string{"/a", "/b"}, []string{"--model", "sonnet", "--add-dir", "/a", "--add-dir", "/b"}, nil},
		{"pi", "x", nil, []string{"--model", "x"}, nil},
		{"pi", "", []string{"/a"}, nil, []string{"pi", "--allow-dir"}},
		{"claude", "", nil, nil, nil},
		{"codex", "", nil, nil, nil},
		{"pi", "", nil, nil, nil},
		{"aider", "x", nil, nil, []string{"aider"}},
		{"aider", "", []string{"/a"}, nil, []string{"aider"}},
		{"aider", "", nil, nil, nil},
	} {
		got, err := AgentFlags(tc.agent, tc.model, tc.dirs)
		if tc.err != nil {
			if err == nil {
				t.Errorf("AgentFlags(%s, %q, %q) = %q, want an error", tc.agent, tc.model, tc.dirs, got)
				continue
			}
			for _, w := range tc.err {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("AgentFlags(%s, %q, %q): error %q does not name %s", tc.agent, tc.model, tc.dirs, err, w)
				}
			}
			continue
		}
		if err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("AgentFlags(%s, %q, %q) = %q, %v; want %q", tc.agent, tc.model, tc.dirs, got, err, tc.want)
		}
	}
	for _, a := range KnownAgents {
		if _, ok := agentOptions[a]; !ok {
			t.Errorf("agentOptions lacks %s", a)
		}
	}
	if len(agentOptions) != len(KnownAgents) {
		t.Errorf("agentOptions has agents KnownAgents lacks")
	}
}
