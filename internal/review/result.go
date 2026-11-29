// Package review is pal's viewer for what an agent wants a person to look at: a diff (unified, changed words
// marked) or a Markdown document (a plan, notes). The person reads it, may comment on lines, and closes it with a
// verdict; the Result is what the agent gets back.
package review

import (
	"fmt"
	"strings"
)

// Verdicts.
const (
	Approved = "approved" // go ahead; comments, if any, are notes
	Changes  = "changes"  // the comments are to be worked through first
	Closed   = "closed"   // looked at and closed without saying either
)

// Comment is a person's note on one line or a range of lines.
type Comment struct {
	ID   string `json:"id"`
	Path string `json:"path"`
	// Side is "-" when the lines only exist on the old side of a diff, so Line and End count the old file's lines.
	Side string `json:"side,omitempty"`
	Line int    `json:"line"`
	End  int    `json:"end,omitempty"` // last line of a range; 0 for a single line
	Code string `json:"code"`          // the commented lines
	Text string `json:"text"`

	gone bool // the content no longer has Code anywhere: the box stands apart, not under some other line
}

// Result is how a review ended.
type Result struct {
	Verdict  string    `json:"verdict"`
	Comments []Comment `json:"comments,omitempty"`
}

// location is how a comment is cited: path:line or path:line-end, marking lines that only exist on the old side.
func (c Comment) location() string {
	loc := fmt.Sprintf("%s:%d", c.Path, c.Line)
	if c.End != 0 {
		loc += fmt.Sprintf("-%d", c.End)
	}
	if c.Side == "-" {
		loc += " (removed)"
	}
	return loc
}

// Text is the result for a person or a prompt: the verdict, then each comment with the lines it is about.
func (r Result) Text() string {
	var b strings.Builder
	switch r.Verdict {
	case Approved:
		b.WriteString("approved")
	case Changes:
		b.WriteString("changes requested")
	default:
		b.WriteString("closed without a verdict")
	}
	if n := len(r.Comments); n == 1 {
		b.WriteString(", 1 comment")
	} else if n > 1 {
		fmt.Fprintf(&b, ", %d comments", n)
	}
	for _, c := range r.Comments {
		text, more, _ := strings.Cut(c.Text, "\n")
		fmt.Fprintf(&b, "\n[%s] %s: %s", c.ID, c.location(), text)
		if more != "" {
			quote(&b, more, "")
		}
		if strings.TrimSpace(c.Code) != "" {
			quote(&b, c.Code, "> ")
		}
	}
	return b.String()
}

func quote(b *strings.Builder, text, prefix string) {
	for _, l := range strings.Split(text, "\n") {
		fmt.Fprintf(b, "\n    %s%s", prefix, l)
	}
}
