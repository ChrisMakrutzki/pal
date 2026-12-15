package kit

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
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

// The host's record is read plainly: claude on the host writes it, so a symlinked one is followed.
func TestClaudeStatusFollowsLink(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cfg := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", cfg)
	if err := os.MkdirAll(filepath.Join(cfg, "sessions"), 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "rec.json")
	if err := os.WriteFile(target, []byte(`{"status":"busy"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(cfg, "sessions", "8.json")); err != nil {
		t.Fatal(err)
	}
	if got, _ := ClaudeStatus(8); got != "working" {
		t.Errorf("through a link: %q, want working", got)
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

// A record is read only as a small regular file: no symlink, FIFO or device, nothing over 64 KiB.
func TestReadRecord(t *testing.T) {
	dir := t.TempDir()
	ok := filepath.Join(dir, "ok.json")
	if err := os.WriteFile(ok, []byte(`{"status":"idle"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if b, err := ReadRecord(ok); err != nil || string(b) != `{"status":"idle"}` {
		t.Errorf("regular: %q %v", b, err)
	}
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(ok, link); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(dir, "fifo.json")
	if err := syscall.Mkfifo(fifo, 0o644); err != nil {
		t.Fatal(err)
	}
	big := filepath.Join(dir, "big.json")
	if err := os.WriteFile(big, make([]byte, maxRecord+1), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{link, fifo, big, "/dev/zero"} {
		if _, err := ReadRecord(p); err == nil {
			t.Errorf("%s: read", p)
		}
	}
	if st, _ := RecordStatus(link); st != "" {
		t.Errorf("status through a link: %q", st)
	}
}
