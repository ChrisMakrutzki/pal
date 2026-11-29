package review

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

const sample = `diff --git a/app.go b/app.go
index 1..2 100644
--- a/app.go
+++ b/app.go
@@ -1,4 +1,4 @@ func main
 package main
-func greet(name string) string { return "hi " + name }
+func greet(name, title string) string { return "hi " + title + name }
 // end
`

func text(segs []seg) string {
	var b strings.Builder
	for _, s := range segs {
		b.WriteString(s.Text)
	}
	return b.String()
}

func marked(line string, marks []span) []string {
	var out []string
	for _, m := range marks {
		out = append(out, line[m.lo:m.hi])
	}
	return out
}

func TestParseDiffNumbersLines(t *testing.T) {
	files := parseDiff(sample)
	if len(files) != 1 || files[0].Path != "app.go" || files[0].Add != 1 || files[0].Del != 1 {
		t.Fatalf("files = %+v", files)
	}
	l := files[0].Hunks[0].Lines
	if l[1].Kind != '-' || l[1].Old != 2 || l[2].Kind != '+' || l[2].New != 2 || l[3].Old != 3 || l[3].New != 3 {
		t.Fatalf("lines = %+v", l)
	}
}

func TestWordDiffMarksOnlyWhatChanged(t *testing.T) {
	a, b := `return "hi " + name`, `return "hi " + title + name`
	am, bm := wordDiff(a, b)
	if len(am) != 0 {
		t.Errorf("removed side marks %q, want none", marked(a, am))
	}
	if got := strings.Join(marked(b, bm), "|"); !strings.Contains(got, "title") || strings.Contains(got, "return") {
		t.Errorf("added side marks %q", got)
	}
	if am, bm := wordDiff("x := compute(a, b)", "// an entirely different line of text"); am != nil || bm != nil {
		t.Errorf("unrelated lines are marked: %v %v", am, bm)
	}
}

func TestMarkWordsPairsReplacedLines(t *testing.T) {
	f := parseDiff(sample)[0]
	markWords(&f)
	l := f.Hunks[0].Lines
	if len(l[2].Marks) == 0 {
		t.Fatalf("the added line has no marks")
	}
	if l[0].Marks != nil {
		t.Errorf("a context line is marked")
	}
}

func TestLayoutHangsBoxUnderTheLastLine(t *testing.T) {
	f := parseDiff(sample)[0]
	base := fileRows(&f, false)
	rows := layout(base, []Comment{{ID: "c1", Path: "app.go", Line: 2, Text: "why"}}, nil, 60, "diff")
	for i, r := range rows {
		if r.kind == rowLine && r.side == '+' {
			if rows[i+1].kind != rowComment {
				t.Fatalf("no box under the added line 2")
			}
			return
		}
	}
	t.Fatal("no added line")
}

func TestLayoutKeepsCommentsOnLinesThatAreGone(t *testing.T) {
	rows := layout(nil, []Comment{{ID: "c1", Path: "gone.go", Line: 9, Text: "x"}}, nil, 60, "diff")
	if len(rows) == 0 || rows[0].kind != rowNote || rows[1].kind != rowComment {
		t.Fatalf("rows = %+v", rows)
	}
}

func TestMarkdownKeepsSourceLines(t *testing.T) {
	doc := strings.Split(strings.TrimSpace(`
# Plan

A first paragraph
that goes on.

- one **bold** item
- [x] done

`+"```go\nfunc main() {}\n```"+`

| a | b |
|---|---|
| 1 | 2 |
`), "\n")
	rows, index := markdown(doc, "plan.md", 60)
	if len(index) != 1 || index[0].label != "Plan" || index[0].line != 1 {
		t.Fatalf("index = %+v", index)
	}
	want := map[string][2]int{
		"Plan": {1, 1}, "A first paragraph that goes on.": {3, 4}, "• one bold item": {6, 6}, "• ☑ done": {7, 7},
		" func main() {}": {10, 10}, "1 │ 2": {15, 15},
	}
	for _, r := range rows {
		if r.kind != rowLine {
			continue
		}
		got := strings.TrimRight(text(r.segs), " ")
		if w, ok := want[got]; ok {
			if r.lo != w[0] || r.hi != w[1] {
				t.Errorf("%q is lines %d-%d, want %d-%d", got, r.lo, r.hi, w[0], w[1])
			}
			delete(want, got)
		}
	}
	for missing := range want {
		t.Errorf("no row %q", missing)
	}
}

func TestMarkdownWrapsAParagraphAsOneBlock(t *testing.T) {
	rows, _ := markdown([]string{strings.Repeat("word ", 30)}, "p.md", 40)
	if len(rows) < 3 {
		t.Fatalf("%d rows, want it wrapped", len(rows))
	}
	for _, r := range rows {
		if r.lo != 1 || r.hi != 1 || segsWidth(r.segs) > 40 {
			t.Errorf("row %q: lines %d-%d, %d wide", text(r.segs), r.lo, r.hi, segsWidth(r.segs))
		}
	}
}

