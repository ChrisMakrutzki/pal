// Package prompt is pal's interactive command prompt: type a command, get its name and then each argument's values
// suggested as you go, see what it will do, and run it with enter.
//
//	tab            accept the selected suggestion
//	enter          run the line (accepting the selected suggestion first when the word is unfinished, or when it
//	               was moved to with the arrow keys)
//	up/down        move through the suggestions (also ctrl+p/ctrl+n; page up/down a screenful)
//	left/right     move the cursor (also home/end, ctrl+a/ctrl+e); right at the end takes the suggestion shown
//	esc            clear the line; on an empty line, close
//	ctrl+u         clear the line before the cursor
//	ctrl+w         drop the word before the cursor
//	ctrl+k         the actions on the selected row; each also has its own ctrl+ letter (pal.Action)
//	ctrl+g         run the line in another project: pick it, and the line goes on there (-C <project>)
//
// A line with -C <dir> is another project's: its commands, values and status are that directory's from then on.
//
// Suggestions match what was typed by name first (also by initials, sn: space new), then by description. A command
// that only reads (status, run logs, a --dry-run) shows its result here and the prompt stays open.
package prompt

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/ChrisMakrutzki/pal/core"
	"github.com/ChrisMakrutzki/pal/internal/pal"
	"github.com/ChrisMakrutzki/pal/theme"
)

var (
	cSelect lipgloss.TerminalColor // the selected row's background, set by Run before the screen starts

	sText   = lipgloss.NewStyle().Foreground(theme.Text)
	sMuted  = lipgloss.NewStyle().Foreground(theme.Muted)
	sGhost  = lipgloss.NewStyle().Foreground(theme.Muted).Faint(true)
	sAccent = lipgloss.NewStyle().Foreground(theme.Accent).Bold(true)
	sRed    = lipgloss.NewStyle().Foreground(theme.Red)
	sWarn   = lipgloss.NewStyle().Foreground(theme.Yellow)
	sGood   = lipgloss.NewStyle().Foreground(theme.Green)
	sKind   = lipgloss.NewStyle().Foreground(theme.Purple)
	sMark   = lipgloss.NewStyle().Foreground(theme.Accent).Bold(true) // the letters of a row that matched
	sCursor = lipgloss.NewStyle().Reverse(true)
	sTitle  = lipgloss.NewStyle().Foreground(theme.Accent).Bold(true).Padding(0, 1)
)

// row is a suggestion: Insert replaces the word being typed (or, for a recent line, the whole line).
type row struct {
	kind   string // "command", "value", "flag", "recent"
	insert string
	label  string
	detail string
	cmd    *pal.Command
	role   *pal.Role // a role's row: cmd is the space open or space new its line runs
	of     string    // a value's kind (pal.Candidate.Kind): what its row actions are
	pinned bool      // stays first (pal.Candidate.Pinned)
	tier   int       // how well it fits what was typed (see tier)
}

// rowActions are the selected row's actions that this directory can run (pal.Action, by the kind of its value).
func (m *model) rowActions() []pal.Action {
	if len(m.rows) == 0 || m.rows[m.sel].kind != "value" {
		return nil
	}
	return m.reg.Actions(m.rows[m.sel].of)
}

// state is what the line means so far.
type state struct {
	done    []string     // finished words
	partial string       // the word being typed ("" after a space)
	cmd     *pal.Command // the command the finished words name, if any
	rest    []string     // finished words after the command name
	arg     *pal.Arg     // the argument the partial word fills, if any
	// flagValue: arg is a --flag waiting for its value, not a positional argument
	flagValue bool
	own       []string // the finished words that are pal's own options (-C dir, --dry-run), as written
	words     []string // the finished words without them: the command and its arguments
	dir       string   // the directory -C names, absolute; "" for where the prompt was opened
	// scope: the word being typed is the value of -C, arg its argument
	scope bool
	// loading: dir is not read yet (or is no directory), so the line cannot be told
	loading bool
}

// scope is a directory the line can be about: where the prompt was opened, or the one -C names.
type scope struct {
	c   *pal.Ctx
	reg *pal.Registry
	err error // why it is none (not a directory)
}

// scopeMsg is the directory a line's -C names, read in the background.
type scopeMsg struct {
	dir string
	sc  *scope
}

// scopeArg is the value of -C: a project to pick, or a folder typed.
var scopeArg = pal.Arg{Name: "project", Complete: "project", Description: "the project (or folder) to run the command in"}

// statusMsg is the status of dir's worktree, found out in the background for the header.
type statusMsg struct {
	dir   string
	parts []pal.StatusPart
}

// output is the result of a command the prompt ran itself.
type output struct {
	line    string   // the command line
	lines   []string // what it reported; nil while it runs
	failed  bool
	running bool
	top     int // the first line shown
}

// ranMsg is the result of the command line the prompt ran.
type ranMsg struct {
	line   string
	text   string
	failed bool
}

type loadedMsg struct {
	key   string
	cands []pal.Candidate
	err   error
}

type model struct {
	usage Usage // how often and lately commands and values were run: the ranking
	// c and reg are the directory the line is about: home's, or with -C that of scopes (analyze sets them)
	c       *pal.Ctx
	reg     *pal.Registry
	home    *scope            // where the prompt was opened
	scopes  map[string]*scope // the directories lines named with -C, by absolute path; nil while one is read
	input   string            // the line up to the cursor: what the suggestions are for
	tail    string            // the line after the cursor
	sel     int
	rows    []row
	st      state
	cache   map[string][]pal.Candidate
	roles   map[string][]pal.Role // the roles that read, by directory: read once
	loading map[string]bool
	errs    map[string]error
	recent  []string
	msg     string
	chosen  string
	picked  bool   // the selection was moved with the arrow keys since the last edit
	hint    string // what enter will do, after a row action filled the line
	// confirm is the line waiting for a second enter (a command with confirm), plan its steps as they will run
	confirm string
	plan    []string
	status  map[string][]pal.StatusPart // the header's status line by directory; none until loaded (or outside a repository)
	query   string                      // what the rows were matched against, for marking the letters that matched
	page    int                         // how many rows the list shows
	// menu is the selected row's actions to choose from (ctrl+k), menuSel the one selected; nil when closed
	menu    []pal.Action
	menuSel int
	// out is what a command run from here reported (one that only reads), shown instead of the suggestions
	out  *output
	w, h int
}

