package host

import (
	"fmt"

	"github.com/ChrisMakrutzki/pal/run"
)

// Beyond spaces (Host), an app has capabilities: tabs to run things in, terminals to jump to, agents to talk to,
// programs to restart, a place beside this terminal. A host has one when it implements the With… interface; the
// plain terminal only has tabs. The …For functions are how the rest of pal asks, so nothing switches on a host's
// name.

// Terminals is what running configurations needs from an app.
type Terminals = run.Terminals

// WithTerminals is an app with tabs to run things in.
type WithTerminals interface{ Terminals() Terminals }

// WithSpaceTerminals is an app whose run tabs can go into a space other than the one pal runs in: the space with the
// id Find returns.
type WithSpaceTerminals interface{ TerminalsIn(space string) Terminals }

// WithPlaces is an app with terminals to jump to.
type WithPlaces interface{ Places() Places }

// WithAgents is an app with agents to talk to.
type WithAgents interface{ Agents() Agents }

// WithPrograms is an app that says what runs in its terminals.
type WithPrograms interface{ Programs() Programs }

// WithSession is an app that acts in one of its sessions.
type WithSession interface{ Session() string }

// WithBeside is an app that shows a program beside this terminal some other way than in a tab of the space.
type WithBeside interface{ Beside() Besides }

// IsApp reports whether h is a terminal app: it has spaces, unlike the plain terminal.
func IsApp(h Host) bool {
	_, none := h.(None)
	return !none
}

// SessionOf is the session h acts in; "" for an app without sessions and the plain terminal.
func SessionOf(h Host) string {
	if w, ok := h.(WithSession); ok {
		return w.Session()
	}
	return ""
}

// TerminalsFor is the run tabs of the app h (in its current space), or with no app this terminal (foreground) or
// the background.
func TerminalsFor(h Host, foreground bool) Terminals {
	if w, ok := h.(WithTerminals); ok {
		return w.Terminals()
	}
	return &NoneTerminals{Foreground: foreground}
}

// TerminalsAt is the run tabs of the space h shows dir in; TerminalsFor when h has no such space, can't run tabs in
// another space, or can't say (Find fails).
func TerminalsAt(h Host, dir string, foreground bool) Terminals {
	if w, ok := h.(WithSpaceTerminals); ok {
		if id, err := h.Find(dir); err == nil && id != "" {
			return w.TerminalsIn(id)
		}
	}
	return TerminalsFor(h, foreground)
}

// PlacesFor is h's places; the plain terminal has none.
func PlacesFor(h Host) (Places, error) {
	if w, ok := h.(WithPlaces); ok {
		return w.Places(), nil
	}
	return nil, fmt.Errorf("no terminal app to jump in")
}

// AgentsFor is h's agents; the plain terminal has none.
func AgentsFor(h Host) (Agents, error) {
	if w, ok := h.(WithAgents); ok {
		return w.Agents(), nil
	}
	return nil, fmt.Errorf("no terminal app with agents to talk to")
}

// ProgramsFor is what runs in h's terminals; the plain terminal knows none.
func ProgramsFor(h Host) (Programs, error) {
	if w, ok := h.(WithPrograms); ok {
		return w.Programs(), nil
	}
	return nil, fmt.Errorf("no terminal app whose programs to find")
}

// Detacher is terminals that may have started a command detached from any terminal: its pid and log, zero when it
// ran in the foreground.
type Detacher interface {
	Detached() (pid int, log string)
}

// TabIDs is terminals that say which terminal a command run in a tab went to: its place id, what Places and Agents
// take.
type TabIDs interface {
	RunInTabID(label, dir, command string) (id string, err error) // RunInTab with closeOnExit false
}

// TabTerminals is terminals that find the terminal of a tab: the place id (see Places) of the tab labelled label
// (see run.IsTab) in the current space, "" when there is none. A tab just made may take a moment to show up.
type TabTerminals interface {
	TabTerminal(label string) (string, error)
}

// WithMachines is an app that reaches the user's other machines.
type WithMachines interface {
	// RunOn runs argv on machine, its programs found on the PATH of the login shell there, and returns what argv
	// wrote and its exit status. err is for a machine argv could not be run on.
	RunOn(machine string, argv []string) (Ran, error)
}

// Ran is what a command run on another machine wrote, and its exit status.
type Ran struct {
	Stdout, Stderr []byte
	Code           int
}

// RunOn runs argv on machine through the app h; the plain terminal reaches no other machine.
func RunOn(h Host, machine string, argv []string) (Ran, error) {
	if w, ok := h.(WithMachines); ok {
		return w.RunOn(machine, argv)
	}
	return Ran{}, fmt.Errorf("--on: no terminal app to reach %s through (Rex, the herdr app)", machine)
}
