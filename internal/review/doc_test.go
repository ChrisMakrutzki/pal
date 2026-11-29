package review

import (
	"strings"
	"testing"
)

// lineTexts is the text of each line row of a document, with the source lines it stands for.
func lineTexts(rows []row) map[string][2]int {
	out := map[string][2]int{}
	for _, r := range rows {
		if r.kind == rowLine {
			out[strings.TrimRight(text(r.segs), " ")] = [2]int{r.lo, r.hi}
		}
	}
	return out
}

func TestMarkdownFenceInAListItem(t *testing.T) {
	doc := strings.Split("1. Build it:\n\n    ```sh\n    make build\n    ```\n\n2. Ship it.", "\n")
	rows, _ := markdown(doc, "p.md", 60)
	got := lineTexts(rows)
	if lines, ok := got[" make build"]; !ok || lines != [2]int{4, 4} {
		t.Errorf("the code line: %v in %v", lines, got)
	}
	for text := range got {
		if strings.Contains(text, "```") || strings.Contains(text, "sh make") {
			t.Errorf("fence shown as text: %q", text)
		}
	}
}

func TestMarkdownHeadings(t *testing.T) {
	doc := strings.Split("# C#\n\nTitle\n=====\n\nPart two\nof it\n---\n\ntext\n\n## Closed ##", "\n")
	rows, index := markdown(doc, "p.md", 60)
	var labels []string
	for _, e := range index {
		labels = append(labels, e.label)
	}
	if got := strings.Join(labels, "|"); got != "C#|Title|  Part two of it|  Closed" {
		t.Errorf("index: %q", got)
	}
	got := lineTexts(rows)
	if got["Title"] != [2]int{3, 4} || got["Part two of it"] != [2]int{6, 8} {
		t.Errorf("setext headings' lines: %v", got)
	}
	for text := range got {
		if strings.Contains(text, "===") || strings.HasPrefix(text, "───") {
			t.Errorf("an underline shown as text: %q", text)
		}
	}
}

func TestTable(t *testing.T) {
	out := table([]string{"| name | n |", "|---|--:|", "| alpha | 1 |", "| b \\| c | `x|y` |"})
	var lines []string
	for _, r := range out {
		lines = append(lines, text(r))
	}
	want := []string{"name  │ n  ", "──────┼────", "alpha │ 1  ", "b | c │ x|y"}
	for i := range want {
		if strings.TrimRight(lines[i], " ") != strings.TrimRight(want[i], " ") {
			t.Errorf("row %d: %q, want %q", i, lines[i], want[i])
		}
	}
}

func TestMarkdownTableWithoutOuterBars(t *testing.T) {
	doc := strings.Split("a | b\n--|--\n1 | 2\n\nnot | a table\n\nTitle\n---", "\n")
	rows, index := markdown(doc, "p.md", 60)
	got := lineTexts(rows)
	if got["1 │ 2"] != [2]int{3, 3} || got["a │ b"] != [2]int{1, 1} {
		t.Errorf("table rows: %v", got)
	}
	if _, ok := got["not | a table"]; !ok {
		t.Errorf("a line with a bar but no separator is a paragraph: %v", got)
	}
	if len(index) != 1 || index[0].label != "  Title" {
		t.Errorf("a heading's underline is no table separator: %+v", index)
	}
}

func TestDocExpandsTabsAndShowsControls(t *testing.T) {
	d := docSource{name: "p.md"}
	c := d.render(snapshot{key: "k", data: "a\tb\x1b[2J\r\n\n\tindented\r\n"}, 60)
	got := lineTexts(c.rows)
	if _, ok := got["a   b␛[2J"]; !ok {
		t.Errorf("rows: %v", got)
	}
	for text := range got {
		if strings.ContainsAny(text, "\t\x1b\r") {
			t.Errorf("raw control character in %q", text)
		}
	}
}

func TestInlineAfterNonASCII(t *testing.T) {
	for in, want := range map[string]string{
		"é_a_":          "é_a_",
		"naïve_x_y":     "naïve_x_y",
		"— _it_ —":      "— it —",
		"**b** and _i_": "b and i",
	} {
		if got := plain(in); got != want {
			t.Errorf("inline(%q) = %q, want %q", in, got, want)
		}
	}
	if segs := inline("é_a_", sPlain); len(segs) != 1 || segs[0].Style.GetItalic() {
		t.Errorf("é_a_ has italics: %+v", segs)
	}
}