// Run shows the prompt, its line started with prefill (e.g. "space new "), and returns the line to run, "" when
// closed without one.
func Run(c *pal.Ctx, reg *pal.Registry, prefill string) (string, error) {
	m := &model{c: c, reg: reg, cache: map[string][]pal.Candidate{}, loading: map[string]bool{},
		errs: map[string]error{}, recent: runnable(reg, Recent()), input: prefill, usage: LoadUsage()}
	cSelect = theme.Select() // asks the terminal, so before bubbletea reads the input
	// Init analyses the line and starts loading its values
	if _, err := tea.NewProgram(m, tea.WithAltScreen()).Run(); err != nil {
		return "", err
	}
	if m.chosen != "" {
		m.record(m.chosen)
	}
	return m.chosen, nil
}

// runnable are the lines whose command exists here (a renamed command's old lines drop out).
// A line for another directory (-C) stays: its commands are that directory's.
func runnable(reg *pal.Registry, lines []string) []string {
	var out []string
	for _, l := range lines {
		g, tokens, err := pal.SplitGlobals(words(l))
		if err != nil {
			continue
		}
		if _, _, err := reg.Match(tokens); err == nil || g.Dir != "" {
			out = append(out, l)
		}
	}
	return out
}

// words splits the line leniently: an open quote counts as closed.
func words(s string) []string {
	if w, err := pal.Split(s); err == nil {
		return w
	}
	for _, q := range []string{"'", `"`} {
		if w, err := pal.Split(s + q); err == nil {
			return w
		}
	}
	return strings.Fields(s)
}

func (m *model) analyze() state {
	var st state
	all := words(m.input)
	if m.input == "" || strings.HasSuffix(m.input, " ") {
		st.done = all
	} else if len(all) > 0 {
		st.done, st.partial = all[:len(all)-1], all[len(all)-1]
	}
	done := st.done
	if n := len(done); n > 0 && done[n-1] == "-C" { // its value is the word being typed
		st.scope, done = true, done[:n-1]
	}
	g, own, rest, err := pal.GlobalWords(done)
	if err != nil { // another option still waits for its value: read as before
		own, rest = nil, done
	}
	st.own, st.words = own, rest
	if m.home == nil {
		m.home = &scope{c: m.c, reg: m.reg}
	}
	sc := m.home
	if g.Dir != "" {
		st.dir = m.abs(g.Dir)
		if sc = m.scopes[st.dir]; sc == nil || sc.err != nil {
			st.loading = true
			return st
		}
	}
	m.c, m.reg = sc.c, sc.reg // the line is about this directory from here on
	if st.scope {
		st.arg = &scopeArg
		return st
	}
	if cmd, rest, err := m.reg.Match(st.words); err == nil {
		st.cmd, st.rest = cmd, rest
		a, fv := pal.NextArg(cmd, rest)
		switch {
		case fv:
			st.arg, st.flagValue = a, true
		case !strings.HasPrefix(st.partial, "--"):
			st.arg = a
		}
	}
	return st
}

// abs is the directory dir names as typed after -C: ~ is home, a relative one is from where the prompt was opened.
func (m *model) abs(dir string) string {
	dir = core.ExpandHome(dir)
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(m.home.c.Dir, dir)
	}
	return filepath.Clean(dir)
}

// loadScope reads dir (its repository, config and commands) in the background, once.
func (m *model) loadScope(dir string) tea.Cmd {
	if _, asked := m.scopes[dir]; asked {
		return nil
	}
	if m.scopes == nil {
		m.scopes = map[string]*scope{}
	}
	m.scopes[dir] = nil
	home := m.home.c
	return func() tea.Msg {
		if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
			return scopeMsg{dir, &scope{err: fmt.Errorf("not a directory: %s", core.ShortPath(dir))}}
		}
		c := pal.NewCtx(home.Host, dir)
		c.Interactive, c.Capture = home.Interactive, home.Capture
		return scopeMsg{dir, &scope{c: c, reg: pal.Load(c)}}
	}
}

// loadStatus finds out the status of c's worktree for the header.
func loadStatus(c *pal.Ctx) tea.Cmd {
	return func() tea.Msg {
		if !c.Repo {
			return nil
		}
		st, err := pal.GetStatus(c)
		if err != nil {
			return nil
		}
		return statusMsg{c.Dir, st.Short()}
	}
}

// key is where the values of the argument being typed are kept: by directory, command and argument.
func (m *model) key() string {
	if m.st.arg == nil {
		return ""
	}
	return m.c.Dir + "\x00" + m.argOf() + "\x00" + m.st.arg.Name
}

// argOf is the command the argument being typed belongs to; -C for its own value.
func (m *model) argOf() string {
	if m.st.cmd == nil {
		return "-C"
	}
	return m.st.cmd.Name
}

