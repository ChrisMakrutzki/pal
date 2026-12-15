package rex

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/ChrisMakrutzki/pal/host"
	"github.com/ChrisMakrutzki/pal/host/internal/kit"
	"github.com/ChrisMakrutzki/pal/host/sandbox"
)

// places are every terminal block of every session's tiled layers (a floating layer is a popup, such as pal's
// own); each is also an agent when claude runs in its foreground.
type places struct{}

// unnamedWindow reports whether label is a window name Rex made up ("Window …"), which says nothing.
func unnamedWindow(label string) bool { return strings.HasPrefix(label, "Window ") }

func (places) Places() ([]host.Place, error) {
	var l struct {
		Sessions []struct {
			ID    string `json:"session_id"`
			Label string `json:"label"`
		} `json:"sessions"`
	}
	if err := rexAPI(&l, "", "session.list", map[string]any{}); err != nil {
		return nil, err
	}
	var out []host.Place
	for _, s := range l.Sessions {
		var v struct {
			Windows []struct {
				ID      string `json:"window_id"`
				Label   string `json:"label"`
				Focused string `json:"focused_block_id"`
				Layers  []struct {
					Kind   string `json:"kind"`
					Blocks []struct {
						ID      string `json:"block_id"`
						Label   string `json:"label"`
						Creator string `json:"creator_name"`
					} `json:"blocks"`
				} `json:"layers"`
			} `json:"windows"`
		}
		if rexAPI(&v, s.ID, "session.view", map[string]any{}) != nil {
			continue
		}
		for _, w := range v.Windows {
			for _, layer := range w.Layers {
				if layer.Kind != "tiled" {
					continue
				}
				for _, b := range layer.Blocks {
					if b.Creator != "com.superlogical.terminal" {
						continue
					}
					p := host.Place{ID: b.ID, Space: s.Label, Tab: w.Label, TabUnnamed: unnamedWindow(w.Label),
						Name: b.Label, Current: b.ID == selfBlock()}
					var proc struct {
						Cwd        string `json:"cwd"`
						Foreground struct {
							PID  int    `json:"pid"`
							Name string `json:"name"`
							Cwd  string `json:"cwd"`
						} `json:"foreground"`
					}
					if rexAPI(&proc, s.ID, "block.method", map[string]any{"block_id": b.ID, "method": "process"}) == nil {
						p.Dir = proc.Cwd
						if proc.Foreground.Cwd != "" {
							p.Dir = proc.Foreground.Cwd
						}
						p.Agent, p.Status, p.Since = agentIn(proc.Foreground.PID, proc.Foreground.Name)
					}
					out = append(out, p)
				}
			}
		}
	}
	return out, nil
}

// Jump has the app show the session at the block's window (so it shows what Rex's focus is on, which is where
// the next key binding acts), then focuses the block among the window's panes.
func (places) Jump(id string) error {
	session, window, block, err := locate(id)
	if err != nil {
		return err
	}
	if err := kit.Call(nil, "", "rex", "focus", "-s", session, block); err != nil {
		return err
	}
	return rexSelect(session, window)
}

// A block's foreground program is the agent; claude's own session record has its status.
//
// A Rex place is its block's id, which says where it is on its own. locate finds the session and window it is in;
// the older "session window block" form is still read.
func locate(id string) (session, window, block string, err error) {
	switch f := strings.Fields(id); len(f) {
	case 3:
		return f[0], f[1], f[2], nil
	case 1:
		block = f[0]
	default:
		return "", "", "", fmt.Errorf("bad Rex place %q (see: pal agent list)", id)
	}
	var l struct {
		Sessions []struct {
			ID string `json:"session_id"`
		} `json:"sessions"`
	}
	if err := rexAPI(&l, "", "session.list", map[string]any{}); err != nil {
		return "", "", "", err
	}
	for _, s := range l.Sessions {
		var v rexView
		if rexAPI(&v, s.ID, "session.view", map[string]any{}) != nil {
			continue
		}
		for _, w := range v.Windows {
			for _, layer := range w.Layers {
				for _, b := range layer.Blocks {
					if b.ID == block {
						return s.ID, w.ID, block, nil
					}
				}
			}
		}
	}
	return "", "", "", fmt.Errorf("no Rex terminal %s (see: pal agent list)", id)
}

func ids(id string) (session, block string, err error) {
	session, _, block, err = locate(id)
	return session, block, err
}

