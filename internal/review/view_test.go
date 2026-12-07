package review

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
)

func TestPasteOutsideTheEditorIsNoKeys(t *testing.T) {
	m := newModel(t, true)
	for _, text := range []string{"looks fine, thanks", "qq", "a"} {
		if _, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(text), Paste: true}); cmd != nil || m.result.Verdict != "" {
			t.Fatalf("pasting %q acted: %+v", text, m.result)
		}
	}
	keys(m, "n", "c")
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("why this?"), Paste: true})
	if m.edit == nil || string(m.edit.input) != "why this?" {
		t.Fatalf("a paste into the editor is its text: %+v", m.edit)
	}
	keys(m, "esc")
	// keys a program sends in one read are still keys
	if keys(m, "jq"); m.result.Verdict != Closed {
		t.Errorf("unbracketed keys: %+v", m.result)
	}
}

func ctrlC(m *model) tea.Cmd {
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	return cmd
}

func TestCtrlCKeepsComments(t *testing.T) {
	m := newModel(t, true)
	keys(m, "n", "c", "x")
	if cmd := ctrlC(m); cmd != nil || m.edit != nil || m.result.Verdict != "" {
		t.Fatalf("ctrl+c in the editor: closed %v, editor %v", cmd != nil, m.edit)
	}
	keys(m, "c", "y", "enter")
	if cmd := ctrlC(m); cmd != nil || m.status == "" {
		t.Fatal("ctrl+c closed at once with a comment unsent")
	}
	if cmd := ctrlC(m); cmd == nil || m.result.Verdict != Closed {
		t.Errorf("a second ctrl+c: %+v", m.result)
	}
	m = docModel(t, "# One\n\ntext")
	keys(m, "f")
	if cmd := ctrlC(m); cmd != nil || m.picker != nil {
		t.Errorf("ctrl+c in the picker closes the picker only")
	}
	if cmd := ctrlC(m); cmd == nil {
		t.Errorf("ctrl+c without comments closes")
	}
}

func docModel(t *testing.T, doc string) *model {
	t.Helper()
	rows, index := markdown(strings.Split(doc, "\n"), "p.md", 60)
	m := &model{src: fake{rows}, review: true, mark: -1}
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	m.Update(loadedMsg{snap: snapshot{key: "k"}, c: content{rows: rows, index: index}, width: m.textWidth()})
	return m
}

func TestPicker(t *testing.T) {
	m := docModel(t, "# One\n\ntext\n\n## Two\n\nmore\n\n## Three")
	keys(m, "f", "t", "w")
	if got := m.matches(); len(got) != 1 || m.c.index[got[0]].label != "  Two" {
		t.Fatalf("matches: %v", got)
	}
	keys(m, "enter")
	if r := m.rows[m.cursor]; m.picker != nil || r.lo != 5 {
		t.Errorf("after enter: picker %v, cursor on %+v", m.picker, r)
	}
	keys(m, "f", "zzz")
	if len(m.matches()) != 0 || !strings.Contains(m.View(), "nothing matches") {
		t.Error("no match shows nothing")
	}
	keys(m, "esc")
	if m.picker != nil {
		t.Error("esc keeps the picker")
	}
}

// counting is a source that counts how often it is laid out.
type counting struct {
	key     *string
	renders *int
	rows    []row
}

func (c counting) title() string  { return "counting" }
func (c counting) numbers() bool  { return true }
func (c counting) noun() string   { return "diff" }
func (c counting) read() snapshot { return snapshot{key: *c.key} }
func (c counting) render(snapshot, int) content {
	*c.renders++
	return content{rows: c.rows}
}

func TestTickLaysOutOnlyWhatChanged(t *testing.T) {
	f := parseDiff(sample)[0]
	key, renders := "a", 0
	m := &model{src: counting{&key, &renders, fileRows(&f, false)}, review: true, mark: -1}
	_, cmd := m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	m.Update(cmd())
	if renders != 1 || !m.loaded {
		t.Fatalf("first load: %d renders", renders)
	}
	_, cmd = m.Update(tickMsg{})
	msg := cmd()
	if _, ok := msg.(unchangedMsg); !ok || renders != 1 {
		t.Fatalf("a tick without a change: %T, %d renders", msg, renders)
	}
	if _, next := m.Update(msg); next == nil {
		t.Fatal("no next tick after the look")
	}
	key = "b"
	_, cmd = m.Update(tickMsg{})
	msg = cmd()
	if l, ok := msg.(loadedMsg); !ok || !l.tick || renders != 2 {
		t.Fatalf("a tick after a change: %T, %d renders", msg, renders)
	}
	if _, next := m.Update(msg); next == nil || m.snap.key != "b" {
		t.Fatal("no next tick after the load")
	}
	// a resize lays out what was read, without reading again
	key = "c"
	_, cmd = m.Update(tea.WindowSizeMsg{Width: 100, Height: 20})
	if l := cmd().(loadedMsg); l.snap.key != "b" || l.tick {
		t.Errorf("resize: %+v", l)
	}
}