// update recomputes the state and the suggestions after the line changed.
func (m *model) update() tea.Cmd {
	m.st = m.analyze()
	m.rows = nil
	var cmd tea.Cmd
	st := m.st
	switch {
	case st.loading:
		m.query, m.sel = "", 0
		return m.loadScope(st.dir)
	case st.cmd == nil && !st.scope:
		typed := strings.TrimSpace(strings.Join(append(append([]string{}, st.words...), st.partial), " "))
		if typed == "" && len(st.own) == 0 { // a recent line would replace the options typed
			for i, l := range m.recent {
				if i == recentShown {
					break
				}
				m.rows = append(m.rows, row{kind: "recent", insert: l, label: l})
			}
		}
		m.query = typed
		var cmds []row
		for _, c := range m.reg.All() {
			c := c
			if t := tier(c.Name, c.Description, typed); t != tierNone {
				cmds = append(cmds, row{kind: "command", insert: c.Name + " ", label: c.Name, detail: c.Description, cmd: &c, tier: t})
			}
		}
		cmds = append(cmds, m.roleRows(typed)...)
		// the best fit first, among equals the most used
		m.byUse(cmds, func(r row) string {
			if r.role != nil {
				return valKey(r.cmd.Name, "role", r.role.Name)
			}
			return cmdKey(r.cmd.Name)
		})
		sort.SliceStable(cmds, func(i, j int) bool { return cmds[i].tier > cmds[j].tier })
		// a command that asks first (it removes or stops something) is no first guess unless it is typed in full:
		// the best of the others that fit as well goes before it, so two letters and enter never land on a removal
		if len(cmds) > 0 && cmds[0].cmd.Confirm && cmds[0].cmd.Name != strings.ToLower(typed) {
			for j := 1; j < len(cmds) && cmds[j].tier == cmds[0].tier; j++ {
				if !cmds[j].cmd.Confirm {
					first := cmds[j]
					copy(cmds[1:j+1], cmds[:j])
					cmds[0] = first
					break
				}
			}
		}
		m.rows = append(m.rows, cmds...)
	case !st.scope && !st.flagValue && (strings.HasPrefix(st.partial, "--") || st.arg == nil && st.partial == ""):
		set := map[string]bool{}
		for _, w := range append(append([]string{}, st.rest...), st.own...) {
			n, _, _ := strings.Cut(w, "=")
			set[n] = true
		}
		m.query = st.partial
		for _, a := range st.cmd.Args {
			f := a.FlagName()
			if !a.Flag || set[f] && !a.Repeat || !strings.HasPrefix(f, st.partial) {
				continue
			}
			ins := f + " "
			m.rows = append(m.rows, row{kind: "flag", insert: ins, label: f, detail: a.Description})
		}
		// pal's own, where it says the most: typed for, or before something is removed or stopped
		if f := "--dry-run"; !set[f] && strings.HasPrefix(f, st.partial) && (st.partial != "" || st.cmd.Confirm) {
			m.rows = append(m.rows, row{kind: "flag", insert: f + " ", label: f, detail: "show what it would do; change nothing"})
		}
	case st.arg != nil && pal.Browses(*st.arg, st.partial): // read as typed: each folder is a level
		m.query = st.partial[strings.LastIndex(st.partial, "/")+1:]
		for _, cd := range pal.Dirs(m.c, st.partial) {
			m.rows = append(m.rows, row{kind: "value", insert: cd.Value, label: cd.Value, detail: cd.Detail, of: cd.Kind})
		}
	case st.arg != nil:
		key := m.key()
		cands, ok := m.cache[key]
		if !ok && !m.loading[key] && st.arg.HasCandidates() {
			m.loading[key] = true
			c, a := m.c, *st.arg
			cmd = func() tea.Msg {
				cs, err := pal.Complete(c, a)
				return loadedMsg{key, cs, err}
			}
		}
		m.query = st.partial
		for _, cd := range cands {
			r := row{kind: "value", insert: cd.Value, label: cd.Value, detail: strings.TrimSpace(cd.Title + "  " + cd.Detail),
				of: cd.Kind, pinned: cd.Pinned}
			switch {
			case cd.Label != "":
				r.label = cd.Label
			case strings.HasPrefix(cd.Value, "/") && cd.Title != "": // a worktree or project: its name says more
				r.label, r.detail = cd.Title, cd.Detail
			}
			if st.scope {
				r.insert = core.ShortPath(cd.Value) // typed after -C, where the line is read: ~/projects/x
			}
			more := cd.Title + " " + cd.Detail
			if r.tier = max(tier(r.insert, more, st.partial), tier(r.label, more, st.partial)); r.tier != tierNone {
				m.rows = append(m.rows, r)
			}
		}
		// the best fit first, among equals the most used; places keep their own order (needs-you first)
		if st.arg.Complete != "place" {
			cmdName, argName := m.argOf(), st.arg.Name
			m.byUse(m.rows, func(r row) string { return valKey(cmdName, argName, r.insert) })
		}
		sort.SliceStable(m.rows, func(i, j int) bool { return m.rows[i].tier > m.rows[j].tier })
		if st.partial == "" {
			sort.SliceStable(m.rows, func(i, j int) bool { return m.rows[i].pinned && !m.rows[j].pinned })
		}
		if _, loaded := m.cache[key]; st.arg.Complete == "target" && loaded {
			nb := newBranchRow(st.partial)
			named := false // a value starts with what was typed: that is likelier meant than a new branch
			for _, r := range m.rows {
				named = named || strings.HasPrefix(strings.ToLower(r.insert), strings.ToLower(st.partial))
			}
			if named {
				m.rows = append(m.rows, nb...)
			} else {
				m.rows = append(nb, m.rows...)
			}
		}
	}
	m.sel = min(m.sel, max(len(m.rows)-1, 0))
	return cmd
}

