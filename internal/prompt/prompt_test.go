package prompt

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ChrisMakrutzki/pal/host"
	"github.com/ChrisMakrutzki/pal/internal/pal"
)

func newModel(t *testing.T) *model {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir()) // no user roles or commands
	reg := &pal.Registry{}
	reg.Add(pal.Builtins()...)
	reg.Add(pal.Command{Name: "deploy", Source: "project", Steps: []string{"sh true"},
		Args: []pal.Arg{{Name: "env", Complete: "enum", Options: []string{"staging", "prod"}},
			{Name: "force", Flag: true, Bool: true}}})
	m := &model{c: pal.NewCtx(nil, t.TempDir()), reg: reg, cache: map[string][]pal.Candidate{},
		loading: map[string]bool{}, errs: map[string]error{}, w: 100, h: 30}
	m.update()
	return m
}

// typeText feeds keys as the terminal would, running completer commands synchronously.
func typeText(m *model, s string) {
	for _, r := range s {
		k := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}}
		if r == ' ' {
			k = tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}}
		}
		press(m, k)
	}
}

func press(m *model, k tea.KeyMsg) tea.Cmd {
	_, cmd := m.Update(k)
	return settle(m, cmd)
}

func settle(m *model, cmd tea.Cmd) tea.Cmd {
	for cmd != nil {
		msg := cmd()
		if b, ok := msg.(tea.BatchMsg); ok { // Init: the line's values and the status
			for _, c := range b {
				settle(m, c)
			}
			return nil
		}
		switch msg.(type) {
		case loadedMsg:
			_, cmd = m.Update(msg)
		case scopeMsg: // then its status and the line's values
			_, next := m.Update(msg)
			return settle(m, next)
		default:
			return cmd
		}
	}
	return nil
}

func TestCommandSuggestionAndGhost(t *testing.T) {
	m := newModel(t)
	typeText(m, "space o")
	if len(m.rows) == 0 || m.rows[0].label != "space open" {
		t.Fatalf("rows: %+v", m.rows)
	}
	if g := m.ghost(); g != "pen" {
		t.Errorf("ghost = %q", g)
	}
	press(m, tea.KeyMsg{Type: tea.KeyTab})
	if m.input != "space open " || m.st.arg == nil || m.st.arg.Name != "dir" {
		t.Errorf("after tab: %q %+v", m.input, m.st.arg)
	}
}

func TestValueCompletionAndRun(t *testing.T) {
	m := newModel(t)
	typeText(m, "dep")
	press(m, tea.KeyMsg{Type: tea.KeyTab})
	typeText(m, "pr")
	if len(m.rows) != 1 || m.rows[0].insert != "prod" || m.ghost() != "od" {
		t.Fatalf("rows %+v ghost %q", m.rows, m.ghost())
	}
	cmd := press(m, tea.KeyMsg{Type: tea.KeyEnter}) // accepts prod, then the line is complete
	if m.chosen != "deploy prod" || cmd == nil {
		t.Errorf("chosen %q", m.chosen)
	}
}

func TestFlagsAfterArgs(t *testing.T) {
	m := newModel(t)
	typeText(m, "deploy staging ")
	if len(m.rows) != 1 || m.rows[0].label != "--force" {
		t.Fatalf("rows: %+v", m.rows)
	}
	typeText(m, "--f")
	press(m, tea.KeyMsg{Type: tea.KeyTab})
	if m.input != "deploy staging --force " {
		t.Errorf("input %q", m.input)
	}
}

func TestMissingArgStays(t *testing.T) {
	m := newModel(t)
	typeText(m, "space new ")
	m.rows = nil // no candidates loaded (no repo)
	press(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.chosen != "" || m.msg == "" {
		t.Errorf("chosen %q msg %q", m.chosen, m.msg)
	}
}

func TestLiteralTargetIsKept(t *testing.T) {
	m := newModel(t)
	typeText(m, "space new feat/x")
	m.rows = []row{{kind: "value", insert: "feat/xyz"}}
	press(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.chosen != "space new feat/x" {
		t.Errorf("chosen %q", m.chosen)
	}
}

// Esc clears the line, and closes on an empty one; ctrl+w takes one word.
func TestEscClearsThenCloses(t *testing.T) {
	m := newModel(t)
	typeText(m, "space new pr:1")
	press(m, tea.KeyMsg{Type: tea.KeyCtrlW})
	if m.input != "space new " {
		t.Errorf("ctrl+w: %q", m.input)
	}
	if _, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEsc}); m.input != "" || cmd != nil && isQuit(cmd) {
		t.Errorf("esc 1: %q", m.input)
	}
	if _, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEsc}); cmd == nil || !isQuit(cmd) {
		t.Error("esc on an empty line did not close")
	}
}

