package herdrapp

import (
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/ChrisMakrutzki/pal/host/internal/kit"
	"github.com/ChrisMakrutzki/pal/run"
)

// Terminals are herdr-core's terminals; run tabs go into the space of Self (the terminal pal runs in).
// herdr-core knows which space and tab a terminal shows in (its herdr.space and herdr.tab labels) and what the
// window calls them ("where": "space / tab").
//
// A terminal of no space (the pal popup mod's: a hidden worker) is told the space and tab it was opened over
// instead, in Space and Tab ($PAL_HERDR_SPACE, $PAL_HERDR_TAB).
//
// Target, when set, is the space run tabs go into instead of the caller's; the caller's tab is still the one selected
// again after a new tab.
type Terminals struct{ Self, Space, Tab, Target string }

type hcTerminal struct {
	Address string            `json:"address"`
	State   string            `json:"state"`
	Where   string            `json:"where"`
	PID     int               `json:"pid"`
	Labels  map[string]string `json:"labels"`
}

// splitWhere reads a terminal's "where", "space / tab". A space's name is the person's (a PR's title may hold
// " / "), a tab's is mostly pal's own ("run: …"), so the tab is what follows the last " / ".
func splitWhere(where string) (space, tab string) {
	i := strings.LastIndex(where, " / ")
	if i < 0 {
		return where, ""
	}
	return where[:i], where[i+3:]
}

func hcGet(t string) (hcTerminal, error) {
	var x hcTerminal
	err := kit.Call(&x, "", "hc", "get", t, "--json")
	return x, err
}

func hcLive() ([]hcTerminal, error) {
	var l struct {
		Terminals []hcTerminal `json:"terminals"`
	}
	if err := kit.Call(&l, "", "hc", "ls", "--json"); err != nil {
		return nil, err
	}
	var out []hcTerminal
	for _, t := range l.Terminals {
		if t.State == "live" {
			out = append(out, t)
		}
	}
	return out, nil
}

func (t Terminals) self() (hcTerminal, error) {
	if t.Space != "" {
		return hcTerminal{Address: t.Self, Labels: map[string]string{"herdr.space": t.Space, "herdr.tab": t.Tab}}, nil
	}
	if t.Self == "" {
		return hcTerminal{}, fmt.Errorf("no herdr-core terminal to run from (HC_TERMINAL_ID)")
	}
	me, err := hcGet(t.Self)
	if err == nil && me.Labels["herdr.space"] == "" {
		err = fmt.Errorf("terminal %s is in no herdr app space", t.Self)
	}
	return me, err
}

// where is the terminal pal runs for and the space its run tabs go into: Target, else the caller's. With a Target, a
// caller that can't be found only means no tab to select again.
func (t Terminals) where() (me hcTerminal, space string, err error) {
	me, err = t.self()
	if t.Target != "" {
		if err != nil {
			me = hcTerminal{}
		}
		return me, t.Target, nil
	}
	if err != nil {
		return hcTerminal{}, "", err
	}
	return me, me.Labels["herdr.space"], nil
}

// tab finds the live terminal of the tab labelled label (see run.IsTab) in space; the window calls it
// "space / tab".
func (t Terminals) tab(space, label string) (hcTerminal, error) {
	ts, err := hcLive()
	if err != nil {
		return hcTerminal{}, err
	}
	for _, x := range ts {
		if _, tab := splitWhere(x.Where); tab == "" || !run.IsTab(tab, label) {
			continue
		}
		if full, err := hcGet(x.Address); err == nil && full.Labels["herdr.space"] == space {
			return full, nil
		}
	}
	return hcTerminal{}, nil
}

// RunInTab makes the tab with herdr-app (it needs the window) and types into an existing one with hc. A new tab is
// shown by the app, so the tab pal runs in is selected again afterwards.
func (t Terminals) RunInTab(label, dir, command string, closeOnExit bool) error {
	_, err := t.runInTab(label, dir, command, closeOnExit)
	return err
}