// roleRows are a row per role that fits typed, where its command is available: one that opens where its role says
// runs space open --role at once; one that needs a target fills space new --role, and the target is picked next.
func (m *model) roleRows(typed string) []row {
	if m.roles == nil {
		m.roles = map[string][]pal.Role{}
	}
	roles, ok := m.roles[m.c.Dir]
	if !ok {
		roles = m.c.Roles()
		m.roles[m.c.Dir] = roles
	}
	var out []row
	for _, r := range roles {
		r := r
		line := "space open --role " + quote(r.Name)
		if r.NeedsTarget() {
			line = "space new --role " + quote(r.Name) + " "
		}
		cmd, _, err := m.reg.Match(strings.Fields(line)[:2])
		if err != nil {
			continue
		}
		if t := tier(r.Name, r.Description, typed); t != tierNone {
			out = append(out, row{kind: "command", insert: line, label: r.Name, detail: roleDetail(r), cmd: cmd, role: &r, tier: t})
		}
	}
	return out
}

// roleDetail is a role row's description, then the agent and model the role sets: steers all spaces (claude, opus).
func roleDetail(r pal.Role) string {
	var sets []string
	for _, f := range []string{r.Agent, r.Model} {
		if f != "" {
			sets = append(sets, f)
		}
	}
	if len(sets) == 0 {
		return r.Description
	}
	return strings.TrimSpace(r.Description + " (" + strings.Join(sets, ", ") + ")")
}

// newBranchRow offers what was typed as a branch name: a new branch, unless a branch has that name (space new
// takes a bare name as a branch, and makes it when none has it).
func newBranchRow(partial string) []row {
	if partial == "" || strings.ContainsAny(partial, ": ~") || strings.HasPrefix(partial, "/") || strings.HasPrefix(partial, ".") ||
		strings.HasPrefix(partial, "-") {
		return nil
	}
	return []row{{kind: "value", insert: partial, label: partial, detail: "branch: new, or the one of that name"}}
}

// recentShown is how many recent lines an empty prompt shows above the commands.
const recentShown = 5

// byUse orders rows by how often and lately their key was used, the most first; ties keep their order.
func (m *model) byUse(rows []row, key func(row) string) {
	now := time.Now()
	sort.SliceStable(rows, func(i, j int) bool { return m.usage.score(key(rows[i]), now) > m.usage.score(key(rows[j]), now) })
}

// quote makes a value one word on the line.
func quote(v string) string { return core.QuoteIfNeeded(v) }

// lineWithout is the line up to the word being typed.
func (m *model) lineWithout() string {
	var parts []string
	for _, w := range m.st.done {
		parts = append(parts, quote(w))
	}
	s := strings.Join(parts, " ")
	if s != "" {
		s += " "
	}
	return s
}

// accept puts r in place of the word being typed.
func (m *model) accept(r row) {
	switch r.kind {
	case "recent":
		m.input = r.insert
	case "command":
		m.input = r.insert
		if len(m.st.own) > 0 { // pal's own options typed before it stay
			var own []string
			for _, w := range m.st.own {
				own = append(own, quote(w))
			}
			m.input = strings.Join(own, " ") + " " + r.insert
		}
	case "flag":
		m.input = m.lineWithout() + r.insert
	default:
		m.input = m.lineWithout() + quote(r.insert) + " "
		if strings.HasSuffix(r.insert, ":") || strings.HasSuffix(r.insert, "/") { // a prefix: the rest of the word follows
			m.input = strings.TrimSuffix(m.input, " ")
		} else if m.st.scope {
			m.scoped()
		}
	}
	m.sel = 0
}

// scoped goes on with the line after its project was picked: what ctrl+g moved behind the cursor is typed again.
func (m *model) scoped() {
	m.input, m.tail = m.input+strings.TrimLeft(m.tail, " "), ""
}

// rescope starts picking the project the line runs in (ctrl+g): -C, its values to choose from, and the line as it
// was after the cursor. A -C the line already has is replaced.
func (m *model) rescope() {
	line := m.input + m.tail
	var rest []string
	ws := words(line)
	for i := 0; i < len(ws); i++ {
		if ws[i] == "-C" {
			i++ // its value
			continue
		}
		if !strings.HasPrefix(ws[i], "-C=") {
			rest = append(rest, quote(ws[i]))
		}
	}
	m.input, m.tail = "-C ", strings.Join(rest, " ")
	if m.tail != "" && strings.HasSuffix(line, " ") {
		m.tail += " "
	}
	m.sel = 0
}

// unfinished reports whether enter should take the selected suggestion before running: a row was picked with the
// arrow keys, the command isn't named yet, or the word being typed is only part of a value.
func (m *model) unfinished(picked bool) bool {
	if len(m.rows) == 0 {
		return false
	}
	if picked { // in every list: the row moved to is the one meant, whatever was typed
		return true
	}
	st := m.st
	if st.cmd == nil && !st.scope {
		return true
	}
	if st.arg != nil && pal.Browses(*st.arg, st.partial) {
		// a folder typed up to its slash is meant; a name typed part way is finished by the selected row
		return !strings.HasSuffix(st.partial, "/")
	}
	if st.partial == "" {
		return st.arg != nil && !st.arg.Optional && st.arg.Default == ""
	}
	for _, r := range m.rows {
		if r.insert == st.partial || strings.TrimSpace(r.insert) == st.partial {
			return false // typed exactly
		}
	}
	if st.arg != nil && st.arg.Complete == "target" {
		// a target can be anything (new:<branch>, a path): one that looks spelled out is meant as typed
		return !strings.ContainsAny(st.partial, ":/~.")
	}
	return true
}

