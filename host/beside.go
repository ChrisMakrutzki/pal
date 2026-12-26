package host

// Besides shows a program where the person sees it while they talk to the agent pal runs for: in a pane next to
// the agent's. It closes when the program ends.
type Besides interface {
	Beside(label, dir string, argv []string) error
}
