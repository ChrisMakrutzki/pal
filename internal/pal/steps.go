package pal

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/ChrisMakrutzki/pal/claude"
	"github.com/ChrisMakrutzki/pal/core"
	"github.com/ChrisMakrutzki/pal/host"
	"github.com/ChrisMakrutzki/pal/run"
	"github.com/ChrisMakrutzki/pal/space"
)

var primitives = map[string]Primitive{}

// Arguments several steps share.
var (
	worktreeArg = Arg{Name: "worktree", Description: "branch or path of a worktree (default: this one)",
		Complete: "worktree", Optional: true, Default: "$WORKTREE"}
	configArg = Arg{Name: "config", Complete: "run", Description: "the run configuration's name"}
	modelArg  = Arg{Name: "model", Flag: true, Description: "the agent's model, e.g. sonnet, passed in the agent's own spelling"}
	allowDir  = Arg{Name: "allow_dir", Flag: true, Repeat: true, Complete: "dir",
		Description: "a folder outside the worktree the agent may use (repeatable), passed in the agent's own spelling"}
	agentFlags = []Arg{
		{Name: "agent", Flag: true, Complete: "agentcli", Command: true, Description: "start this agent in the first tab: claude, codex or pi, whichever are installed; <agent>@<role> (claude@reviewer) also gives --role"},
		{Name: "role", Flag: true, Complete: "role",
			Description: "start the agent with this role file's text appended to its system prompt, its agent, model and where as defaults (see pal role list)"},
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
		{Name: "space.open", Rex: true, Run: spaceOpen,
			Description: "make the worktree for pr:N, issue:N, a URL or a branch (new:<branch> or a name no branch has: a new one), or take a directory, then show its space",
			Args: append(append([]Arg{
				{Name: "target", Complete: "target", OptionalWith: "role",
					Description: "pr:N, issue:N, a GitHub PR or issue URL, or a branch name (new or existing); with --dir a folder; with --role the role's where when left out"},
				{Name: "dir", Flag: true, Bool: true, Description: "the target is a directory, also a relative one"}},
				agentFlags...),
				Arg{Name: "command", Flag: true, Description: "a new space's first tab runs this instead of a shell, e.g. a board"},
				Arg{Name: "replace", Flag: true, Bool: true, Description: "close a space already showing it and make it anew"},
				baseArg)},
		{Name: "space.list", Shows: true, Reads: true, Run: spaceList,
			Description: "the project's checkouts (main first): branch, path, whether a space shows it"},
		{Name: "space.close", Rex: true, Run: spaceClose, Args: []Arg{worktreeArg},
			Description: "close the worktree's space, keeping the worktree"},
		{Name: "space.remove", Rex: true, Run: spaceRemove,
			Description: "remove the worktree (wt remove) and close its space; its branch goes when merged, a squash-merged PR included",
			Args: []Arg{worktreeArg,
				{Name: "force", Flag: true, Bool: true, Description: "also a dirty worktree (uncommitted or untracked files)"},
				{Name: "delete_branch", Flag: true, Bool: true, Description: "delete the branch even when unmerged"},
				{Name: "keep_branch", Flag: true, Bool: true, Description: "keep the branch, merged or not"}}},
		{Name: "space.cleanup", Rex: true, Shows: true,
			Description: "remove the worktrees (with their spaces and merged branches) that hold nothing unmerged, and say why the others stay; --dry-run only classifies",
			Run:         func(c *Ctx, s *Step) (any, error) { return cleanup(c, false) },
			Preview:     func(c *Ctx, s *Step) (any, error) { return cleanup(c, true) }},
		{Name: "branch.update", Run: branchUpdate, Args: []Arg{worktreeArg},
			Description: "fetch origin, then rebase the worktree's branch onto origin's default branch, or fast-forward that branch itself; uncommitted changes stay (it refuses when they touch files the update changes), and a rebase with conflicts is aborted"},
		{Name: "status", Shows: true, Reads: true, Run: func(c *Ctx, s *Step) (any, error) { return GetStatus(c) },
			Description: "the worktree's branch against the default one, its PR with checks and review, and what runs in it"},
		{Name: "run.start", Rex: true, Run: runStart,
			Description: "start a run configuration in its tab",
			Args: []Arg{configArg,
				{Name: "wait_for", Flag: true, Description: "wait until its new output shows this text, e.g. a server's ready line"},
				timeoutArg("300", "--wait-for waits")}},
		{Name: "run.wait", Rex: true, Run: runWait,
			Description: "wait until a running run configuration's output shows text, e.g. its ready line",
			Args:        []Arg{configArg, {Name: "text", Rest: true, Description: "what its output must show"}, timeoutArg("300", "to wait")}},
		{Name: "run.logs", Rex: true, Shows: true, Reads: true, Run: runLogs,
			Description: "the output of a run configuration's tab",
			Args:        []Arg{configArg, {Name: "lines", Flag: true, Default: "200", Description: "how many of the last lines (0: all)"}}},
		{Name: "run.stop", Rex: true, Run: runStop, Args: []Arg{configArg}, Description: "stop a run configuration by its port"},
		{Name: "run.list", Shows: true, Reads: true, Run: runList, Description: "the run configurations and whether they run"},
		{Name: "port.list", Shows: true, Reads: true, Run: portList,
			Description: "the dev servers (TCP listeners) in this project's checkouts, worktrees too, by port",
			Args:        []Arg{{Name: "all", Flag: true, Bool: true, Description: "every checkout under the projects folder"}}},
		{Name: "port.stop", Rex: true, Run: portStop, Args: []Arg{{Name: "port", Complete: "port", Description: "the port"}},
			Description: "stop what listens on a port, in whichever worktree it runs: ctrl+c in its terminal, else SIGINT"},
		{Name: "port.stop.all", Rex: true, Run: portStopAll, Preview: portStopAllPreview,
			Description: "stop every dev server in this project's checkouts, worktrees too, as port.stop does",
			Args:        []Arg{{Name: "everywhere", Flag: true, Bool: true, Description: "in every checkout under the projects folder"}}},
		{Name: "go", Rex: true, Run: goTo, Args: []Arg{{Name: "place", Complete: "place", Description: "a terminal of this app"}},
			Description: "show a terminal: agents that need you first, then recent ones"},
		{Name: "open.app", Run: openApp, Description: "open a worktree in a macOS app",
			Args: []Arg{{Name: "app", Description: "the app's name, e.g. Finder"}, worktreeArg}},
		{Name: "claude.update", Shows: true, Run: claudeUpdate,
			Description: "upgrade claude, then restart Rex's idle claudes on an older version"},
		{Name: "claude.restart", Rex: true, Shows: true, Run: claudeRestart, Preview: claudeList,
			Description: "restart Rex's idle claudes on an older version, with --force every idle one; --dry-run only shows them",
			Args:        []Arg{{Name: "force", Flag: true, Bool: true, Description: "also idle claudes already on the installed version"}}},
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
	c.warnIgnored()
	var role *Role
	if name := s.Str("role"); name != "" {
		r, err := c.findRole(name)
		if err != nil {
			return nil, err
		}
		role = &r
	}
	target, isDir, here := s.Str("target"), s.Bool("dir"), false
	if target == "" { // left out for the role's where
		switch {
		case role == nil || role.Where == "" || role.Where == "worktree":
			return nil, c.missingTarget()
		case role.Where == "here":
			here = true
		default:
			target, isDir = role.Where, true
		}
	}
	var t core.Target
	var err error
	switch {
	case here:
	case isDir:
		t, err = c.dirTarget(target)
	default:
		t, err = core.ParseTarget(target)
	}
	if err != nil {
		return nil, err
	}
	so := space.Options{NoFocus: s.Bool("no_focus"), Task: s.Str("task"), Command: s.Str("command"), Replace: s.Bool("replace"),
		Base: s.Str("base")}
	if so.Base != "" && (here || t.Kind == "path") {
		return nil, fmt.Errorf("--base: only for a new branch")
	}
	if a := s.Str("agent"); a != "" || so.Task != "" || role != nil {
		if so.Agent, err = c.agentCommand(a, s, role); err != nil {
			return nil, err
		}
	} else if s.Str("model") != "" || len(s.List("allow_dir")) > 0 {
		return nil, errors.New("--model and --allow-dir need --agent or --task: no agent would start")
	}
	if role != nil {
		so.Label, so.Env = role.Name, map[string]string{"PAL_ROLE": role.Name}
	}
	var r space.Result
	if here {
		r, err = c.openHere(so)
	} else {
		r, err = space.Open(c.Host, c.Main, t, so, c.progress)
	}
	if err != nil {
		return r, err
	}
	s.Vars["SPACE"], s.Vars["SPACE_BRANCH"] = r.Path, r.Branch
	return r, nil
}

// openHere starts the agent of so in a new tab of the space pal runs in, in this worktree.
func (c *Ctx) openHere(so space.Options) (space.Result, error) {
	r := space.Result{Path: c.Worktree, Branch: c.Vars["BRANCH"], Main: c.Main}
	sp := host.Spec{Name: filepath.Base(c.Worktree), Dir: c.Worktree, Tabs: []host.Tab{{Name: so.Label}}, Agent: so.Agent, Task: so.Task}
	line, err := sp.FirstCommand()
	if err != nil {
		return r, err
	}
	c.progress("opening a " + so.Label + " tab here")
	r.SpaceID, err = c.Host.NewTab(so.Label, c.Worktree, line, so.Env, so.NoFocus)
	var ns *host.NotShownError
	if errors.As(err, &ns) { // the tab is there, the app just didn't switch to it
		r.Warning, err = ns.Error(), nil
	}
	return r, err
}

// missingTarget is the usage error for a space.open without a target and no role's where to take instead: the
// command's own, as Bind gives it without --role, when a command runs the step.
func (c *Ctx) missingTarget() error {
	if cmd := c.command; cmd != nil {
		for i, a := range cmd.Args {
			if !a.Flag && a.OptionalWith != "" {
				return missingArg(cmd, cmd.Name, cmd.Usage(), &cmd.Args[i])
			}
		}
	}
	p := primitives["space.open"]
	return missingArg(nil, p.Name, p.Usage(), &p.Args[0])
}

// agentCommand is the words of the agent's command line: agent (a command such as "claude --verbose"; "" for the
// role's agent, else the default agent), then the step's --model (else the role's) and --allow-dir (resolved like a
// --dir target) and the role's prompt file in that agent's spelling. role may be nil.
func (c *Ctx) agentCommand(agent string, s *Step, role *Role) ([]string, error) {
	words := strings.Fields(agent)
	if len(words) == 0 && role != nil && role.Agent != "" {
		if !slices.Contains(host.InstalledAgents(), role.Agent) {
			return nil, fmt.Errorf("--role %s: agent must be an installed agent (%s; installed: %s)", role.Name,
				strings.Join(host.KnownAgents, ", "), orNone(host.InstalledAgents()))
		}
		words = []string{role.Agent}
	}
	if len(words) == 0 {
		a, err := defaultAgent()
		if err != nil {
			return nil, err
		}
		words = []string{a}
	}
	var dirs []string
	for _, d := range s.List("allow_dir") {
		t, err := c.dirTarget(d)
		if err != nil {
			return nil, err
		}
		dirs = append(dirs, t.Key)
	}
	model, roleFile := s.Str("model"), ""
	if role != nil {
		if model == "" {
			model = role.Model
		}
		roleFile = role.promptFile()
	}
	flags, err := host.AgentFlags(filepath.Base(words[0]), model, dirs, roleFile)
	if err != nil {
		if role != nil && strings.HasPrefix(err.Error(), "role needs") {
			err = fmt.Errorf("--role %s: %w", role.Name, err)
		}
		return nil, err
	}
	if role != nil {
		if _, err := role.writePromptFile(); err != nil {
			return nil, err
		}
	}
	return append(words, flags...), nil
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
		id := ""
		if c.Host != nil {
			id, _ = c.Host.Find(w.Path)
		}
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
	return space.RemoveWorktree(c.Host, w, s.Bool("force"), mode)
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
	r := space.Result{Path: path, Main: c.Main}
	id, err := c.Host.Find(path)
	if err != nil || id == "" {
		return r, err
	}
	r.SpaceID = id
	return r, c.Host.Close(id)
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

// terminals is the run tabs of the Rex session pal runs in.
func (c *Ctx) terminals() run.Terminals { return c.Host.Terminals() }

// RunResult is what run.start, run.wait and run.stop report.
type RunResult struct {
	Name  string `json:"name"`
	Ready bool   `json:"ready,omitempty"` // --wait-for saw its text
	Tab   string `json:"tab,omitempty"`
	Port  int    `json:"port,omitempty"`
}

func (r RunResult) Text() string {
	if r.Tab == "" {
		return ""
	}
	s := fmt.Sprintf("started %s in tab %q", r.Name, r.Tab)
	if r.Ready {
		s += ", ready"
	}
	if r.Port > 0 {
		s += fmt.Sprintf(", port %d", r.Port)
	}
	return s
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
	c.warnIgnored()
	cfg, err := findRun(c, s)
	if err != nil {
		return nil, err
	}
	t := c.terminals()
	text := s.Str("wait_for")
	if text == "" {
		err = run.Start(t, cfg, c.Worktree)
	} else {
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
	r.Tab = run.ShownLabel(cfg, r.Port)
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

// LogsResult is what run.logs reports: the text of a terminal.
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
	Running bool `json:"running"`
	Port    int  `json:"port,omitempty"`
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
				port = fmt.Sprintf(":%d", s.Port)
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
	for _, cfg := range cfgs {
		out = append(out, RunState{cfg, run.Running(cfgs, cfg, c.Worktree), run.PortIn(cfg, c.Worktree)})
	}
	return out, nil
}

// defaultAgent is the agent a task without --agent goes to: the first of host.KnownAgents that is installed.
func defaultAgent() (string, error) {
	if a := host.InstalledAgents(); len(a) > 0 {
		return a[0], nil
	}
	return "", fmt.Errorf("no agent installed: pal starts %s, none of which is on PATH", strings.Join(host.KnownAgents, ", "))
}

func openApp(c *Ctx, s *Step) (any, error) {
	path, err := c.worktreePath(s.Str("worktree"))
	if err != nil {
		return nil, err
	}
	_, err = core.Run(c.Dir, "open", "-a", s.Str("app"), path)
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
	if c.Host == nil {
		return nil, nil // outside Rex: no claudes to restart
	}
	return restartClaudes(c, false) // outdated ones only
}

// ClaudeState is a running claude as claude.restart --dry-run reports it.
type ClaudeState struct {
	Instance string `json:"instance"`
	Version  string `json:"version"`
	Action   string `json:"action"` // restart, restart (forced), current, or skip (busy)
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
	return restartClaudes(c, s.Bool("force"))
}

// restartClaudes restarts Rex's idle claudes on an older version, and with force every idle one, each with its role
// read again as it is now.
func restartClaudes(c *Ctx, force bool) (any, error) {
	app := c.Host.Programs()
	if force {
		c.progress("restarting idle claudes")
	} else {
		c.progress("restarting idle claudes on an older version")
	}
	return claude.RestartIdle(app, force, restartRoleFile)
}

// claudeList is what claude.restart would do to each running claude.
func claudeList(c *Ctx, s *Step) (any, error) {
	app := c.Host.Programs()
	version, err := claude.InstalledVersion()
	if err != nil {
		return nil, err
	}
	ins, err := claude.Find(app)
	if err != nil {
		return nil, err
	}
	return claudeStates(ins, version, s.Bool("force")), nil
}

// claudeStates is what claude.restart would do to each instance, as claude.Decide says.
func claudeStates(ins []claude.Instance, version string, force bool) ClaudeList {
	out := ClaudeList{}
	for _, in := range ins {
		var action string
		switch a, reason := claude.Decide(in, version, force); {
		case a == "":
			action = "current"
		case a == "skip":
			action = "skip (" + reason + ")"
		case reason == "forced":
			action = "restart (forced)"
		default:
			action = "restart"
		}
		out = append(out, ClaudeState{in.Label(), in.Version, action})
	}
	return out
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
