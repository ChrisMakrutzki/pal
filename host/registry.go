package host

import (
	"fmt"
	"slices"
	"strings"
)

// Adapter is a terminal app as its package registers it: what --host calls it, how pal tells it runs inside it,
// and how to make its Host.
type Adapter struct {
	Name string
	// Order is where detection looks for the app among the others: lower first, for when the environment says
	// pal runs inside more than one.
	Order int
	Here  func() bool          // pal runs inside the app
	New   func(o Options) Host // the app's Host, set up with o
	// Sessions reports whether the app has sessions for --session to name; an app without refuses the option.
	Sessions bool
}

// Options are what the command line tells the app, each used by the apps it means something to.
type Options struct {
	Session string // --session: the app's session to act in, instead of the one pal runs in
}

// adapters are the registered apps, in Order.
var adapters []Adapter

// Register adds an app; its package calls it from init, and the binary picks its apps by importing their packages.
func Register(a Adapter) {
	if a.Name == "" || a.Name == "none" || a.Here == nil || a.New == nil {
		panic(fmt.Sprintf("host: bad adapter %q", a.Name))
	}
	for _, x := range adapters {
		if x.Name == a.Name {
			panic("host: " + a.Name + " registered twice")
		}
	}
	adapters = append(adapters, a)
	slices.SortStableFunc(adapters, func(x, y Adapter) int { return x.Order - y.Order })
}

// Apps are the registered apps' names, in the order detection looks for them.
func Apps() []string {
	var out []string
	for _, a := range adapters {
		out = append(out, a.Name)
	}
	return out
}

// Names are the hosts --host takes: the apps and none.
func Names() []string { return append(Apps(), "none") }

// Detect picks the app from the environment, or the named one. name may list several, comma-separated, tried in
// order: "auto,<app>" is the app pal runs in, else that app.
func Detect(name string, o Options) (Host, error) { return detect(name, o, false) }

// DetectOrNone is Detect, with None for a plain terminal instead of an error. "none" names it explicitly.
func DetectOrNone(name string, o Options) (Host, error) { return detect(name, o, true) }

// detect tries name's choices in order; with orNone, "none" names the plain terminal, and it is what is left when
// no app is detected.
func detect(name string, o Options, orNone bool) (Host, error) {
	none := func() (Host, error) {
		if o.Session != "" {
			return nil, fmt.Errorf("--session: a plain terminal has no sessions")
		}
		return None{}, nil
	}
	for _, n := range strings.Split(name, ",") {
		n = strings.TrimSpace(n)
		var found *Adapter
		for i, a := range adapters {
			if a.Name == n || (n == "" || n == "auto") && a.Here() {
				found = &adapters[i]
				break
			}
		}
		switch {
		case found != nil:
			if o.Session != "" && !found.Sessions {
				return nil, fmt.Errorf("--session: %s has no sessions", found.Name)
			}
			return found.New(o), nil
		case n == "none" && orNone:
			return none()
		case n != "" && n != "auto":
			return nil, fmt.Errorf("unknown host %q (%s)", n, strings.Join(Names(), ", "))
		}
	}
	if orNone {
		return none()
	}
	return nil, fmt.Errorf("not inside a terminal app (%s): pass --host", strings.Join(Apps(), ", "))
}
