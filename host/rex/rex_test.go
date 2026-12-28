package rex

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/ChrisMakrutzki/pal/host/internal/kit"
)

func TestSession(t *testing.T) {
	t.Setenv("PAL_REX_BLOCK", "")
	t.Setenv("REX_BLOCK", "b1")
	t.Setenv("REX_SESSION", "")
	if r := New().Terminals().(Terminals); r.Session != "b1" {
		t.Errorf("$REX_BLOCK: %#v", r)
	}
	t.Setenv("REX_SESSION", "env")
	if r := New().Terminals().(Terminals); r.Session != "env" {
		t.Errorf("$REX_SESSION: %#v", r)
	}
	if b := New().Beside(); b != (beside{"env"}) {
		t.Errorf("beside: %#v", b)
	}
	if r := New().TerminalsIn("s2"); r != (Terminals{Session: "s2"}) {
		t.Errorf("worktree's space: %#v", r)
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

// A block's status is what its foreground program reported to Rex; a record of a program that has exited is not.
func TestReported(t *testing.T) {
	_, restore := kit.Fake(func(cmd []string, _ string) (string, error) {
		return `{"records":[{"id":"build","state":"working","owner":{"pid":7,"name":"claude"}},` +
			`{"state":"blocked","effective_app":"claude-code","updated_at":"2026-12-26T00:00:00Z","owner":{"pid":7,"name":"claude"}}]}`, nil
	})
	defer restore()
	if a, st, since := reported("s1", "b1", 7, "claude"); a != "claude" || st != "blocked" || since.IsZero() {
		t.Errorf("claude: %q %q %v", a, st, since)
	}
	if _, st, _ := reported("s1", "b1", 8, "zsh"); st != "" {
		t.Errorf("another owner: %q", st)
	}
}

// A window label's session_id is the session's id, also when pal knows its session by a block.
func TestSessionID(t *testing.T) {
	_, restore := kit.Fake(func(cmd []string, _ string) (string, error) {
		if slices.Contains(cmd, "session.view") && slices.Contains(cmd, "block:b1") {
			return `{"session_id":"session:s1"}`, nil
		}
		return "", errors.New("unexpected " + strings.Join(cmd, " "))
	})
	defer restore()
	if id, err := sessionID("block:b1"); err != nil || id != "session:s1" {
		t.Errorf("block: %q %v", id, err)
	}
	if id, err := sessionID("session:s2"); err != nil || id != "session:s2" {
		t.Errorf("session: %q %v", id, err)
	}
}
