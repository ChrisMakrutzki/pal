package rex

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ChrisMakrutzki/pal/host"
	"github.com/ChrisMakrutzki/pal/host/internal/kit"
	"github.com/ChrisMakrutzki/pal/host/sandbox"
)

func TestSession(t *testing.T) {
	t.Setenv("REX_SESSION", "env")
	if r, ok := host.TerminalsFor(New(host.Options{Session: "s1"}), false).(Terminals); !ok || r.Session != "s1" {
		t.Errorf("--session: %#v", r)
	}
	if r := host.TerminalsFor(New(host.Options{}), false).(Terminals); r.Session != "env" {
		t.Errorf("$REX_SESSION: %#v", r)
	}
	if b, _ := host.BesideFor(New(host.Options{Session: "s1"})); b != (beside{"s1"}) {
		t.Errorf("beside: %#v", b)
	}
	if r := New(host.Options{}).(*Host).TerminalsIn("s2"); r != (Terminals{Session: "s2"}) {
		t.Errorf("worktree's space: %#v", r)
	}
	if r := New(host.Options{Session: "s1"}).(*Host).TerminalsIn("s2"); r != (Terminals{Session: "s1"}) {
		t.Errorf("--session over the worktree's space: %#v", r)
	}
}

func TestUnnamedWindow(t *testing.T) {
	for label, want := range map[string]bool{"Window a459af8f": true, "run: Staging": false, "1": false} {
		if unnamedWindow(label) != want {
			t.Errorf("%q: want %v", label, want)
		}
	}
}

// From the popup, the viewer splits the block the popup was opened over, its words passed as they are.
func TestBesideSplitsTheBlockUnderThePopup(t *testing.T) {
	t.Setenv("REX_BLOCK", "popup")
	t.Setenv("PAL_REX_BLOCK", "b1")
	var got [][]string
	_, restore := kit.Fake(func(cmd []string, _ string) (string, error) {
		got = append(got, cmd)
		return "", nil
	})
	defer restore()
	argv := []string{"/bin/pal", "-C", "/my dir", "doc", "show", "/my dir/it's.md", "--here"}
	if err := (beside{"s1"}).Beside("doc: it's.md", "/w", argv); err != nil {
		t.Fatal(err)
	}
	want := append([]string{"rex", "split", "--split=right", "--label", "doc: it's.md", "-c", "/w", "-s", "s1", "-b", "b1", "--"}, argv...)
	if len(got) != 1 || !slices.Equal(got[0], want) {
		t.Errorf("ran %q", got)
	}
}

func TestBesideFallsBackToTheFocusedBlock(t *testing.T) {
	t.Setenv("PAL_REX_BLOCK", "")
	t.Setenv("REX_BLOCK", "gone")
	calls, restore := kit.Fake(func(cmd []string, _ string) (string, error) {
		if slices.Contains(cmd, "-b") {
			return "", errors.New("no block gone")
		}
		return "", nil
	})
	defer restore()
	if err := (beside{}).Beside("diff", "/w", []string{"pal"}); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 2 || (*calls)[1] != "rex split --split=right --label diff -c /w -- pal" {
		t.Errorf("ran %q", *calls)
	}
}

func TestRunInTabStartsTheCommandAsTheWindowsProgram(t *testing.T) {
	calls, restore := kit.Fake(func(cmd []string, stdin string) (string, error) {
		switch {
		case slices.Contains(cmd, "session.view"):
			return `{"windows":[{"window_id":"w1","label":"shell"}]}`, nil
		case slices.Contains(cmd, "session.new_window"):
			return `{"block_ids":["b9"]}`, nil
		}
		return "", nil
	})
	defer restore()
	if err := (Terminals{Session: "s1"}).RunInTab("run: web", "/w", "npm start", true); err != nil {
		t.Fatal(err)
	}
	last := (*calls)[len(*calls)-1]
	if !strings.HasPrefix(last, "rex api call -s s1 session.new_window - <<< ") || !strings.Contains(last, `"focus":false`) ||
		!strings.Contains(last, `"window_label":"run: web"`) || !strings.Contains(last, `(npm start); s=$?`) ||
		!strings.Contains(last, `"cwd":"/w"`) {
		t.Errorf("ran %q", *calls)
	}
}

