package review

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/mattn/go-runewidth"
)

// What both viewers are made of: rows. A source (a diff, a document) gives the rows of its content; the comments'
// boxes are laid between them.

// seg is a run of text in one style.
type seg struct {
	Text  string
	Style lipgloss.Style
}

// span is the display columns [lo, hi) of a line.
type span struct{ lo, hi int }

type rowKind int

const (
	rowGap rowKind = iota
	rowFile
	rowNote
	rowHunk
	rowLine
	rowComment // a row of a saved comment's box
	rowEditor  // a row of the comment editor's box
)

type row struct {
	kind rowKind
	path string // the file or document it belongs to; "" for comments outside the content

	// rowFile
	status   byte // 'A' added, 'M' modified, 'D' deleted, 'R' renamed
	add, del int

	// rowHunk: the enclosing function; rowNote: the note; box rows: the title (top) or one wrapped line
	text string

	// rowLine: one line of a diff, or one screen line of a document's block
	side     byte   // '+' added, '-' removed, ' ' neither
	lo, hi   int    // the source lines it stands for, on its side
	old, new int    // a diff's line numbers, 0 on the side the line doesn't exist
	segs     []seg  // what it shows
	marks    []span // the changed words of a changed line
	src      string // its source text, quoted in a comment
	stop     bool   // n and p stop here: a change's first line, a heading
	code     bool   // on the code background: a document's code block
	fixed    bool   // not wrapped, so it scrolls sideways

	// box rows
	comment string // the comment's id
	part    byte   // 't' top border, 'm' content, 'b' bottom border
	caret   bool   // rowEditor content: the line the caret is on
}

// entry is a place the picker jumps to: a file of a diff, a heading of a document.
type entry struct {
	label, detail string
	status        byte // a file's; 0 for a heading
	add, del      int
	path          string
	line          int // the line to land on; 0 for the file's header
}

// content is what a source shows at one moment.
type content struct {
	rows    []row
	index   []entry
	summary string // the right end of the title line
}

// snapshot is a source's state at one moment: key changes when the content does, data is what render lays out,
// err is why it could not be read (render shows it).
type snapshot struct {
	key  string
	data any
	err  error
}

// source is what a viewer shows. The viewer reads it every few seconds and lays it out again only when its key
// changed, since laying a large diff out takes far longer than reading it.
type source interface {
	title() string
	// read takes the source's current state, cheaply.
	read() snapshot
	// render lays a snapshot out for width columns of text.
	render(s snapshot, width int) content
	// numbers reports whether lines show their numbers (a diff).
	numbers() bool
	// noun is what the content is called: "diff" or "document".
	noun() string
}

// draft is a comment being written: a new one, or an existing one (ID set) being edited.
type draft struct {
	c     Comment
	input []rune
}

// sameBlock reports whether a and b are screen lines of one source block.
func sameBlock(a, b row) bool {
	return a.kind == rowLine && b.kind == rowLine && a.path == b.path && a.side == b.side && a.lo == b.lo && a.hi == b.hi
}

// endsOn reports whether r shows the last line c is about, which its box hangs under.
func endsOn(c Comment, r row) bool {
	end := max(c.Line, c.End)
	return r.kind == rowLine && r.path == c.Path && (c.Side == "-") == (r.side == '-') && r.hi == end
}

// covers reports whether r is in c's range.
func covers(c Comment, r row) bool {
	return r.kind == rowLine && r.path == c.Path && (c.Side == "-") == (r.side == '-') &&
		r.lo >= c.Line && r.hi <= max(c.Line, c.End)
}

// reanchor keeps each comment with the code it quotes, as the content changes under the viewer: when its line
// now holds other code, the comment moves to the nearest line of its file and side that holds its code; when no
// line does, it is gone, and layout lists it apart. A comment on a blank line stays at its line number.
func reanchor(rows []row, comments []Comment) []Comment {
	out := make([]Comment, len(comments))
	for i, c := range comments {
		c.gone = false
		want := firstLine(c.Code)
		if strings.TrimSpace(want) != "" {
			best, found := 0, false
			for _, r := range rows {
				if r.kind != rowLine || r.path != c.Path || (c.Side == "-") != (r.side == '-') || firstLine(r.src) != want {
					continue
				}
				if !found || abs(r.lo-c.Line) < abs(best-c.Line) {
					best, found = r.lo, true
				}
			}
			switch {
			case !found:
				c.gone = true
			case best != c.Line:
				if c.End != 0 {
					c.End += best - c.Line
				}
				c.Line = best
			}
		}
		out[i] = c
	}
	return out
}

func firstLine(s string) string {
	l, _, _ := strings.Cut(s, "\n")
	return l
}

func abs(n int) int { return max(n, -n) }

// wrapText wraps s to w columns, keeping its own line breaks.
func wrapText(s string, w int) []string {
	var out []string
	for _, p := range strings.Split(s, "\n") {
		out = append(out, strings.Split(ansi.Wrap(p, w, ""), "\n")...)
	}
	return out
}

