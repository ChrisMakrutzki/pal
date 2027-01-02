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
		role         string
		want         []string
		err          []string // what the error names
	}{
		{"claude", "sonnet", []string{"/a", "/b"}, "", []string{"--model", "sonnet", "--add-dir", "/a", "--add-dir", "/b"}, nil},
		{"codex", "sonnet", []string{"/a", "/b"}, "", []string{"--model", "sonnet", "--add-dir", "/a", "--add-dir", "/b"}, nil},
		{"pi", "x", nil, "", []string{"--model", "x"}, nil},
		{"pi", "", []string{"/a"}, "", nil, []string{"pi", "--allow-dir"}},
		{"claude", "", nil, "", nil, nil},
		{"codex", "", nil, "", nil, nil},
		{"pi", "", nil, "", nil, nil},
		{"aider", "x", nil, "", nil, []string{"aider"}},
		{"aider", "", []string{"/a"}, "", nil, []string{"aider"}},
		{"aider", "", nil, "", nil, nil},
		{"claude", "opus", []string{"/a"}, "/r/x.md", []string{"--model", "opus", "--add-dir", "/a", "--append-system-prompt-file", "/r/x.md"}, nil},
		{"claude", "", nil, "/r/x.md", []string{"--append-system-prompt-file", "/r/x.md"}, nil},
		{"codex", "", nil, "/r/x.md", nil, []string{"role needs claude for now", "codex"}},
		{"codex", "m", nil, "/r/x.md", nil, []string{"role needs claude for now", "codex"}},
		{"pi", "", nil, "/r/x.md", nil, []string{"role needs claude for now", "pi"}},
	} {
		got, err := AgentFlags(tc.agent, tc.model, tc.dirs, tc.role)
		if tc.err != nil {
			if err == nil {
				t.Errorf("AgentFlags(%s, %q, %q, %q) = %q, want an error", tc.agent, tc.model, tc.dirs, tc.role, got)
				continue
			}
			for _, w := range tc.err {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("AgentFlags(%s, %q, %q, %q): error %q does not name %s", tc.agent, tc.model, tc.dirs, tc.role, err, w)
				}
			}
			continue
		}
		if err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("AgentFlags(%s, %q, %q, %q) = %q, %v; want %q", tc.agent, tc.model, tc.dirs, tc.role, got, err, tc.want)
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

func TestTakesRole(t *testing.T) {
	for agent, want := range map[string]bool{"claude": true, "codex": false, "pi": false, "aider": false, "": false} {
		if got := TakesRole(agent); got != want {
			t.Errorf("TakesRole(%q) = %v, want %v", agent, got, want)
		}
	}
}