func isQuit(cmd tea.Cmd) bool {
	_, ok := cmd().(tea.QuitMsg)
	return ok
}

func TestRecent(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	Remember("runs")
	Remember("space new pr:1")
	Remember("runs")
	if got := Recent(); len(got) != 2 || got[0] != "runs" {
		t.Errorf("Recent = %q", got)
	}
}

func TestEmptyEnterRunsLatest(t *testing.T) {
	m := newModel(t)
	m.recent = []string{"claude update"}
	m.update()
	press(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.chosen != "claude update" {
		t.Errorf("enter on the empty line: chosen %q", m.chosen)
	}
}

func TestConfirm(t *testing.T) {
	m := newModel(t)
	typeText(m, "space remove feature --force")
	press(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.chosen != "" || m.confirm == "" || len(m.plan) != 1 || m.plan[0] != "space.remove feature --force=true --delete-branch=false --keep-branch=false" {
		t.Fatalf("first enter: chosen %q, confirm %q, plan %q", m.chosen, m.confirm, m.plan)
	}
	press(m, tea.KeyMsg{Type: tea.KeyEsc}) // cancels the question only
	if m.confirm != "" || m.input != "space remove feature --force" {
		t.Fatalf("esc: confirm %q, input %q", m.confirm, m.input)
	}
	press(m, tea.KeyMsg{Type: tea.KeyEnter})
	press(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.chosen != "space remove feature --force" {
		t.Errorf("second enter: chosen %q", m.chosen)
	}
}

func TestConfirmRowAction(t *testing.T) {
	m := newModel(t)
	m.rows = []row{{kind: "value", insert: "4200", of: "port"}}
	press(m, tea.KeyMsg{Type: tea.KeyCtrlX})
	if m.chosen != "" || m.confirm != "port stop 4200" {
		t.Fatalf("ctrl+x on a port ran at once: chosen %q, confirm %q", m.chosen, m.confirm)
	}
}

func TestFlagValueGetsItsOwnSuggestions(t *testing.T) {
	m := newModel(t)
	m.reg.Add(pal.Command{Name: "ship", Steps: []string{"sh true"}, Args: []pal.Arg{
		{Name: "what"},
		{Name: "env", Flag: true, Complete: "enum", Options: []string{"staging", "prod"}}}})
	typeText(m, "ship --env ")
	if !m.st.flagValue || len(m.rows) != 2 || m.rows[0].insert != "staging" {
		t.Fatalf("flag value rows: %+v (flagValue %v)", m.rows, m.st.flagValue)
	}
	press(m, tea.KeyMsg{Type: tea.KeyTab})
	if m.input != "ship --env staging " || m.st.arg == nil || m.st.arg.Name != "what" {
		t.Errorf("after tab: %q %+v", m.input, m.st.arg)
	}
}

func TestDollarSurvivesEditing(t *testing.T) {
	m := newModel(t)
	typeText(m, "space new x --task 'cost $5' --no-focus")
	for i := 0; i < 3; i++ { // each drop re-quotes the words before it
		press(m, tea.KeyMsg{Type: tea.KeyCtrlW})
		typeText(m, "--no-focus")
	}
	press(m, tea.KeyMsg{Type: tea.KeyCtrlW})
	if m.input != "space new x --task 'cost $5' " {
		t.Fatalf("input %q", m.input)
	}
	press(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.chosen != "space new x --task 'cost $5'" {
		t.Errorf("chosen %q", m.chosen)
	}
	words, _ := pal.Split(m.chosen)
	if words[4] != "cost $5" {
		t.Errorf("task word %q", words[4])
	}
}

func TestNewBranchRow(t *testing.T) {
	m := newModel(t)
	typeText(m, "space new ")
	for _, r := range m.rows {
		if r.detail == newBranchRow("x")[0].detail {
			t.Fatalf("new branch row with nothing typed: %+v", m.rows)
		}
	}
	typeText(m, "fix-x")
	if len(m.rows) == 0 || m.rows[0].insert != "fix-x" {
		t.Errorf("typed new branch row: %+v", m.rows)
	}
	for in, want := range map[string]string{"zzq": "zzq", "pr:1": "", "~/x": "", "./a": "", "-x": ""} {
		got := ""
		if r := newBranchRow(in); len(r) > 0 {
			got = r[0].insert
		}
		if got != want {
			t.Errorf("newBranchRow(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBrowseFolders(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, d := range []string{"Docs/sub", "repo/.git", ".hidden"} {
		if err := os.MkdirAll(filepath.Join(home, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	m := newModel(t)
	typeText(m, "space open ")
	if len(m.rows) != 0 { // the checkouts, of which this home has none; a path browses
		t.Fatalf("checkouts: %+v", m.rows)
	}
	typeText(m, "~/")
	if len(m.rows) != 2 || m.rows[0].insert != "~/repo/" || m.rows[1].insert != "~/Docs/" {
		t.Fatalf("home: %+v", m.rows)
	}
	press(m, tea.KeyMsg{Type: tea.KeyDown})
	press(m, tea.KeyMsg{Type: tea.KeyRight})
	if m.input != "space open ~/Docs/" || len(m.rows) != 1 || m.rows[0].insert != "~/Docs/sub/" {
		t.Fatalf("into Docs: %q %+v", m.input, m.rows)
	}
	press(m, tea.KeyMsg{Type: tea.KeyBackspace})
	if m.input != "space open ~/" {
		t.Fatalf("up: %q", m.input)
	}
	typeText(m, "D")
	press(m, tea.KeyMsg{Type: tea.KeyEnter}) // a name typed part way: the selected folder
	if m.chosen != "space open ~/Docs/" {
		t.Errorf("chosen %q", m.chosen)
	}
	m = newModel(t)
	typeText(m, "space open ~/Docs/")
	press(m, tea.KeyMsg{Type: tea.KeyEnter}) // typed up to its slash: that folder, not the one inside
	if m.chosen != "space open ~/Docs/" {
		t.Errorf("typed folder: chosen %q", m.chosen)
	}
}

// space open lists the checkouts until a path is typed; a name picks one of them.
func TestOpenListsCheckouts(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, d := range []string{"projects/webapp/.git", "projects/tools/.git"} {
		if err := os.MkdirAll(filepath.Join(home, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	m := newModel(t)
	typeText(m, "space open ")
	if len(m.rows) != 2 || m.browsing() {
		t.Fatalf("checkouts: %+v", m.rows)
	}
	typeText(m, "web")
	press(m, tea.KeyMsg{Type: tea.KeyEnter})
	if want := "space open " + filepath.Join(home, "projects/webapp"); m.chosen != want {
		t.Errorf("chosen %q, want %q (rows %+v)", m.chosen, want, m.rows)
	}
}

func TestPrefillAndRowActions(t *testing.T) {
	m := newModel(t)
	m.reg.Add(pal.Command{Name: "run stop", Steps: []string{"sh true"}, Args: []pal.Arg{{Name: "config"}}})
	m.reg.Add(pal.Command{Name: "space remove", Steps: []string{"sh true"}, Args: []pal.Arg{{Name: "worktree"}}})
	m.input = "run "
	m.update()
	m.rows = []row{{kind: "value", insert: "Staging", label: "Staging", of: "run"}}
	if acts := m.rowActions(); len(acts) == 0 || acts[0].Key != "ctrl+x" {
		t.Fatalf("run row actions: %+v", acts)
	}
	press(m, tea.KeyMsg{Type: tea.KeyCtrlX})
	if m.chosen != "run stop Staging" {
		t.Errorf("ctrl+x ran %q", m.chosen)
	}

	m = newModel(t)
	m.reg.Add(pal.Command{Name: "space remove", Steps: []string{"sh true"}, Args: []pal.Arg{{Name: "worktree"}}})
	m.input = "space open "
	m.update()
	m.rows = []row{{kind: "value", insert: "/w/feat x", label: "feat", of: "worktree"}}
	press(m, tea.KeyMsg{Type: tea.KeyCtrlD})
	if m.chosen != "" || m.input != "space remove '/w/feat x'" || m.hint == "" {
		t.Errorf("ctrl+d: chosen %q input %q hint %q", m.chosen, m.input, m.hint)
	}
	m.reg.Add(pal.Command{Name: "open pr", Steps: []string{"sh true"}, Args: []pal.Arg{{Name: "pr"}}})
	m.rows = []row{{kind: "value", insert: "pr:1", of: "pr"}}
	if acts := m.rowActions(); len(acts) != 1 || acts[0].Line("pr:1") != "open pr 1" {
		t.Errorf("pr row: %+v", acts)
	}
	// a registry without open pr (as where the repo isn't on GitHub) offers no ctrl+o
	m.reg = &pal.Registry{}
	m.reg.Add(pal.Command{Name: "space open", Steps: []string{"sh true"}})
	if acts := m.rowActions(); len(acts) != 0 {
		t.Errorf("unavailable action offered: %+v", acts)
	}
}

func TestPrefillLoadsOnInit(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	reg := &pal.Registry{}
	reg.Add(pal.Command{Name: "deploy", Steps: []string{"sh true"},
		Args: []pal.Arg{{Name: "env", Complete: "enum", Options: []string{"staging", "prod"}}}})
	m := &model{c: pal.NewCtx(nil, t.TempDir()), reg: reg, cache: map[string][]pal.Candidate{},
		loading: map[string]bool{}, errs: map[string]error{}, input: "deploy ", w: 80, h: 20}
	settle(m, m.Init())
	if len(m.rows) != 2 || m.rows[0].insert != "staging" {
		t.Errorf("prefilled line's values not loaded: %+v", m.rows)
	}
}

func TestRankingByUse(t *testing.T) {
	m := newModel(t)
	now := time.Now().Unix()
	m.usage = Usage{
		cmdKey("space close"):                 {N: 1, Last: now - 30*24*3600}, // old: 0.5
		cmdKey("space remove"):                {N: 3, Last: now},              // 12
		valKey("deploy", "env", "prod"):       {N: 2, Last: now},
		cmdKey("claude update"):               {N: 9, Last: now}, // no prefix match: stays after the prefixed ones
		valKey("go", "place", "t9"):           {N: 9, Last: now},
		valKey("space open", "target", "x:1"): {N: 1, Last: now},
	}
	typeText(m, "space ")
	// the most used first, but one that asks first (space remove) is never the first guess
	if len(m.rows) < 3 || m.rows[0].label != "space close" || m.rows[1].label != "space remove" {
		t.Errorf("commands by use: %v", labels(m.rows))
	}
	m.input = ""
	typeText(m, "deploy ")
	if len(m.rows) != 2 || m.rows[0].insert != "prod" {
		t.Errorf("values by use: %v", labels(m.rows))
	}
}

func labels(rows []row) []string {
	var out []string
	for _, r := range rows {
		out = append(out, r.label)
	}
	return out
}

func TestRecordUse(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	m := newModel(t)
	RecordUse(m.reg, m.c.Vars, "deploy prod --force")
	RecordUse(m.reg, m.c.Vars, "deploy prod")
	RecordUse(m.reg, m.c.Vars, "bogus thing")
	u := LoadUsage()
	if u[cmdKey("deploy")].N != 2 || u[valKey("deploy", "env", "prod")].N != 2 || len(u) != 2 {
		t.Errorf("usage: %+v", u)
	}
}

// Every key the footer names for a row runs its action, also a user's own from a [[keys]] table.
func TestRowActionKeysAllWork(t *testing.T) {
	keys := map[string]tea.KeyType{"ctrl+d": tea.KeyCtrlD, "ctrl+o": tea.KeyCtrlO, "ctrl+x": tea.KeyCtrlX, "ctrl+l": tea.KeyCtrlL,
		"ctrl+r": tea.KeyCtrlR, "ctrl+g": tea.KeyCtrlG}
	for _, kind := range []string{"worktree", "checkout", "pr", "issue", "run", "port"} {
		m := newModel(t)
		m.reg.Add(pal.Command{Name: "open pr", Steps: []string{"sh true"}, Args: []pal.Arg{{Name: "pr"}}},
			pal.Command{Name: "open issue", Steps: []string{"sh true"}, Args: []pal.Arg{{Name: "issue"}}})
		m.reg.AddKeys(pal.Action{Kind: "pr", Key: "ctrl+g", Name: "deploy it", Command: "deploy staging"})
		as := m.reg.Actions(kind)
		if len(as) == 0 {
			t.Errorf("%s: no actions", kind)
		}
		for _, a := range as {
			m.chosen, m.input, m.confirm = "", "", ""
			m.rows, m.sel = []row{{kind: "value", insert: "v", of: kind}}, 0
			k, ok := keys[a.Key]
			if !ok {
				t.Fatalf("%s: no key message for %s", kind, a.Key)
			}
			m.out = nil
			m.Update(tea.KeyMsg{Type: k})
			ran := ""
			if m.out != nil { // a command that only reads runs here
				ran = m.out.line
			}
			if want := a.Line("v"); m.chosen != want && m.input != want && m.confirm != want && ran != want {
				t.Errorf("%s %s: chosen %q input %q, want %q", kind, a.Key, m.chosen, m.input, want)
			}
		}
	}
}

// The cursor moves along the line: typing and deleting happen at it, and enter runs the line as it stands.
func TestCursorEditing(t *testing.T) {
	m := newModel(t)
	typeText(m, "deploy prd")
	press(m, tea.KeyMsg{Type: tea.KeyLeft})
	typeText(m, "o")
	if m.input+m.tail != "deploy prod" || m.tail != "d" {
		t.Fatalf("after insert: %q|%q", m.input, m.tail)
	}
	press(m, tea.KeyMsg{Type: tea.KeyHome})
	if m.input != "" || m.tail != "deploy prod" {
		t.Fatalf("home: %q|%q", m.input, m.tail)
	}
	press(m, tea.KeyMsg{Type: tea.KeyEnd})
	press(m, tea.KeyMsg{Type: tea.KeyLeft})
	press(m, tea.KeyMsg{Type: tea.KeyDelete})
	typeText(m, "d")
	press(m, tea.KeyMsg{Type: tea.KeyLeft})
	press(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.chosen != "deploy prod" {
		t.Errorf("chosen %q (msg %q)", m.chosen, m.msg)
	}
}

// --dry-run in the prompt's line runs a command with confirm at once, here: it changes nothing, and the prompt stays.
func TestDryRunInPrompt(t *testing.T) {
	m := newModel(t)
	m.reg.Add(pal.Command{Name: "nuke", Confirm: true, Steps: []string{"sh true"}})
	typeText(m, "nuke --dry-run")
	cmd := press(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.chosen != "" || m.confirm != "" || m.out == nil || !m.out.running || m.input != "" {
		t.Fatalf("chosen %q confirm %q out %+v", m.chosen, m.confirm, m.out)
	}
	finish(m, cmd)
	if m.out.running || len(m.out.lines) != 1 || m.out.lines[0] != "▸ sh true" {
		t.Errorf("out %+v", m.out)
	}
	typeText(m, "d") // typing goes back to the line
	if m.out != nil || m.input != "d" {
		t.Errorf("after typing: out %v input %q", m.out, m.input)
	}
}

// finish runs what a key started in the background and hands its messages to the model.
func finish(m *model, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		for _, c := range msg {
			finish(m, c)
		}
	case nil:
	default:
		m.Update(msg)
	}
}

// A command that only reads runs here: its report replaces the suggestions and can be scrolled.
func TestReadsStayOpen(t *testing.T) {
	m := newModel(t)
	m.reg.Add(pal.Command{Name: "ports", Steps: []string{"port.list"}}, pal.Command{Name: "say", Steps: []string{"sh echo hi"}})
	typeText(m, "ports")
	finish(m, press(m, tea.KeyMsg{Type: tea.KeyEnter}))
	if m.chosen != "" || m.out == nil || m.out.running || len(m.out.lines) == 0 {
		t.Fatalf("ports: chosen %q out %+v", m.chosen, m.out)
	}
	if v := m.View(); !strings.Contains(v, "› ports") {
		t.Errorf("view: %s", v)
	}
	if got := Recent(); len(got) == 0 || got[0] != "ports" {
		t.Errorf("recent %q", got)
	}
	press(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.out != nil {
		t.Error("esc left the result")
	}
	typeText(m, "say")
	press(m, tea.KeyMsg{Type: tea.KeyEnter}) // a shell step may do anything: it runs in the terminal
	if m.chosen != "say" || m.out != nil {
		t.Errorf("say: chosen %q out %v", m.chosen, m.out)
	}
}

// Matching: initials and a name without its spaces find a command, a name beats a description, and a command that
// asks first is not the first guess.
func TestMatchingAndOrder(t *testing.T) {
	first := func(typed string) string {
		m := newModel(t)
		typeText(m, typed)
		if len(m.rows) == 0 {
			return ""
		}
		return m.rows[0].label
	}
	for typed, want := range map[string]string{"sn": "space new", "spnew": "space new", "new sp": "space new", "space cleanup": "space cleanup"} {
		if got := first(typed); got != want {
			t.Errorf("%q: first %q, want %q", typed, got, want)
		}
	}
	if got := first("sp"); got == "space cleanup" || got == "space remove" {
		t.Errorf("sp: first is %q, which asks first", got)
	}
}

// Right at the end of the line takes the suggestion shown after the cursor; text needs no quotes.
func TestRightAcceptsAndRestOfLine(t *testing.T) {
	m := newModel(t)
	typeText(m, "deploy st")
	press(m, tea.KeyMsg{Type: tea.KeyRight})
	if m.input != "deploy staging " {
		t.Errorf("right: %q", m.input)
	}
	m = newModel(t)
	m.reg.Add(pal.Command{Name: "tell", Steps: []string{`sh echo "$text"`}, Args: []pal.Arg{{Name: "who"}, {Name: "text", Rest: true}}})
	typeText(m, "tell a1 look at the test")
	press(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.chosen != "tell a1 look at the test" {
		t.Errorf("rest: chosen %q msg %q", m.chosen, m.msg)
	}
}

// ctrl+k lists the selected row's actions; enter runs the one selected.
func TestActionsMenu(t *testing.T) {
	m := newModel(t)
	m.rows, m.sel = []row{{kind: "value", insert: "feat", label: "feat", of: "worktree"}}, 0
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlK})
	if len(m.menu) != 2 {
		t.Fatalf("menu %+v", m.menu)
	}
	if v := m.View(); !strings.Contains(v, "actions on") || !strings.Contains(v, "update branch") {
		t.Errorf("view: %s", v)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.menu != nil || m.chosen != "branch update feat" {
		t.Errorf("menu %v chosen %q input %q", m.menu, m.chosen, m.input)
	}
}

// A long list says where in it the rows shown are, and page down moves a screenful.
func TestListPosition(t *testing.T) {
	m := newModel(t)
	m.h = 16
	v := m.View()
	if !strings.Contains(v, "of "+fmt.Sprint(len(m.rows))) || !strings.Contains(v, "↓ more") {
		t.Fatalf("view: %s", v)
	}
	press(m, tea.KeyMsg{Type: tea.KeyPgDown})
	if m.sel != m.page || !strings.Contains(m.View(), "↑ more") {
		t.Errorf("sel %d page %d", m.sel, m.page)
	}
}

// The line takes pal's own options: they are not the command's arguments, wherever they are typed.
func TestGlobalFlagsInPrompt(t *testing.T) {
	m := newModel(t)
	typeText(m, "deploy prod --json")
	press(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.chosen != "deploy prod --json" {
		t.Errorf("chosen %q msg %q", m.chosen, m.msg)
	}
	m = newModel(t)
	typeText(m, "--dry-run dep")
	press(m, tea.KeyMsg{Type: tea.KeyTab})
	if m.input != "--dry-run deploy " || m.st.cmd == nil || m.st.arg == nil || m.st.arg.Name != "env" {
		t.Errorf("input %q state %+v", m.input, m.st)
	}
}

// otherProject is a folder with a command of its own, hello, and one that asks first, wipe.
func otherProject(t *testing.T) string {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".pal"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := "[[commands]]\nname = \"hello\"\nsteps = [\"sh true\"]\nargs = [{name = \"who\", complete = \"enum\", options = [\"world\", \"moon\"]}]\n\n" +
		"[[commands]]\nname = \"wipe\"\nconfirm = true\nsteps = [\"sh true\"]\n"
	if err := os.WriteFile(filepath.Join(dir, ".pal", "config.toml"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// A line with -C is another directory's: its commands and values are suggested, checked and confirmed as there.
func TestOtherDirectory(t *testing.T) {
	dir := otherProject(t)
	m := newModel(t)
	typeText(m, "-C "+dir+" hel")
	if len(m.rows) == 0 || m.rows[0].label != "hello" {
		t.Fatalf("rows %+v msg %q", m.rows, m.msg)
	}
	press(m, tea.KeyMsg{Type: tea.KeyTab})
	if m.input != "-C "+dir+" hello " || len(m.rows) != 2 || m.rows[0].insert != "world" {
		t.Fatalf("input %q rows %+v", m.input, m.rows)
	}
	typeText(m, "mo")
	press(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.chosen != "-C "+dir+" hello moon" {
		t.Errorf("chosen %q msg %q", m.chosen, m.msg)
	}

	m = newModel(t) // the option goes anywhere, and the command there still asks first
	typeText(m, "wipe")
	if m.st.cmd != nil {
		t.Fatalf("wipe is not a command here: %+v", m.st)
	}
	typeText(m, " -C "+dir+" ")
	press(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.chosen != "" || m.confirm == "" {
		t.Fatalf("chosen %q confirm %q msg %q", m.chosen, m.confirm, m.msg)
	}
	press(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.chosen != "wipe -C "+dir {
		t.Errorf("chosen %q", m.chosen)
	}

	m = newModel(t) // back here without it, and nothing runs in a directory that is none
	typeText(m, "-C "+dir+" ")
	press(m, tea.KeyMsg{Type: tea.KeyCtrlU})
	typeText(m, "deploy ")
	if m.st.cmd == nil || m.st.cmd.Name != "deploy" {
		t.Errorf("deploy is a command here: %+v", m.st)
	}
	press(m, tea.KeyMsg{Type: tea.KeyCtrlU})
	typeText(m, "-C /definitely/not/here deploy prod")
	press(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.chosen != "" || !strings.Contains(m.msg, "not a directory") {
		t.Errorf("chosen %q msg %q", m.chosen, m.msg)
	}
}

// ctrl+g picks the project the line runs in and goes on with the line; a second time picks another.
func TestPickProject(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, p := range []string{"alpha", "beta"} {
		if err := os.MkdirAll(filepath.Join(home, "projects", p, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	m := newModel(t)
	typeText(m, "deploy pr")
	press(m, tea.KeyMsg{Type: tea.KeyCtrlG})
	if m.input != "-C " || m.tail != "deploy pr" || len(m.rows) != 2 || m.rows[1].label != "beta" {
		t.Fatalf("input %q tail %q rows %+v", m.input, m.tail, m.rows)
	}
	press(m, tea.KeyMsg{Type: tea.KeyDown})
	press(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.input != "-C ~/projects/beta deploy pr" || m.tail != "" || m.chosen != "" {
		t.Fatalf("input %q tail %q chosen %q", m.input, m.tail, m.chosen)
	}
	if m.c.Dir != filepath.Join(home, "projects", "beta") {
		t.Errorf("the line is about %s", m.c.Dir)
	}
	press(m, tea.KeyMsg{Type: tea.KeyCtrlG})
	typeText(m, "al")
	press(m, tea.KeyMsg{Type: tea.KeyTab})
	if m.input != "-C ~/projects/alpha deploy pr" {
		t.Errorf("input %q tail %q", m.input, m.tail)
	}
}

func TestGhostOnAnEmptyLine(t *testing.T) {
	m := newModel(t)
	if len(m.rows) == 0 {
		t.Fatal("no rows")
	}
	for i := 0; i < len(m.rows); i++ { // every row shows what tab takes, as it does once something is typed
		if g, want := m.ghost(), strings.TrimRight(m.rows[m.sel].insert, " "); g != want {
			t.Errorf("row %d: ghost = %q, want %q", i, g, want)
		}
		press(m, tea.KeyMsg{Type: tea.KeyDown})
	}
}

func TestEnterTakesTheRowMovedTo(t *testing.T) {
	m := newModel(t)
	typeText(m, "space new 58")
	m.cache[m.key()] = []pal.Candidate{{Value: "pr:5866", Title: "a PR"}}
	m.update()
	if len(m.rows) != 2 || m.rows[0].insert != "58" || m.rows[1].insert != "pr:5866" {
		t.Fatalf("rows: %+v", m.rows)
	}
	press(m, tea.KeyMsg{Type: tea.KeyDown})
	press(m, tea.KeyMsg{Type: tea.KeyEnter}) // not the 58 typed, which is a row of its own
	if m.chosen != "space new pr:5866" {
		t.Errorf("chosen %q, input %q", m.chosen, m.input)
	}

	m = newModel(t)
	typeText(m, "deploy ") // an optional value: enter alone runs without it, a row moved to is taken
	press(m, tea.KeyMsg{Type: tea.KeyDown})
	press(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.chosen != "deploy prod" {
		t.Errorf("chosen %q, input %q, rows %+v", m.chosen, m.input, m.rows)
	}
}

// roleModel is newModel with role files (name → text) in the user's roles folder.
func roleModel(t *testing.T, roles map[string]string) *model {
	t.Helper()
	m := newModel(t)
	cfg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	dir := filepath.Join(cfg, "pal", "roles")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, text := range roles {
		if err := os.WriteFile(filepath.Join(dir, name+".md"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	m.roles = nil // read them anew
	m.update()
	return m
}

var testRoles = map[string]string{
	"foreman":  "---\ndescription: steers all spaces\nagent: claude\nmodel: opus\nwhere: ~\n---\nSteer.\n",
	"reviewer": "---\ndescription: reviews a branch\n---\nReview.\n",
	"bare":     "Just text.\n",
	"broken":   "---\nnope: x\n---\n",
}

func rowOf(rows []row, label string) *row {
	for i := range rows {
		if rows[i].label == label {
			return &rows[i]
		}
	}
	return nil
}

// Each role is a row: one with a where runs space open --role at once, one without fills space new --role and asks
// for the target.
func TestRoleRows(t *testing.T) {
	m := roleModel(t, testRoles)
	for label, detail := range map[string]string{"foreman": "steers all spaces (claude, opus)", "reviewer": "reviews a branch", "bare": ""} {
		if r := rowOf(m.rows, label); r == nil || r.detail != detail || r.role == nil {
			t.Errorf("%s: row %+v, want detail %q", label, r, detail)
		}
	}
	if r := rowOf(m.rows, "broken"); r != nil || m.msg != "" {
		t.Errorf("broken role: row %+v, msg %q", r, m.msg)
	}
	if r := rowOf(m.rows, "foreman"); r.insert != "space open --role foreman" || r.cmd.Name != "space open" {
		t.Errorf("foreman: %+v", r)
	}
	if r := rowOf(m.rows, "reviewer"); r.insert != "space new --role reviewer " || r.cmd.Name != "space new" {
		t.Errorf("reviewer: %+v", r)
	}

	typeText(m, "fore")
	if len(m.rows) == 0 || m.rows[0].label != "foreman" {
		t.Fatalf("fore: %v", labels(m.rows))
	}
	if cmd := press(m, tea.KeyMsg{Type: tea.KeyEnter}); m.chosen != "space open --role foreman" || cmd == nil || !isQuit(cmd) {
		t.Errorf("enter on foreman: chosen %q, msg %q", m.chosen, m.msg)
	}

	// tab only fills the line; enter then runs it, without a dir picked
	m = roleModel(t, testRoles)
	typeText(m, "forem")
	press(m, tea.KeyMsg{Type: tea.KeyTab})
	if m.input != "space open --role foreman" || m.chosen != "" {
		t.Fatalf("tab on foreman: %q, chosen %q", m.input, m.chosen)
	}
	press(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.chosen != "space open --role foreman" {
		t.Errorf("enter after tab: chosen %q, msg %q", m.chosen, m.msg)
	}

	// a role without where: enter fills space new and lists the targets; nothing runs
	for _, cached := range []bool{false, true} {
		m = roleModel(t, testRoles)
		if cached {
			m.cache[m.c.Dir+"\x00space new\x00target"] = []pal.Candidate{{Value: "pr:1", Kind: "pr"}}
		}
		typeText(m, "revi")
		if len(m.rows) == 0 || m.rows[0].label != "reviewer" {
			t.Fatalf("revi: %v", labels(m.rows))
		}
		press(m, tea.KeyMsg{Type: tea.KeyEnter})
		if m.input != "space new --role reviewer " || m.chosen != "" || m.st.arg == nil || m.st.arg.Name != "target" {
			t.Errorf("enter on reviewer (cached %v): %q, chosen %q, arg %+v", cached, m.input, m.chosen, m.st.arg)
		}
		if cached && (len(m.rows) != 1 || m.rows[0].insert != "pr:1") {
			t.Errorf("target rows: %+v", m.rows)
		}
	}
	// the same after picking it with the arrow keys
	m = roleModel(t, testRoles)
	m.cache[m.c.Dir+"\x00space new\x00target"] = []pal.Candidate{{Value: "pr:1", Kind: "pr"}}
	for m.rows[m.sel].label != "reviewer" {
		press(m, tea.KeyMsg{Type: tea.KeyDown})
	}
	press(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.input != "space new --role reviewer " || m.chosen != "" {
		t.Errorf("picked reviewer: %q, chosen %q", m.input, m.chosen)
	}
	press(m, tea.KeyMsg{Type: tea.KeyEnter}) // takes the target, then runs
	if m.chosen != "space new --role reviewer pr:1" {
		t.Errorf("with its target: chosen %q, msg %q", m.chosen, m.msg)
	}
}

// Without role files the rows are what they were.
func TestRoleRowsWithoutRoles(t *testing.T) {
	for _, typed := range []string{"", "sp", "rev", "fore"} {
		plain := newModel(t)
		typeText(plain, typed)
		m := roleModel(t, nil)
		typeText(m, typed)
		if fmt.Sprint(rowsShown(m.rows)) != fmt.Sprint(rowsShown(plain.rows)) || m.ghost() != plain.ghost() || m.footer() != plain.footer() {
			t.Errorf("%q: %v\nwant %v", typed, rowsShown(m.rows), rowsShown(plain.rows))
		}
	}
}

func rowsShown(rows []row) []string {
	var out []string
	for _, r := range rows {
		out = append(out, r.kind+"|"+r.label+"|"+r.insert+"|"+r.detail)
	}
	return out
}

// A role used often ranks before unused commands that fit as well.
func TestRoleRowsRankByUse(t *testing.T) {
	m := roleModel(t, testRoles)
	for i := 0; i < 3; i++ {
		RecordUse(m.reg, m.c.Vars, "space open --role foreman")
	}
	m.usage = LoadUsage()
	m.update()
	// space open was used as often (the line ran it): the others come after the role
	got := labels(m.rows)
	if i := slices.Index(got, "foreman"); i < 0 || i > 1 || got[1-i] != "space open" {
		t.Errorf("rows: %v", got)
	}
}

// Role rows follow their command: none outside Rex, and outside a repository only those that need no target.
func TestRoleRowsHidden(t *testing.T) {
	m := roleModel(t, testRoles)
	m.reg.Hide(m.c) // no Rex, no repository
	m.update()
	for _, r := range m.rows {
		if r.role != nil {
			t.Errorf("outside Rex: role row %q", r.label)
		}
	}
	m = roleModel(t, testRoles)
	m.c.Host = rexHost{}
	m.reg.Hide(m.c) // Rex, no repository
	m.update()
	if rowOf(m.rows, "foreman") == nil || rowOf(m.rows, "reviewer") != nil || rowOf(m.rows, "bare") != nil {
		t.Errorf("outside a repository: %v", labels(m.rows))
	}
}

// rexHost is a host that is there, for what needs Rex; nothing of it is used.
type rexHost struct{ host.App }