// layout is the content's rows with the comments' boxes under the lines they are about, the editor's among them;
// comments whose lines the content no longer has come last. noun names the content there.
func layout(base []row, comments []Comment, edit *draft, width int, noun string) []row {
	var rows []row
	inner := max(10, width-1-4) // marker, then "│ " text " │"
	// a box's rows keep the place of the line (under) they hang, so the cursor finds its way back from them
	box := func(kind rowKind, under row, id, title string, body []row) {
		edge := row{kind: kind, path: under.path, side: under.side, lo: under.lo, hi: under.hi, comment: id}
		top, bottom := edge, edge
		top.part, top.text, bottom.part = 't', title, 'b'
		rows = append(rows, top)
		for _, b := range body {
			mid := edge
			mid.part, mid.text, mid.caret = 'm', b.text, b.caret
			rows = append(rows, mid)
		}
		rows = append(rows, bottom)
	}
	placed := map[string]bool{}
	commentBox := func(c Comment, under row) {
		placed[c.ID] = true
		if edit != nil && edit.c.ID == c.ID {
			return // the editor stands in for it
		}
		var body []row
		for _, t := range wrapText(c.Text, inner) {
			body = append(body, row{text: t})
		}
		box(rowComment, under, c.ID, c.ID+" · "+c.location(), body)
	}
	editorPlaced := false
	editorBox := func(under row) {
		editorPlaced = true
		lines := wrapText(string(edit.input), inner-1)
		var body []row
		for i, t := range lines {
			body = append(body, row{text: t, caret: i == len(lines)-1})
		}
		box(rowEditor, under, edit.c.ID, "comment · "+edit.c.location(), body)
	}

	for i, r := range base {
		rows = append(rows, r)
		if r.kind != rowLine || (i+1 < len(base) && sameBlock(r, base[i+1])) {
			continue // boxes go under a block's last screen line
		}
		for _, c := range comments {
			if !placed[c.ID] && !c.gone && endsOn(c, r) {
				commentBox(c, r)
			}
		}
		if edit != nil && !editorPlaced && !edit.c.gone && endsOn(edit.c, r) {
			editorBox(r)
		}
	}
	first := true
	for _, c := range comments {
		if placed[c.ID] {
			continue
		}
		if first {
			if len(rows) > 0 {
				rows = append(rows, row{kind: rowGap})
			}
			rows = append(rows, row{kind: rowNote, text: "comments on lines the " + noun + " no longer has"})
			first = false
		}
		commentBox(c, row{})
	}
	if edit != nil && !editorPlaced {
		editorBox(row{})
	}
	return rows
}

// paint renders segs cut to the columns [start, start+width) over bg, the marked columns over markBg. It returns
// the text and how many columns it fills.
func paint(segs []seg, marks []span, start, width int, bg, markBg lipgloss.TerminalColor) (string, int) {
	var out, run strings.Builder
	var style lipgloss.Style
	runMarked, used, col, mi := false, 0, 0, 0
	flush := func() {
		if run.Len() == 0 {
			return
		}
		s, b := style, bg
		if runMarked && markBg != nil {
			b = markBg
		}
		if b != nil {
			s = s.Background(b)
		}
		out.WriteString(s.Render(run.String()))
		run.Reset()
	}
	for _, s := range segs {
		flush()
		style = s.Style
		for _, r := range s.Text {
			rw := runewidth.RuneWidth(r)
			for mi < len(marks) && marks[mi].hi <= col {
				mi++
			}
			marked := mi < len(marks) && col >= marks[mi].lo
			if col >= start && col+rw <= start+width {
				if marked != runMarked {
					flush()
					runMarked = marked
				}
				run.WriteRune(r)
				used += rw
			}
			col += rw
		}
		if col >= start+width {
			break
		}
	}
	flush()
	return out.String(), used
}

// segsWidth is the columns segs fill.
func segsWidth(segs []seg) int {
	n := 0
	for _, s := range segs {
		n += runewidth.StringWidth(s.Text)
	}
	return n
}

// wrapSegs breaks segs into lines of at most width columns at spaces; a word longer than a line is cut. Lines after
// the first start with indent columns of space.
func wrapSegs(segs []seg, width, indent int) [][]seg {
	width = max(8, width)
	type word struct {
		seg
		space bool
		w     int
	}
	var words []word
	for _, s := range segs {
		text := s.Text
		for text != "" {
			space := text[0] == ' '
			n := 0
			for n < len(text) && (text[n] == ' ') == space {
				n++
			}
			words = append(words, word{seg{text[:n], s.Style}, space, runewidth.StringWidth(text[:n])})
			text = text[n:]
		}
	}
	var lines [][]seg
	var cur []seg
	used := 0
	pad := func() {
		cur, used = nil, 0
		if indent > 0 {
			cur, used = []seg{{Text: strings.Repeat(" ", indent)}}, indent
		}
	}
	add := func(s seg, w int) {
		if n := len(cur); n > 0 && sameStyle(cur[n-1].Style, s.Style) {
			cur[n-1].Text += s.Text
		} else {
			cur = append(cur, s)
		}
		used += w
	}
	newline := func() {
		lines = append(lines, cur)
		pad()
	}
	for _, w := range words {
		switch {
		case used+w.w <= width:
			add(w.seg, w.w)
		case w.space:
			newline() // the break takes the spaces' place
		case w.w > width-indent: // longer than any line: cut it
			for _, r := range w.Text {
				rw := runewidth.RuneWidth(r)
				if used+rw > width {
					newline()
				}
				add(seg{string(r), w.Style}, rw)
			}
		default:
			newline()
			add(w.seg, w.w)
		}
	}
	if len(cur) > 0 && (used > indent || len(lines) == 0) {
		lines = append(lines, cur)
	}
	if len(lines) == 0 {
		lines = [][]seg{nil}
	}
	return lines
}

// sameStyle reports whether a and b draw text alike.
func sameStyle(a, b lipgloss.Style) bool {
	return a.GetForeground() == b.GetForeground() && a.GetBold() == b.GetBold() && a.GetItalic() == b.GetItalic() &&
		a.GetUnderline() == b.GetUnderline() && a.GetStrikethrough() == b.GetStrikethrough() && a.GetFaint() == b.GetFaint()
}
