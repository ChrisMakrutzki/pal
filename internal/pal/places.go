package pal

import (
	"encoding/json"
	"errors"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/ChrisMakrutzki/pal/core"
	"github.com/ChrisMakrutzki/pal/host"
)

// places lists where `go` can jump: agents that need you first, then the places jumped to most recently, then the
// rest in the app's order, and where you are last, so enter on the first row goes somewhere else.
func places(c *Ctx) ([]Candidate, error) {
	if c.Host == nil {
		return nil, errNotRex
	}
	ps, err := c.Host.Places().Places()
	if err != nil {
		return nil, err
	}
	rankPlaces(ps)
	var out []Candidate
	for _, x := range ps {
		out = append(out, Candidate{Value: x.ID, Label: placeLabel(x), Detail: placeDetail(x), Kind: "place"})
	}
	return out, nil
}

// rankPlaces orders places: agents that need you first, then the most recently jumped to, then the app's order,
// and where you are last.
func rankPlaces(ps []host.Place) {
	jumped := loadJumps()
	rank := func(x host.Place) int {
		switch {
		case x.Current:
			return 2
		case x.NeedsYou():
			return 0
		}
		return 1
	}
	sort.SliceStable(ps, func(i, j int) bool {
		if ri, rj := rank(ps[i]), rank(ps[j]); ri != rj {
			return ri < rj
		}
		return jumped[ps[i].ID] > jumped[ps[j].ID]
	})
}

// placeLabel is "space / tab", with the pane's own name when it says more than the tab's.
func placeLabel(x host.Place) string {
	tab := x.Tab
	if (tab == "" || x.TabUnnamed) && x.Name != "" { // a name the app made up says nothing
		tab = x.Name
	}
	if tab == "shell" && x.Agent != "" { // nor does a pane called shell that runs an agent
		tab = x.Agent
	}
	l := x.Space
	if tab != "" {
		l += " / " + tab
	}
	if x.Name != "" && x.Name != tab && x.Name != "shell" {
		l += " · " + x.Name
	}
	return l
}

func placeDetail(x host.Place) string {
	var parts []string
	if x.Agent != "" {
		a := x.Agent
		if x.Status != "" {
			a += " " + x.Status
		}
		parts = append(parts, a)
	}
	if x.Current {
		parts = append(parts, "here")
	}
	if x.Dir != "" {
		parts = append(parts, core.ShortPath(x.Dir))
	}
	return strings.Join(parts, "  ")
}

var errNotRex = errors.New("needs Rex: run it in a Rex terminal")

func jumpsPath() string { return core.StatePath("pal", "jumps.json") }

// loadJumps maps a place to when it was last jumped to (unix seconds).
func loadJumps() map[string]int64 {
	m := map[string]int64{}
	if b, err := os.ReadFile(jumpsPath()); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	return m
}

// recordJump notes the jump; places gone for a week are dropped.
func recordJump(id string) {
	m := loadJumps()
	now := time.Now().Unix()
	m[id] = now
	for k, t := range m {
		if now-t > 7*24*3600 {
			delete(m, k)
		}
	}
	_ = core.WriteJSON(jumpsPath(), m)
}

func goTo(c *Ctx, s *Step) (any, error) {
	if c.Host == nil {
		return nil, errNotRex
	}
	if err := c.Host.Places().Jump(s.Str("place")); err != nil {
		return nil, err
	}
	recordJump(s.Str("place"))
	return nil, nil
}
