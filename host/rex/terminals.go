package rex

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/ChrisMakrutzki/pal/host/internal/kit"
	"github.com/ChrisMakrutzki/pal/run"
)

// Terminals runs configurations in tabs (windows) of one Rex session, and finds terminals in all of them.
type Terminals struct {
	Session string
}

type rexView struct {
	Windows []struct {
		ID      string `json:"window_id"`
		Label   string `json:"label"`
		Focused string `json:"focused_block_id"`
		Layers  []struct {
			Kind   string `json:"kind"`
			Blocks []struct {
				ID      string `json:"block_id"`
				Creator string `json:"creator_name"`
			} `json:"blocks"`
		} `json:"layers"`
	} `json:"windows"`
}

func rexAPI(out any, session, method string, args map[string]any) error {
	b, _ := json.Marshal(args)
	cmd := []string{"api", "call"}
	if session != "" {
		cmd = append(cmd, "-s", session)
	}
	return kit.Call(out, string(b), "rex", append(cmd, method, "-")...)
}

func rexWrite(session, block, data string) error {
	return rexAPI(nil, session, "block.method", map[string]any{
		"block_id": block, "method": "write", "args": map[string]any{"data": data},
	})
}

// RunInTab leaves focus where it is: the app keeps showing the tab it shows, and moving Rex's focus to the run tab
// without the app following would make the next action act on that hidden tab.
//
// closeOnExit runs command as the tab's own program instead of typing it into a shell, so the tab closes when it
// ends; on an exit other than 0 or an interrupt it stays open, showing why, until Enter.
func (t Terminals) RunInTab(label, dir, command string, closeOnExit bool) error {
	if t.Session == "" {
		return fmt.Errorf("no Rex session to run in: run pal in a Rex terminal")
	}
	if !closeOnExit {
		_, err := t.RunInTabID(label, dir, command)
		return err
	}
	win, _, err := t.window(label)
	if err != nil {
		return err
	}
	if win != "" {
		// stopping the previous run closes its tab; one left open (failed run, stuck program) is closed here
		for i := 0; i < 15 && win != ""; i++ {
			time.Sleep(200 * time.Millisecond)
			if win, _, err = t.window(label); err != nil {
				return err
			}
		}
		if win != "" {
			if err := rexAPI(nil, t.Session, "session.close_window", map[string]any{"window_id": win}); err != nil {
				return err
			}
		}
	}
	_, _, err = t.newWindow(label, dir, []string{kit.LoginShell(), "-lic", kit.KeepOpen(command)}, nil)
	return err
}

// RunInTabID types command into the tab labelled label, a new one when there is none, and returns the block it went
// to: its place id.
func (t Terminals) RunInTabID(label, dir, command string) (string, error) {
	if t.Session == "" {
		return "", fmt.Errorf("no Rex session to run in: run pal in a Rex terminal")
	}
	_, block, err := t.window(label)
	if err != nil {
		return "", err
	}
	if block == "" {
		if _, block, err = t.newWindow(label, dir, nil, nil); err != nil {
			return "", err
		}
	}
	if err := rexWrite(t.Session, block, command+"\n"); err != nil {
		return "", err
	}
	return block, nil
}

// Relabel makes the window labelled label show shown.
func (t Terminals) Relabel(label, shown string) error {
	win, _, err := t.window(label)
	if err != nil || win == "" {
		return kit.NoTab(label, err)
	}
	id, err := sessionID(t.Session)
	if err != nil {
		return err
	}
	return rexAPI(nil, t.Session, "session.set_window_label", map[string]any{
		"session_id": id, "window_id": win, "label": shown,
	})
}

// sessionID is the id ("session:…") of the session s names: s itself, or for a block id the session holding the
// block. -s takes either, but a method's session_id argument only the former.
func sessionID(s string) (string, error) {
	if !strings.HasPrefix(s, "block:") {
		return s, nil
	}
	var v struct {
		ID string `json:"session_id"`
	}
	if err := rexAPI(&v, s, "session.view", map[string]any{}); err != nil {
		return "", err
	}
	if v.ID == "" {
		return "", fmt.Errorf("no Rex session holds %s", s)
	}
	return v.ID, nil
}

