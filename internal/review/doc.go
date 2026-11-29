package review

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ChrisMakrutzki/pal/theme"
	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"
)

// A Markdown document as a source. It is laid out block by block (heading, paragraph, list item, code line, table
// row), each keeping the source lines it came from, so a comment cites the lines of the file the agent wrote.

type docSource struct {
	file string // where it is read from
	name string // what comments call it: the path as given
}

func (d docSource) title() string { return d.name }
func (d docSource) numbers() bool { return false }
func (d docSource) noun() string  { return "document" }

// read takes the file's text, which is its own key.
func (d docSource) read() snapshot {
	b, err := os.ReadFile(d.file)
	if err != nil {
		return snapshot{key: "error\x00" + err.Error(), err: err}
	}
	return snapshot{key: string(b), data: string(b)}
}

func (d docSource) render(s snapshot, width int) content {
	if s.err != nil {
		return content{rows: []row{{kind: rowNote, text: s.err.Error()}}}
	}
	text, _ := s.data.(string)
	lines := strings.Split(strings.TrimRight(strings.ReplaceAll(text, "\r\n", "\n"), "\n"), "\n")
	for i, l := range lines {
		lines[i] = clean(l)
	}
	var c content
	c.rows, c.index = markdown(lines, d.name, width)
	c.summary = fmt.Sprintf("%d lines", len(lines))
	if len(lines) == 1 {
		c.summary = "1 line"
	}
	return c
}

var (
	sPlain  = lipgloss.NewStyle()
	sMuted  = lipgloss.NewStyle().Foreground(theme.Muted)
	sAccent = lipgloss.NewStyle().Foreground(theme.Accent)
	sCode   = lipgloss.NewStyle().Foreground(theme.Orange)
	sLink   = lipgloss.NewStyle().Foreground(theme.Accent).Underline(true)

	headingRe = regexp.MustCompile(`^ {0,3}(#{1,6})(?:\s+(.*?))??(?:\s+#+)?\s*$`)
	setextRe  = regexp.MustCompile(`^ {0,3}(=+|-+)\s*$`)
	fenceRe   = regexp.MustCompile("^(\\s*)(```+|~~~+)\\s*([^`\\s]*)")
	itemRe    = regexp.MustCompile(`^(\s*)([-*+]|\d+[.)])\s+(\[[ xX]\]\s+)?(.*)$`)
	ruleRe    = regexp.MustCompile(`^ {0,3}([-*_])(\s*[-*_]){2,}\s*$`)
	quoteRe   = regexp.MustCompile(`^ {0,3}>\s?(.*)$`)
	alertRe   = regexp.MustCompile(`^\[!(NOTE|TIP|IMPORTANT|WARNING|CAUTION)\]\s*$`)
	tableSep  = regexp.MustCompile(`^\s*\|?\s*:?-{2,}:?\s*(\|\s*:?-{2,}:?\s*)*\|?\s*$`)
)

var headingStyles = []lipgloss.Style{
	lipgloss.NewStyle().Foreground(theme.Accent).Bold(true).Underline(true),
	lipgloss.NewStyle().Foreground(theme.Accent).Bold(true),
	lipgloss.NewStyle().Foreground(theme.Purple).Bold(true),
	lipgloss.NewStyle().Bold(true),
}

var alertColors = map[string]lipgloss.Color{
	"NOTE": theme.Accent, "TIP": theme.Green, "IMPORTANT": theme.Purple, "WARNING": theme.Yellow, "CAUTION": theme.Red,
}

