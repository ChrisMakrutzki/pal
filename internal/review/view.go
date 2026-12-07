package review

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ChrisMakrutzki/pal/mascot"
	"github.com/ChrisMakrutzki/pal/theme"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/lucasb-eyer/go-colorful"
)

// The viewer: the content as one scrollable page with a cursor row. With review on, comments sit in boxes under
// the lines they are about, and closing it gives a verdict.

// Backgrounds, mixed from the terminal's own in Run.
var (
	cSelect, cHeader, cCodeBg          lipgloss.TerminalColor
	cAddBg, cDelBg, cAddMark, cDelMark lipgloss.TerminalColor
)

func colours() {
	cSelect = theme.Select()
	cHeader = theme.Tint("#808080", 0.14)
	cCodeBg = theme.Tint("#808080", 0.08)
	// the hues of the terminal's own green and red, so the washes match its theme; GitHub's when it doesn't say
	green, red := vivid(theme.ANSI(2, "#3FB950")), vivid(theme.ANSI(1, "#F85149"))
	cAddBg, cAddMark = theme.Tint(green, 0.20), theme.Tint(green, 0.38)
	cDelBg, cDelMark = theme.Tint(red, 0.18), theme.Tint(red, 0.38)
}

// vivid is the colour hex at full brightness and 70% saturation, its hue kept. A light theme darkens its green and
// red to read as text on white; mixed into the background as they are, they would only grey it.
func vivid(hex string) string {
	c, err := colorful.Hex(hex)
	if err != nil {
		return hex
	}
	h, _, _ := c.Hsv()
	return colorful.Hsv(h, 0.7, 1).Hex()
}

// Options are how a viewer is shown.
type Options struct {
	// Review lets the person comment and give a verdict; without it they only read and the result is Closed.
	Review bool
	// Abandoned, if set, reports whether nobody waits for the verdict any more. The viewer asks it every few
	// seconds; once it says so, the viewer tells the person and takes no more comments.
	Abandoned func() bool
}

// Diff shows the changes of scope in the repository at root.
func Diff(root string, scope Scope, o Options) (Result, error) {
	return show(diffSource{root, scope}, o)
}

// Empty reports whether scope holds no changes, so there is nothing to show, or why git could not tell.
func Empty(root string, scope Scope) (bool, error) {
	s := diffSource{root, scope}.read()
	if s.err != nil {
		return false, s.err
	}
	st, _ := s.data.(diffState)
	return len(st.untracked) == 0 && len(parseDiff(st.raw)) == 0, nil
}

// Doc shows the Markdown file, which comments cite as name.
func Doc(file, name string, o Options) (Result, error) {
	if _, err := os.Stat(file); err != nil {
		return Result{}, err
	}
	if abs, err := filepath.Abs(file); err == nil {
		file = abs
	}
	return show(docSource{file, name}, o)
}

func show(src source, o Options) (Result, error) {
	colours() // asks the terminal, before bubbletea takes its input
	m := &model{src: src, review: o.Review, abandoned: o.Abandoned, mark: -1}
	out, err := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion()).Run()
	if fm, ok := out.(*model); ok && fm.result.Verdict != "" {
		return fm.result, nil
	}
	if err != nil && err != tea.ErrInterrupted && err != tea.ErrProgramKilled {
		return Result{}, err
	}
	return Result{Verdict: Closed}, nil
}

// picker is the `f` overlay listing the content's places, filtered by what is typed.
type picker struct {
	query []rune
	sel   int
}

type model struct {
	src       source
	review    bool
	abandoned func() bool // see Options.Abandoned
	orphaned  bool        // abandoned said so: nobody waits for the verdict

	snap     snapshot // what c was laid out from
	c        content
	loaded   bool
	rows     []row
	comments []Comment
	next     int // the last comment id's number

	cursor, offset, xoff int
	mark                 int // row where a range selection started, -1 without one
	width, height        int
	edit                 *draft
	picker               *picker
	help                 bool
	status               string // a hint for the last key, until the next one
	armed                bool   // q was pressed with unsent comments
	result               Result
}