func TestRunInTabIDTypesIntoANewWindowAndReturnsItsBlock(t *testing.T) {
	calls, restore := kit.Fake(func(cmd []string, stdin string) (string, error) {
		switch {
		case slices.Contains(cmd, "session.view"):
			return `{"windows":[{"window_id":"w1","label":"shell"}]}`, nil
		case slices.Contains(cmd, "session.new_window"):
			return `{"block_ids":["b9"]}`, nil
		}
		return "", nil
	})
	defer restore()
	id, err := (Terminals{Session: "s1"}).RunInTabID("claude", "/w", "claude 'hi'")
	if err != nil {
		t.Fatal(err)
	}
	c := *calls
	if id != "b9" || len(c) != 3 || !strings.Contains(c[1], "session.new_window") ||
		!strings.Contains(c[2], `"block_id":"b9"`) || !strings.Contains(c[2], `"data":"claude 'hi'\n"`) {
		t.Errorf("id %q, ran %q", id, c)
	}
}

func TestRunInTabIDTypesIntoTheWindowOfThatLabel(t *testing.T) {
	calls, restore := kit.Fake(func(cmd []string, stdin string) (string, error) {
		if slices.Contains(cmd, "session.view") {
			return `{"windows":[{"window_id":"w1","label":"shell"},{"window_id":"w2","label":"claude","focused_block_id":"b3"}]}`, nil
		}
		return "", nil
	})
	defer restore()
	id, err := (Terminals{Session: "s1"}).RunInTabID("claude", "/w", "claude")
	if err != nil {
		t.Fatal(err)
	}
	c := *calls
	if id != "b3" || len(c) != 2 || strings.Contains(strings.Join(c, " "), "session.new_window") ||
		!strings.Contains(c[1], `"block_id":"b3"`) || !strings.Contains(c[1], `"data":"claude\n"`) {
		t.Errorf("id %q, ran %q", id, c)
	}
}

func TestTabTerminal(t *testing.T) {
	_, restore := kit.Fake(func(cmd []string, _ string) (string, error) {
		if slices.Contains(cmd, "session.view") {
			return `{"windows":[{"window_id":"w1","label":"shell","focused_block_id":"b1"},` +
				`{"window_id":"w2","label":"claude","layers":[{"kind":"tiled","blocks":[{"block_id":"b2"}]}]}]}`, nil
		}
		return "", nil
	})
	defer restore()
	a := Terminals{Session: "s1"}
	if id, err := a.TabTerminal("claude"); err != nil || id != "b2" {
		t.Errorf("claude: %q %v", id, err)
	}
	if id, err := a.TabTerminal("codex"); err != nil || id != "" {
		t.Errorf("none: %q %v", id, err)
	}
}

// Rex can tell only claude's status; another agent's is host.ErrNoStatus, not an agent missing.
func TestStatusOfAnotherAgent(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // no claude session records
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	fg := `{"foreground":{"pid":4242,"name":"codex"}}`
	_, restore := kit.Fake(func(cmd []string, _ string) (string, error) {
		if slices.Contains(cmd, "block.method") {
			return fg, nil
		}
		return "", nil
	})
	defer restore()
	if _, err := (places{}).Status("s1 w1 b1"); !errors.Is(err, host.ErrNoStatus) || !strings.Contains(err.Error(), "codex runs in s1 w1 b1") {
		t.Errorf("codex: %v", err)
	}
	fg = `{"foreground":{"pid":4243,"name":"zsh"}}`
	if _, err := (places{}).Status("s1 w1 b1"); err == nil || errors.Is(err, host.ErrNoStatus) {
		t.Errorf("shell: %v", err)
	}
}