func (places) Status(id string) (string, error) {
	session, block, err := ids(id)
	if err != nil {
		return "", err
	}
	var proc struct {
		Foreground struct {
			PID  int    `json:"pid"`
			Name string `json:"name"`
		} `json:"foreground"`
	}
	if err := rexAPI(&proc, session, "block.method", map[string]any{"block_id": block, "method": "process"}); err != nil {
		return "", err
	}
	a, st, _ := agentIn(proc.Foreground.PID, proc.Foreground.Name)
	if st == "" {
		if a == "claude" { // up, but no session record yet: not ready, unlike an agent Rex can never read
			return "", fmt.Errorf("claude in %s is starting", id)
		}
		if a != "" {
			return "", noStatus(fmt.Sprintf("%s runs in %s, but only claude tells Rex users whether it is working (the herdr app knows for every agent)", a, id))
		}
		return "", fmt.Errorf("no agent runs in %s", id)
	}
	return st, nil
}

// noStatus is an agent running whose status Rex can't tell: host.ErrNoStatus, with its own message.
type noStatus string

func (e noStatus) Error() string { return string(e) }
func (e noStatus) Unwrap() error { return host.ErrNoStatus }

// agentIn is the agent in a block's foreground (pid, named name) and, for a claude with a session record, its
// status and since when. The record is the host's for pid; for a container exec into one of pal's sandboxes (only a
// foreground named container is asked), the one ExecOf finds in the sandbox's Claude config dir.
func agentIn(pid int, name string) (agent, status string, since time.Time) {
	if st, since := kit.ClaudeStatus(pid); st != "" {
		return "claude", st, since
	}
	if filepath.Base(name) != "container" {
		return foregroundAgent(pid, name), "", time.Time{} // no status of its own
	}
	e, ok := sandbox.ExecOf(pid)
	if !ok || e.Record == "" {
		return e.Agent, "", time.Time{} // a claude without a record yet is starting
	}
	status, since = kit.RecordStatus(e.Record)
	return e.Agent, status, since
}

// foregroundAgent is the known agent (claude, codex, pi) that the foreground program pid named name runs, or "".
// Only a script runtime's command line is read, so a shell costs nothing.
func foregroundAgent(pid int, name string) string {
	if a := host.AgentOf(name, ""); a != "" || pid <= 0 || !host.IsScriptRuntime(name) {
		return a
	}
	out, err := exec.Command("ps", "-o", "command=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return ""
	}
	return host.AgentOf(name, string(out))
}

// Send types text and presses Enter. Several lines go in as a bracketed paste, so their newlines stay in the message
// instead of submitting it early (claude and other agents turn bracketed paste on).
func (places) Send(id, text string) error {
	session, block, err := ids(id)
	if err != nil {
		return err
	}
	if strings.Contains(text, "\n") {
		text = "\x1b[200~" + text + "\x1b[201~"
	}
	if err := rexWrite(session, block, text); err != nil {
		return err
	}
	time.Sleep(150 * time.Millisecond)
	return rexWrite(session, block, "\r")
}

func (places) Read(id string, lines int) (string, error) {
	session, block, err := ids(id)
	if err != nil {
		return "", err
	}
	out, err := exec.Command("rex", "capture", "-s", session, "-b", block).Output()
	if err != nil {
		return "", fmt.Errorf("rex capture: %v", err)
	}
	return kit.Tail(string(out), lines), nil
}

// programs: Rex's sessions, through the rex CLI.
type programs struct{}

func (programs) Name() string { return "Rex" }

func (programs) Foregrounds() ([]host.Foreground, error) {
	if _, err := exec.LookPath("rex"); err != nil {
		return nil, err
	}
	ps, err := Terminals{}.Processes()
	if err != nil {
		return nil, err
	}
	var out []host.Foreground
	for _, p := range ps {
		out = append(out, host.Foreground{Terminal: p.Terminal, PID: p.Foreground.PID})
	}
	return out, nil
}

func (programs) TypeLine(t, line string) error { return Terminals{}.Type(t, line+"\n") }

// beside splits the pane pal acts for (selfBlock), else the focused one, and focuses the new pane, which is there to
// be read. Rex hands the words of argv to the program as they are, spaces and quotes included.
type beside struct{ session string }

func (r beside) Beside(label, dir string, argv []string) error {
	args := []string{"split", "--split=right", "--label", label, "-c", dir}
	if r.session != "" {
		args = append(args, "-s", r.session)
	}
	tail := append([]string{"--"}, argv...)
	var err error
	if b := selfBlock(); b != "" {
		if err = kit.Call(nil, "", "rex", append(append(append([]string{}, args...), "-b", b), tail...)...); err == nil {
			return nil
		}
	}
	if err2 := kit.Call(nil, "", "rex", append(args, tail...)...); err2 != nil {
		if err != nil {
			return err
		}
		return err2
	}
	return nil
}