type (
	// loadedMsg is content laid out for width; tick says a tick asked for it, so the next tick is due.
	loadedMsg struct {
		snap  snapshot
		c     content
		width int
		tick  bool
	}
	// unchangedMsg is a tick's look that found the content as it was.
	unchangedMsg struct{ orphaned bool }
	tickMsg      struct{}
)

func (m *model) textWidth() int { return max(20, m.width-m.gutter()) }

// gutter is the columns before a line's text: the cursor's mark, and for a diff both line numbers and the sign.
func (m *model) gutter() int {
	if !m.src.numbers() {
		return 2
	}
	return 1 + 2*m.digits() + 4
}

func (m *model) digits() int {
	most := 0
	for _, r := range m.c.rows {
		most = max(most, r.old, r.new)
	}
	return max(3, len(fmt.Sprint(most)))
}

// load reads the source and lays it out for the current width.
func (m *model) load() tea.Cmd {
	src, w := m.src, m.textWidth()
	return func() tea.Msg {
		snap := src.read()
		return loadedMsg{snap: snap, c: src.render(snap, w), width: w}
	}
}

// relayout lays the content already read out again, for a new width.
func (m *model) relayout() tea.Cmd {
	src, w, snap := m.src, m.textWidth(), m.snap
	return func() tea.Msg { return loadedMsg{snap: snap, c: src.render(snap, w), width: w} }
}

// look reads the source and lays it out only when it changed; either way the next tick is due once it is done, so
// a slow load never has another start behind it.
func (m *model) look() tea.Cmd {
	src, w, key, abandoned := m.src, m.textWidth(), m.snap.key, m.abandoned
	return func() tea.Msg {
		orphaned := abandoned != nil && abandoned()
		snap := src.read()
		if snap.key == key {
			return unchangedMsg{orphaned}
		}
		return loadedMsg{snap: snap, c: src.render(snap, w), width: w, tick: true}
	}
}

func tick() tea.Cmd {
	return tea.Tick(2*time.Second, func(time.Time) tea.Msg { return tickMsg{} })
}

func (m *model) Init() tea.Cmd { return tick() }

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		if m.loaded {
			m.rebuild()
			return m, m.relayout()
		}
		return m, m.load()
	case tickMsg: // the content may change under the viewer: the agent keeps working
		if !m.loaded {
			return m, tick()
		}
		return m, m.look()
	case unchangedMsg:
		m.orphan(msg.orphaned)
		return m, tick()
	case loadedMsg:
		var next tea.Cmd
		if msg.tick {
			next = tick()
		}
		if msg.width != m.textWidth() {
			return m, next // laid out for a width since left; the new width's layout is on its way
		}
		a := m.anchor()
		m.snap, m.c, m.loaded, m.mark = msg.snap, msg.c, true, -1
		m.comments = reanchor(m.c.rows, m.comments)
		if m.edit != nil {
			m.edit.c = reanchor(m.c.rows, []Comment{m.edit.c})[0]
		}
		m.rows = layout(m.c.rows, m.comments, m.edit, m.width, m.src.noun())
		m.cursor = m.find(a)
		m.follow()
		return m, next
	case tea.MouseMsg:
		switch msg.Button {
		case tea.MouseButtonWheelUp:
			m.scroll(-3)
		case tea.MouseButtonWheelDown:
			m.scroll(3)
		}
		return m, nil
	case tea.KeyMsg:
		if msg.Paste && m.edit == nil && m.picker == nil {
			m.status = "pasted text is only taken in a comment: c opens one"
			return m, nil // text, not keys: "looks fine" must not approve
		}
		if msg.Type != tea.KeyRunes || len(msg.Runes) < 2 || m.edit != nil || m.picker != nil {
			return m.key(msg)
		}
		// keys that arrive in one read (typed fast, or sent by a program) are still one key each
		var cmd tea.Cmd
		for i, r := range msg.Runes {
			if m.edit != nil || m.picker != nil { // the rest is text for what a key just opened
				return m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: msg.Runes[i:]})
			}
			if _, cmd = m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}}); cmd != nil {
				break
			}
		}
		return m, cmd
	}
	return m, nil
}

