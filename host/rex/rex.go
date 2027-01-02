// Package rex is pal's Rex client: a session per space, windows for tabs, blocks for terminals.
package rex

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/ChrisMakrutzki/pal/core"
	"github.com/ChrisMakrutzki/pal/host"
	"github.com/ChrisMakrutzki/pal/host/internal/kit"
)

var _ host.App = (*Host)(nil)

const shellFlavor = "com.superlogical.terminal.shell"

// Here reports whether pal runs inside Rex.
func Here() bool {
	return os.Getenv("REX_SESSION") != "" || os.Getenv("REX_BLOCK") != "" || os.Getenv("REX_SERVER") != ""
}

// selfBlock is the block pal acts for: in the popup (a floating block, no pane to split or call current) the one it
// was opened over, which init.lua passes in $PAL_REX_BLOCK; else the one pal runs in ($REX_BLOCK).
func selfBlock() string {
	if b := os.Getenv("PAL_REX_BLOCK"); b != "" {
		return b
	}
	return os.Getenv("REX_BLOCK")
}

// Host makes a session per space. Sessions are found by the folder they were made for through a registry file, so
// renaming a session doesn't lose it; entries for sessions that are gone are dropped on the next read.
type Host struct {
	session  string          // the session whose tabs run configurations use
	sessions map[string]bool // live session ids, loaded once
}

// New is Rex, acting in the session pal runs in: $REX_SESSION, else the session of the block pal acts for (Rex takes
// a block id wherever a session goes).
func New() *Host {
	s := os.Getenv("REX_SESSION")
	if s == "" {
		s = selfBlock()
	}
	return &Host{session: s}
}

func (r *Host) Terminals() host.Terminals             { return Terminals{Session: r.session} }
func (*Host) TerminalsIn(space string) host.Terminals { return Terminals{Session: space} }
func (*Host) Places() host.Places                     { return places{} }
func (*Host) Programs() host.Programs                 { return programs{} }
func (r *Host) Beside() host.Besides                  { return beside{r.session} }

// registryPath keeps its first name's folder: the sessions of open spaces are recorded there.
func registryPath() string { return core.StatePath("wtspace", "rex") }

// registry reads path → session id, keeping only live sessions.
func (r *Host) registry() (map[string]string, error) {
	if r.sessions == nil {
		var l struct {
			Sessions []struct {
				ID string `json:"session_id"`
			} `json:"sessions"`
		}
		if err := kit.Call(&l, "", "rex", "api", "call", "session.list"); err != nil {
			return nil, err
		}
		r.sessions = map[string]bool{}
		for _, s := range l.Sessions {
			r.sessions[s.ID] = true
		}
	}
	m := map[string]string{}
	b, _ := os.ReadFile(registryPath())
	for _, line := range strings.Split(string(b), "\n") {
		if path, id, ok := strings.Cut(line, "\t"); ok && r.sessions[id] {
			m[path] = id
		}
	}
	return m, nil
}

func writeRegistry(m map[string]string) error {
	var b strings.Builder
	for path, id := range m {
		b.WriteString(path + "\t" + id + "\n")
	}
	return core.WriteFile(registryPath(), []byte(b.String()))
}

func (r *Host) Find(dir string) (string, error) {
	m, err := r.registry()
	if err != nil {
		return "", err
	}
	return m[dir], nil
}