// submit runs the line if it is a whole command, else explains what is missing. On an empty line it runs the
// selected suggestion: at first the latest recent line.
func (m *model) submit(picked bool) tea.Cmd {
	if m.st.scope { // enter on a project picks it; the line runs with the next enter
		if m.unfinished(picked) {
			m.accept(m.rows[m.sel])
		} else if m.st.partial != "" {
			m.input += " "
			m.scoped()
		}
		return m.update()
	}
	whole := m.tail != "" // edited in the middle: the line is meant as it stands
	if whole {
		m.input, m.tail = m.input+m.tail, ""
		m.update()
	}
	if strings.TrimSpace(m.input) == "" && len(m.rows) == 0 {
		return nil
	}
	if !whole && m.unfinished(picked) {
		r := m.rows[m.sel]
		m.accept(r)
		c := m.update()
		switch {
		case r.role != nil && !r.role.NeedsTarget(): // runs as it stands: the role says where
		case c != nil || picked && r.kind == "flag" || r.role != nil:
			// a flag picked from the list may want a value, a role's space new its target: the next enter runs
			return c
		}
	}
	st := m.analyze()
	tokens := append(append([]string{}, st.done...), st.partial)
	if st.partial == "" {
		tokens = st.done
	}
	g, tokens, err := pal.SplitGlobals(tokens) // pal's own options go in the line too
	if err != nil {
		m.msg = err.Error()
		return nil
	}
	if st.loading { // -C names a directory that is not read yet, or none
		if sc := m.scopes[st.dir]; sc != nil && sc.err != nil {
			m.msg = sc.err.Error()
		} else {
			m.msg = "still reading " + core.ShortPath(st.dir)
		}
		return m.loadScope(st.dir)
	}
	cmd, rest, err := m.reg.Match(tokens)
	if err != nil {
		m.msg = err.Error()
		return nil
	}
	v, err := cmd.Bind(rest, m.c.Vars)
	if err != nil {
		m.msg = err.Error()
		return nil
	}
	line := strings.TrimSpace(m.input)
	if cmd.Confirm && !g.DryRun && !g.Help && m.confirm != line {
		if m.plan, err = pal.Plan(m.c, cmd, v); err != nil {
			m.msg = err.Error()
			return nil
		}
		m.confirm = line
		return nil
	}
	if (g.DryRun || pal.Reads(cmd)) && !g.JSON && !g.Help { // it only reports: shown here, and the prompt stays
		return m.runHere(line, cmd, v, g.DryRun)
	}
	m.chosen = line
	return tea.Quit
}

// runHere runs a command that changes nothing in the background and shows what it reports instead of the
// suggestions; the line is cleared for the next command.
func (m *model) runHere(line string, cmd *pal.Command, v pal.Values, dry bool) tea.Cmd {
	m.record(line)
	m.out = &output{line: line, running: true}
	m.input, m.tail, m.confirm, m.plan = "", "", "", nil
	c := m.c.Quiet()
	run := func() tea.Msg {
		var reports []pal.StepReport
		var err error
		if dry {
			reports, err = pal.DryRun(c, cmd, v)
		} else {
			reports, err = pal.Run(c, cmd, v, silent{})
		}
		var parts []string
		for _, r := range reports {
			if dry {
				parts = append(parts, "▸ "+r.Step)
			}
			for _, t := range []string{strings.TrimRight(r.Output, "\n"), r.Text} {
				if t != "" {
					parts = append(parts, t)
				}
			}
		}
		if err != nil {
			parts = append(parts, err.Error())
		}
		return ranMsg{line, strings.Join(parts, "\n"), err != nil}
	}
	return tea.Batch(m.update(), run)
}

type silent struct{}

func (silent) Start(string)        {}
func (silent) Done(pal.StepReport) {}

// record counts a line that is run, and keeps it among the recent ones.
func (m *model) record(line string) {
	RecordUse(m.reg, m.c.Vars, line)
	if !strings.HasPrefix(line, "go ") { // a jump's place id says nothing on a later visit
		Remember(line)
		m.recent = runnable(m.reg, Recent())
	}
	m.usage = LoadUsage()
}

