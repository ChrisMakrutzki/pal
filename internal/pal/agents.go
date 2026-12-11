package pal

import (
	"fmt"
	"text/tabwriter"
	"time"

	"github.com/ChrisMakrutzki/pal/host"
)

// AgentState is an agent as agent.list reports it.
type AgentState struct {
	ID       string    `json:"id"` // the place id the other agent commands take
	Label    string    `json:"label"`
	Agent    string    `json:"agent"`
	Status   string    `json:"status"`
	Since    time.Time `json:"since,omitzero"` // when the status last changed, where the app tells
	NeedsYou bool      `json:"needs_you,omitempty"`
	Dir      string    `json:"dir,omitempty"`
	Current  bool      `json:"current,omitempty"` // the terminal pal runs in
}

// AgentResult is what agent.send and agent.wait report.
type AgentResult struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	// NeedsYou is true exactly when the agent stopped blocked on a prompt or question. Unlike agent list's needs_you
	// it leaves out done: a finished turn is what a wait is for, not something for the user.
	NeedsYou bool `json:"needs_you,omitempty"`
}

// agentPlaces are the places with an agent, in places' order (needs-you first).
func agentPlaces(c *Ctx) ([]host.Place, error) {
	p, err := host.PlacesFor(c.Host)
	if err != nil {
		return nil, err
	}
	ps, err := p.Places()
	if err != nil {
		return nil, err
	}
	var out []host.Place
	for _, x := range ps {
		if x.Agent != "" {
			out = append(out, x)
		}
	}
	rankPlaces(out)
	return out, nil
}

// AgentList is what agent.list reports.
type AgentList []AgentState

func (l AgentList) Text() string {
	if len(l) == 0 {
		return "no agents"
	}
	return table(func(w *tabwriter.Writer) {
		for _, a := range l {
			mark := ""
			if a.NeedsYou {
				mark = "needs you"
			}
			fmt.Fprintf(w, "%s\t%s\t%s %s\t%s\n", a.ID, a.Label, a.Agent, a.Status, mark)
		}
	})
}

func (r AgentResult) Text() string {
	if r.NeedsYou {
		return r.ID + ": " + r.Status + ", needs you"
	}
	return r.ID + ": " + r.Status
}

func agentList(c *Ctx, s *Step) (any, error) {
	ps, err := agentPlaces(c)
	if err != nil {
		return nil, err
	}
	out := AgentList{}
	for _, x := range ps {
		out = append(out, AgentState{ID: x.ID, Label: placeLabel(x), Agent: x.Agent, Status: x.Status, Since: x.Since,
			NeedsYou: x.NeedsYou(), Dir: x.Dir, Current: x.Current})
	}
	return out, nil
}

func agentCandidates(c *Ctx) ([]Candidate, error) {
	ps, err := agentPlaces(c)
	if err != nil {
		return nil, err
	}
	var out []Candidate
	for _, x := range ps {
		out = append(out, Candidate{Value: x.ID, Label: placeLabel(x), Detail: placeDetail(x), Kind: "agent"})
	}
	return out, nil
}

func agentSend(c *Ctx, s *Step) (any, error) {
	a, err := host.AgentsFor(c.Host)
	if err != nil {
		return nil, err
	}
	id := s.Str("agent")
	if err := a.Send(id, s.Str("text")); err != nil {
		return nil, err
	}
	if !s.Bool("wait") {
		st, _ := a.Status(id)
		return AgentResult{ID: id, Status: st, NeedsYou: st == "blocked"}, nil
	}
	timeout, err := s.Seconds("timeout")
	if err != nil {
		return nil, err
	}
	c.progress("waiting for its turn to end")
	st, err := host.WaitAgent(a, id, true, timeout)
	return AgentResult{ID: id, Status: st, NeedsYou: st == "blocked"}, err
}

func agentWait(c *Ctx, s *Step) (any, error) {
	a, err := host.AgentsFor(c.Host)
	if err != nil {
		return nil, err
	}
	timeout, err := s.Seconds("timeout")
	if err != nil {
		return nil, err
	}
	st, err := host.WaitAgent(a, s.Str("agent"), s.Bool("after_start"), timeout)
	return AgentResult{ID: s.Str("agent"), Status: st, NeedsYou: st == "blocked"}, err
}

func agentRead(c *Ctx, s *Step) (any, error) {
	lines, err := s.Int("lines", 0)
	if err != nil {
		return nil, err
	}
	a, err := host.AgentsFor(c.Host)
	if err != nil {
		return nil, err
	}
	text, err := a.Read(s.Str("agent"), lines)
	if err != nil {
		return nil, err
	}
	return LogsResult{Name: s.Str("agent"), Output: text}, nil
}
