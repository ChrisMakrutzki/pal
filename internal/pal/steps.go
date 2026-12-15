package pal

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/ChrisMakrutzki/pal/claude"
	"github.com/ChrisMakrutzki/pal/core"
	"github.com/ChrisMakrutzki/pal/host"
	"github.com/ChrisMakrutzki/pal/host/sandbox"
	"github.com/ChrisMakrutzki/pal/run"
	"github.com/ChrisMakrutzki/pal/space"
)

var primitives = map[string]Primitive{}

// Arguments several steps share.
var (
	worktreeArg = Arg{Name: "worktree", Description: "branch or path of a worktree (default: this one)",
		Complete: "worktree", Optional: true, Default: "$WORKTREE"}
	configArg = Arg{Name: "config", Complete: "run", Description: "the run configuration's name"}
	agentArg  = Arg{Name: "agent", Complete: "agent", Description: "the agent (an id from pal agent list)"}
	agentsArg = Arg{Name: "agent", Complete: "agent", Rest: true, Description: "one or more agents (ids from pal agent list)"}
	modelArg  = Arg{Name: "model", Flag: true, Description: "the agent's model, e.g. sonnet, passed in the agent's own spelling"}
	allowDir  = Arg{Name: "allow_dir", Flag: true, Repeat: true, Complete: "dir",
		Description: "a folder outside the worktree the agent may use (repeatable), passed in the agent's own spelling"}
	agentFlags = []Arg{
		{Name: "agent", Flag: true, Complete: "agentcli", Command: true, Description: "start this agent in the first tab: claude, codex or pi, whichever are installed"},
		{Name: "task", Flag: true, Description: "the agent's first message (without --agent: the first installed of claude, codex and pi)"},
		modelArg, allowDir,
		{Name: "no_focus", Flag: true, Bool: true, Description: "make the space in the background"},
	}
)

// baseArg is the ref a new branch starts from, for space new and the space.open it runs.
var baseArg = Arg{Name: "base", Flag: true,
	Description: "start a new branch from this ref instead of the default branch; a remote's branch (origin/main) is fetched first; a branch that already exists is refused"}

func timeoutArg(seconds, what string) Arg {
	return Arg{Name: "timeout", Flag: true, Default: seconds, Description: "seconds " + what}
}