// orphan, once nobody waits for the verdict, says so and stops taking comments: they would go nowhere.
func (m *model) orphan(orphaned bool) {
	if !orphaned || m.orphaned {
		return
	}
	m.orphaned, m.review, m.edit, m.mark = true, false, nil, -1
	if m.loaded {
		m.rebuild()
	}
}

func (m *model) key(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	m.status = ""
	if msg.Type == tea.KeyCtrlC {
		if m.edit != nil || m.picker != nil || m.help {
			msg = tea.KeyMsg{Type: tea.KeyEsc} // gives up what is open, like esc
		} else {
			msg = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'q'}} // closes as q does: asking first
		}
	}
	switch {
	case m.edit != nil:
		m.typing(msg)
		return m, nil
	case m.picker != nil:
		m.pickerKey(msg)
		return m, nil
	case m.help:
		m.help = false
		return m, nil
	}
	k := msg.String()
	if k != "q" {
		m.armed = false
	}
	half := max(1, m.body()/2)
	switch k {
	case "q":
		if len(m.comments) > 0 && !m.armed && !m.orphaned {
			m.armed = true
			m.status = fmt.Sprintf("%d unsent: s sends them, q again closes without", len(m.comments))
			return m, nil
		}
		return m.finish(Closed)
	case "?":
		m.help = true
	case "j", "down":
		m.move(1)
	case "k", "up":
		m.move(-1)
	case "ctrl+d", "pgdown", " ":
		m.move(half)
	case "ctrl+u", "pgup":
		m.move(-half)
	case "g", "home":
		m.move(-len(m.rows))
	case "G", "end":
		m.move(len(m.rows))
	case "n":
		m.seek(1, func(r row) bool { return r.stop })
	case "N", "p":
		m.seek(-1, func(r row) bool { return r.stop })
	case "]":
		m.seek(1, func(r row) bool { return r.kind == rowFile })
	case "[":
		m.seek(-1, func(r row) bool { return r.kind == rowFile })
	case "l", "right":
		m.xoff += 8
	case "h", "left":
		m.xoff = max(0, m.xoff-8)
	case "f":
		if len(m.c.index) > 0 {
			m.picker = &picker{}
		}
	case "v":
		if m.mark >= 0 {
			m.mark = -1
		} else {
			m.mark = m.cursor
		}
	case "esc":
		m.mark = -1
	default:
		if m.review {
			return m.reviewKey(k)
		}
	}
	return m, nil
}

// reviewKey handles the keys that comment and give the verdict.
func (m *model) reviewKey(k string) (tea.Model, tea.Cmd) {
	switch k {
	case "c":
		c, ok := m.draftAt()
		if !ok {
			m.status = "put the cursor on a line to comment"
			break
		}
		m.edit, m.mark = &draft{c: c}, -1
		m.rebuild()
	case "e", "enter":
		c := m.commentAt()
		if c == nil {
			if k == "e" {
				m.status = "put the cursor on a comment to edit it"
			}
			break
		}
		m.edit = &draft{c: *c, input: []rune(c.Text)}
		m.rebuild()
	case "d":
		c := m.commentAt()
		if c == nil {
			m.status = "put the cursor on a comment to delete it"
			break
		}
		for i := range m.comments {
			if m.comments[i].ID == c.ID {
				m.comments = append(m.comments[:i], m.comments[i+1:]...)
				break
			}
		}
		m.rebuild()
	case "a":
		return m.finish(Approved)
	case "s":
		if len(m.comments) == 0 {
			m.status = "no comments to send: c writes one, a approves"
			break
		}
		return m.finish(Changes)
	}
	return m, nil
}

