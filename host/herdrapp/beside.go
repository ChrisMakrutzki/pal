package herdrapp

import (
	"strings"

	"github.com/ChrisMakrutzki/pal/host/internal/kit"
)

// beside shows a program to the person in a pane split off the one pal acts for: the pane the popup was opened over
// ($PAL_HERDR_PANE, set by the pal mod), else the pane of the terminal pal runs in. Where no pane is found or the
// split fails, it opens a new tab of the space instead, shown at once. Nothing is looked up or closed by its label,
// so a second viewer opens beside the first instead of replacing it.
type beside struct {
	t    Terminals
	pane string
}

func (b beside) Beside(label, dir string, argv []string) error {
	words := make([]string, len(argv))
	for i, a := range argv {
		words[i] = kit.ShellQuote(a)
	}
	cmd := []string{kit.LoginShell(), "-lic", "cd " + kit.ShellQuote(dir) + " && exec " + strings.Join(words, " ")}
	pane := b.pane
	if pane == "" && b.t.Self != "" {
		pane = paneOf(b.t.Self)
	}
	if pane != "" {
		if _, err := appDo("pane.split", map[string]any{"direction": "right", "pane": pane, "argv": cmd}); err == nil {
			return nil
		}
	}
	args := map[string]any{"name": label, "folder": dir, "argv": cmd}
	if me, err := b.t.self(); err == nil {
		args["space"] = me.Labels["herdr.space"]
	}
	_, err := appDo("tab.new", args)
	return err
}

// paneOf is the id of the pane that shows terminal, from the window's listing; "" when none does.
func paneOf(terminal string) string {
	var l any
	if kit.Call(&l, "", "herdr-app", "ls") != nil {
		return ""
	}
	return findPane(l, terminal)
}

// findPane looks through a listing (spaces > tabs > terminals) for the entry of terminal that names its pane.
func findPane(v any, terminal string) string {
	switch x := v.(type) {
	case map[string]any:
		pane, _ := x["pane"].(string)
		if pane != "" && (x["terminal"] == terminal || x["address"] == terminal) {
			return pane
		}
		for _, c := range x {
			if p := findPane(c, terminal); p != "" {
				return p
			}
		}
	case []any:
		for _, c := range x {
			if p := findPane(c, terminal); p != "" {
				return p
			}
		}
	}
	return ""
}
