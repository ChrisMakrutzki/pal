// Package host opens, finds and closes spaces in the terminal app pal runs in. Each app is an adapter in its own
// package that registers itself (see Register); this package holds what is the same for every app.
package host

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/ChrisMakrutzki/pal/core"
	"github.com/ChrisMakrutzki/pal/host/internal/kit"
)

// Tab is one tab of a new space: a shell in the space's folder that runs Command, if any, as if typed.
type Tab struct {
	Name    string
	Command string
}

// Spec is a space to create. The first tab is the one that gets focus.
type Spec struct {
	Name string
	Dir  string
	Tabs []Tab
	// Agent, if set, starts in the first tab instead of its Command, with Task as its first message.
	Agent []string
	Task  string
	// NoFocus leaves the app showing what it shows; the new space waits in the background.
	NoFocus bool
}

// FirstCommand is what the first tab runs: the agent with its task, or the tab's command.
func (s Spec) FirstCommand() (string, error) {
	if len(s.Agent) == 0 {
		return s.Tabs[0].Command, nil
	}
	parts := make([]string, len(s.Agent))
	for i, a := range s.Agent {
		parts[i] = kit.ShellQuote(a)
	}
	cmd := strings.Join(parts, " ")
	if s.Task == "" {
		return cmd, nil
	}
	f, err := saveTask(filepath.Base(s.Dir), s.Task) // the folder's name: the space's name can carry a mark
	if err != nil {
		return "", err
	}
	return cmd + ` "$(cat ` + kit.ShellQuote(f) + `)"`, nil
}

// saveTask keeps the task in a file the typed agent command reads, so it needn't be quoted onto the command line.
// The folder keeps pal's first name.
func saveTask(name, task string) (string, error) {
	dir := core.StatePath("wtspace", "tasks")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, name+"-*.md")
	if err != nil {
		return "", err
	}
	defer f.Close()
	_, err = f.WriteString(task)
	return f.Name(), err
}

// NotShownError is a space that exists but that the app could not be made to show.
type NotShownError struct{ Err error }

func (e *NotShownError) Error() string { return "space not shown: " + e.Err.Error() }
func (e *NotShownError) Unwrap() error { return e.Err }

// Host is a terminal app's spaces. What else an app can do it offers as capabilities (see capabilities.go).
type Host interface {
	Name() string
	// Find returns the id of the space showing dir, or "" when none does.
	Find(dir string) (string, error)
	// Focus shows the space.
	Focus(id string) error
	// Create makes the space and shows it, unless the spec says NoFocus.
	Create(s Spec) (string, error)
	// Close ends the space and its terminals.
	Close(id string) error
}