func (m *model) finish(verdict string) (tea.Model, tea.Cmd) {
	m.result = Result{Verdict: verdict}
	if verdict != Closed {
		m.result.Comments = m.comments
	}
	return m, tea.Quit
}

// typing handles keys while the comment editor is open: ⏎ saves, ctrl+j or alt+⏎ starts a new line, esc cancels.
func (m *model) typing(msg tea.KeyMsg) {
	e := m.edit
	switch {
	case msg.Type == tea.KeyEsc:
		m.edit = nil
	case msg.Type == tea.KeyCtrlJ || (msg.Type == tea.KeyEnter && msg.Alt):
		e.input = append(e.input, '\n')
	case msg.Type == tea.KeyEnter:
		m.edit = nil
		text := strings.TrimSpace(string(e.input))
		if text == "" {
			break
		}
		c := e.c
		c.Text = text
		if c.ID == "" {
			m.next++
			c.ID = fmt.Sprintf("c%d", m.next)
			m.comments = append(m.comments, c)
		} else {
			for i := range m.comments {
				if m.comments[i].ID == c.ID {
					m.comments[i] = c
				}
			}
		}
		m.rebuild()
		m.cursor = m.find(place{comment: c.ID})
		m.follow()
		return
	case msg.Type == tea.KeyBackspace:
		if len(e.input) > 0 {
			e.input = e.input[:len(e.input)-1]
		}
	case msg.Type == tea.KeyCtrlU:
		e.input = nil
	case msg.Type == tea.KeySpace:
		e.input = append(e.input, ' ')
	case msg.Type == tea.KeyRunes:
		for _, r := range msg.Runes {
			if r == '\r' {
				r = '\n'
			}
			e.input = append(e.input, r)
		}
	}
	m.rebuild()
}

// place is where the cursor is, in terms that survive a reload.
type place struct {
	path    string
	side    byte
	lo      int
	header  bool   // on the file's header
	comment string // on this comment's box
}

func (m *model) anchor() place {
	if m.cursor >= len(m.rows) {
		return place{}
	}
	r := m.rows[m.cursor]
	p := place{path: r.path, side: r.side, lo: r.lo, header: r.kind == rowFile}
	if r.kind == rowComment || r.kind == rowEditor { // the editor of a comment stands where its box was
		p.comment = r.comment
	}
	return p
}

// find returns the row at p: the comment's box, else its line, else the nearest line before it, else the file's
// header, else the cursor.
func (m *model) find(p place) int {
	header, near, line := -1, -1, -1
	for i, r := range m.rows {
		if p.comment != "" && r.kind == rowComment && r.comment == p.comment {
			return i
		}
		if r.path != p.path {
			continue
		}
		switch {
		case r.kind == rowFile:
			header = i
		case r.kind != rowLine || p.header || p.lo == 0:
		case r.side == p.side && r.lo == p.lo:
			if line < 0 {
				line = i
			}
		case r.side != '-' && r.lo < p.lo:
			near = i
		}
	}
	switch {
	case line >= 0:
		return line
	case p.path == "" && p.lo == 0:
	case near >= 0 && !p.header:
		return near
	case header >= 0:
		return header
	}
	return max(0, min(m.cursor, len(m.rows)-1))
}

func (m *model) rebuild() {
	a := m.anchor()
	m.rows = layout(m.c.rows, m.comments, m.edit, m.width, m.src.noun())
	m.cursor = m.find(a)
	if m.edit != nil { // keep the editor in view: the cursor sits on its bottom border
		for i := len(m.rows) - 1; i >= 0; i-- {
			if m.rows[i].kind == rowEditor {
				m.cursor = i
				break
			}
		}
	}
	m.mark = min(m.mark, len(m.rows)-1)
	m.follow()
}

// commentAt is the comment whose box the cursor is on, if any.
func (m *model) commentAt() *Comment {
	if m.cursor >= len(m.rows) || m.rows[m.cursor].kind != rowComment {
		return nil
	}
	for i := range m.comments {
		if m.comments[i].ID == m.rows[m.cursor].comment {
			return &m.comments[i]
		}
	}
	return nil
}