func (r *Host) Create(s host.Spec) (string, error) {
	block := func(label string, env map[string]string) map[string]any {
		opts := map[string]any{"cwd": s.Dir}
		if len(env) > 0 {
			opts["env"] = env // kept with the terminal, so a restart of Rex sets it again
		}
		return map[string]any{"block": map[string]any{"flavor": shellFlavor, "label": label, "options": opts}}
	}
	var windows []map[string]any
	for i, t := range s.Tabs {
		var env map[string]string
		if i == 0 {
			env = s.Env
		}
		windows = append(windows, map[string]any{"window_label": t.Name, "layout": block(t.Name, env)})
	}
	req, _ := json.Marshal(map[string]any{"label": s.Name, "initial_windows": windows})
	var res struct {
		ID      string `json:"session_id"`
		Windows []struct {
			WindowID string   `json:"window_id"`
			BlockIDs []string `json:"block_ids"`
		} `json:"initial_windows"`
	}
	if err := kit.Call(&res, string(req), "rex", "api", "call", "session.create", "-"); err != nil {
		return "", err
	}
	if res.ID == "" || len(res.Windows) != len(s.Tabs) {
		return "", fmt.Errorf("rex session.create: unexpected result")
	}

	m, err := r.registry()
	if err != nil {
		return "", err
	}
	m[s.Dir] = res.ID
	if err := writeRegistry(m); err != nil {
		return "", err
	}

	first, err := s.FirstCommand()
	if err != nil {
		return "", err
	}
	for i, t := range s.Tabs {
		cmd := t.Command
		if i == 0 {
			cmd = first
		}
		if cmd == "" || len(res.Windows[i].BlockIDs) == 0 {
			continue
		}
		args, _ := json.Marshal(map[string]any{
			"block_id": res.Windows[i].BlockIDs[0], "method": "write", "args": map[string]any{"data": cmd + "\n"},
		})
		if err := kit.Call(nil, string(args), "rex", "api", "call", "-s", res.ID, "block.method", "-"); err != nil {
			return "", err
		}
	}
	if len(res.Windows) > 1 { // the last window made is the active one; the first tab is the one to land on
		args, _ := json.Marshal(map[string]any{"window_id": res.Windows[0].WindowID})
		if err := kit.Call(nil, string(args), "rex", "api", "call", "-s", res.ID, "session.focus_window", "-"); err != nil {
			return "", err
		}
	}
	if s.NoFocus {
		return res.ID, nil
	}
	return res.ID, r.Focus(res.ID)
}

// NewTab opens a new window in the session pal runs in, even when one has that label, and types command into its
// shell.
func (r *Host) NewTab(label, dir, command string, env map[string]string, noFocus bool) (string, error) {
	if r.session == "" {
		return "", fmt.Errorf("no Rex session to run in: run pal in a Rex terminal")
	}
	t := Terminals{Session: r.session}
	win, block, err := t.newWindow(label, dir, nil, env)
	if err != nil {
		return "", err
	}
	if err := rexWrite(r.session, block, command+"\n"); err != nil {
		return "", err
	}
	id, err := sessionID(r.session)
	if err != nil || noFocus {
		return id, err
	}
	return id, rexSelect(id, win)
}

// Focus shows the session in the Rex app: the one showing this terminal's session, else every connected app.
func (r *Host) Focus(id string) error { return rexSelect(id, "") }

// rexSelect shows the session in the Rex app, at its window when window is set: the app showing this terminal's
// session, else every connected app. Rex's own focus moving to another window doesn't move the app with it.
func rexSelect(id, window string) error {
	var l struct {
		Clients []struct {
			ID   string `json:"client_id"`
			Info struct {
				Kind string `json:"kind"`
			} `json:"info"`
			Sessions []string `json:"session_ids"`
		} `json:"clients"`
	}
	if err := kit.Call(&l, "", "rex", "client", "ls", "--json"); err != nil {
		return err
	}
	var apps, mine []string
	for _, c := range l.Clients {
		if c.Info.Kind != "app" {
			continue
		}
		apps = append(apps, c.ID)
		for _, s := range c.Sessions {
			if s == os.Getenv("REX_SESSION") {
				mine = append(mine, c.ID)
			}
		}
	}
	if len(mine) > 0 {
		apps = mine
	}
	if len(apps) == 0 {
		return &host.NotShownError{Err: fmt.Errorf("no Rex app is connected")}
	}
	for _, c := range apps {
		args := []string{"-C", c, "do", "session.select", "session_id=" + id}
		if window != "" {
			args = append(args, "window_id="+window)
		}
		if err := kit.Call(nil, "", "rex", args...); err != nil {
			if strings.Contains(err.Error(), "not accepting actions") {
				return &host.NotShownError{Err: fmt.Errorf("turn on Remote Control in Rex → Settings → Rex Server")}
			}
			return err
		}
	}
	return nil
}

func (r *Host) Close(id string) error {
	args, _ := json.Marshal(map[string]any{"session_id": id})
	if err := kit.Call(nil, string(args), "rex", "api", "call", "-s", id, "session.destroy", "-"); err != nil {
		return err
	}
	m, err := r.registry()
	if err != nil {
		return err
	}
	for p, sid := range m {
		if sid == id {
			delete(m, p)
		}
	}
	return writeRegistry(m)
}
