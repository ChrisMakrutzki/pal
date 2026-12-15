// Package kit holds what the app adapters under host share: running their CLIs, quoting for a shell, reading
// claude's status. It is internal to host, so it is no part of the adapter contract.
package kit

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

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
// blocked, idle) and since when, "" when pid is no claude.
func ClaudeStatus(pid int) (string, time.Time) {
	home, _ := os.UserHomeDir()
	b, err := os.ReadFile(filepath.Join(home, ".claude", "sessions", fmt.Sprintf("%d.json", pid)))
	if err != nil {
		return "", time.Time{}
	}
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