// selection is the range of rows from the mark to the cursor, or just the cursor row.
func (m *model) selection() (lo, hi int) {
	if m.mark < 0 {
		return m.cursor, m.cursor
	}
	return min(m.mark, m.cursor), max(m.mark, m.cursor)
}

// draftAt is a new comment on the selected lines, or false when the selection holds no line. A range stays in one
// file and counts new-side line numbers, unless it holds only removed lines.
func (m *model) draftAt() (Comment, bool) {
	lo, hi := m.selection()
	var lines []row
	for i := lo; i <= hi && i < len(m.rows); i++ {
		r := m.rows[i]
		if r.kind != rowLine || (len(lines) > 0 && r.path != lines[0].path) {
			continue
		}
		lines = append(lines, r)
	}
	if len(lines) == 0 {
		return Comment{}, false
	}
	var kept []row
	for _, l := range lines {
		if l.side != '-' {
			kept = append(kept, l)
		}
	}
	c := Comment{Path: lines[0].path}
	if len(kept) == 0 {
		c.Side, kept = "-", lines
	}
	c.Line, c.End = kept[0].lo, kept[len(kept)-1].hi
	if c.End == c.Line {
		c.End = 0
	}
	var code []string
	for i, l := range kept {
		if (i == 0 || !sameBlock(kept[i-1], l)) && len(code) < 10 {
			code = append(code, l.src)
		}
	}
	c.Code = strings.Join(code, "\n")
	return c, true
}

// selected reports whether row i is highlighted: inside the range selection, or inside the open editor's range.
func (m *model) selected(i int) bool {
	r := m.rows[i]
	if r.kind != rowLine {
		return false
	}
	if m.edit != nil {
		return covers(m.edit.c, r)
	}
	if m.mark < 0 {
		return false
	}
	lo, hi := m.selection()
	return i >= lo && i <= hi
}

// nothingLines is the body area when there is nothing to show: the mascot waiting, centred, with that under it.
func (m *model) nothingLines(h int) []string {
	art := lipgloss.JoinVertical(lipgloss.Center, mascot.Body(mascot.Waiting), "", sMuted.Render("nothing to show"))
	if lipgloss.Height(art) > h || lipgloss.Width(art) > m.width {
		return []string{sMuted.Render(" nothing to show")} // too small a pane for the bot
	}
	return strings.Split(lipgloss.Place(m.width, h, lipgloss.Center, lipgloss.Center, art), "\n")
}

// body is the rows of content on screen: all but the title and the footer.
func (m *model) body() int { return max(1, m.height-2) }

// follow scrolls so the cursor row is on screen.
func (m *model) follow() {
	h := m.body()
	if m.cursor < m.offset {
		m.offset = m.cursor
	}
	if m.cursor >= m.offset+h {
		m.offset = m.cursor - h + 1
	}
	m.offset = max(0, min(m.offset, len(m.rows)-1))
}

func (m *model) move(n int) {
	m.cursor = max(0, min(m.cursor+n, len(m.rows)-1))
	m.follow()
}

// seek moves the cursor to the next (dir 1) or previous (dir -1) row that is one.
func (m *model) seek(dir int, is func(row) bool) {
	for i := m.cursor + dir; i >= 0 && i < len(m.rows); i += dir {
		if is(m.rows[i]) {
			m.cursor = i
			if i < m.offset || i >= m.offset+m.body()-2 { // off screen, or at its very end: show what follows too
				m.offset = max(0, i-m.body()/3)
			}
			m.follow()
			return
		}
	}
}

func (m *model) scroll(n int) {
	m.offset = max(0, min(m.offset+n, len(m.rows)-m.body()))
	m.cursor = max(m.offset, min(m.cursor, m.offset+m.body()-1))
}

