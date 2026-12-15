// Package kit holds what the app adapters under host share: running their CLIs, quoting for a shell, reading
// claude's status. It is internal to host, so it is no part of the adapter contract.
package kit

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/ChrisMakrutzki/pal/core"
)

// Agents are the agent CLIs pal knows (host.KnownAgents, which says more); here so host/sandbox, which host
// imports by way of run, can tell them too.
var Agents = []string{"claude", "codex", "pi"}

// Call runs a CLI and decodes its JSON stdout into out, when out is non-nil. stdin, if non-empty, is piped in. It is
// a variable so tests can see the commands an adapter runs without the app.
var Call = call

// Output runs a CLI as Call does and returns its stdout as it is, for one that prints no JSON. It is a variable for
// the same reason; Fake replaces it too.
var Output = output

func output(stdin string, name string, args ...string) (string, error) {
	var stderr bytes.Buffer
	cmd := exec.Command(name, args...)
	cmd.Stderr = &stderr
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	b, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("%s %s: %s", name, strings.Join(args, " "), msg)
	}
	return string(b), nil
}

func call(out any, stdin string, name string, args ...string) error {
	s, err := output(stdin, name, args...)
	if err != nil {
		return err
	}
	b := []byte(s)
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(b, out); err != nil {
		return fmt.Errorf("%s %s: %v", name, args[0], err)
	}
	return nil
}

// ShellQuote quotes s for a POSIX shell, leaving it bare when it needs no quotes.
func ShellQuote(s string) string {
	if s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_./=:@%+") == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// KeepOpen wraps command so its tab closes when it ends well or is interrupted, and otherwise stays open on why.
func KeepOpen(command string) string {
	return "(" + command + `); s=$?; case $s in 0|130|143) ;; *) printf '\n[exited %d: Enter closes this tab]' "$s"; read -r _ ;; esac`
}

// LoginShell is the user's shell, to start a tab's program in.
func LoginShell() string {
	if sh := os.Getenv("SHELL"); sh != "" {
		return sh
	}
	return "/bin/zsh"
}

// ClaudeStatus is the status claude records for its process pid (busy → working, waiting on a prompt or question →
// blocked, idle) and since when, "" when pid is no claude. The record is in core.ClaudeDir()/sessions; claude on the
// host writes it, so it is read plainly.
func ClaudeStatus(pid int) (string, time.Time) {
	b, err := os.ReadFile(filepath.Join(core.ClaudeDir(), "sessions", fmt.Sprintf("%d.json", pid)))
	if err != nil {
		return "", time.Time{}
	}
	return statusOf(b)
}

// RecordStatus is the status in claude's session record at path, mapped as ClaudeStatus says, and since when; ""
// when the file can't be read. It is for a record a sandbox's container writes, read as ReadRecord says.
func RecordStatus(path string) (string, time.Time) {
	b, err := ReadRecord(path)
	if err != nil {
		return "", time.Time{}
	}
	return statusOf(b)
}

// statusOf is the status in the session record b, mapped as ClaudeStatus says, and since when; "" when b isn't one.
func statusOf(b []byte) (string, time.Time) {
	var r struct {
		Status  string
		Updated int64 `json:"statusUpdatedAt"`
	}
	if json.Unmarshal(b, &r) != nil {
		return "", time.Time{}
	}
	var since time.Time
	if r.Updated > 0 {
		since = time.UnixMilli(r.Updated)
	}
	switch r.Status {
	case "busy":
		return "working", since
	case "waiting":
		return "blocked", since
	}
	return r.Status, since
}

// maxRecord is the most ReadRecord reads; claude's session records are well under 1 KiB.
const maxRecord = 64 << 10

// ReadRecord reads claude's session record at path: a regular file, not reached through a symlink, of at most
// 64 KiB. A sandbox's records are written from inside its container, so they may be anything: a link to a host file,
// a FIFO (opened without blocking), /dev/zero.
func ReadRecord(path string) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: not a regular file", path)
	}
	b, err := io.ReadAll(io.LimitReader(f, maxRecord+1))
	if err == nil && len(b) > maxRecord {
		err = fmt.Errorf("%s: over %d bytes", path, maxRecord)
	}
	return b, err
}

// Tail keeps the last n lines of s (all when n <= 0).
func Tail(s string, n int) string {
	s = strings.TrimRight(s, "\n")
	if n <= 0 {
		return s
	}
	lines := strings.Split(s, "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// NoTab is err, or when there is none, that the space has no tab labelled label.
func NoTab(label string, err error) error {
	if err != nil {
		return err
	}
	return fmt.Errorf("no %q tab in this space", label)
}
