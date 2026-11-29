package rex

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/ChrisMakrutzki/pal/host"
	"github.com/ChrisMakrutzki/pal/host/internal/kit"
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
