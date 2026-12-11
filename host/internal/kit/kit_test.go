package kit

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestShellQuote(t *testing.T) {
	for in, want := range map[string]string{
		"claude":    "claude",
		"--model=x": "--model=x",
		"a b":       "'a b'",
		"it's":      `'it'\''s'`,
		"":          "''",
	} {
		if got := ShellQuote(in); got != want {
			t.Errorf("ShellQuote(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestClaudeStatus(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".claude", "sessions")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for pid, tc := range map[int]struct{ recorded, want string }{
		1: {"busy", "working"},
		2: {"waiting", "blocked"},
		3: {"idle", "idle"},
	} {
		b := []byte(`{"status":"` + tc.recorded + `","statusUpdatedAt":1700000000000}`)
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%d.json", pid)), b, 0o644); err != nil {
			t.Fatal(err)
		}
		if got, _ := ClaudeStatus(pid); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.recorded, got, tc.want)
		}
	}
	if got, _ := ClaudeStatus(4); got != "" {
		t.Errorf("no record: %q", got)
	}
}