// matches is the indices of the picker's entries whose label contains the query, ignoring case.
func (m *model) matches() []int {
	q := strings.ToLower(string(m.picker.query))
	var out []int
	for i, e := range m.c.index {
		if strings.Contains(strings.ToLower(e.label), q) {
			out = append(out, i)
		}
	}
	return out
}

// pickerKey handles keys while the picker is open: type to filter, ↑↓ to choose, ⏎ to jump, esc to close.
func (m *model) pickerKey(msg tea.KeyMsg) {
	p := m.picker
	matches := m.matches()
	switch msg.Type {
	case tea.KeyEsc:
		m.picker = nil
	case tea.KeyEnter:
		m.picker = nil
		if p.sel < len(matches) {
			e := m.c.index[matches[p.sel]]
			m.cursor = m.find(place{path: e.path, side: ' ', lo: e.line, header: e.line == 0})
			m.offset = m.cursor
			m.follow()
		}
	case tea.KeyUp, tea.KeyCtrlP, tea.KeyCtrlK:
		p.sel = max(0, p.sel-1)
	case tea.KeyDown, tea.KeyCtrlN, tea.KeyCtrlJ:
		p.sel = max(0, min(len(matches)-1, p.sel+1))
	case tea.KeyBackspace:
		if len(p.query) > 0 {
			p.query, p.sel = p.query[:len(p.query)-1], 0
		}
	case tea.KeySpace:
		p.query, p.sel = append(p.query, ' '), 0
	case tea.KeyRunes:
		p.query, p.sel = append(p.query, msg.Runes...), 0
	}
}

func (m *model) View() string {
	if m.width == 0 {
		return ""
	}
	out := []string{m.titleLine()}
	h := m.body()
	switch {
	case !m.loaded:
		out = append(out, sMuted.Render(" loading…"))
	case m.help:
		out = append(out, m.helpLines()...)
	case m.picker != nil:
		out = append(out, m.pickerLines(h)...)
	case len(m.rows) == 0:
		out = append(out, m.nothingLines(h)...)
	default:
		for i := m.offset; i < min(len(m.rows), m.offset+h); i++ {
			out = append(out, m.renderRow(i))
		}
	}
	for len(out) < h+1 {
		out = append(out, "")
	}
	return strings.Join(append(out[:h+1], m.footer()), "\n")
}

func (m *model) titleLine() string {
	w := m.width
	left := sAccent.Render(" ◆ ") + lipgloss.NewStyle().Bold(true).Render(m.src.title())
	right := sMuted.Render(m.c.summary + " ")
	if n := len(m.comments); n == 1 {
		right = lipgloss.NewStyle().Foreground(theme.Yellow).Render("1 comment  ") + right
	} else if n > 1 {
		right = lipgloss.NewStyle().Foreground(theme.Yellow).Render(fmt.Sprintf("%d comments  ", n)) + right
	}
	left = ansi.Truncate(left, max(0, w-lipgloss.Width(right)-1), "…")
	return left + strings.Repeat(" ", max(1, w-lipgloss.Width(left)-lipgloss.Width(right))) + right
}

func (m *model) footer() string {
	var s string
	switch {
	case m.status != "":
		return ansi.Truncate(lipgloss.NewStyle().Foreground(theme.Yellow).Render(" "+m.status), m.width, "…")
	case m.orphaned:
		return ansi.Truncate(lipgloss.NewStyle().Foreground(theme.Yellow).Render(
			" nobody waits for this review any more: comments and a verdict would go nowhere · q close"), m.width, "…")
	case m.edit != nil:
		s = "⏎ save · ctrl+j new line · esc cancel"
	case m.picker != nil:
		s = "type to filter · ↑↓ choose · ⏎ jump · esc close"
	case m.help:
		s = "any key closes"
	case m.mark >= 0 && m.review:
		s = "selecting · c comment on the range · v/esc cancel"
	case m.review:
		s = "c comment · v range · a approve · s send comments · q close · ? keys"
	default:
		s = "j/k move · n/p next · f jump · q close · ? keys"
	}
	return ansi.Truncate(sMuted.Render(" "+s), m.width, "…")
}

