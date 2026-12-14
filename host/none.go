package host

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/ChrisMakrutzki/pal/core"
	"github.com/ChrisMakrutzki/pal/host/internal/kit"
)

// None is no terminal app: a plain terminal. There are no spaces to find, show or close; creating one only reports
// success, so the caller can cd into the worktree instead.
type None struct{}

func (None) Name() string                    { return "none" }
func (None) Find(dir string) (string, error) { return "", nil }
func (None) Focus(id string) error           { return nil }
func (None) Create(s Spec) (string, error)   { return "", nil }
func (None) Close(id string) error           { return nil }

// NoneTerminals runs commands without a terminal app: in the foreground of this terminal, or detached with their
// output in a log file. It knows no terminals, so stopping falls back to signalling the listener.
type NoneTerminals struct {
	Foreground bool
	// set by a detached RunInTab
	PID int
	Log string
}

func (t *NoneTerminals) RunInTab(label, dir, command string, closeOnExit bool) error {
	sh := os.Getenv("SHELL")
	if sh == "" {
		sh = "/bin/sh"
	}
	cmd := exec.Command(sh, "-c", command)
	cmd.Dir = dir
	if t.Foreground {
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		return cmd.Run()
	}
	t.Log = LogPath(label, dir)
	if err := os.MkdirAll(filepath.Dir(t.Log), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(t.Log, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	fmt.Fprintf(f, "\n--- %s  %s\n", time.Now().Format(time.RFC3339), command)
	cmd.Stdout, cmd.Stderr = f, f
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // outlives pal and the terminal
	if err := cmd.Start(); err != nil {
		return err
	}
	t.PID = cmd.Process.Pid
	return cmd.Process.Release()
}

// Headless reports whether RunInTab runs detached, without a TTY.
func (t *NoneTerminals) Headless() bool { return !t.Foreground }

// Detached is the pid and log of the command RunInTab started in the background.
func (t *NoneTerminals) Detached() (int, string) { return t.PID, t.Log }

func (t *NoneTerminals) Roots() (map[int]string, error) { return map[int]string{}, nil }

func (t *NoneTerminals) Interrupt(terminal string) error {
	return fmt.Errorf("no terminal app to interrupt %s in", terminal)
}

// Read is the detached run's log; a run in the foreground of this terminal has none to read.
func (t *NoneTerminals) Read(label, dir string, lines int) (string, error) {
	b, err := os.ReadFile(LogPath(label, dir))
	if err != nil {
		return "", fmt.Errorf("no log of %q (it runs in the background only when started without a terminal app)", label)
	}
	return kit.Tail(string(b), lines), nil
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// LogPath is where a detached run of label in worktree dir writes its output.
func LogPath(label, dir string) string {
	name := strings.Trim(unsafeName.ReplaceAllString(filepath.Base(dir)+"-"+strings.TrimPrefix(label, "run: "), "-"), "-")
	return core.StatePath("pal", "logs", name+".log")
}