func TestInline(t *testing.T) {
	for in, want := range map[string]string{
		"a `code` b":            "a code b",
		"**bold** and *it*":     "bold and it",
		"snake_case_name stays": "snake_case_name stays",
		"[text](http://x) end":  "text end",
		"2 * 3 * 4":             "2 * 3 * 4",
		`\*not\*`:               "*not*",
	} {
		if got := plain(in); got != want {
			t.Errorf("inline(%q) = %q, want %q", in, got, want)
		}
	}
}

// fake is a source with fixed rows.
type fake struct{ rows []row }

func (f fake) title() string                { return "fake" }
func (f fake) numbers() bool                { return true }
func (f fake) noun() string                 { return "diff" }
func (f fake) read() snapshot               { return snapshot{key: "k"} }
func (f fake) render(snapshot, int) content { return content{rows: f.rows} }

func keys(m *model, ks ...string) tea.Cmd {
	var cmd tea.Cmd
	for _, k := range ks {
		msg := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
		switch k {
		case "enter":
			msg = tea.KeyMsg{Type: tea.KeyEnter}
		case "esc":
			msg = tea.KeyMsg{Type: tea.KeyEsc}
		}
		_, cmd = m.Update(msg)
	}
	return cmd
}

func newModel(t *testing.T, review bool) *model {
	t.Helper()
	f := parseDiff(sample)[0]
	m := &model{src: fake{fileRows(&f, false)}, review: review, mark: -1}
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	snap := m.src.read()
	m.Update(loadedMsg{snap: snap, c: m.src.render(snap, m.textWidth()), width: m.textWidth()})
	if len(m.rows) == 0 {
		t.Fatal("nothing loaded")
	}
	return m
}

func TestCommentThenSendGivesChanges(t *testing.T) {
	m := newModel(t, true)
	keys(m, "n", "n") // the removed line, then no further change: stays
	keys(m, "c", "w", "h", "y", "enter")
	if len(m.comments) != 1 {
		t.Fatalf("comments = %+v", m.comments)
	}
	c := m.comments[0]
	if c.Path != "app.go" || c.Side != "-" || c.Line != 2 || c.Text != "why" || !strings.Contains(c.Code, "greet") {
		t.Errorf("comment = %+v", c)
	}
	if cmd := keys(m, "s"); cmd == nil || m.result.Verdict != Changes || len(m.result.Comments) != 1 {
		t.Errorf("result = %+v", m.result)
	}
	if got := m.result.Text(); !strings.Contains(got, "[c1] app.go:2 (removed): why") {
		t.Errorf("text = %q", got)
	}
}

func TestRangeCommentCountsNewLines(t *testing.T) {
	m := newModel(t, true)
	keys(m, "n", "v", "j", "j", "c", "x", "enter") // removed 2, added 2, context 3
	if c := m.comments[0]; c.Side != "" || c.Line != 2 || c.End != 3 {
		t.Errorf("comment = %+v", c)
	}
}

func TestQuitAsksBeforeDroppingComments(t *testing.T) {
	m := newModel(t, true)
	keys(m, "n", "c", "x", "enter")
	if cmd := keys(m, "q"); cmd != nil || m.status == "" {
		t.Fatalf("q closed at once")
	}
	if keys(m, "q"); m.result.Verdict != Closed || len(m.result.Comments) != 0 {
		t.Errorf("result = %+v", m.result)
	}
}

func TestReadOnlyTakesNoComments(t *testing.T) {
	m := newModel(t, false)
	keys(m, "n", "c", "a", "s")
	if m.edit != nil || m.result.Verdict != "" {
		t.Errorf("a viewer without review took a comment or a verdict")
	}
}

func TestViewFitsTheScreen(t *testing.T) {
	m := newModel(t, true)
	lines := strings.Split(m.View(), "\n")
	if len(lines) != 20 {
		t.Errorf("%d lines, want 20", len(lines))
	}
}

func TestCursorStaysWithTheComment(t *testing.T) {
	m := newModel(t, true)
	keys(m, "n", "c", "x", "enter")
	if r := m.rows[m.cursor]; r.kind != rowComment || r.comment != "c1" {
		t.Fatalf("after saving, the cursor is on %+v", r)
	}
	keys(m, "e", "y", "esc") // an edit given up leaves the comment
	if r := m.rows[m.cursor]; r.kind != rowComment || m.comments[0].Text != "x" {
		t.Errorf("after esc: row %+v, comments %+v", r, m.comments)
	}
	keys(m, "d")
	if r := m.rows[m.cursor]; r.kind != rowLine || r.side != '-' || len(m.comments) != 0 {
		t.Errorf("after deleting, the cursor is on %+v", r)
	}
}