func (m *model) helpLines() []string {
	keys := [][2]string{
		{"j k ↑ ↓", "move"}, {"space ctrl+d / ctrl+u", "half a page down / up"}, {"g G", "top, bottom"},
		{"n p", "next, previous change (document: heading)"}, {"] [", "next, previous file"},
		{"f", "jump to a file or heading"}, {"h l ← →", "scroll code sideways"},
	}
	if m.review {
		keys = append(keys, [][2]string{
			{"c", "comment on the line, or the range chosen with v"}, {"v", "start or end choosing a range"},
			{"e ⏎", "edit the comment under the cursor"}, {"d", "delete it"},
			{"a", "approve (comments go along as notes)"}, {"s", "send the comments: changes wanted"},
		}...)
	}
	keys = append(keys, [2]string{"q ctrl+c", "close without a verdict (with comments unsent, press it twice)"})
	out := []string{""}
	for _, k := range keys {
		out = append(out, "  "+sAccent.Render(fmt.Sprintf("%-22s", k[0]))+k[1])
	}
	return out
}

func (m *model) pickerLines(h int) []string {
	matches := m.matches()
	out := []string{sMuted.Render(" jump to ") + string(m.picker.query) + sAccent.Render("▌"), ""}
	rows := max(1, h-len(out))
	start := max(0, m.picker.sel-rows+1)
	for n := start; n < min(len(matches), start+rows); n++ {
		e := m.c.index[matches[n]]
		st, marker := lipgloss.NewStyle(), " "
		if n == m.picker.sel {
			st, marker = st.Foreground(theme.Accent).Bold(true), sAccent.Render("▌")
		}
		line := marker
		stat := ""
		if e.status != 0 {
			icon, ic := statusIcon(e.status)
			line += lipgloss.NewStyle().Foreground(ic).Render(icon) + " "
			stat = lipgloss.NewStyle().Foreground(theme.Green).Render(fmt.Sprintf("+%d", e.add)) + " " +
				lipgloss.NewStyle().Foreground(theme.Red).Render(fmt.Sprintf("-%d", e.del)) + " "
		}
		line += st.Render(truncateLeft(e.label, max(8, m.width-lipgloss.Width(line)-lipgloss.Width(stat)-1)))
		out = append(out, line+strings.Repeat(" ", max(1, m.width-lipgloss.Width(line)-lipgloss.Width(stat)))+stat)
	}
	if len(matches) == 0 {
		out = append(out, sMuted.Render(" nothing matches"))
	}
	return out
}

// on is style over bg, when there is one.
func on(s lipgloss.Style, bg lipgloss.TerminalColor) lipgloss.Style {
	if bg != nil {
		return s.Background(bg)
	}
	return s
}