// markdown lays lines (the document's, 1 is the first) out for width columns: its rows and its headings.
func markdown(lines []string, path string, width int) ([]row, []entry) {
	var rows []row
	var index []entry
	line := func(lo, hi int, segs []seg, r row) {
		r.kind, r.path, r.side, r.lo, r.hi, r.segs = rowLine, path, ' ', lo, hi, segs
		r.src = strings.Join(lines[lo-1:hi], "\n")
		rows = append(rows, r)
	}
	// block wraps segs under a first-line prefix; the lines after it are indented to the prefix's width.
	block := func(lo, hi int, prefix, segs []seg, r row) {
		for i, l := range wrapSegs(append(append([]seg{}, prefix...), segs...), width, segsWidth(prefix)) {
			r.stop = r.stop && i == 0
			line(lo, hi, l, r)
		}
	}
	gap := func() {
		if n := len(rows); n > 0 && rows[n-1].kind != rowGap {
			rows = append(rows, row{kind: rowGap, path: path})
		}
	}
	starts := func(l string) bool { // l begins a block of its own, so it ends the paragraph before it
		return strings.TrimSpace(l) == "" || headingRe.MatchString(l) || fenceRe.MatchString(l) ||
			itemRe.MatchString(l) || quoteRe.MatchString(l) || ruleRe.MatchString(l) || strings.HasPrefix(strings.TrimSpace(l), "|")
	}

	i := 0
	if len(lines) > 0 && lines[0] == "---" { // front matter
		for j := 1; j < len(lines); j++ {
			if lines[j] == "---" {
				for k := 0; k <= j; k++ {
					line(k+1, k+1, []seg{{lines[k], sMuted}}, row{fixed: true})
				}
				i = j + 1
				break
			}
		}
	}
	for i < len(lines) {
		l := lines[i]
		n := i + 1 // its line number
		switch {
		case strings.TrimSpace(l) == "":
			gap()
			i++
		case fenceRe.MatchString(l): // at any indent: a list item's code block is indented under it
			m := fenceRe.FindStringSubmatch(l)
			indent, fence, lang := len(m[1]), m[2], m[3]
			end := i + 1
			for end < len(lines) && !strings.HasPrefix(strings.TrimSpace(lines[end]), fence) {
				end++
			}
			body := append([]string{}, lines[i+1:min(end, len(lines))]...)
			for k, b := range body { // the fence's own indent is no part of the code
				cut := 0
				for cut < indent && cut < len(b) && b[cut] == ' ' {
					cut++
				}
				body[k] = b[cut:]
			}
			var segs [][]seg
			if lexer := lexerFor(lang); lexer != nil && len(body) > 0 {
				segs = tokenise(lexer, body)
			}
			if lang != "" {
				line(n, n, []seg{{" " + lang, sMuted}}, row{code: true, fixed: true})
			}
			for k, text := range body {
				s := []seg{{Text: " " + text}}
				if segs != nil {
					s = append([]seg{{Text: " "}}, segs[k]...)
				}
				line(n+1+k, n+1+k, s, row{code: true, fixed: true})
			}
			i = min(end+1, len(lines))
		case headingRe.MatchString(l):
			m := headingRe.FindStringSubmatch(l)
			level := len(m[1])
			st := headingStyles[min(level, len(headingStyles))-1]
			gap()
			block(n, n, nil, inline(m[2], st), row{stop: true})
			index = append(index, entry{label: strings.Repeat("  ", level-1) + plain(m[2]), path: path, line: n})
			i++
		case ruleRe.MatchString(l):
			line(n, n, []seg{{strings.Repeat("─", max(8, width)), sMuted}}, row{})
			i++
		case quoteRe.MatchString(l):
			text := quoteRe.FindStringSubmatch(l)[1]
			bar := []seg{{"│ ", sMuted}}
			if a := alertRe.FindStringSubmatch(text); a != nil {
				st := lipgloss.NewStyle().Foreground(alertColors[a[1]]).Bold(true)
				line(n, n, []seg{{"│ ", st}, {strings.ToUpper(a[1][:1]) + strings.ToLower(a[1][1:]), st}}, row{})
			} else {
				for _, w := range wrapSegs(inline(text, sPlain.Italic(true)), width-2, 0) {
					line(n, n, append(append([]seg{}, bar...), w...), row{})
				}
			}
			i++
		case isTable(lines, i):
			end := i
			for end < len(lines) && strings.TrimSpace(lines[end]) != "" && strings.Contains(lines[end], "|") {
				end++
			}
			for k, r := range table(lines[i:end]) {
				line(n+k, n+k, r, row{fixed: true})
			}
			i = end
		case itemRe.MatchString(l):
			m := itemRe.FindStringSubmatch(l)
			end := i + 1
			text := m[4]
			for end < len(lines) && !starts(lines[end]) {
				text += " " + strings.TrimSpace(lines[end])
				end++
			}
			indent := strings.Repeat(" ", runewidth.StringWidth(strings.ReplaceAll(m[1], "\t", "    ")))
			bullet := "• "
			if m[2] != "-" && m[2] != "*" && m[2] != "+" {
				bullet = m[2] + " "
			}
			prefix := []seg{{indent + bullet, sAccent}}
			st := sPlain
			switch strings.TrimSpace(m[3]) {
			case "[ ]":
				prefix = append(prefix, seg{"☐ ", sMuted})
			case "[x]", "[X]":
				prefix = append(prefix, seg{"☑ ", lipgloss.NewStyle().Foreground(theme.Green)})
				st = sMuted
			}
			block(n, end, prefix, inline(text, st), row{})
			i = end
		default:
			end := i + 1
			text := strings.TrimSpace(l)
			level := 0
			for end < len(lines) {
				if m := setextRe.FindStringSubmatch(lines[end]); m != nil { // the paragraph was a heading
					level = 1
					if m[1][0] == '-' {
						level = 2
					}
					break
				}
				if starts(lines[end]) {
					break
				}
				text += " " + strings.TrimSpace(lines[end])
				end++
			}
			if level == 0 {
				block(n, end, nil, inline(text, sPlain), row{})
				i = end
				break
			}
			gap()
			block(n, end+1, nil, inline(text, headingStyles[level-1]), row{stop: true})
			index = append(index, entry{label: strings.Repeat("  ", level-1) + plain(text), path: path, line: n})
			i = end + 1
		}
	}
	for len(rows) > 0 && rows[len(rows)-1].kind == rowGap {
		rows = rows[:len(rows)-1]
	}
	return rows, index
}

