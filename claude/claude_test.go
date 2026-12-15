package claude

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ChrisMakrutzki/pal/core"
)

// terminals is one terminal (t1) whose foreground is pid 77, recording the lines typed into it.
type terminals struct{ typed []string }

func (*terminals) Name() string { return "Test" }

func (*terminals) Foregrounds() ([]Foreground, error) {
	return []Foreground{{Terminal: "t1", PID: 77}}, nil
}

func (a *terminals) TypeLine(t, line string) error {
	a.typed = append(a.typed, t+": "+line)
	return nil
}

// A session id is typed into the terminal and globbed: Find lists only ids of ASCII letters, digits and '-'.
func TestFindRejectsUnsafeSessionIDs(t *testing.T) {
	setup := func(t *testing.T, id string) {
		t.Setenv("HOME", t.TempDir())
		dir := t.TempDir()
		t.Setenv("CLAUDE_CONFIG_DIR", dir)
		b, err := json.Marshal(map[string]any{"pid": 77, "sessionId": id, "status": "idle", "version": "1.0.0"})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(dir, "sessions"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "sessions", "77.json"), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	rejected := []string{"a\x03b", "a\x15b", "a\rclaude", "a\nb", "a\x1bb", "a\x7fb", "a\x00b", "a b", "a'b", "a\"b",
		"a;b", "a$b", "*", "a?b", "a[b", "../x", "../../x", "a/b", "a\\b", "a.b", "a\u009bb", "aéb", ""}
	accepted := []string{"0b9c4d5e-1f2a-4b3c-8d7e-6f5a4b3c2d1e", "0B9C4D5E-1F2A-4B3C-8D7E-6F5A4B3C2D1E", "sid"}
	for _, id := range rejected {
		t.Run(fmt.Sprintf("%q", id), func(t *testing.T) {
			setup(t, id)
			if ins, err := Find(&terminals{}); err != nil || len(ins) != 0 {
				t.Errorf("Find: %+v %v", ins, err)
			}
		})
	}
	for _, id := range accepted {
		t.Run(fmt.Sprintf("%q", id), func(t *testing.T) {
			setup(t, id)
			if ins, err := Find(&terminals{}); err != nil || len(ins) != 1 || ins[0].SessionID != id {
				t.Errorf("Find: %+v %v", ins, err)
			}
		})
	}
}

// The restart line quotes claude's arguments, so the session id is one literal word, and leaves claude itself bare,
// so the user's alias for it still applies.
func TestRestartLineQuoted(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	if err := os.MkdirAll(filepath.Join(dir, "projects", "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"sid", "a b;$(x)'c"} {
		if err := os.WriteFile(filepath.Join(dir, "projects", "x", id+".jsonl"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if line := restartLine(Instance{PID: 1, SessionID: "sid"}); line != "claude '--resume' 'sid'" {
		t.Errorf("sid: %q", line)
	}
	id := "a b;$(x)'c"
	line := restartLine(Instance{PID: 1, SessionID: id})
	if want := "claude " + core.ShellJoin([]string{"--resume", id}); line != want {
		t.Errorf("%s:\n got %q\nwant %q", id, line, want)
	}
	if args := strings.TrimPrefix(line, "claude "); args == "--resume "+id {
		t.Errorf("arguments unquoted: %q", args)
	}
	if line := restartLine(Instance{PID: 1, SessionID: "none"}); line != "claude" {
		t.Errorf("no transcript: %q", line)
	}
}