func init() {
	for _, p := range []Primitive{
		{Name: "space.open", Run: spaceOpen,
			Description: "make the worktree for pr:N, issue:N, a URL or a branch (new:<branch> or a name no branch has: a new one), or take a directory, then show its space (no app: cd into it)",
			Args: append(append([]Arg{
				{Name: "target", Complete: "target", Description: "pr:N, issue:N, a GitHub PR or issue URL, or a branch name (new or existing); with --dir a folder"},
				{Name: "dir", Flag: true, Bool: true, Description: "the target is a directory, also a relative one"}},
				agentFlags...),
				Arg{Name: "command", Flag: true, Description: "a new space's first tab runs this instead of a shell, e.g. a board"},
				Arg{Name: "replace", Flag: true, Bool: true, Description: "close a space already showing it and make it anew"},
				baseArg)},
		{Name: "space.list", Shows: true, Reads: true, Run: spaceList,
			Description: "the project's checkouts (main first): branch, path, whether a space shows it"},
		{Name: "space.close", Run: spaceClose, Args: []Arg{worktreeArg},
			Description: "close the worktree's space, keeping the worktree"},
		{Name: "space.remove", Run: spaceRemove,
			Description: "remove the worktree (wt remove) and close its space; its branch goes when merged, a squash-merged PR included",
			Args: []Arg{worktreeArg,
				{Name: "force", Flag: true, Bool: true, Description: "also a dirty worktree (uncommitted or untracked files)"},
				{Name: "delete_branch", Flag: true, Bool: true, Description: "delete the branch even when unmerged"},
				{Name: "keep_branch", Flag: true, Bool: true, Description: "keep the branch, merged or not"}}},
		{Name: "space.cleanup", Shows: true,
			Description: "remove the worktrees (with their spaces and merged branches) that hold nothing unmerged, and say why the others stay; --dry-run only classifies",
			Run:         func(c *Ctx, s *Step) (any, error) { return cleanup(c, false) },
			Preview:     func(c *Ctx, s *Step) (any, error) { return cleanup(c, true) }},
		{Name: "branch.update", Run: branchUpdate, Args: []Arg{worktreeArg},
			Description: "fetch origin, then rebase the worktree's branch onto origin's default branch, or fast-forward that branch itself; uncommitted changes stay (it refuses when they touch files the update changes), and a rebase with conflicts is aborted"},
		{Name: "status", Shows: true, Reads: true, Run: func(c *Ctx, s *Step) (any, error) { return GetStatus(c) },
			Description: "the worktree's branch against the default one, its PR with checks and review, and what runs in it"},
		{Name: "host", Shows: true, Reads: true, Run: func(c *Ctx, s *Step) (any, error) { return hostOf(c), nil },
			Description: "the terminal app pal runs in (rex, herdr-app or none) and its session, and whether a sandbox can run here and the project sets one"},

		{Name: "run.start", Run: runStart,
			Description: "start a run configuration in its tab (no app: in the foreground, or detached with a log)",
			Args: []Arg{configArg,
				{Name: "wait_for", Flag: true, Description: "wait until its new output shows this text, e.g. a server's ready line"},
				timeoutArg("300", "--wait-for waits")}},
		{Name: "run.wait", Run: runWait,
			Description: "wait until a running run configuration's output shows text, e.g. its ready line",
			Args:        []Arg{configArg, {Name: "text", Rest: true, Description: "what its output must show"}, timeoutArg("300", "to wait")}},
		{Name: "run.logs", Shows: true, Reads: true, Run: runLogs,
			Description: "the output of a run configuration's tab (no app: its log)",
			Args:        []Arg{configArg, {Name: "lines", Flag: true, Default: "200", Description: "how many of the last lines (0: all)"}}},
		{Name: "run.stop", Run: runStop, Args: []Arg{configArg}, Description: "stop a run configuration by its port"},
		{Name: "run.list", Shows: true, Reads: true, Run: runList, Description: "the run configurations and whether they run"},
		{Name: "port.list", Shows: true, Reads: true, Run: portList,
			Description: "the dev servers (TCP listeners) in this project's checkouts, worktrees too, by port",
			Args:        []Arg{{Name: "all", Flag: true, Bool: true, Description: "every checkout under the projects folder"}}},
		{Name: "port.stop", Run: portStop, Args: []Arg{{Name: "port", Complete: "port", Description: "the port"}},
			Description: "stop what listens on a port, in whichever worktree it runs: ctrl+c in its terminal, else SIGINT"},
		{Name: "port.stop.all", Run: portStopAll, Preview: portStopAllPreview,
			Description: "stop every dev server in this project's checkouts, worktrees too, as port.stop does",
			Args:        []Arg{{Name: "everywhere", Flag: true, Bool: true, Description: "in every checkout under the projects folder"}}},
		{Name: "tab.new", Run: tabNew,
			Description: "run a command in a labelled tab of the current space (made when missing; no app: in the foreground, or detached)",
			Args:        []Arg{{Name: "label", Description: "the tab's name"}, {Name: "command", Optional: true, Description: "what to run in it (default: a shell)"}}},

		{Name: "go", Run: goTo, Args: []Arg{{Name: "place", Complete: "place", Description: "a terminal of this app"}},
			Description: "show a terminal: agents that need you first, then recent ones"},
		{Name: "agent.list", Shows: true, Reads: true, Run: agentList, Description: "the app's agents and what they are doing, those that need you first",
			Args: []Arg{{Name: "dir", Flag: true, Complete: "dir", Description: "only agents in this directory or below it"},
				{Name: "label", Flag: true, Description: "only agents whose label contains this text (any case)"}}},
		{Name: "agent.start", Run: agentStart,
			Description: "start an agent in a new tab of the current space",
			Args: []Arg{{Name: "agent", Complete: "agentcli", Command: true, Optional: true, Description: "the agent's command: claude, codex or pi, whichever are installed (default: the first of them)"},
				{Name: "task", Flag: true, Description: "its first message, typed in once the agent is up"},
				modelArg, allowDir,
				{Name: "label", Flag: true, Description: "the tab's name (default: the command's)"}}},
		{Name: "agent.send", Run: agentSend,
			Description: "send a message to an agent (typed and submitted)",
			Args: []Arg{agentArg, {Name: "text", Rest: true, Description: "the message"},
				{Name: "wait", Flag: true, Bool: true, Description: "wait until its turn ends, or it needs you (a prompt)"},
				timeoutArg("600", "--wait waits")}},
		{Name: "agent.read", Shows: true, Reads: true, Run: agentRead,
			Description: "an agent's screen and history",
			Args:        []Arg{agentArg, {Name: "lines", Flag: true, Default: "100", Description: "how many of the last lines (0: all)"}}},
		{Name: "agent.wait", Run: agentWait,
			Args: []Arg{agentsArg, timeoutArg("600", "to wait"),
				{Name: "after_start", Flag: true, Bool: true, Description: "wait for the turn that is starting: until the agent has worked and stopped (one agent only)"},
				{Name: "through_prompts", Flag: true, Bool: true, Description: "keep waiting while the agent is blocked on a prompt the user answers; the result says needed_you if it was (one agent only)"}},
			Description: "wait until an agent stops working, or needs you (a prompt); given several, until the first of them does"},

		{Name: "open.app", Run: openApp, Description: "open a worktree in a macOS app",
			Args: []Arg{{Name: "app", Description: "the app's name, e.g. Finder"}, worktreeArg}},
		{Name: "open.url", Run: openURL, Args: []Arg{{Name: "url", Description: "the URL"}}, Description: "open a URL in the browser"},
		{Name: "claude.update", Shows: true, Run: claudeUpdate,
			Description: "upgrade claude, then restart the app's idle claudes on an older version"},
		{Name: "claude.restart", Shows: true, Run: claudeRestart, Preview: claudeList,
			Description: "restart the app's idle claudes on an older version; --dry-run only shows them"},
		{Name: "sh", Raw: true, Shows: true, Args: []Arg{{Name: "script"}},
			Description: "run a shell script in the worktree; variables are in its environment, the command's positional arguments are $1, $2…",
			Run:         func(c *Ctx, s *Step) (any, error) { _, err := c.shell(s, s.Raw, false); return nil, err }},
		{Name: "set", Raw: true, Args: []Arg{{Name: "NAME"}, {Name: "script"}},
			Description: "run a shell script and keep its output in $NAME for the steps after it", Run: setVar},
	} {
		primitives[p.Name] = p
	}
}

