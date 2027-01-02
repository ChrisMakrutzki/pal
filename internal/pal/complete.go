package pal

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/ChrisMakrutzki/pal/core"
	"github.com/ChrisMakrutzki/pal/host"
	"github.com/ChrisMakrutzki/pal/run"
)

// Candidate is a value an argument can take: Value is what goes on the command line.
type Candidate struct {
	Value  string `json:"value"`
	Label  string `json:"label,omitempty"` // how the prompt shows it, when Value says little (a terminal id)
	Title  string `json:"title,omitempty"`
	Detail string `json:"detail,omitempty"`
	// Kind is what it is (a key of kinds); the prompt's row actions depend on it.
	Kind string `json:"kind,omitempty"`
	// Pinned: shown first, whatever was used most (the PR or issue whose URL is on the clipboard).
	Pinned bool `json:"pinned,omitempty"`
}

// Kind is a kind of value an argument can take (Arg.Complete): where its values come from, and what the prompt can
// do to one of them besides taking it. A new kind is one entry in kinds.
type Kind struct {
	// List is the values; nil for a kind without a list of its own (dir is browsed as typed, enum has its Options).
	List func(c *Ctx, a Arg) ([]Candidate, error)
	// Browse: a value can also be any folder, typed as a path and browsed a level at a time (Dirs).
	Browse bool
	// Actions are the prompt's keys on a row of this kind.
	Actions []Action
}

// Action is a key of the prompt that runs a command on the selected row: Command is its line, with $value for the
// row's value and $id for the value without its "pr:" or "issue:". User and project files add their own as [[keys]].
type Action struct {
	Kind    string `json:"kind" toml:"kind"`
	Key     string `json:"key" toml:"key"`   // ctrl+ a letter the prompt doesn't use itself
	Name    string `json:"name" toml:"name"` // what the footer calls it
	Command string `json:"command" toml:"command"`
	// Fill only puts the line in the prompt, to run with enter (a removal); otherwise it runs at once, or for a
	// command with confirm asks first.
	Fill bool `json:"fill,omitempty" toml:"fill"`
}

// Line is the command line the action runs on value.
func (a Action) Line(value string) string {
	id := value
	if i := strings.Index(value, ":"); i >= 0 {
		id = value[i+1:]
	}
	words, err := splitStep(a.Command)
	if err != nil {
		return ""
	}
	for i, w := range words {
		words[i] = core.QuoteIfNeeded(expand(w, map[string]string{"value": value, "id": id}))
	}
	return strings.Join(words, " ")
}

// promptKeys are the ctrl keys the prompt uses itself (or the terminal sends for tab, enter and backspace), which no
// action can take.
const promptKeys = "abcefhijkmnpuw"

func checkAction(a Action) error {
	letter := strings.TrimPrefix(a.Key, "ctrl+")
	switch {
	case kinds[a.Kind].List == nil && !kinds[a.Kind].Browse:
		return fmt.Errorf("unknown kind %q (%s)", a.Kind, strings.Join(kindNames(), ", "))
	case len(letter) != 1 || letter[0] < 'a' || letter[0] > 'z' || !strings.HasPrefix(a.Key, "ctrl+"):
		return fmt.Errorf("key %q: ctrl+ and a letter", a.Key)
	case strings.Contains(promptKeys, letter):
		return fmt.Errorf("key %s is the prompt's own", a.Key)
	case a.Name == "" || strings.TrimSpace(a.Command) == "":
		return fmt.Errorf("key %s: needs a name and a command", a.Key)
	}
	if _, err := splitStep(a.Command); err != nil {
		return fmt.Errorf("key %s: %v", a.Key, err)
	}
	return nil
}

var kinds = map[string]Kind{}