// RunInTabID is RunInTab without closeOnExit, returning the terminal the command went to: its address, "" when
// herdr-app does not say which terminal it made.
func (t Terminals) RunInTabID(label, dir, command string) (string, error) {
	return t.runInTab(label, dir, command, false)
}

func (t Terminals) runInTab(label, dir, command string, closeOnExit bool) (string, error) {
	me, space, err := t.where()
	if err != nil {
		return "", err
	}
	existing, err := t.tab(space, label)
	if err != nil {
		return "", err
	}
	if existing.Address != "" && !closeOnExit {
		if err := kit.Call(nil, "", "hc", "send", existing.Address, command); err != nil {
			return "", err
		}
		return existing.Address, nil
	}
	if existing.Address != "" { // a server's tab left open (failed run, stuck program): replace it
		if _, err := appDo("tab.close", map[string]any{"id": existing.Labels["herdr.tab"], "confirmed": true}); err != nil {
			return "", err
		}
	}
	// the command is the tab's program, so nothing is typed into a shell that may not be up yet; a plain command
	// leaves a shell behind when it ends, a server's tab closes with it
	args := map[string]any{"name": label, "space": space, "folder": dir}
	switch {
	case closeOnExit:
		args["argv"] = []string{kit.LoginShell(), "-lic", kit.KeepOpen(command)}
	case command != "":
		args["argv"] = []string{kit.LoginShell(), "-lic", command + "; exec " + kit.ShellQuote(kit.LoginShell()) + " -li"}
	}
	ids, err := appDo("tab.new", args)
	if err != nil {
		return "", err
	}
	if back := me.Labels["herdr.tab"]; back != "" {
		_, _ = appDo("tab.select", map[string]any{"id": back})
	}
	return ids["terminal"], nil
}

// Relabel makes the tab labelled label in the target space show shown. A tab just made may take a moment to show up.
func (t Terminals) Relabel(label, shown string) error {
	_, space, err := t.where()
	if err != nil {
		return err
	}
	for i := 0; ; i++ {
		x, err := t.tab(space, label)
		if err != nil {
			return err
		}
		if id := x.Labels["herdr.tab"]; id != "" {
			_, err := appDo("tab.rename", map[string]any{"id": id, "name": shown})
			return err
		}
		if i == 10 {
			return kit.NoTab(label, nil)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// TabTerminal is the address (its place id) of the terminal of the tab labelled label in the target space, "" when
// there is none. A tab just made may take a moment to show up.
func (t Terminals) TabTerminal(label string) (string, error) {
	_, space, err := t.where()
	if err != nil {
		return "", err
	}
	for i := 0; ; i++ {
		x, err := t.tab(space, label)
		if err != nil || x.Address != "" || i == 10 {
			return x.Address, err
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// Roots maps each live terminal's program pid (its shell, or the program it was started with) to the terminal.
func (t Terminals) Roots() (map[int]string, error) {
	ts, err := hcLive()
	if err != nil {
		return nil, err
	}
	roots := map[int]string{}
	for _, x := range ts {
		if full, err := hcGet(x.Address); err == nil && full.PID > 0 {
			roots[full.PID] = x.Address
		}
	}
	return roots, nil
}

func (t Terminals) Interrupt(terminal string) error {
	return kit.Call(nil, "", "hc", "keys", terminal, "ctrl+c")
}

// Read is the text of the tab labelled label: screen and history, its last lines at most.
func (t Terminals) Read(label, dir string, lines int) (string, error) {
	_, space, err := t.where()
	if err != nil {
		return "", err
	}
	x, err := t.tab(space, label)
	if err != nil || x.Address == "" {
		return "", kit.NoTab(label, err)
	}
	n := lines
	if n <= 0 {
		n = 10000
	}
	out, err := exec.Command("hc", "read", x.Address, "--lines", strconv.Itoa(n)).Output()
	if err != nil {
		return "", fmt.Errorf("hc read %s: %v", x.Address, err)
	}
	return kit.Tail(string(out), lines), nil
}