// isTable reports whether lines[i] is the header row of a table: a row with a bar, then a separator line. A table
// written without outer bars needs a bar in its separator, so a lone "---" stays a rule or a heading's underline.
func isTable(lines []string, i int) bool {
	if i+1 >= len(lines) || !strings.Contains(lines[i], "|") || !tableSep.MatchString(lines[i+1]) {
		return false
	}
	return strings.HasPrefix(strings.TrimSpace(lines[i]), "|") || strings.Contains(lines[i+1], "|")
}

// table is the rows of a Markdown table, its columns aligned; the separator line becomes a rule.
func table(lines []string) [][]seg {
	cells := make([][][]seg, len(lines))
	var widths []int
	for i, l := range lines {
		if i == 1 {
			continue // the separator
		}
		l = strings.TrimSpace(l)
		l = strings.TrimSuffix(strings.TrimPrefix(l, "|"), "|")
		st := sPlain
		if i == 0 {
			st = sPlain.Bold(true)
		}
		for j, cell := range splitCells(l) {
			segs := inline(strings.TrimSpace(cell), st)
			cells[i] = append(cells[i], segs)
			if j == len(widths) {
				widths = append(widths, 0)
			}
			widths[j] = max(widths[j], segsWidth(segs))
		}
	}
	out := make([][]seg, len(lines))
	for i := range lines {
		if i == 1 {
			var parts []string
			for _, w := range widths {
				parts = append(parts, strings.Repeat("─", w))
			}
			out[i] = []seg{{strings.Join(parts, "─┼─"), sMuted}}
			continue
		}
		for j, w := range widths {
			if j > 0 {
				out[i] = append(out[i], seg{" │ ", sMuted})
			}
			used := 0
			if j < len(cells[i]) {
				out[i] = append(out[i], cells[i][j]...)
				used = segsWidth(cells[i][j])
			}
			out[i] = append(out[i], seg{Text: strings.Repeat(" ", w-used)})
		}
	}
	return out
}

// splitCells splits a table row at its bars, except escaped ones and those in code.
func splitCells(l string) []string {
	var out []string
	var cur strings.Builder
	code := false
	for i := 0; i < len(l); i++ {
		switch {
		case l[i] == '\\' && i+1 < len(l) && l[i+1] == '|':
			cur.WriteByte('|')
			i++
		case l[i] == '`':
			code = !code
			cur.WriteByte(l[i])
		case l[i] == '|' && !code:
			out = append(out, cur.String())
			cur.Reset()
		default:
			cur.WriteByte(l[i])
		}
	}
	return append(out, cur.String())
}

