package host

import (
	"errors"
	"slices"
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
