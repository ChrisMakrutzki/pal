package pal

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/ChrisMakrutzki/pal/core"
	"github.com/ChrisMakrutzki/pal/host"
	"github.com/ChrisMakrutzki/pal/host/sandbox"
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
	// ClaudeDir is the Claude config dir on the host of the sandboxed space Dir is in (see sandbox.ClaudeDir)
	ClaudeDir string `json:"claude_dir,omitempty"`
}

// AgentResult is what agent.send and agent.wait report.
type AgentResult struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	// NeedsYou is true exactly when the agent stopped blocked on a prompt or question. Unlike agent list's needs_you
	// it leaves out done: a finished turn is what a wait is for, not something for the user.
	NeedsYou bool `json:"needs_you,omitempty"`
	// NeededYou is true when the agent was blocked at some point during an agent wait --through-prompts.
	NeededYou bool `json:"needed_you,omitempty"`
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
	if r.NeededYou {
		return r.ID + ": " + r.Status + ", needed you"
	}
	return r.ID + ": " + r.Status
}

func agentList(c *Ctx, s *Step) (any, error) {
	ps, err := agentPlaces(c)
	if err != nil {
		return nil, err
	}
	out := AgentList{}
	lookup := claudeDirLookup()
	for _, x := range ps {
		cd := lookup(x.Dir)
		out = append(out, AgentState{ID: x.ID, Label: placeLabel(x), Agent: x.Agent, Status: x.Status, Since: x.Since,
			NeedsYou: x.NeedsYou(), Dir: x.Dir, Current: x.Current, ClaudeDir: cd})
	}
	dir := s.Str("dir")
	if dir == "~" || strings.HasPrefix(dir, "~/") {
		home, _ := os.UserHomeDir()
		dir = home + dir[1:]
	}
	if dir != "" && !filepath.IsAbs(dir) {
		dir = filepath.Join(c.Dir, dir)
	}
	return filterAgents(out, dir, s.Str("label")), nil
}

// claudeDirOf is sandbox.ClaudeDirOf, a variable so tests can count calls.
var claudeDirOf = sandbox.ClaudeDirOf

// claudeDirLookup returns a function giving the Claude config dir of the sandboxed space a dir is in, "" when the dir
// is empty, outside a repository, in a host space or in one whose config can't be read. It locates each dir once and
// reads each space's config once, whatever folders of it the dirs are in.
func claudeDirLookup() func(dir string) string {
	type space struct{ main, worktree string }
	byDir := map[string]string{}
	bySpace := map[space]string{}
	return func(dir string) string {
		if dir == "" {
			return ""
		}
		if cd, ok := byDir[dir]; ok {
			return cd
		}
		cd := ""
		if worktree, main, ok := core.Locate(dir); ok {
			sp := space{main, worktree}
			var seen bool
			if cd, seen = bySpace[sp]; !seen {
				cd, _ = claudeDirOf(main, worktree)
				bySpace[sp] = cd
			}
		}
		byDir[dir] = cd
		return cd
	}
}

// filterAgents keeps the agents in dir or below it and whose label contains label (any case); "" doesn't filter.
// It keeps l's order and is never nil.
func filterAgents(l AgentList, dir, label string) AgentList {
	if dir != "" {
		dir = filepath.Clean(dir)
	}
	label = strings.ToLower(label)
	out := AgentList{}
	for _, a := range l {
		if dir != "" {
			d := filepath.Clean(a.Dir)
			if a.Dir == "" || d != dir && !strings.HasPrefix(d, strings.TrimSuffix(dir, "/")+"/") {
				continue
			}
		}
		if label != "" && !strings.Contains(strings.ToLower(a.Label), label) {
			continue
		}
		out = append(out, a)
	}
	return out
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
	st, _, err := host.WaitAgent(a, id, true, false, timeout)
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
	var ids []string
	for _, id := range strings.Fields(s.Str("agent")) {
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	through := s.Bool("through_prompts")
	if len(ids) == 1 {
		st, neededYou, err := host.WaitAgent(a, ids[0], s.Bool("after_start"), through, timeout)
		return AgentResult{ID: ids[0], Status: st, NeedsYou: st == "blocked", NeededYou: through && neededYou}, err
	}
	if s.Bool("after_start") {
		return nil, fmt.Errorf("--after-start waits on one agent, not %d", len(ids))
	}
	if through {
		return nil, fmt.Errorf("--through-prompts waits on one agent, not %d", len(ids))
	}
	id, st, err := host.WaitAgents(a, ids, timeout)
	if err != nil {
		return nil, err
	}
	return AgentResult{ID: id, Status: st, NeedsYou: st == "blocked"}, nil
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
