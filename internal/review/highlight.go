package review

import (
	"regexp"
	"strings"

	"github.com/ChrisMakrutzki/pal/theme"
	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"
)

// Syntax colours, from the terminal's palette; a token type without an entry falls back to its subcategory, then
// its category, then plain text.
var syntax = map[chroma.TokenType]lipgloss.TerminalColor{
	chroma.Keyword:           theme.Purple,
	chroma.KeywordType:       theme.Cyan,
	chroma.KeywordConstant:   theme.Yellow,
	chroma.NameFunction:      theme.Accent,
	chroma.NameBuiltin:       theme.Cyan,
	chroma.NameClass:         theme.Yellow,
	chroma.NameDecorator:     theme.Yellow,
	chroma.NameAttribute:     theme.Yellow,
	chroma.NameTag:           theme.Red,
	chroma.NameConstant:      theme.Yellow,
	chroma.LiteralString:     theme.Green,
	chroma.LiteralNumber:     theme.Yellow,
	chroma.Comment:           theme.Muted,
	chroma.CommentPreproc:    theme.Purple,
	chroma.Operator:          theme.Cyan,
	chroma.GenericHeading:    theme.Accent,
	chroma.GenericSubheading: theme.Accent,
	chroma.GenericEmph:       theme.Yellow,
	chroma.GenericStrong:     theme.Yellow,
}

func styleFor(t chroma.TokenType) lipgloss.Style {
	for _, k := range []chroma.TokenType{t, t.SubCategory(), t.Category()} {
		if c, ok := syntax[k]; ok {
			return lipgloss.NewStyle().Foreground(c)
		}
	}
	return lipgloss.NewStyle()
}

// lexerFor is the lexer for a file name or a code block's language; nil when chroma knows none.
func lexerFor(name string) chroma.Lexer {
	l := lexers.Match(name)
	if l == nil {
		l = lexers.Get(name)
	}
	if l == nil {
		return nil
	}
	return chroma.Coalesce(l)
}

// highlight fills Segs for every line of f. Each side of a hunk (context plus removed, context plus added) is
// tokenised as one text, so strings and comments spanning lines keep their colour.
func highlight(f *fileDiff) {
	name := f.Path
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		name = name[i+1:]
	}
	lexer := lexerFor(name)
	if lexer == nil {
		return
	}
	for hi := range f.Hunks {
		lines := f.Hunks[hi].Lines
		for _, side := range []byte{'-', '+'} {
			var idx []int
			var text []string
			for i, l := range lines {
				if l.Kind == ' ' || l.Kind == side {
					idx = append(idx, i)
					text = append(text, l.Text)
				}
			}
			if len(idx) == 0 {
				continue
			}
			segs := tokenise(lexer, text)
			for j, i := range idx {
				if lines[i].Kind != ' ' || side == '+' { // context lines take the new side's colours
					lines[i].Segs = segs[j]
				}
			}
		}
	}
}

// tokenise is the coloured segments of each of lines, read as one text; on a lexer error every line stays plain.
func tokenise(lexer chroma.Lexer, lines []string) [][]seg {
	out := make([][]seg, len(lines))
	it, err := lexer.Tokenise(nil, strings.Join(lines, "\n")+"\n")
	if err != nil {
		for i, l := range lines {
			out[i] = []seg{{Text: l}}
		}
		return out
	}
	line := 0
	for tok := it(); tok != chroma.EOF && line < len(lines); tok = it() {
		st := styleFor(tok.Type)
		for pi, p := range strings.Split(tok.Value, "\n") {
			if pi > 0 {
				line++
			}
			if p != "" && line < len(lines) {
				out[line] = append(out[line], seg{p, st})
			}
		}
	}
	return out
}

var wordRe = regexp.MustCompile(`[\pL\pN_]+|\s+|.`)

// markWords marks, in every changed line of f that replaces another, the words that differ: the runs of removed
// lines and the added lines right after them are paired in order.
func markWords(f *fileDiff) {
	for hi := range f.Hunks {
		lines := f.Hunks[hi].Lines
		for i := 0; i < len(lines); {
			if lines[i].Kind != '-' {
				i++
				continue
			}
			del := i
			for i < len(lines) && lines[i].Kind == '-' {
				i++
			}
			add := i
			for i < len(lines) && lines[i].Kind == '+' {
				i++
			}
			for k := 0; k < min(add-del, i-add); k++ {
				lines[del+k].Marks, lines[add+k].Marks = wordDiff(lines[del+k].Text, lines[add+k].Text)
			}
		}
	}
}

// wordDiff is the columns of a and b holding the words the other lacks. Lines with too little in common get none:
// the whole line is the change.
func wordDiff(a, b string) (am, bm []span) {
	x, y := wordRe.FindAllString(a, -1), wordRe.FindAllString(b, -1)
	if len(x) == 0 || len(y) == 0 || len(x) > 400 || len(y) > 400 {
		return nil, nil
	}
	// longest common subsequence of the words
	lcs := make([][]int, len(x)+1)
	for i := range lcs {
		lcs[i] = make([]int, len(y)+1)
	}
	for i := len(x) - 1; i >= 0; i-- {
		for j := len(y) - 1; j >= 0; j-- {
			if x[i] == y[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	keepX, keepY := make([]bool, len(x)), make([]bool, len(y))
	common, total := 0, 0
	for i, j := 0, 0; i < len(x) && j < len(y); {
		switch {
		case x[i] == y[j]:
			keepX[i], keepY[j] = true, true
			if strings.TrimSpace(x[i]) != "" {
				common += len(x[i])
			}
			i, j = i+1, j+1
		case lcs[i+1][j] >= lcs[i][j+1]:
			i++
		default:
			j++
		}
	}
	for _, w := range append(append([]string{}, x...), y...) {
		if strings.TrimSpace(w) != "" {
			total += len(w)
		}
	}
	if total == 0 || common*2*100/total < 40 {
		return nil, nil
	}
	return spans(x, keepX), spans(y, keepY)
}

// spans is the columns of the words not kept, neighbours joined; leading and trailing space is no change to mark.
func spans(words []string, keep []bool) []span {
	var out []span
	col := 0
	for i, w := range words {
		n := runewidth.StringWidth(w)
		if !keep[i] {
			if k := len(out); k > 0 && out[k-1].hi == col {
				out[k-1].hi = col + n
			} else if strings.TrimSpace(w) != "" || (i > 0 && i < len(words)-1) {
				out = append(out, span{col, col + n})
			}
		}
		col += n
	}
	return out
}