// window is the window labelled label (see run.IsTab) and the block to type into, empty when there is none.
func (t Terminals) window(label string) (win, block string, err error) {
	var v rexView
	if err := rexAPI(&v, t.Session, "session.view", map[string]any{}); err != nil {
		return "", "", err
	}
	for _, w := range v.Windows {
		if !run.IsTab(w.Label, label) {
			continue
		}
		block = w.Focused
		for _, l := range w.Layers {
			if block == "" && l.Kind == "tiled" && len(l.Blocks) > 0 {
				block = l.Blocks[0].ID
			}
		}
		return w.ID, block, nil
	}
	return "", "", nil
}

// newWindow opens an unfocused window labelled label in dir, running argv, or a shell when argv is nil, with env
// (if any) in its environment. It returns the window and its block.
func (t Terminals) newWindow(label, dir string, argv []string, env map[string]string) (win, block string, err error) {
	opts := map[string]any{"cwd": dir}
	if argv != nil {
		opts["command"] = argv
	}
	if len(env) > 0 {
		opts["env"] = env
	}
	var res struct {
		WindowID string   `json:"window_id"`
		BlockIDs []string `json:"block_ids"`
	}
	if err := rexAPI(&res, t.Session, "session.new_window", map[string]any{
		"window_label": label, "focus": false,
		"layout": map[string]any{"block": map[string]any{"flavor": shellFlavor, "label": label, "options": opts}},
	}); err != nil {
		return "", "", err
	}
	if len(res.BlockIDs) == 0 {
		return "", "", fmt.Errorf("rex session.new_window: no block")
	}
	return res.WindowID, res.BlockIDs[0], nil
}

// Process is a terminal's process state as Rex's process method reports it.
type Process struct {
	Terminal   string // "session block"
	Root       int    // the terminal's login pid: every program in it descends from it
	Foreground struct {
		PID  int    `json:"pid"`
		Name string `json:"name"`
		Cwd  string `json:"cwd"`
	}
}

// Processes lists the terminals of every session with their process state.
func (t Terminals) Processes() ([]Process, error) {
	var l struct {
		Sessions []struct {
			ID string `json:"session_id"`
		} `json:"sessions"`
	}
	if err := rexAPI(&l, "", "session.list", map[string]any{}); err != nil {
		return nil, err
	}
	var ps []Process
	for _, s := range l.Sessions {
		var v rexView
		if rexAPI(&v, s.ID, "session.view", map[string]any{}) != nil {
			continue
		}
		for _, w := range v.Windows {
			for _, layer := range w.Layers {
				for _, b := range layer.Blocks {
					if b.Creator != "com.superlogical.terminal" {
						continue
					}
					var p struct {
						Child struct {
							PID int `json:"pid"`
						} `json:"child"`
						Foreground json.RawMessage `json:"foreground"`
					}
					if rexAPI(&p, s.ID, "block.method", map[string]any{"block_id": b.ID, "method": "process"}) != nil {
						continue
					}
					proc := Process{Terminal: s.ID + " " + b.ID, Root: p.Child.PID}
					_ = json.Unmarshal(p.Foreground, &proc.Foreground)
					ps = append(ps, proc)
				}
			}
		}
	}
	return ps, nil
}

// Roots maps each terminal's login pid to its terminal, over every session.
func (t Terminals) Roots() (map[int]string, error) {
	ps, err := t.Processes()
	if err != nil {
		return nil, err
	}
	roots := map[int]string{}
	for _, p := range ps {
		if p.Root > 0 {
			roots[p.Root] = p.Terminal
		}
	}
	return roots, nil
}

// Type writes text into the terminal as if typed.
func (t Terminals) Type(terminal, text string) error {
	session, block, ok := strings.Cut(terminal, " ")
	if !ok {
		return fmt.Errorf("bad terminal %q", terminal)
	}
	return rexWrite(session, block, text)
}

func (t Terminals) Interrupt(terminal string) error {
	session, block, ok := strings.Cut(terminal, " ")
	if !ok {
		return fmt.Errorf("bad terminal %q", terminal)
	}
	return rexWrite(session, block, "\x03")
}

// Read is the text of the tab labelled label: screen and history, its last lines at most.
func (t Terminals) Read(label, dir string, lines int) (string, error) {
	if t.Session == "" {
		return "", fmt.Errorf("no Rex session to read from: run pal in a Rex terminal")
	}
	_, block, err := t.window(label)
	if err != nil || block == "" {
		return "", kit.NoTab(label, err)
	}
	out, err := exec.Command("rex", "capture", "-s", t.Session, "-b", block).Output()
	if err != nil {
		return "", fmt.Errorf("rex capture: %v", err)
	}
	return kit.Tail(string(out), lines), nil
}
