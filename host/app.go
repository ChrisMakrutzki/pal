package host

import "github.com/ChrisMakrutzki/pal/run"

// Terminals is what running configurations needs from the app.
type Terminals = run.Terminals

// App is Rex as pal uses it: its spaces (sessions), the tabs to run things in, the terminals to jump to, what runs
// in them, and a pane beside this terminal. The rex package is the real one; tests use fakes.
type App interface {
	Host
	// Terminals is the run tabs of the space pal runs in.
	Terminals() Terminals
	// TerminalsIn is the run tabs of the space with the id Find returns.
	TerminalsIn(space string) Terminals
	Places() Places
	Programs() Programs
	Beside() Besides
}