func (m *model) Init() tea.Cmd {
	return tea.Batch(m.update(), loadStatus(m.c))
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
	case statusMsg:
		if m.status == nil {
			m.status = map[string][]pal.StatusPart{}
		}
		m.status[msg.dir] = msg.parts
		return m, nil
	case scopeMsg:
		m.scopes[msg.dir] = msg.sc
		if msg.sc.err != nil {
			return m, m.update()
		}
		return m, tea.Batch(m.update(), loadStatus(msg.sc.c))
	case ranMsg:
		if m.out != nil && m.out.line == msg.line {
			text := msg.text
			if text == "" {
				text = "(nothing to report)"
			}
			m.out.lines, m.out.failed, m.out.running = strings.Split(text, "\n"), msg.failed, false
		}
		return m, nil
	case loadedMsg:
		delete(m.loading, msg.key)
		m.cache[msg.key], m.errs[msg.key] = msg.cands, msg.err
		return m, m.update()
	case tea.KeyMsg:
		m.msg, m.hint = "", ""
		picked := m.picked
		m.picked = false
		if m.confirm != "" && msg.String() != "enter" {
			m.confirm, m.plan = "", nil // any other key cancels; esc only that
			if msg.String() == "esc" {
				return m, nil
			}
		}
		if m.out != nil { // a result is shown: these keys read it, any other goes back to the line
			switch msg.String() {
			case "up", "ctrl+p":
				m.out.top = max(m.out.top-1, 0)
				return m, nil
			case "down", "ctrl+n":
				m.out.top++
				return m, nil
			case "pgup":
				m.out.top = max(m.out.top-max(m.page, 1), 0)
				return m, nil
			case "pgdown":
				m.out.top += max(m.page, 1)
				return m, nil
			case "esc", "enter":
				m.out = nil
				return m, nil
			case "ctrl+c":
				return m, tea.Quit
			}
			m.out = nil
		}
		if m.menu != nil { // the row's actions to choose from
			as := m.menu
			switch msg.String() {
			case "up", "ctrl+p":
				m.menuSel = max(m.menuSel-1, 0)
				return m, nil
			case "down", "ctrl+n":
				m.menuSel = min(m.menuSel+1, len(as)-1)
				return m, nil
			case "enter":
				m.menu = nil
				return m, m.act(as[m.menuSel])
			case "ctrl+c":
				return m, tea.Quit
			}
			m.menu = nil
			if k := msg.String(); k == "esc" || k == "ctrl+k" {
				return m, nil
			}
		}
		// a row action's key comes before the editing keys, so every key the footer names works
		for _, a := range m.rowActions() {
			if a.Key == msg.String() {
				return m, m.act(a)
			}
		}
		switch msg.String() {
		case "ctrl+g":
			m.rescope()
		case "ctrl+k":
			if as := m.rowActions(); len(as) > 0 {
				m.menu, m.menuSel = as, 0
			}
			return m, nil
		case "pgup":
			m.sel, m.picked = max(m.sel-max(m.page, 1), 0), true
			return m, nil
		case "pgdown":
			m.sel, m.picked = min(m.sel+max(m.page, 1), max(len(m.rows)-1, 0)), true
			return m, nil
		case "ctrl+c":
			return m, tea.Quit
		case "esc":
			if m.input == "" && m.tail == "" {
				return m, tea.Quit
			}
			m.input, m.tail, m.sel = "", "", 0 // a second esc closes
		case "up", "ctrl+p":
			m.sel, m.picked = max(m.sel-1, 0), true
			return m, nil
		case "down", "ctrl+n":
			m.sel, m.picked = min(m.sel+1, max(len(m.rows)-1, 0)), true
			return m, nil
		case "tab":
			if len(m.rows) > 0 {
				m.accept(m.rows[m.sel])
			}
		case "left", "ctrl+b":
			if r := []rune(m.input); len(r) > 0 {
				m.input, m.tail = string(r[:len(r)-1]), string(r[len(r)-1:])+m.tail
			}
		case "right", "ctrl+f": // along the line, and at its end into the selected folder
			if r := []rune(m.tail); len(r) > 0 {
				m.input, m.tail = m.input+string(r[:1]), string(r[1:])
			} else if len(m.rows) > 0 && (m.browsing() || m.ghost() != "") { // the suggestion shown after the cursor
				m.accept(m.rows[m.sel])
			}
		case "home", "ctrl+a":
			m.input, m.tail = "", m.input+m.tail
		case "end", "ctrl+e":
			m.input, m.tail = m.input+m.tail, ""
		case "delete":
			if r := []rune(m.tail); len(r) > 0 {
				m.tail = string(r[1:])
			}
		case "enter":
			return m, m.submit(picked)
		case "ctrl+u":
			m.input = ""
		case "ctrl+w":
			m.dropWord()
		case "backspace":
			if p := m.st.partial; m.browsing() && strings.HasSuffix(p, "/") && p != "/" && p != "~/" {
				up := strings.TrimSuffix(p, "/") // up a level: back to the slash before
				m.input = m.lineWithout() + quote(up[:strings.LastIndex(up, "/")+1])
				m.sel = 0
			} else if r := []rune(m.input); len(r) > 0 {
				m.input = string(r[:len(r)-1])
			}
		default:
			if msg.Type == tea.KeyRunes || msg.Type == tea.KeySpace {
				if msg.Type == tea.KeySpace && (m.input == "" || strings.HasSuffix(m.input, " ")) {
					return m, nil
				}
				m.input += string(msg.Runes)
				if msg.Type == tea.KeySpace {
					m.input = strings.TrimRight(m.input, " ") + " "
				}
				m.sel = 0
			}
		}
		return m, m.update()
	}
	return m, nil
}

// act runs a row action on the selected row: at once, or for a command that asks first after showing what it will
// do; one that only fills the line leaves it to enter.
func (m *model) act(a pal.Action) tea.Cmd {
	line := a.Line(m.rows[m.sel].insert)
	cmd, _, err := m.reg.Match(words(line))
	if m.st.dir != "" { // the row is another directory's: so is what is done with it
		line = "-C " + quote(core.ShortPath(m.st.dir)) + " " + line
	}
	if !a.Fill && err == nil && !cmd.Confirm && !pal.Reads(cmd) {
		m.chosen = line
		return tea.Quit
	}
	m.input, m.tail = line, ""
	if !a.Fill { // submit it, which asks first, or shows what a command that only reads reports
		m.update()
		return m.submit(false)
	}
	m.hint = "enter to " + a.Name
	return m.update()
}

// browsing reports whether the word being typed is a folder (space open).
func (m *model) browsing() bool { return m.st.arg != nil && pal.Browses(*m.st.arg, m.st.partial) }

// dropWord removes the word being typed, or the last finished one.
func (m *model) dropWord() {
	st := m.analyze()
	if st.partial == "" && len(st.done) > 0 {
		st.done = st.done[:len(st.done)-1]
	}
	m.st = state{done: st.done}
	m.input = m.lineWithout()
	m.sel = 0
}

// ghost is the rest of the selected suggestion after what was typed, shown dimmed after the cursor: what tab or
// right takes. On an empty line or word it is the whole suggestion.
func (m *model) ghost() string {
	if len(m.rows) == 0 {
		return ""
	}
	r := m.rows[m.sel]
	typed := m.st.partial
	if r.kind == "command" || r.kind == "recent" {
		typed = m.input
	}
	rest, ok := strings.CutPrefix(r.insert, typed)
	if !ok {
		return ""
	}
	return strings.TrimRight(rest, " ")
}

// cursorAndGhost draws the cursor as a block on the first suggested character, so the suggestion follows the typed
// text without a gap; with no suggestion it is a block on an empty cell.
func (m *model) cursorAndGhost() string {
	if t := []rune(m.tail); len(t) > 0 { // in the middle of the line: the cursor is on what follows
		return sCursor.Render(string(t[0])) + sText.Render(string(t[1:]))
	}
	g := []rune(m.ghost())
	if len(g) == 0 {
		return sCursor.Render(" ")
	}
	return sCursor.Render(string(g[0])) + sGhost.Render(string(g[1:]))
}

