package herdrapp

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"github.com/ChrisMakrutzki/pal/host"
	"github.com/ChrisMakrutzki/pal/host/internal/kit"
)

// places are herdr-core's live terminals that the window shows (a "where" of "space / tab"); herdr-core reports
// each terminal's agent and status itself.
type places struct{}

func (places) Places() ([]host.Place, error) {
	var l struct {
		Terminals []struct {
			Address string `json:"address"`
			Agent   string `json:"agent"`
			Status  string `json:"status"`
			Where   string `json:"where"`
			Cwd     string `json:"cwd"`
			State   string `json:"state"`
		} `json:"terminals"`
	}
	if err := kit.Call(&l, "", "hc", "ls", "--json"); err != nil {
		return nil, err
	}
	var out []host.Place
	for _, t := range l.Terminals {
		if t.State != "live" || t.Where == "" || t.Address == os.Getenv("HC_TERMINAL_ID") {
			continue // hidden workers, and the terminal pal runs in
		}
		space, tab := splitWhere(t.Where)
		p := host.Place{ID: t.Address, Space: space, Tab: tab, Dir: t.Cwd}
		if t.Agent != "" && t.Agent != "zsh" && t.Agent != "bash" && t.Agent != "fish" && t.Agent != "sh" {
			p.Agent, p.Status = strings.TrimSuffix(t.Agent, "-code"), t.Status
		}
		out = append(out, p)
	}
	return out, nil
}

func (places) Jump(id string) error {
	_, err := appDo("pane.focus", map[string]any{"terminal": id})
	return err
}

func (places) Status(id string) (string, error) {
	var t struct {
		Status string `json:"status"`
		State  string `json:"state"`
	}
	if err := kit.Call(&t, "", "hc", "get", id, "--json"); err != nil {
		return "", err
	}
	if t.State != "live" {
		return "", fmt.Errorf("terminal %s has ended", id)
	}
	return t.Status, nil
}

// Send pastes text and presses Enter; hc waits for a person's unfinished draft first.
func (places) Send(id, text string) error { return kit.Call(nil, "", "hc", "send", id, text) }

func (places) Read(id string, lines int) (string, error) {
	n := lines
	if n <= 0 {
		n = 10000
	}
	out, err := exec.Command("hc", "read", id, "--lines", strconv.Itoa(n)).Output()
	if err != nil {
		return "", fmt.Errorf("hc read %s: %v", id, err)
	}
	return kit.Tail(string(out), lines), nil
}

// programs: the herdr app's terminals, which run in herdr-core, through hc.
type programs struct{}

func (programs) Name() string { return "herdr app" }

func (programs) Foregrounds() ([]host.Foreground, error) {
	ts, err := hcLive()
	if err != nil {
		return nil, err
	}
	var out []host.Foreground
	for _, t := range ts {
		var g struct {
			Foreground struct {
				PID int `json:"pid"`
			} `json:"foreground"`
		}
		if kit.Call(&g, "", "hc", "get", t.Address, "--json") == nil && g.Foreground.PID > 0 {
			out = append(out, host.Foreground{Terminal: t.Address, PID: g.Foreground.PID})
		}
	}
	return out, nil
}

// TypeLine: hc send pastes the text and presses enter.
func (programs) TypeLine(t, line string) error { return kit.Call(nil, "", "hc", "send", t, line) }
