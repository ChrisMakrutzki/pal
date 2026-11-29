package host

// Programs is what runs in the foreground of an app's terminals, and typing a line into one: what finding and
// restarting the claudes of an app needs.
type Programs interface {
	Name() string // the app as a person calls it
	Foregrounds() ([]Foreground, error)
	TypeLine(terminal, line string) error
}

// Foreground is a program in the foreground of a terminal.
type Foreground struct {
	Terminal string
	PID      int
}