func (m *model) focusCmd() *pal.Command {
	if m.st.cmd != nil {
		return m.st.cmd
	}
	if len(m.rows) > 0 && m.rows[m.sel].cmd != nil {
		return m.rows[m.sel].cmd
	}
	return nil
}

func (m *model) View() string {
	if m.w == 0 {
		return ""
	}
	var b strings.Builder
	title := sTitle.Background(cSelect).Render("pal")
	where := core.ShortPath(m.c.Worktree)
	right := sMuted.Render(cutLeft(where, max(m.w-lipgloss.Width(title)-3, 0)))
	b.WriteString(title + strings.Repeat(" ", max(m.w-lipgloss.Width(title)-lipgloss.Width(right)-1, 1)) + right + "\n")
	b.WriteString(m.statusLine() + "\n\n")
	b.WriteString(sAccent.Render(" › ") + sText.Render(m.input) + m.cursorAndGhost() + "\n\n")

	help := m.helpLines()
	foot := sMuted.Render(" " + m.footer())
	body := max(m.h-strings.Count(b.String(), "\n")-len(help)-3, 1) // the rows between the line and the help
	m.page = body
	switch {
	case m.out != nil:
		b.WriteString(m.outputView(body))
	case m.menu != nil:
		b.WriteString(m.menuView())
	default:
		b.WriteString(m.listView(body))
	}
	pad := m.h - strings.Count(b.String(), "\n") - len(help) - 2
	b.WriteString(strings.Repeat("\n", max(pad, 1)))
	for _, l := range help {
		b.WriteString(l + "\n")
	}
	return b.String() + foot
}

// footer names the keys that do something now, the selected row's own first; the usual ones make room for them.
func (m *model) footer() string {
	switch {
	case m.out != nil:
		return "↑↓ scroll · esc back · type the next command"
	case m.menu != nil:
		return "↑↓ select · enter run · esc back"
	}
	usual, short := "tab complete · enter run · ↑↓ select · ←→ edit · esc clear · ctrl+g project", "tab · enter · ↑↓ · ←→ · esc · ctrl+g"
	if m.st.scope {
		usual = "tab, enter pick the project · ↑↓ select · type a path for another folder · esc clear"
	}
	as := m.rowActions()
	if len(as) == 0 {
		return cut(usual, max(m.w-1, 0))
	}
	own := ""
	for _, a := range as {
		own = a.Key + " " + a.Name + " · " + own
	}
	for _, keys := range []string{own + usual, own + short, "ctrl+k actions · " + usual} {
		if lipgloss.Width(keys) <= m.w-1 {
			return keys
		}
	}
	return cut("ctrl+k actions · "+short, max(m.w-1, 0))
}

// listView is the suggestions, the selected one in view, with the letters that matched marked; when they don't all
// fit, a last line says which are shown.
func (m *model) listView(space int) string {
	var b strings.Builder
	key := m.key()
	switch {
	case m.st.loading:
		if sc := m.scopes[m.st.dir]; sc != nil && sc.err != nil {
			b.WriteString(sRed.Render(" "+sc.err.Error()) + "\n")
		} else {
			b.WriteString(sMuted.Render(" reading "+core.ShortPath(m.st.dir)+"…") + "\n")
		}
	case key != "" && m.loading[key]:
		b.WriteString(sMuted.Render(" loading "+m.st.arg.Name+"…") + "\n")
	case key != "" && m.errs[key] != nil:
		b.WriteString(sRed.Render(" "+m.errs[key].Error()) + "\n")
	case len(m.rows) == 0 && m.st.cmd == nil && !m.st.scope:
		b.WriteString(sMuted.Render(" no command matches") + "\n")
	case len(m.rows) == 0 && key != "" && len(m.cache[key]) > 0:
		b.WriteString(sMuted.Render(" no "+m.st.arg.Name+" matches; enter takes it as typed") + "\n")
	}
	shown := space
	if len(m.rows) > space {
		shown = max(space-1, 1) // a line for where in the list this is
	}
	m.page = shown
	start := 0
	if m.sel >= shown {
		start = m.sel - shown + 1
	}
	end := min(start+shown, len(m.rows))
	labelW := 0
	for _, r := range m.rows {
		labelW = max(labelW, min(lipgloss.Width(r.label), labelMax))
	}
	for i := start; i < end; i++ {
		b.WriteString(m.rowLine(m.rows[i], i == m.sel, labelW) + "\n")
	}
	if len(m.rows) > shown {
		where := fmt.Sprintf(" %d–%d of %d", start+1, end, len(m.rows))
		if start > 0 {
			where += " · ↑ more"
		}
		if end < len(m.rows) {
			where += " · ↓ more"
		}
		b.WriteString(sGhost.Render(where) + "\n")
	}
	return b.String()
}

// labelMax is how wide a row's name gets; a longer one loses its middle.
const labelMax = 40

func (m *model) rowLine(r row, selected bool, labelW int) string {
	on := func(st lipgloss.Style) lipgloss.Style {
		if selected {
			return st.Background(cSelect)
		}
		return st
	}
	kind := map[string]string{"recent": "↺", "command": "›", "flag": "-", "value": "·"}[r.kind]
	label := []rune(cutMiddle(r.label, labelMax))
	var hit map[int]bool
	if r.kind != "recent" && m.query != "" {
		from := 0
		if r.of == "dir" { // the folder's own name is what was typed, not the path to it
			from = strings.LastIndex(strings.TrimSuffix(string(label), "/"), "/") + 1
			from = len([]rune(string(label)[:from]))
		}
		hit = map[int]bool{}
		for i := range marks(string(label[from:]), m.query) {
			hit[from+i] = true
		}
	}
	var name strings.Builder
	for i, ch := range label {
		st := sText
		if hit[i] {
			st = sMark
		}
		name.WriteString(on(st).Render(string(ch)))
	}
	name.WriteString(on(sText).Render(strings.Repeat(" ", max(labelW-len(label), 0))))
	line := on(sText).Render(" ") + on(sKind).Render(kind) + on(sText).Render(" ") + name.String() +
		on(sMuted).Render("  "+cut(r.detail, max(m.w-labelW-8, 0)))
	return line + on(sText).Render(strings.Repeat(" ", max(m.w-lipgloss.Width(line), 0)))
}

