package kit

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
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
	t.Setenv("CLAUDE_CONFIG_DIR", "")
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

func TestClaudeStatusInClaudeConfigDir(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cfg := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", cfg)
	if err := os.MkdirAll(filepath.Join(cfg, "sessions"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg, "sessions", "7.json"), []byte(`{"status":"busy"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, _ := ClaudeStatus(7); got != "working" {
		t.Errorf("from $CLAUDE_CONFIG_DIR: %q, want working", got)
	}
}

func TestRecordStatus(t *testing.T) {
	dir := t.TempDir()
	for recorded, want := range map[string]string{"busy": "working", "waiting": "blocked", "idle": "idle"} {
		path := filepath.Join(dir, recorded+".json")
		b := []byte(`{"status":"` + recorded + `","statusUpdatedAt":1700000000000}`)
		if err := os.WriteFile(path, b, 0o644); err != nil {
			t.Fatal(err)
		}
		got, since := RecordStatus(path)
		if got != want || !since.Equal(time.UnixMilli(1700000000000)) {
			t.Errorf("%s: %q since %v, want %q", recorded, got, since, want)
		}
	}
	if got, _ := RecordStatus(filepath.Join(dir, "none.json")); got != "" {
		t.Errorf("unreadable: %q", got)
	}
}