func init() {
	rows := func(kind string) func(*Ctx, Arg) ([]Candidate, error) {
		return func(c *Ctx, a Arg) ([]Candidate, error) {
			if !c.Repo {
				return nil, nil
			}
			rows, _, err := core.LoadRows(c.Main)
			if err != nil {
				return nil, err
			}
			var out []Candidate
			for _, r := range rows {
				if r.Kind == kind {
					out = append(out, Candidate{Value: r.Key, Title: r.Title, Detail: r.Detail, Kind: r.Kind})
				}
			}
			return out, nil
		}
	}
	update := Action{Key: "ctrl+r", Name: "update branch", Command: "branch update $value"}
	kinds = map[string]Kind{
		"pr":     {List: rows("pr"), Actions: []Action{{Key: "ctrl+o", Name: "open on GitHub", Command: "open pr $id"}}},
		"issue":  {List: rows("issue"), Actions: []Action{{Key: "ctrl+o", Name: "open on GitHub", Command: "open issue $id"}}},
		"branch": {List: rows("branch")},
		"target": {List: targets}, // its rows are PRs, issues and branches, with their actions
		"worktree": {List: worktrees, Actions: []Action{
			{Key: "ctrl+d", Name: "remove", Command: "space remove $value", Fill: true}, update}},
		"checkout": {List: func(c *Ctx, a Arg) ([]Candidate, error) { return checkouts(c, c.open), nil }, Actions: []Action{update}},
		// a main checkout under ~/projects to pick, or any folder once a path is typed
		"project": {Browse: true, List: func(c *Ctx, a Arg) ([]Candidate, error) {
			var out []Candidate
			for _, r := range core.ProjectRows(c.open) {
				out = append(out, Candidate{Value: r.Key, Title: r.Title, Detail: r.Detail, Kind: "project"})
			}
			return out, nil
		}},
		"run": {List: runCandidates, Actions: []Action{
			{Key: "ctrl+x", Name: "stop", Command: "run stop $value"}, {Key: "ctrl+l", Name: "logs", Command: "run logs $value"}}},
		"port":  {List: func(c *Ctx, a Arg) ([]Candidate, error) { return portCandidates(c) }, Actions: []Action{{Key: "ctrl+x", Name: "stop", Command: "port stop $value"}}},
		"place": {List: func(c *Ctx, a Arg) ([]Candidate, error) { return places(c) }},
		// the agents pal can start that are installed, then agent@role for each that takes a role and each role
		"agentcli": {List: func(c *Ctx, a Arg) ([]Candidate, error) {
			var out []Candidate
			agents := host.InstalledAgents()
			for _, n := range agents {
				out = append(out, Candidate{Value: n})
			}
			if !slices.ContainsFunc(agents, host.TakesRole) {
				return out, nil
			}
			for _, r := range c.Roles() {
				for _, n := range agents {
					if host.TakesRole(n) {
						out = append(out, Candidate{Value: n + "@" + r.Name, Detail: r.Description})
					}
				}
			}
			return out, nil
		}},
		"role": {List: func(c *Ctx, a Arg) ([]Candidate, error) { // the role files that read, with their descriptions
			var out []Candidate
			for _, r := range c.Roles() {
				out = append(out, Candidate{Value: r.Name, Detail: r.Description})
			}
			return out, nil
		}},
		"enum": {List: func(c *Ctx, a Arg) ([]Candidate, error) {
			var out []Candidate
			for _, o := range a.Options {
				out = append(out, Candidate{Value: o})
			}
			return out, nil
		}},
		"dir":      {Browse: true},             // folders, browsed as typed (Dirs)
		"scope":    {List: scopeCandidates},    // what a diff shows; a commit or range can be typed too
		"markdown": {List: markdownCandidates}, // the worktree's Markdown files; any path can be typed too
		// a checkout to pick, or any folder once a path is typed
		"folder": {Browse: true, List: func(c *Ctx, a Arg) ([]Candidate, error) { return checkouts(c, c.open), nil }, Actions: []Action{update}},
	}
	for name, k := range kinds {
		for i := range k.Actions {
			k.Actions[i].Kind = name
		}
	}
}

