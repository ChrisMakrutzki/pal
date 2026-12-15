package core

import (
	"path/filepath"
	"testing"
)

func TestClaudeDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "/elsewhere/claude")
	if got := ClaudeDir(); got != "/elsewhere/claude" {
		t.Errorf("set: %s", got)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	if got, want := ClaudeDir(), filepath.Join(home, ".claude"); got != want {
		t.Errorf("empty: %s, want %s", got, want)
	}
}