// plain is s without its Markdown marks.
func plain(s string) string {
	var b strings.Builder
	for _, sg := range inline(s, sPlain) {
		b.WriteString(sg.Text)
	}
	return b.String()
}

// inline is s as styled runs: code, bold, italic, strikethrough, links and images, over the style base.
func inline(s string, base lipgloss.Style) []seg {
	var out []seg
	var lit strings.Builder
	flush := func() {
		if lit.Len() > 0 {
			out = append(out, seg{lit.String(), base})
			lit.Reset()
		}
	}
	wordBefore := func(i int) bool {
		r, _ := utf8.DecodeLastRuneInString(s[:i])
		return unicode.IsLetter(r) || unicode.IsDigit(r)
	}
	// closing finds delim after from, with text between that doesn't start or end in a space.
	closing := func(from int, delim string) int {
		for j := from; j < len(s); j++ {
			k := strings.Index(s[j:], delim)
			if k < 0 {
				return -1
			}
			j += k
			if j > from && s[j-1] != ' ' && s[j-1] != '\\' && s[from] != ' ' {
				return j
			}
		}
		return -1
	}
	for i := 0; i < len(s); {
		rest := s[i:]
		switch {
		case rest[0] == '\\' && len(rest) > 1 && strings.ContainsRune("\\`*_{}[]()#+-.!|~<>", rune(rest[1])):
			lit.WriteByte(rest[1])
			i += 2
			continue
		case rest[0] == '`':
			n := len(rest) - len(strings.TrimLeft(rest, "`"))
			if j := strings.Index(rest[n:], rest[:n]); j >= 0 {
				flush()
				out = append(out, seg{strings.TrimSpace(rest[n : n+j]), sCode.Inherit(base)})
				i += n + j + n
				continue
			}
		case strings.HasPrefix(rest, "**") || (strings.HasPrefix(rest, "__") && !wordBefore(i)):
			if j := closing(i+2, rest[:2]); j > i+2 {
				flush()
				out = append(out, inline(s[i+2:j], base.Bold(true))...)
				i = j + 2
				continue
			}
		case strings.HasPrefix(rest, "~~"):
			if j := closing(i+2, "~~"); j > i+2 {
				flush()
				out = append(out, inline(s[i+2:j], base.Strikethrough(true))...)
				i = j + 2
				continue
			}
		case rest[0] == '*' || (rest[0] == '_' && !wordBefore(i)):
			if j := closing(i+1, rest[:1]); j > i+1 {
				flush()
				out = append(out, inline(s[i+1:j], base.Italic(true))...)
				i = j + 1
				continue
			}
		case rest[0] == '!' && strings.HasPrefix(rest, "!["):
			if text, _, n := link(rest[1:]); n > 0 {
				flush()
				out = append(out, seg{"[image: " + text + "]", sMuted})
				i += 1 + n
				continue
			}
		case rest[0] == '[':
			if text, url, n := link(rest); n > 0 {
				flush()
				if text == "" {
					text = url
				}
				out = append(out, inline(text, sLink)...)
				i += n
				continue
			}
		case rest[0] == '<':
			if j := strings.IndexByte(rest, '>'); j > 0 && (strings.HasPrefix(rest, "<http://") || strings.HasPrefix(rest, "<https://")) {
				flush()
				out = append(out, seg{rest[1:j], sLink})
				i += j + 1
				continue
			}
		}
		lit.WriteByte(rest[0])
		i++
	}
	flush()
	return out
}

// link reads [text](url) at the start of s: its parts and how many bytes it takes, 0 when s starts with none.
func link(s string) (text, url string, n int) {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				if i+1 >= len(s) || s[i+1] != '(' {
					return "", "", 0
				}
				j := strings.IndexByte(s[i+1:], ')')
				if j < 0 {
					return "", "", 0
				}
				return s[1:i], s[i+2 : i+1+j], i + 1 + j + 1
			}
		}
	}
	return "", "", 0
}
