package herdrapp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/ChrisMakrutzki/pal/host"
	"github.com/ChrisMakrutzki/pal/host/internal/kit"
)

func TestTerminals(t *testing.T) {
	t.Setenv("HC_TERMINAL_ID", "t7")
	if a, ok := host.TerminalsFor(Host{}, false).(Terminals); !ok || a.Self != "t7" {
		t.Errorf("herdr-app: %#v", a)
	}
	t.Setenv("PAL_HERDR_SPACE", "sp1")
	t.Setenv("PAL_HERDR_TAB", "tb2")
	a := host.TerminalsFor(Host{}, false).(Terminals)
	if me, err := a.self(); err != nil || me.Labels["herdr.space"] != "sp1" || me.Labels["herdr.tab"] != "tb2" {
		t.Errorf("popup terminal's space: %+v %v", me, err)
	}
}

func TestSplitWhere(t *testing.T) {
	for where, want := range map[string][2]string{
		"api / run: web":       {"api", "run: web"},
		"Fix a / b / run: web": {"Fix a / b", "run: web"},
		"solo":                 {"solo", ""},
	} {
		if s, tb := splitWhere(where); s != want[0] || tb != want[1] {
			t.Errorf("%q: %q %q", where, s, tb)
		}
	}
}

// do is the JSON argument of a herdr-app do call, "" for another command.
func do(cmd []string, name string) map[string]any {
	if len(cmd) < 4 || cmd[0] != "herdr-app" || cmd[1] != "do" || cmd[2] != name {
		return nil
	}
	var args map[string]any
	json.Unmarshal([]byte(cmd[3]), &args)
	return args
}

// The viewer splits the pane the popup was opened over, shown, running its words as they are.
func TestBesideSplitsThePane(t *testing.T) {
	var split map[string]any
	calls, restore := kit.Fake(func(cmd []string, _ string) (string, error) {
		if a := do(cmd, "pane.split"); a != nil {
			split = a
			return `{"result":{"pane":"p9","terminal":"t9"}}`, nil
		}
		return "", nil
	})
	defer restore()
	b := beside{t: Terminals{Self: "t1", Space: "sp1", Tab: "tb1"}, pane: "p1"}
	if err := b.Beside("diff", "/my dir", []string{"/bin/pal", "-C", "/my dir", "diff", "show", "--here"}); err != nil {
		t.Fatal(err)
	}
	argv, _ := split["argv"].([]any)
	if len(*calls) != 1 || split["pane"] != "p1" || split["direction"] != "right" || len(argv) != 3 ||
		argv[2] != `cd '/my dir' && exec /bin/pal -C '/my dir' diff show --here` {
		t.Errorf("ran %q", *calls)
	}
}

func TestBesideFindsThePaneOfItsTerminal(t *testing.T) {
	var split map[string]any
	_, restore := kit.Fake(func(cmd []string, _ string) (string, error) {
		if cmd[0] == "herdr-app" && cmd[1] == "ls" {
			return `{"spaces":[{"id":"sp1","tabs":[{"id":"tb1","terminals":[{"terminal":"t0","pane":"p0"},{"terminal":"t1","pane":"p1"}]}]}]}`, nil
		}
		if a := do(cmd, "pane.split"); a != nil {
			split = a
		}
		return "", nil
	})
	defer restore()
	if err := (beside{t: Terminals{Self: "t1"}}).Beside("diff", "/w", []string{"pal"}); err != nil || split["pane"] != "p1" {
		t.Errorf("split %v: %v", split, err)
	}
}

// Without a pane to split, the viewer opens in a new tab that stays shown, and replaces no other viewer.
func TestBesideFallsBackToAShownTab(t *testing.T) {
	calls, restore := kit.Fake(func(cmd []string, _ string) (string, error) {
		if cmd[1] == "ls" {
			return `{"spaces":[]}`, nil
		}
		return "", nil
	})
	defer restore()
	b := beside{t: Terminals{Self: "t1", Space: "sp1", Tab: "tb1"}}
	if err := b.Beside("diff", "/w", []string{"pal"}); err != nil {
		t.Fatal(err)
	}
	var made map[string]any
	for _, c := range *calls {
		if strings.Contains(c, "tab.select") || strings.Contains(c, "tab.close") || strings.HasPrefix(c, "hc ") {
			t.Errorf("ran %q", c)
		}
		if strings.HasPrefix(c, "herdr-app do tab.new ") {
			json.Unmarshal([]byte(strings.TrimPrefix(c, "herdr-app do tab.new ")), &made)
		}
	}
	if made["name"] != "diff" || made["space"] != "sp1" || made["folder"] != "/w" {
		t.Errorf("tab.new %v", made)
	}
}

func TestRunInTabSelectsTheCallersTabAgain(t *testing.T) {
	calls, restore := kit.Fake(func(cmd []string, _ string) (string, error) {
		if cmd[0] == "hc" && cmd[1] == "ls" {
			return `{"terminals":[]}`, nil
		}
		return "", nil
	})
	defer restore()
	if err := (Terminals{Self: "t1", Space: "sp1", Tab: "tb1"}).RunInTab("run: web", "/w", "npm start", true); err != nil {
		t.Fatal(err)
	}
	c := *calls
	if len(c) != 3 || !strings.HasPrefix(c[1], `herdr-app do tab.new {"argv":[`) || !strings.Contains(c[1], `(npm start); s=$?`) ||
		!strings.Contains(c[1], `"name":"run: web"`) || c[2] != `herdr-app do tab.select {"id":"tb1"}` {
		t.Errorf("ran %q", c)
	}
}

