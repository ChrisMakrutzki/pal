package mascot

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

var moods = map[string]Mood{"idle": Idle, "happy": Happy, "waiting": Waiting}

// sameWidth fails unless every line of s has the display width of the first, escape codes aside.
func sameWidth(t *testing.T, what, s string) {
	t.Helper()
	lines := strings.Split(s, "\n")
	if len(lines) != 3 {
		t.Fatalf("%s: %d lines, want 3:\n%s", what, len(lines), s)
	}
	w := ansi.StringWidth(lines[0])
	for i, l := range lines {
		if got := ansi.StringWidth(l); got != w {
			t.Errorf("%s: line %d is %d wide, line 0 is %d:\n%s", what, i, got, w, ansi.Strip(s))
		}
	}
}

func TestBodyLinesHaveOneWidth(t *testing.T) {
	for name, m := range moods {
		sameWidth(t, name, Body(m))
		if w := ansi.StringWidth(strings.Split(Body(m), "\n")[0]); w != 7 {
			t.Errorf("%s: body is %d wide, want 7", name, w)
		}
	}
}

func TestSayLinesHaveOneWidth(t *testing.T) {
	texts := map[string]string{
		"short": "ok",
		"long":  "installed ~/.claude/skills/pal: SKILL.md, BRIEF.md, CLOSE.md, COMMANDS.md, SHOW.md; removed OLD.md",
		"wide":  "インストール完了 ✓ 技能",
		"empty": "",
	}
	for name, m := range moods {
		for kind, text := range texts {
			s := Say(m, text)
			sameWidth(t, name+"/"+kind, s)
			if want := ansi.StringWidth(text) + 12; ansi.StringWidth(strings.Split(s, "\n")[1]) != want {
				t.Errorf("%s/%s: %d wide, want %d", name, kind, ansi.StringWidth(strings.Split(s, "\n")[1]), want)
			}
			if !strings.Contains(ansi.Strip(s), text) {
				t.Errorf("%s/%s: the text is missing:\n%s", name, kind, ansi.Strip(s))
			}
		}
	}
}

func TestSayJoinsTheBotToItsMessage(t *testing.T) {
	want := "╭─────╮ ╭────╮\n│ ^ᴗ^ ├─┤ ok │\n╰─┬─┬─╯ ╰────╯"
	if got := ansi.Strip(Say(Happy, "ok")); got != want {
		t.Errorf("Say(Happy, \"ok\") =\n%s\nwant\n%s", got, want)
	}
}

func TestFaces(t *testing.T) {
	for m, face := range map[Mood]string{Idle: "│ •ᴗ• │", Happy: "│ ^ᴗ^ │", Waiting: "│ •_• │"} {
		if got := strings.Split(ansi.Strip(Body(m)), "\n")[1]; got != face {
			t.Errorf("mood %d: %q, want %q", m, got, face)
		}
	}
}