// menuView is the selected row's actions to choose from.
func (m *model) menuView() string {
	var b strings.Builder
	r := m.rows[m.sel]
	b.WriteString(sMuted.Render(" actions on ") + sText.Render(cutMiddle(r.label, max(m.w-14, 4))) + "\n")
	nameW := 0
	for _, a := range m.menu {
		nameW = max(nameW, lipgloss.Width(a.Name))
	}
	for i, a := range m.menu {
		on := func(st lipgloss.Style) lipgloss.Style {
			if i == m.menuSel {
				return st.Background(cSelect)
			}
			return st
		}
		line := on(sText).Render(" ") + on(sKind).Render("›") + on(sText).Render(" "+a.Name+strings.Repeat(" ", nameW-lipgloss.Width(a.Name))) +
			on(sAccent).Render("  "+a.Key) + on(sMuted).Render("  "+cut(a.Line(r.insert), max(m.w-nameW-16, 0)))
		b.WriteString(line + on(sText).Render(strings.Repeat(" ", max(m.w-lipgloss.Width(line), 0))) + "\n")
	}
	return b.String()
}

// outputView is what the command run from here reported, from its line top on, and where in it that is.
func (m *model) outputView(space int) string {
	o := m.out
	var b strings.Builder
	head := sMuted
	if o.failed {
		head = sRed
	}
	b.WriteString(head.Render(" › "+cut(o.line, max(m.w-4, 0))) + "\n")
	if o.running {
		return b.String() + sMuted.Render(" running…") + "\n"
	}
	shown := max(space-1, 1)
	if len(o.lines) > shown {
		shown = max(shown-1, 1)
	}
	m.page = shown
	o.top = max(min(o.top, len(o.lines)-shown), 0)
	end := min(o.top+shown, len(o.lines))
	for _, l := range o.lines[o.top:end] {
		b.WriteString(" " + sText.Render(cut(strings.ReplaceAll(l, "\t", "    "), max(m.w-2, 0))) + "\n")
	}
	if len(o.lines) > shown {
		b.WriteString(sGhost.Render(fmt.Sprintf(" lines %d–%d of %d", o.top+1, end, len(o.lines))) + "\n")
	}
	return b.String()
}

// statusLine is the worktree's status under the title, as much of it as fits.
func (m *model) statusLine() string {
	tones := map[string]lipgloss.Style{"": sMuted, "good": sGood, "warn": sWarn, "bad": sRed}
	line, sep := " ", sMuted.Render(" · ")
	for i, p := range m.status[m.c.Dir] {
		part := tones[p.Tone].Render(p.Text)
		switch {
		case p.Join:
			part = " " + part
		case i > 0:
			part = sep + part
		}
		if lipgloss.Width(line+part) > m.w-1 {
			break
		}
		line += part
	}
	return line
}

// helpLines describe the command in focus: usage, description, a user or project command's steps; then a message
// or warnings.
func (m *model) helpLines() []string {
	var out []string
	if m.st.scope {
		out = append(out, sMuted.Render(strings.Repeat("─", max(m.w, 1))))
		out = append(out, " "+sAccent.Render("-C <project>")+sMuted.Render("  the line runs in this project instead of here"))
	}
	if c := m.focusCmd(); c != nil {
		out = append(out, sMuted.Render(strings.Repeat("─", max(m.w, 1))))
		out = append(out, " "+sAccent.Render(c.Usage())+sMuted.Render("  ("+c.Source+")"))
		if c.Description != "" {
			out = append(out, " "+sText.Render(cut(c.Description, max(m.w-2, 0))))
		}
		for _, a := range c.Args {
			if a.Description != "" && m.st.arg != nil && a.Name == m.st.arg.Name {
				out = append(out, " "+sMuted.Render(a.Name+": "+cut(a.Description, max(m.w-len(a.Name)-4, 0))))
			}
		}
		for _, s := range c.Steps {
			if m.confirm != "" || c.Source == "builtin" { // a built-in's steps say what its name does
				break
			}
			out = append(out, sMuted.Render("   ▸ "+cut(s, max(m.w-6, 0))))
		}
	}
	if m.confirm != "" {
		for _, s := range m.plan {
			out = append(out, sWarn.Render("   ▸ "+cut(s, max(m.w-6, 0))))
		}
		return append(out, sWarn.Render(" enter to confirm · esc to cancel"))
	}
	switch {
	case m.msg != "":
		out = append(out, sRed.Render(" "+cut(m.msg, max(m.w-2, 0))))
	case m.hint != "":
		out = append(out, sAccent.Render(" "+cut(m.hint, max(m.w-2, 0))))
	case len(m.reg.Warnings) > 0:
		out = append(out, sWarn.Render(" "+cut(m.reg.Warnings[0], max(m.w-2, 0))))
	}
	return out
}

func cut(s string, n int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if r := []rune(s); len(r) > n {
		if n <= 1 {
			return ""
		}
		return string(r[:n-1]) + "…"
	}
	return s
}

// cutLeft keeps the end of s, where a path says the most.
func cutLeft(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return "…" + string(r[len(r)-max(n-1, 0):])
	}
	return s
}