func TestAbandonedViewerSaysSo(t *testing.T) {
	m := newModel(t, true)
	gone := false
	m.abandoned = func() bool { return gone }
	keys(m, "n", "c", "x", "enter")
	gone = true
	_, cmd := m.Update(tickMsg{})
	m.Update(cmd())
	if !m.orphaned || m.review || !strings.Contains(m.View(), "nobody waits") {
		t.Fatalf("orphaned %v, review %v", m.orphaned, m.review)
	}
	if keys(m, "c"); m.edit != nil {
		t.Error("an abandoned viewer takes comments")
	}
	if cmd := keys(m, "q"); cmd == nil {
		t.Error("q asks first though the comments go nowhere")
	}
}

const moved = `diff --git a/app.go b/app.go
index 1..2 100644
--- a/app.go
+++ b/app.go
@@ -1,4 +1,5 @@ func main
 package main
+// greet greets
-func greet(name string) string { return "hi " + name }
+func greet(name, title string) string { return "hi " + title + name }
 // end
`

func TestCommentFollowsItsCode(t *testing.T) {
	f := parseDiff(sample)[0]
	m := &model{src: fake{fileRows(&f, false)}, review: true, mark: -1}
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	m.Update(loadedMsg{snap: snapshot{key: "1"}, c: content{rows: fileRows(&f, false)}, width: m.textWidth()})
	keys(m, "n", "j", "c", "x", "enter") // on the added line 2
	if c := m.comments[0]; c.Line != 2 || !strings.Contains(c.Code, "title") {
		t.Fatalf("comment: %+v", c)
	}
	load := func(diff, key string) {
		f := parseDiff(diff)[0]
		m.Update(loadedMsg{snap: snapshot{key: key}, c: content{rows: fileRows(&f, false)}, width: m.textWidth()})
	}
	load(moved, "2")
	if c := m.comments[0]; c.Line != 3 {
		t.Errorf("after a line was added above: %+v", c)
	}
	for i, r := range m.rows {
		if r.kind == rowComment && r.part == 't' && !strings.Contains(m.rows[i-1].src, "title") {
			t.Errorf("the box hangs under %q", m.rows[i-1].src)
		}
	}
	load(strings.Replace(moved, "title + name", "name", 1), "3")
	note := -1
	for i, r := range m.rows {
		if r.kind == rowNote && strings.Contains(r.text, "no longer has") {
			note = i
		}
		if r.kind == rowComment && r.part == 't' && note < 0 {
			t.Errorf("a comment whose code is gone hangs under %q", m.rows[i-1].src)
		}
	}
	if note < 0 {
		t.Error("no section for the comment whose code is gone")
	}
	load(moved, "4")
	if c := m.comments[0]; c.Line != 3 || c.gone {
		t.Errorf("when its code is back: %+v", c)
	}
}

func TestPaint(t *testing.T) {
	old := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(old)
	bg, mark := lipgloss.Color("#0000ff"), lipgloss.Color("#ff0000")
	segs := []seg{{Text: "abc"}, {Text: "def"}}
	got, used := paint(segs, []span{{3, 5}}, 2, 3, bg, mark)
	want := sPlain.Background(bg).Render("c") + sPlain.Background(mark).Render("de")
	if got != want || used != 3 {
		t.Errorf("paint = %q (%d), want %q", got, used, want)
	}
	if got, used := paint([]seg{{Text: "世界x"}}, nil, 1, 3, nil, nil); got != "界" || used != 2 {
		t.Errorf("a wide rune cut by the offset: %q (%d)", got, used)
	}
	if got, used := paint(segs, nil, 10, 5, nil, nil); got != "" || used != 0 {
		t.Errorf("scrolled past the end: %q (%d)", got, used)
	}
}

func TestNothingToShowIsTheMascotWaiting(t *testing.T) {
	m := docModel(t, "")
	if len(m.rows) != 0 {
		t.Skipf("an empty doc has %d rows", len(m.rows))
	}
	v := ansi.Strip(m.View())
	lines := strings.Split(v, "\n")
	if len(lines) != 20 {
		t.Errorf("%d lines, want the pane's 20", len(lines))
	}
	face, said := -1, -1
	for i, l := range lines {
		if strings.Contains(l, "│ •_• │") {
			face = i
		}
		if strings.Contains(l, "nothing to show") {
			said = i
		}
	}
	if face < 3 || said <= face || said > 17 {
		t.Fatalf("face on line %d, text on line %d:\n%s", face, said, v)
	}
	if l := lines[face]; strings.Index(l, "│") < 30 {
		t.Errorf("the bot is not centred: %q", l)
	}

	small := docModel(t, "")
	small.Update(tea.WindowSizeMsg{Width: 40, Height: 5})
	if v := ansi.Strip(small.View()); strings.Contains(v, "•_•") || !strings.Contains(v, "nothing to show") {
		t.Errorf("a pane too small for the bot:\n%s", v)
	}
}

// A light theme's dark text green and a dark theme's neon green give the same wash hue.
func TestVivid(t *testing.T) {
	for in, want := range map[string]string{
		"#4dff88": "#4dff88", // Hot Neon Soft's green, already vivid
		"#ff4d6d": "#ff4d6d",
		"#057c38": "#4dff99", // Hot Neon Light's green
		"#d2164a": "#ff4d7e",
	} {
		if got := vivid(in); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}