func TestStatusOfAStartingClaude(t *testing.T) {
	home := t.TempDir() // no session record yet
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	_, restore := kit.Fake(func(cmd []string, _ string) (string, error) {
		if slices.Contains(cmd, "block.method") {
			return `{"foreground":{"pid":4244,"name":"claude"}}`, nil
		}
		return "", nil
	})
	defer restore()
	if _, err := (places{}).Status("s1 w1 b1"); err == nil || errors.Is(err, host.ErrNoStatus) || !strings.Contains(err.Error(), "claude in s1 w1 b1 is starting") {
		t.Errorf("starting: %v", err)
	}
	dir := filepath.Join(home, ".claude", "sessions")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "4244.json"), []byte(`{"status":"idle"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if st, err := (places{}).Status("s1 w1 b1"); err != nil || st != "idle" {
		t.Errorf("up: %q %v", st, err)
	}
}

// A claude behind container exec in a sandbox: its status is in the sandbox's Claude config dir, from the record
// that started with the terminal's process.
func TestStatusOfASandboxedClaude(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("PAL_REX_BLOCK", "")
	t.Setenv("REX_BLOCK", "")
	sessions := filepath.Join(sandbox.ClaudeDir("pal-r-s"), "sessions")
	if err := os.MkdirAll(sessions, 0o700); err != nil {
		t.Fatal(err)
	}
	start := time.Now().Add(-time.Minute)
	command := "container exec -i -t -e TERM=xterm-256color --workdir /w pal-r-s claude"
	defer sandbox.FakeProcess(func(pid int) (string, time.Time, error) {
		if pid != 4245 {
			return "", time.Time{}, errors.New("no such process")
		}
		return command, start, nil
	})()
	calls, restore := kit.Fake(func(cmd []string, _ string) (string, error) {
		switch {
		case slices.Contains(cmd, "block.method"):
			return `{"cwd":"/w","foreground":{"pid":4245,"name":"container","cwd":"/w"}}`, nil
		case slices.Contains(cmd, "session.list"):
			return `{"sessions":[{"session_id":"s1","label":"space"}]}`, nil
		case slices.Contains(cmd, "session.view"):
			return `{"windows":[{"window_id":"w1","label":"claude","layers":[{"kind":"tiled","blocks":[` +
				`{"block_id":"b1","creator_name":"com.superlogical.terminal"}]}]}]}`, nil
		}
		return "", nil
	})
	defer restore()

	if _, err := (places{}).Status("s1 w1 b1"); err == nil || errors.Is(err, host.ErrNoStatus) || !strings.Contains(err.Error(), "claude in s1 w1 b1 is starting") {
		t.Errorf("no record: %v", err)
	}
	record := func(status string) {
		b := fmt.Sprintf(`{"pid":12,"sessionId":"x","status":%q,"startedAt":%d}`, status, start.Add(3*time.Second).UnixMilli())
		if err := os.WriteFile(filepath.Join(sessions, "12.json"), []byte(b), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	record("busy")
	if st, err := (places{}).Status("s1 w1 b1"); err != nil || st != "working" {
		t.Errorf("busy: %q %v", st, err)
	}
	ps, err := (places{}).Places()
	if err != nil || len(ps) != 1 || ps[0].Agent != "claude" || ps[0].Status != "working" || ps[0].Dir != "/w" {
		t.Errorf("Places: %+v %v", ps, err)
	}
	record("idle")
	if st, err := (places{}).Status("s1 w1 b1"); err != nil || st != "idle" {
		t.Errorf("idle: %q %v", st, err)
	}

	command = "container exec -i -t -e TERM=xterm-256color --workdir /w pal-r-s codex"
	if _, err := (places{}).Status("s1 w1 b1"); !errors.Is(err, host.ErrNoStatus) {
		t.Errorf("codex: %v", err)
	}
	if ps, err := (places{}).Places(); err != nil || len(ps) != 1 || ps[0].Agent != "codex" || ps[0].Status != "" {
		t.Errorf("Places, codex: %+v %v", ps, err)
	}
	for _, c := range *calls {
		if strings.HasPrefix(c, "container") {
			t.Errorf("container call: %s", c)
		}
	}
}
