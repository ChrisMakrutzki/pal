package host

import "time"

// Place is a terminal to jump to: a pane of a tab (window) of a space (session, workspace).
type Place struct {
	ID    string `json:"id"` // what Jump takes
	Space string `json:"space"`
	Tab   string `json:"tab"`
	// TabUnnamed: Tab is a name the app made up, which says nothing about the tab.
	TabUnnamed bool      `json:"-"`
	Name       string    `json:"name,omitempty"` // the pane's own name, when it has one
	Dir        string    `json:"dir,omitempty"`
	Agent      string    `json:"agent,omitempty"`  // e.g. claude; empty for a plain shell
	Status     string    `json:"status,omitempty"` // an agent's: working, blocked, done or idle
	Since      time.Time `json:"since,omitzero"`   // when the agent's status last changed, where the app tells
	Current    bool      `json:"current,omitempty"`
}

// NeedsYou: a blocked agent waits for an answer, a done one for a look.
func (p Place) NeedsYou() bool { return p.Status == "blocked" || p.Status == "done" }

// Places lists the terminals of an app and jumps to one.
type Places interface {
	Places() ([]Place, error)
	Jump(id string) error
}
