// Package herdrapp is pal's adapter for the herdr desktop app: spaces and tabs through the herdr-app CLI, its
// terminals (which run in herdr-core) through hc.
package herdrapp

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/ChrisMakrutzki/pal/host"
	"github.com/ChrisMakrutzki/pal/host/internal/kit"
)

func init() {
	host.Register(host.Adapter{
		Name:  "herdr-app",
		Order: 20, // looked for after Rex
		Here:  func() bool { return os.Getenv("HC_TERMINAL_ID") != "" },
		New:   func(host.Options) host.Host { return Host{} },
	})
}

// Host makes a space in the herdr desktop app. Its terminals run in herdr-core, where hc types the tab commands.
type Host struct{}

func (Host) Name() string { return "herdr-app" }

// Terminals are the run tabs of the space pal runs in, or (in the popup) the one it was opened over.
func (Host) Terminals() host.Terminals {
	return Terminals{Self: os.Getenv("HC_TERMINAL_ID"), Space: os.Getenv("PAL_HERDR_SPACE"), Tab: os.Getenv("PAL_HERDR_TAB")}
}

// TerminalsIn are the run tabs of space, made from the terminal pal runs in, whose tab is selected again.
func (h Host) TerminalsIn(space string) host.Terminals {
	t := h.Terminals().(Terminals)
	t.Target = space
	return t
}

func (h Host) Beside() host.Besides {
	return beside{t: h.Terminals().(Terminals), pane: os.Getenv("PAL_HERDR_PANE")}
}
func (Host) Places() host.Places     { return places{} }
func (Host) Agents() host.Agents     { return places{} }
func (Host) Programs() host.Programs { return programs{} }

// activeSpace is the space the app shows, or "".
func activeSpace() string {
	var l struct {
		Spaces []struct {
			ID     string `json:"id"`
			Active bool   `json:"active"`
		} `json:"spaces"`
	}
	if kit.Call(&l, "", "herdr-app", "ls") != nil {
		return ""
	}
	for _, s := range l.Spaces {
		if s.Active {
			return s.ID
		}
	}
	return ""
}

func (Host) Find(dir string) (string, error) {
	var l struct {
		Spaces []struct {
			ID     string `json:"id"`
			Folder string `json:"folder"`
		} `json:"spaces"`
	}
	if err := kit.Call(&l, "", "herdr-app", "ls"); err != nil {
		return "", err
	}
	for _, s := range l.Spaces {
		if s.Folder == dir {
			return s.ID, nil
		}
	}
	return "", nil
}

// appDo runs a herdr-app command with a JSON argument object and returns the IDs in its result.
func appDo(cmd string, args map[string]any) (ids map[string]string, err error) {
	b, _ := json.Marshal(args)
	var res map[string]any
	if err := kit.Call(&res, "", "herdr-app", "do", cmd, string(b)); err != nil {
		return nil, err
	}
	if e, ok := res["error"].(string); ok {
		return nil, fmt.Errorf("herdr-app %s: %s", cmd, e)
	}
	if inner, ok := res["result"].(map[string]any); ok {
		res = inner
	}
	ids = map[string]string{}
	for _, k := range []string{"space", "tab", "terminal"} {
		switch v := res[k].(type) {
		case string:
			ids[k] = v
		case map[string]any: // {"space": {"id": ...}}
			if id, ok := v["id"].(string); ok {
				ids[k] = id
			}
		}
	}
	return ids, nil
}

func (Host) Create(s host.Spec) (string, error) {
	if len(s.Tabs) == 0 {
		return "", fmt.Errorf("no tabs")
	}
	args := map[string]any{"name": s.Name, "folder": s.Dir, "tab": s.Tabs[0].Name, "machine": ""}
	if len(s.Agent) > 0 { // the app starts agents itself, so it can track them
		args["argv"] = s.Agent
		if s.Task != "" {
			args["task"] = s.Task
		}
	}
	prev := activeSpace() // space.new shows the new space; NoFocus switches back to this one
	ids, err := appDo("space.new", args)
	if err != nil {
		return "", err
	}
	space, firstTab := ids["space"], ids["tab"]
	if space == "" {
		return "", fmt.Errorf("herdr-app space.new: no space id in the result")
	}
	terms := []string{ids["terminal"]}
	for _, t := range s.Tabs[1:] {
		ids, err := appDo("tab.new", map[string]any{"name": t.Name, "space": space, "folder": s.Dir})
		if err != nil {
			return space, err
		}
		terms = append(terms, ids["terminal"])
	}
	for i, t := range s.Tabs {
		if t.Command == "" || (i == 0 && len(s.Agent) > 0) {
			continue
		}
		if terms[i] == "" {
			return space, fmt.Errorf("herdr-app: no terminal for tab %q to run %q in", t.Name, t.Command)
		}
		if err := kit.Call(nil, "", "hc", "send", terms[i], t.Command); err != nil {
			return space, err
		}
	}
	if len(s.Tabs) > 1 && firstTab != "" {
		if _, err := appDo("tab.select", map[string]any{"id": firstTab}); err != nil {
			return space, err
		}
	}
	if s.NoFocus && prev != "" {
		_, err := appDo("space.select", map[string]any{"id": prev})
		return space, err
	}
	return space, nil
}

func (Host) Focus(id string) error {
	_, err := appDo("space.select", map[string]any{"id": id})
	return err
}

func (Host) Close(id string) error {
	_, err := appDo("space.close", map[string]any{"id": id, "confirmed": true})
	return err
}