// In another space a new tab goes there, and the caller's tab is selected again; a tab with the label in the
// caller's space is not the one.
func TestRunInTabInAnotherSpace(t *testing.T) {
	for name, ls := range map[string]string{
		"no terminals":         `{"terminals":[]}`,
		"same label elsewhere": `{"terminals":[{"address":"t5","state":"live","where":"one / claude"}]}`,
	} {
		calls, restore := kit.Fake(func(cmd []string, _ string) (string, error) {
			switch {
			case cmd[0] == "hc" && cmd[1] == "ls":
				return ls, nil
			case cmd[0] == "hc" && cmd[1] == "get":
				return `{"address":"t5","labels":{"herdr.space":"sp1","herdr.tab":"tb5"}}`, nil
			}
			return "", nil
		})
		err := (Terminals{Self: "t1", Space: "sp1", Tab: "tb1", Target: "sp2"}).RunInTab("claude", "/w", "claude", false)
		restore()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var news, selects []string
		for _, c := range *calls {
			switch {
			case strings.HasPrefix(c, "herdr-app do tab.new "):
				news = append(news, c)
			case strings.HasPrefix(c, "herdr-app do tab.select "), strings.HasPrefix(c, "hc send"):
				selects = append(selects, c)
			}
		}
		if len(news) != 1 || !strings.Contains(news[0], `"space":"sp2"`) ||
			len(selects) != 1 || selects[0] != `herdr-app do tab.select {"id":"tb1"}` ||
			(*calls)[len(*calls)-1] != selects[0] {
			t.Errorf("%s: ran %q", name, *calls)
		}
	}
}

func TestRunInTabIDReturnsTheNewTabsTerminal(t *testing.T) {
	for name, tc := range map[string]struct{ answer, want string }{
		"terminal":    {`{"result":{"tab":"tb9","terminal":"t9"}}`, "t9"},
		"no terminal": {`{"result":{"tab":"tb9"}}`, ""},
	} {
		calls, restore := kit.Fake(func(cmd []string, _ string) (string, error) {
			switch {
			case cmd[0] == "hc" && cmd[1] == "ls":
				return `{"terminals":[]}`, nil
			case cmd[0] == "herdr-app" && cmd[2] == "tab.new":
				return tc.answer, nil
			}
			return "", nil
		})
		id, err := (Terminals{Self: "t1", Space: "sp1", Tab: "tb1"}).RunInTabID("claude", "/w", "claude")
		restore()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		c := *calls
		if id != tc.want || len(c) != 3 || !strings.HasPrefix(c[1], "herdr-app do tab.new ") ||
			c[2] != `herdr-app do tab.select {"id":"tb1"}` {
			t.Errorf("%s: id %q, ran %q", name, id, c)
		}
	}
}

func TestRunInTabIDSendsToTheTabsTerminal(t *testing.T) {
	calls, restore := kit.Fake(func(cmd []string, _ string) (string, error) {
		switch {
		case cmd[0] == "hc" && cmd[1] == "ls":
			return `{"terminals":[{"address":"t5","state":"live","where":"sp / claude"}]}`, nil
		case cmd[0] == "hc" && cmd[1] == "get":
			return `{"address":"t5","state":"live","labels":{"herdr.space":"sp1","herdr.tab":"tb5"}}`, nil
		}
		return "", nil
	})
	defer restore()
	id, err := (Terminals{Self: "t1", Space: "sp1", Tab: "tb1"}).RunInTabID("claude", "/w", "claude")
	if err != nil {
		t.Fatal(err)
	}
	c := *calls
	if id != "t5" || len(c) != 3 || c[2] != "hc send t5 claude" {
		t.Errorf("id %q, ran %q", id, c)
	}
}

func TestTabTerminal(t *testing.T) {
	_, restore := kit.Fake(func(cmd []string, _ string) (string, error) {
		switch {
		case cmd[0] == "hc" && cmd[1] == "ls":
			return `{"terminals":[{"address":"t2","state":"live","where":"other / claude"},` +
				`{"address":"t3","state":"ended","where":"mine / claude"},` +
				`{"address":"t4","state":"live","where":"mine / claude"}]}`, nil
		case cmd[0] == "hc" && cmd[1] == "get" && cmd[2] == "t2":
			return `{"address":"t2","labels":{"herdr.space":"sp2"}}`, nil
		case cmd[0] == "hc" && cmd[1] == "get" && cmd[2] == "t4":
			return `{"address":"t4","labels":{"herdr.space":"sp1"}}`, nil
		}
		return "", nil
	})
	defer restore()
	a := Terminals{Self: "t1", Space: "sp1", Tab: "tb1"}
	if id, err := a.TabTerminal("claude"); err != nil || id != "t4" {
		t.Errorf("claude: %q %v", id, err)
	}
	if id, err := a.TabTerminal("codex"); err != nil || id != "" {
		t.Errorf("none: %q %v", id, err)
	}
	a.Target = "sp2" // agent start in the worktree's space: its tab, not the caller's
	if id, err := a.TabTerminal("claude"); err != nil || id != "t2" {
		t.Errorf("target: %q %v", id, err)
	}
}