// kindNames are the values Arg.Complete can take.
func kindNames() []string {
	var out []string
	for k := range kinds {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Browses reports whether the word typed for a is a folder to browse rather than one of a list: always for a kind
// that only browses (dir), and for one that also has a list (folder) once the word is a path.
func Browses(a Arg, typed string) bool {
	k := kinds[a.Complete]
	if !k.Browse || a.OptionsCommand != "" {
		return false
	}
	return k.List == nil || strings.ContainsRune(typed, '/') || strings.HasPrefix(typed, "~") || strings.HasPrefix(typed, ".")
}

// open reports whether a space shows path.
func (c *Ctx) open(path string) bool {
	if c.Host == nil {
		return false
	}
	id, err := c.Host.Find(path)
	return err == nil && id != ""
}

// Complete lists the values for a. Kinds without a list (free text) have none.
func Complete(c *Ctx, a Arg) ([]Candidate, error) {
	if a.OptionsCommand != "" {
		return optionsCommand(c, a.OptionsCommand)
	}
	if k := kinds[a.Complete]; k.List != nil {
		return k.List(c, a)
	}
	return nil, nil
}

// targets are what a new space can be for: PRs, issues, branches (those of a PR too), the PR or issue on the
// clipboard first.
func targets(c *Ctx, a Arg) ([]Candidate, error) {
	if !c.Repo {
		return nil, nil
	}
	rows, _, err := core.LoadRows(c.Main)
	if err != nil {
		return nil, err
	}
	var out []Candidate
	clip := clipboardTarget(c)
	for _, r := range rows {
		v := r.Target()
		if r.Kind == "branch" {
			v = r.Key // a bare name is a branch
		}
		cd := Candidate{Value: v, Title: r.Title, Detail: r.Kind + ": " + r.Detail, Kind: r.Kind}
		if clip != nil && cd.Value == clip.Value {
			clip.Title, clip.Detail = r.Title, "clipboard · "+cd.Detail
			continue
		}
		out = append(out, cd)
	}
	if clip != nil {
		out = append([]Candidate{*clip}, out...)
	}
	return out, nil
}

func worktrees(c *Ctx, a Arg) ([]Candidate, error) {
	ws, err := core.Worktrees(c.Main)
	if err != nil {
		return nil, err
	}
	var out []Candidate
	for _, w := range ws {
		d := core.ShortPath(w.Path)
		if c.open(w.Path) {
			d += ", open"
		}
		cand := Candidate{Value: w.Branch, Detail: d, Kind: "worktree"}
		if w.Branch == "" { // detached HEAD: picked by its path
			cand.Value, cand.Title = core.ShortPath(w.Path), "(detached)"
		}
		out = append(out, cand)
	}
	return out, nil
}

func runCandidates(c *Ctx, a Arg) ([]Candidate, error) {
	cfgs, err := c.runs()
	if err != nil {
		return nil, err
	}
	var out []Candidate
	for _, cfg := range cfgs {
		d := cfg.Command
		if p := run.PortIn(cfg, c.Worktree); p > 0 {
			d = fmt.Sprintf(":%d  %s", p, d)
		}
		if run.Running(cfgs, cfg, c.Worktree) {
			d = "running  " + d
		}
		out = append(out, Candidate{Value: cfg.Name, Detail: d, Kind: "run"})
	}
	return out, nil
}

// checkouts are the main checkouts under ~/projects and their worktrees, this project's first.
func checkouts(c *Ctx, open func(string) bool) []Candidate {
	projects := core.ProjectRows(nil)
	lists := make([][]Candidate, len(projects))
	var wg sync.WaitGroup
	for i, p := range projects {
		wg.Add(1)
		go func() {
			defer wg.Done()
			mainBranch, _ := core.Run(p.Key, "git", "branch", "--show-current")
			ws, _ := core.Worktrees(p.Key)
			all := append([]core.Worktree{{Path: p.Key, Branch: mainBranch}}, ws...)
			for _, w := range all {
				d := w.Branch
				if open(w.Path) {
					d += ", open"
				}
				lists[i] = append(lists[i], Candidate{Value: w.Path, Title: filepath.Base(w.Path), Detail: d, Kind: "checkout"})
			}
		}()
	}
	wg.Wait()
	var own, other []Candidate
	for i, p := range projects {
		if p.Key == c.Main {
			own = append(own, lists[i]...)
		} else {
			other = append(other, lists[i]...)
		}
	}
	return append(own, other...)
}

// Dirs are the folders in the directory of path (a folder path being typed: "~/pro" and "pro" list ~/ filtered by
// "pro"; "./x" and "x/y" are relative to where pal started),
// each as that directory plus its name and a slash, so going on typing goes into it. Git repositories come first;
// hidden folders only when the name typed starts with a dot.
func Dirs(c *Ctx, path string) []Candidate {
	if !strings.Contains(path, "/") && !strings.HasPrefix(path, ".") { // browsing starts at ~: a bare name is in it
		path = "~/" + strings.TrimPrefix(path, "~")
	}
	parent, name := path[:strings.LastIndex(path, "/")+1], path[strings.LastIndex(path, "/")+1:]
	dir := parent
	switch {
	case strings.HasPrefix(parent, "~/"):
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, parent[2:])
	case !filepath.IsAbs(parent):
		dir = filepath.Join(c.Dir, parent)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var repos, plain []Candidate
	for _, e := range entries {
		n := e.Name()
		if strings.HasPrefix(n, ".") && !strings.HasPrefix(name, ".") || !strings.HasPrefix(strings.ToLower(n), strings.ToLower(name)) {
			continue
		}
		full := filepath.Join(dir, n)
		if fi, err := os.Stat(full); err != nil || !fi.IsDir() { // symlinks to folders count
			continue
		}
		cd := Candidate{Value: parent + n + "/", Kind: "dir"}
		if _, err := os.Stat(filepath.Join(full, ".git")); err == nil {
			cd.Detail = "git"
			repos = append(repos, cd)
		} else {
			plain = append(plain, cd)
		}
	}
	return append(repos, plain...)
}

// clipboardTarget is the PR or issue whose GitHub URL is on the clipboard, as a pinned target, when it belongs to
// this project (its repository, or its issues_repo for an issue) or to another one under ~/projects; nil otherwise.
func clipboardTarget(c *Ctx) *Candidate {
	if !c.Repo {
		return nil
	}
	text, err := exec.Command("pbpaste").Output()
	if err != nil || len(text) > 500 {
		return nil
	}
	own, _ := core.RepoSlug(c.Main)
	if cd := urlTarget(string(text), own, c.Vars["ISSUES_REPO"]); cd != nil {
		return cd
	}
	return foreignTarget(c.Main, string(text))
}

// foreignTarget is the target for a PR or issue URL of another project under ~/projects, pinned: the URL itself,
// which space new takes to that project's checkout. nil for any other text.
func foreignTarget(main, text string) *Candidate {
	repo, kind, num, ok := core.GitHubRef(text)
	if !ok {
		return nil
	}
	other, err := core.CheckoutFor(main, core.Target{Kind: kind, Key: num, Repo: repo})
	if err != nil || other == main {
		return nil
	}
	path := map[string]string{"pr": "pull", "issue": "issues"}[kind]
	return &Candidate{Value: "https://github.com/" + repo + "/" + path + "/" + num, Pinned: true,
		Label: filepath.Base(other) + " " + kind + " #" + num, Detail: "clipboard · in " + core.ShortPath(other)}
}

// urlTarget is the target for a PR or issue URL of repo own (or an issue of issuesRepo), pinned; nil for any other
// text.
func urlTarget(text, own, issuesRepo string) *Candidate {
	repo, kind, num, ok := core.GitHubRef(text)
	if !ok {
		return nil
	}
	if !strings.EqualFold(repo, own) && !(kind == "issue" && strings.EqualFold(repo, issuesRepo)) {
		return nil
	}
	return &Candidate{Value: kind + ":" + num, Detail: "clipboard · " + kind + " #" + num, Kind: kind, Pinned: true}
}

// NextArg is the argument the next word fills after tokens: the value of a --flag that is still waiting for it
// (flagValue), else the first positional argument without a value; nil when all have one.
func NextArg(cmd *Command, tokens []string) (a *Arg, flagValue bool) {
	given := 0
	for i := 0; i < len(tokens); i++ {
		t := tokens[i]
		if t == "--" { // the rest is positional
			given += len(tokens) - i - 1
			break
		}
		if strings.HasPrefix(t, "--") {
			name, _, hasVal := strings.Cut(t, "=")
			if f := cmd.flag(name); f != nil && !f.Bool && !hasVal {
				if i == len(tokens)-1 {
					return f, true
				}
				i++ // its value
			}
			continue
		}
		given++
	}
	pos := cmd.positionals()
	if given < len(pos) {
		return &pos[given], false
	}
	if n := len(pos); n > 0 && pos[n-1].Rest {
		return &pos[n-1], false // text that goes on: the next word is more of it
	}
	return nil, false
}

// HasCandidates reports whether the argument has values to offer.
func (a Arg) HasCandidates() bool {
	return a.OptionsCommand != "" || kinds[a.Complete].List != nil && (a.Complete != "enum" || len(a.Options) > 0)
}

// optionsCommand runs script in the worktree; each output line is "value" or "value<TAB>detail".
func optionsCommand(c *Ctx, script string) ([]Candidate, error) {
	out, err := c.shell(&Step{Vars: c.Vars}, script, true)
	if err != nil {
		return nil, err
	}
	var cands []Candidate
	for _, l := range strings.Split(out, "\n") {
		v, d, _ := strings.Cut(l, "\t")
		if strings.TrimSpace(v) != "" {
			cands = append(cands, Candidate{Value: v, Detail: d})
		}
	}
	return cands, nil
}