func (m *model) renderRow(i int) string {
	r, w := m.rows[i], m.width
	cur := i == m.cursor
	marker := func(bg lipgloss.TerminalColor) string {
		if cur {
			return on(sAccent, bg).Render("▌")
		}
		return on(sPlain, bg).Render(" ")
	}
	switch r.kind {
	case rowFile:
		bg := cHeader
		icon, ic := statusIcon(r.status)
		stat := on(lipgloss.NewStyle().Foreground(theme.Green), bg).Render(fmt.Sprintf("+%d", r.add)) + on(sPlain, bg).Render(" ") +
			on(lipgloss.NewStyle().Foreground(theme.Red), bg).Render(fmt.Sprintf("-%d", r.del)) + on(sPlain, bg).Render(" ")
		name := r.path
		if r.text != "" {
			name = r.text + " → " + r.path
		}
		st := on(lipgloss.NewStyle().Bold(true), bg)
		if cur {
			st = st.Foreground(theme.Accent)
		}
		left := marker(bg) + on(lipgloss.NewStyle().Foreground(ic), bg).Render(icon) + on(sPlain, bg).Render(" ") +
			st.Render(truncateLeft(name, max(8, w-4-lipgloss.Width(stat))))
		return left + on(sPlain, bg).Render(strings.Repeat(" ", max(1, w-lipgloss.Width(left)-lipgloss.Width(stat)))) + stat
	case rowNote:
		return marker(nil) + sMuted.Italic(true).Render("  "+r.text)
	case rowComment, rowEditor:
		return marker(nil) + m.renderBox(r, w-1)
	case rowHunk:
		label := ""
		if r.text != "" {
			label = ansi.Truncate(" "+r.text+" ", max(0, w-6), "…")
		}
		return marker(nil) + sMuted.Render(strings.Repeat("╌", 3)+label+strings.Repeat("╌", max(0, w-4-lipgloss.Width(label))))
	case rowLine:
		var bg, markBg lipgloss.TerminalColor
		sign, signStyle := " ", sMuted
		switch r.side {
		case '+':
			bg, markBg, sign, signStyle = cAddBg, cAddMark, "+", lipgloss.NewStyle().Foreground(theme.Green)
		case '-':
			bg, markBg, sign, signStyle = cDelBg, cDelMark, "-", lipgloss.NewStyle().Foreground(theme.Red)
		}
		if r.code {
			bg = cCodeBg
		}
		if m.selected(i) {
			bg, markBg = cSelect, nil
		}
		out := marker(bg)
		if m.src.numbers() {
			d := m.digits()
			num := func(n int) string {
				if n == 0 {
					return strings.Repeat(" ", d)
				}
				return fmt.Sprintf("%*d", d, n)
			}
			ns := sMuted
			if cur {
				ns = sAccent
			}
			out += on(ns, bg).Render(num(r.old)+" "+num(r.new)+" ") + on(signStyle, bg).Render(sign) + on(sPlain, bg).Render(" ")
		} else {
			out += on(sPlain, bg).Render(" ")
		}
		xoff := 0
		if r.fixed {
			xoff = m.xoff
		}
		text, used := paint(r.segs, r.marks, xoff, w-m.gutter(), bg, markBg)
		out += text
		if bg != nil {
			out += on(sPlain, bg).Render(strings.Repeat(" ", max(0, w-m.gutter()-used)))
		}
		return out
	}
	return ""
}

// renderBox draws one row of a comment or editor box, bw columns wide.
func (m *model) renderBox(r row, bw int) string {
	border, title := lipgloss.TerminalColor(theme.Yellow), lipgloss.TerminalColor(theme.Yellow)
	switch {
	case r.kind == rowEditor:
		border = theme.Accent
	case m.cursor < len(m.rows) && m.rows[m.cursor].kind == rowComment && m.rows[m.cursor].comment == r.comment:
	default:
		border = theme.Muted
	}
	b := lipgloss.NewStyle().Foreground(border)
	switch r.part {
	case 't':
		t := ansi.Truncate(" "+r.text+" ", max(0, bw-4), "…")
		return b.Render("╭─") + lipgloss.NewStyle().Foreground(title).Render(t) +
			b.Render(strings.Repeat("─", max(0, bw-3-lipgloss.Width(t)))+"╮")
	case 'b':
		return b.Render("╰" + strings.Repeat("─", max(0, bw-2)) + "╯")
	}
	content := r.text
	if r.caret {
		content += sAccent.Render("▌")
	}
	return b.Render("│ ") + content + strings.Repeat(" ", max(0, bw-4-lipgloss.Width(content))) + b.Render(" │")
}

func statusIcon(st byte) (string, lipgloss.Color) {
	switch st {
	case 'A':
		return "+", theme.Green
	case 'D':
		return "−", theme.Red
	case 'R':
		return "→", theme.Accent
	}
	return "~", theme.Yellow
}

// truncateLeft cuts s to w columns from its start, so a path keeps its file name.
func truncateLeft(s string, w int) string {
	if lipgloss.Width(s) <= w {
		return s
	}
	return "…" + ansi.TruncateLeft(s, lipgloss.Width(s)-w+1, "")
}