// Primitives is every built-in step, sorted by name.
func Primitives() []Primitive {
	var out []Primitive
	for _, p := range primitives {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// table lays rows out in columns.
func table(rows func(w *tabwriter.Writer)) string {
	var b strings.Builder
	w := tabwriter.NewWriter(&b, 0, 4, 2, ' ', 0)
	rows(w)
	w.Flush()
	return strings.TrimRight(b.String(), "\n")
}

func spaceOpen(c *Ctx, s *Step) (any, error) {
	var t core.Target
	var err error
	if s.Bool("dir") {
		t, err = c.dirTarget(s.Str("target"))
	} else {
		t, err = core.ParseTarget(s.Str("target"))
	}
	if err != nil {
		return nil, err
	}
	so := space.Options{NoFocus: s.Bool("no_focus"), Task: s.Str("task"), Command: s.Str("command"), Replace: s.Bool("replace"),
		Base: s.Str("base")}
	if so.Base != "" && t.Kind == "path" {
		return nil, fmt.Errorf("--base: only for a new branch")
	}
	if a := s.Str("agent"); a != "" || so.Task != "" {
		// the main checkout's config picks the default agent: the new worktree and its container may not exist yet
		if so.Agent, so.AllowDirs, err = c.agentCommand(a, c.Main, s); err != nil {
			return nil, err
		}
	} else if s.Str("model") != "" || len(s.List("allow_dir")) > 0 {
		return nil, errors.New("--model and --allow-dir need --agent or --task: no agent would start")
	}
	app := host.IsApp(c.Host)
	warn := ""
	if !app && len(so.Agent) > 0 {
		so.Agent, so.Task, warn = nil, "", "no terminal app: the agent was not started"
	}
	r, err := space.Open(c.Host, c.Main, t, so, c.progress)
	if err != nil {
		return r, err
	}
	if warn != "" {
		if r.Warning != "" {
			warn += "; " + r.Warning
		}
		r.Warning = warn
	}
	s.Vars["SPACE"], s.Vars["SPACE_BRANCH"] = r.Path, r.Branch
	if !app {
		c.CD = r.Path
	}
	return r, nil
}

// agentCommand is the words of the agent's command line: agent (a command such as "claude --verbose"; "" for the
// default agent, as worktree's config decides), then the step's --model and --allow-dir (resolved like a --dir
// target) in that agent's spelling; dirs are those --allow-dir folders, resolved.
func (c *Ctx) agentCommand(agent, worktree string, s *Step) (words, dirs []string, err error) {
	words = strings.Fields(agent)
	if len(words) == 0 {
		a, err := defaultAgent(c.Main, worktree)
		if err != nil {
			return nil, nil, err
		}
		words = []string{a}
	}
	for _, d := range s.List("allow_dir") {
		t, err := c.dirTarget(d)
		if err != nil {
			return nil, nil, err
		}
		dirs = append(dirs, t.Key)
	}
	flags, err := host.AgentFlags(filepath.Base(words[0]), s.Str("model"), dirs)
	if err != nil {
		return nil, nil, err
	}
	return append(words, flags...), dirs, nil
}

// dirTarget is the directory p names (~/…, absolute, or relative to where pal started) as a target.
func (c *Ctx) dirTarget(p string) (core.Target, error) {
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, _ := os.UserHomeDir()
		p = home + p[1:]
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(c.Dir, p)
	}
	p = filepath.Clean(p)
	if fi, err := os.Stat(p); err != nil || !fi.IsDir() {
		return core.Target{}, fmt.Errorf("not a directory: %s", core.ShortPath(p))
	}
	return core.Target{Kind: "path", Key: p}, nil
}

// SpaceState is a checkout as space.list reports it.
type SpaceState struct {
	Branch  string `json:"branch"`
	Path    string `json:"path"`
	Main    bool   `json:"main,omitempty"`    // the main checkout
	Open    bool   `json:"open,omitempty"`    // a space shows it
	Current bool   `json:"current,omitempty"` // where pal runs
}

// SpaceList is what space.list reports.
type SpaceList []SpaceState

func (l SpaceList) Text() string {
	return table(func(w *tabwriter.Writer) {
		for _, x := range l {
			var marks []string
			if x.Main {
				marks = append(marks, "main checkout")
			}
			if x.Open {
				marks = append(marks, "open")
			}
			if x.Current {
				marks = append(marks, "here")
			}
			fmt.Fprintf(w, "%s\t%s\t%s\n", x.Branch, core.ShortPath(x.Path), strings.Join(marks, ", "))
		}
	})
}

func spaceList(c *Ctx, s *Step) (any, error) {
	ws, err := core.Worktrees(c.Main)
	if err != nil {
		return nil, err
	}
	mainBranch, _ := core.Run(c.Main, "git", "branch", "--show-current")
	all := append([]core.Worktree{{Path: c.Main, Branch: mainBranch, Main: c.Main}}, ws...)
	out := SpaceList{}
	for i, w := range all {
		id, _ := c.Host.Find(w.Path)
		out = append(out, SpaceState{Branch: w.Branch, Path: w.Path, Main: i == 0, Open: id != "", Current: w.Path == c.Worktree})
	}
	return out, nil
}

func spaceRemove(c *Ctx, s *Step) (any, error) {
	mode := core.BranchIfMerged
	switch del, keep := s.Bool("delete_branch"), s.Bool("keep_branch"); {
	case del && keep:
		return nil, errors.New("--delete-branch and --keep-branch exclude each other")
	case del:
		mode = core.BranchDelete
	case keep:
		mode = core.BranchKeep
	}
	w, err := space.Find(c.Main, s.Str("worktree"))
	if err != nil {
		return nil, err
	}
	if mode == core.BranchIfMerged && w.Branch != "" && mergedPRCovers(c, w) {
		mode = core.BranchDelete // worktrunk sees a squash merge as unmerged
	}
	c.progress("removing the worktree")
	r, err := space.RemoveWorktree(c.Host, w, s.Bool("force"), mode)
	if err != nil {
		return r, err
	}
	if r.Path != "" && (c.Dir == r.Path || strings.HasPrefix(c.Dir, r.Path+"/")) {
		c.CD = r.Main // the shell's directory is gone
	}
	return r, nil
}

// mergedPRCovers says whether w's branch has a merged PR (the latest) that holds its HEAD. Without gh, or with no
// merged PR, it is false: worktrunk's own check decides.
func mergedPRCovers(c *Ctx, w core.Worktree) bool {
	out, err := core.Run(c.Main, "gh", "pr", "list", "--head", w.Branch, "--state", "merged", "--json", "number,headRefOid")
	var list []pr
	if err != nil || json.Unmarshal([]byte(out), &list) != nil || len(list) == 0 {
		return false
	}
	p := list[0]
	for _, q := range list[1:] {
		if q.Number > p.Number {
			p = q
		}
	}
	head, err := core.Run(w.Path, "git", "rev-parse", "HEAD")
	if err != nil {
		return false
	}
	covered, _ := prCovers(w.Path, head, p)
	return covered
}

func spaceClose(c *Ctx, s *Step) (any, error) {
	path, err := c.worktreePath(s.Str("worktree"))
	if err != nil {
		return nil, err
	}
	// The sandbox container stops first, open space or not: closing the space can end this process.
	_, main, _ := core.Locate(path)
	sb, sbErr := sandbox.Load(main, path)
	if sbErr == nil {
		sbErr = sandbox.Stop(sb, main, path)
	}
	r := space.Result{Host: c.Host.Name(), Path: path, Main: c.Main}
	id, err := c.Host.Find(path)
	if err != nil || id == "" {
		return r, errors.Join(sbErr, err)
	}
	r.SpaceID = id
	return r, errors.Join(sbErr, c.Host.Close(id))
}

// worktreePath is the top of the checkout key names: a directory (a worktree or the main checkout, also the default
// $WORKTREE) or a branch with a worktree; "" is this worktree.
func (c *Ctx) worktreePath(key string) (string, error) {
	if key == "" {
		return c.Worktree, nil
	}
	p := key
	if strings.HasPrefix(p, "~/") {
		home, _ := os.UserHomeDir()
		p = filepath.Join(home, p[2:])
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(c.Dir, p)
	}
	if fi, err := os.Stat(p); err == nil && fi.IsDir() {
		if top, err := core.Run(p, "git", "rev-parse", "--show-toplevel"); err == nil {
			return top, nil
		}
		return p, nil
	}
	w, err := space.Find(c.Main, key)
	if err != nil {
		return "", err
	}
	return w.Path, nil
}

// terminals is what runs configurations in the current app.
func (c *Ctx) terminals() run.Terminals {
	return host.TerminalsFor(c.Host, c.Interactive)
}

// RunResult is what run.start, run.wait and run.stop report.
type RunResult struct {
	Name  string `json:"name"`
	Ready bool   `json:"ready,omitempty"` // --wait-for saw its text
	Tab   string `json:"tab,omitempty"`
	Port  int    `json:"port,omitempty"`
	PID   int    `json:"pid,omitempty"` // detached, without an app
	Log   string `json:"log,omitempty"`
}

func (r RunResult) Text() string {
	switch {
	case r.Log != "":
		return fmt.Sprintf("started %s in the background (pid %d), log: %s", r.Name, r.PID, core.ShortPath(r.Log))
	case r.Tab != "":
		s := fmt.Sprintf("started %s in tab %q", r.Name, r.Tab)
		if r.Ready {
			s += ", ready"
		}
		if r.Port > 0 {
			s += fmt.Sprintf(", port %d", r.Port)
		}
		return s
	}
	return ""
}

// findRun is the run configuration a step's config argument names.
func findRun(c *Ctx, s *Step) (run.Config, error) {
	cfgs, err := c.runs()
	if err != nil {
		return run.Config{}, err
	}
	return run.Find(cfgs, s.Str("config"))
}

func runStart(c *Ctx, s *Step) (any, error) {
	cfg, err := findRun(c, s)
	if err != nil {
		return nil, err
	}
	t := c.terminals()
	text := s.Str("wait_for")
	if text == "" {
		err = run.Start(t, cfg, c.Worktree)
	} else {
		t = host.TerminalsFor(c.Host, false) // waiting needs it in the background, with output to read
		timeout, terr := s.Seconds("timeout")
		if terr != nil {
			return nil, terr
		}
		c.progress(fmt.Sprintf("waiting up to %s for %q", timeout, text))
		err = run.StartAndWait(t, cfg, c.Worktree, text, timeout)
	}
	if err != nil {
		return nil, err
	}
	r := RunResult{Name: cfg.Name, Port: run.PortIn(cfg, c.Worktree), Ready: text != ""}
	if d, ok := t.(host.Detacher); ok {
		r.PID, r.Log = d.Detached()
	} else {
		r.Tab = run.ShownLabel(cfg, r.Port)
	}
	return r, nil
}

func runWait(c *Ctx, s *Step) (any, error) {
	cfg, err := findRun(c, s)
	if err != nil {
		return nil, err
	}
	timeout, err := s.Seconds("timeout")
	if err != nil {
		return nil, err
	}
	c.progress(fmt.Sprintf("waiting up to %s for %q", timeout, s.Str("text")))
	if err := run.WaitFor(c.terminals(), cfg, c.Worktree, s.Str("text"), timeout); err != nil {
		return nil, err
	}
	return RunResult{Name: cfg.Name, Port: run.PortIn(cfg, c.Worktree), Ready: true}, nil
}

// LogsResult is what run.logs and agent.read report: the text of a terminal.
type LogsResult struct {
	Name   string `json:"name"`
	Output string `json:"text"`
}

func (r LogsResult) Text() string {
	if r.Output == "" {
		return "(no output yet)"
	}
	return r.Output
}

func runLogs(c *Ctx, s *Step) (any, error) {
	cfg, err := findRun(c, s)
	if err != nil {
		return nil, err
	}
	lines, err := s.Int("lines", 0)
	if err != nil {
		return nil, err
	}
	text, err := run.Logs(c.terminals(), cfg, c.Worktree, lines)
	if err != nil {
		return nil, err
	}
	return LogsResult{cfg.Name, text}, nil
}

func runStop(c *Ctx, s *Step) (any, error) {
	cfg, err := findRun(c, s)
	if err != nil {
		return nil, err
	}
	if !run.HasPort(cfg) {
		return nil, fmt.Errorf("%s has no port to stop it by", cfg.Name)
	}
	return RunResult{Name: cfg.Name}, run.Stop(c.terminals(), cfg, c.Worktree)
}

// RunState is a run configuration and whether it runs, as run.list reports it.
type RunState struct {
	run.Config
	Running bool   `json:"running"`
	Port    int    `json:"port,omitempty"`
	Address string `json:"address,omitempty"` // the sandbox container's, when it runs in one
}

// RunList is what run.list reports.
type RunList []RunState

func (l RunList) Text() string {
	return table(func(w *tabwriter.Writer) {
		for _, s := range l {
			state, port := "", ""
			if s.Running {
				state = "running"
			}
			if s.Port > 0 {
				port = fmt.Sprintf("%s:%d", s.Address, s.Port)
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", s.Name, state, port, s.Command)
		}
	})
}

func runList(c *Ctx, s *Step) (any, error) {
	cfgs, err := c.runs()
	if err != nil {
		return nil, err
	}
	out := RunList{}
	addr, err := run.Address(c.Worktree)
	if err != nil {
		return nil, err
	}
	for _, cfg := range cfgs {
		on, err := run.Running(cfgs, cfg, c.Worktree)
		if err != nil {
			return nil, err
		}
		st := RunState{cfg, on, run.PortIn(cfg, c.Worktree), ""}
		if st.Running {
			st.Address = addr
		}
		out = append(out, st)
	}
	return out, nil
}

func tabNew(c *Ctx, s *Step) (any, error) {
	command := ""
	t := c.terminals()
	if s.Str("command") != "" {
		var err error
		command, err = core.SandboxLine(c.Main, c.Worktree, core.MainExports(c.Main)+" && "+s.Str("command"), run.HasTTY(t))
		if err != nil {
			return nil, err
		}
	}
	if err := t.RunInTab(s.Str("label"), c.Worktree, command, false); err != nil {
		return nil, err
	}
	return tabResult(t, s.Str("label")), nil
}

// defaultAgent is the agent a task without --agent goes to: the first of host.KnownAgents that is installed, in the
// sandbox image when the main checkout's config has [sandbox] (see sandbox.Load), else on PATH. A config that can't be
// read is an error, not the PATH agent: it may be a sandboxed one.
func defaultAgent(main, worktree string) (string, error) {
	sb, err := sandbox.Load(main, worktree)
	if err != nil {
		return "", err
	}
	if sb != nil {
		a, err := host.AgentInImage(sb.Image)
		if err == nil && a == "" {
			err = fmt.Errorf("no agent in the sandbox image %s: pal starts %s, none of which is on its PATH",
				sb.Image, strings.Join(host.KnownAgents, ", "))
		}
		return a, err
	}
	if a := host.InstalledAgents(); len(a) > 0 {
		return a[0], nil
	}
	return "", fmt.Errorf("no agent installed: pal starts %s, none of which is on PATH", strings.Join(host.KnownAgents, ", "))
}

func agentStart(c *Ctx, s *Step) (any, error) {
	words, _, err := c.agentCommand(s.Str("agent"), c.Worktree, s)
	if err != nil {
		return nil, err
	}
	label := s.Str("label")
	if label == "" {
		label = filepath.Base(words[0])
	}
	sb, err := sandbox.Load(c.Main, c.Worktree)
	if err != nil {
		return nil, err
	}
	if err := core.SandboxIdentity(sb); err != nil { // before anything is typed: the agent would commit as someone else
		return nil, err
	}
	t := host.TerminalsAt(c.Host, c.Worktree, c.Interactive) // the worktree's space, else the one pal runs in
	argv, err := core.SandboxExec(c.Main, c.Worktree, words, run.HasTTY(t))
	if err != nil {
		return nil, err
	}
	claudeDir, err := sandbox.ClaudeDirOf(c.Main, c.Worktree)
	if err != nil {
		return nil, err
	}
	command := core.ShellJoin(argv)
	task := s.Str("task")
	var a host.Agents
	if task != "" {
		if a, err = host.AgentsFor(c.Host); err != nil {
			return nil, err
		}
	}
	id := ""
	if ti, ok := t.(host.TabIDs); ok {
		if id, err = ti.RunInTabID(label, c.Worktree, command); err != nil {
			return nil, err
		}
	} else if err := t.RunInTab(label, c.Worktree, command, false); err != nil {
		return nil, err
	}
	r := tabResult(t, label)
	r.ID, r.ClaudeDir = id, claudeDir
	if task == "" {
		return r, nil
	}
	// the task is typed in once the agent is up, never put on its command line, where an option taking several
	// values (claude --add-dir) would swallow it; when starting it didn't say the terminal, the tab's is looked up
	if id == "" {
		tt, ok := t.(host.TabTerminals)
		if !ok {
			return nil, fmt.Errorf("agent start: this app can't find the terminal of a tab to send the task to")
		}
		var err error
		if id, err = tt.TabTerminal(label); err == nil && id == "" {
			err = fmt.Errorf("no terminal for tab %q", label)
		}
		if err != nil {
			return nil, fmt.Errorf("agent start: %w", err)
		}
	}
	agent := filepath.Base(words[0])
	c.progress("waiting for " + agent + " to accept input")
	st, err := host.SubmitTask(a, agent, id, task, agentStartTimeout)
	if err != nil {
		return nil, fmt.Errorf("agent start: %w", err)
	}
	r.ID, r.Status = id, st
	return r, nil
}

// agentStartTimeout is how long agent start waits for an agent to accept its task: enough for a cold start.
var agentStartTimeout = 60 * time.Second

// TabResult is what tab.new and agent.start report.
type TabResult struct {
	Tab string `json:"tab,omitempty"`
	ID  string `json:"id,omitempty"`  // agent.start: the terminal it went to, its place id
	PID int    `json:"pid,omitempty"` // detached, without an app
	Log string `json:"log,omitempty"`
	// agent.start with a task: the agent's status once it took the task
	Status string `json:"status,omitempty"`
	// agent.start in a sandboxed space: its Claude config dir on the host (see sandbox.ClaudeDir)
	ClaudeDir string `json:"claude_dir,omitempty"`
}

func (r TabResult) Text() string {
	switch {
	case r.Log != "":
		return fmt.Sprintf("started in the background (pid %d), log: %s", r.PID, core.ShortPath(r.Log))
	case r.Tab != "" && r.ID != "":
		if r.Status != "" {
			return fmt.Sprintf("running in tab %q, agent %s %s", r.Tab, r.ID, r.Status)
		}
		return fmt.Sprintf("running in tab %q (id %s)", r.Tab, r.ID)
	case r.Tab != "":
		return fmt.Sprintf("running in tab %q", r.Tab)
	}
	return ""
}

func tabResult(t run.Terminals, label string) TabResult {
	if d, ok := t.(host.Detacher); ok {
		pid, log := d.Detached()
		return TabResult{PID: pid, Log: log}
	}
	return TabResult{Tab: label}
}

func openApp(c *Ctx, s *Step) (any, error) {
	path, err := c.worktreePath(s.Str("worktree"))
	if err != nil {
		return nil, err
	}
	_, err = core.Run(c.Dir, "open", "-a", s.Str("app"), path)
	return nil, err
}

func openURL(c *Ctx, s *Step) (any, error) {
	_, err := core.Run(c.Dir, "open", s.Str("url"))
	return nil, err
}

func claudeUpdate(c *Ctx, s *Step) (any, error) {
	argv := claude.UpdateCommand()
	c.progress(strings.Join(argv, " "))
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdout, cmd.Stderr = c.Out, c.Err
	if c.Interactive {
		cmd.Stdin = os.Stdin
	}
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%s: %v", strings.Join(argv, " "), err)
	}
	if !host.IsApp(c.Host) {
		return nil, nil // no app whose claudes to restart
	}
	return claudeRestart(c, s)
}

// ClaudeState is a running claude as claude.restart --dry-run reports it.
type ClaudeState struct {
	Instance string `json:"instance"`
	Version  string `json:"version"`
	Action   string `json:"action"` // restart, current, or skip (busy)
}

// ClaudeList is what claude.restart --dry-run reports.
type ClaudeList []ClaudeState

func (l ClaudeList) Text() string {
	if len(l) == 0 {
		return "no claudes"
	}
	return table(func(w *tabwriter.Writer) {
		for _, s := range l {
			fmt.Fprintf(w, "%s\t%s\t%s\n", s.Action, s.Version, s.Instance)
		}
	})
}

func claudeRestart(c *Ctx, s *Step) (any, error) {
	app, err := claude.App(c.Host)
	if err != nil {
		return nil, err
	}
	c.progress("restarting idle claudes on an older version")
	return claude.RestartOutdated(app)
}

// claudeList is what claude.restart would do to each running claude.
func claudeList(c *Ctx, s *Step) (any, error) {
	app, err := claude.App(c.Host)
	if err != nil {
		return nil, err
	}
	targets, err := claude.NewTargets()
	if err != nil {
		return nil, err
	}
	ins, err := claude.Find(app)
	if err != nil {
		return nil, err
	}
	out := ClaudeList{}
	for _, in := range ins {
		action := "restart"
		version, err := targets.For(in)
		switch {
		case err != nil:
			action = "skip (" + err.Error() + ")"
		case in.Version == version:
			action = "current"
		case in.Status != "idle":
			action = "skip (" + in.Status + ")"
		}
		out = append(out, ClaudeState{in.Label(), in.Version, action})
	}
	return out, nil
}

func setVar(c *Ctx, s *Step) (any, error) {
	name, script := firstWord(s.Raw)
	if !identifier.MatchString(name) || script == "" {
		return nil, errors.New("usage: " + primitives["set"].Usage())
	}
	out, err := c.shell(s, script, true)
	if err != nil {
		return nil, err
	}
	s.Vars[name] = out
	return map[string]string{name: out}, nil
}
