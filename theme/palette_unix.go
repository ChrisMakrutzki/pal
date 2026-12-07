//go:build unix

package theme

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/charmbracelet/x/term"
	"github.com/lucasb-eyer/go-colorful"
	"golang.org/x/sys/unix"
)

// cursorReport ends the answers: every terminal answers the cursor position query, after any OSC 4 answers.
var cursorReport = regexp.MustCompile(`\x1b\[\d+;\d+R`)

// queryPalette asks the terminal on stdout for ANSI colours 0–15, as termenv asks for the background: OSC 4
// queries, then a cursor position query whose answer says the terminal is done. A terminal that doesn't know OSC 4
// only answers the last; nil when pal can't ask (no terminal, in the background, a multiplexer).
func queryPalette() map[int]colorful.Color {
	t := os.Getenv("TERM")
	if strings.HasPrefix(t, "screen") || strings.HasPrefix(t, "tmux") || strings.HasPrefix(t, "dumb") {
		return nil
	}
	fd := int(os.Stdout.Fd())
	if !term.IsTerminal(uintptr(fd)) {
		return nil
	}
	if pg, err := unix.IoctlGetInt(fd, unix.TIOCGPGRP); err != nil || pg != unix.Getpgrp() {
		return nil // in the background, the terminal isn't ours to ask
	}
	st, err := term.MakeRaw(uintptr(fd))
	if err != nil {
		return nil
	}
	defer term.Restore(uintptr(fd), st)
	var q strings.Builder
	for n := range 16 {
		fmt.Fprintf(&q, "\x1b]4;%d;?\x1b\\", n)
	}
	q.WriteString("\x1b[6n")
	if _, err := os.Stdout.WriteString(q.String()); err != nil {
		return nil
	}
	var got []byte
	buf := make([]byte, 256)
	deadline := time.Now().Add(2 * time.Second)
	for !cursorReport.Match(got) && len(got) < 4096 {
		left := time.Until(deadline)
		if left <= 0 {
			break
		}
		var fds unix.FdSet
		fds.Set(fd)
		tv := unix.NsecToTimeval(int64(left))
		if n, err := unix.Select(fd+1, &fds, nil, nil, &tv); err == unix.EINTR {
			continue
		} else if err != nil || n == 0 {
			break
		}
		n, err := os.Stdout.Read(buf)
		if err != nil {
			break
		}
		got = append(got, buf[:n]...)
	}
	return parsePalette(string(got))
}
