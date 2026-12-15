// Package space ties a worktree to a space: open makes the worktree (if needed) and opens or focuses its space,
// remove removes the worktree and closes its space. The CLI and the picker both go through here.
package space

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/ChrisMakrutzki/pal/core"
	"github.com/ChrisMakrutzki/pal/host"
	"github.com/ChrisMakrutzki/pal/host/sandbox"
)

type Options struct {
	Agent []string // start this agent in the first tab, e.g. ["claude"]; empty for a plain shell
	Task  string   // the agent's first message
	// Command runs in the first tab instead of a plain shell, when no agent starts there (e.g. a board).
	Command string
	// Replace closes a space already showing the worktree and makes it anew, e.g. when what it ran has ended.
	Replace bool
	// NoFocus creates the space in the background, and leaves an open one unfocused.
	NoFocus bool
	// Base is the ref a new branch starts from instead of the default branch (see core.Resolve); "" for the default.
	Base string
	// AllowDirs are the agent's --allow-dir folders (absolute), which a sandbox container also mounts.
	AllowDirs []string
}

// Result is what open and remove report, also as the JSON output of pal (for scripts and other tools).
type Result struct {
	Host    string `json:"host"`
	SpaceID string `json:"space_id,omitempty"`
	Path    string `json:"path"`
	Branch  string `json:"branch,omitempty"`
	Main    string `json:"main"`
	Created bool   `json:"created,omitempty"` // a new space was made, rather than an open one focused
	Removed bool   `json:"removed,omitempty"`
	Closed  bool   `json:"closed,omitempty"`  // the removed worktree's space was closed
	Warning string `json:"warning,omitempty"` // the space is there, but something went not quite as asked: e.g. showing it failed
	// ClaudeDir is a sandboxed space's Claude config dir on the host (see sandbox.ClaudeDir); only Open sets it
	ClaudeDir string `json:"claude_dir,omitempty"`
}

// Text is the result for a person.
func (r Result) Text() string {
	var s string
	switch {
	case r.Removed:
		s = "removed " + core.ShortPath(r.Path)
		if r.Closed {
			s += " and closed its space"
		} else if r.SpaceID != "" {
			s += "; its space was not closed"
		}
	case r.Host == "none":
		s = "worktree " + core.ShortPath(r.Path) + " (" + r.Branch + ") is ready; no terminal app to open a space in"
	case r.Created:
		s = fmt.Sprintf("created %s space for %s (%s)", r.Host, core.ShortPath(r.Path), r.Branch)
	case r.SpaceID == "":
		s = "no open space for " + core.ShortPath(r.Path)
	default:
		s = fmt.Sprintf("%s space for %s (%s)", r.Host, core.ShortPath(r.Path), r.Branch)
	}
	if r.Warning != "" {
		s += "\nwarning: " + r.Warning
	}
	return s
}

// shown turns a failure to show the space into a warning: the space exists, the app just didn't switch to it.
func (r *Result) shown(err error) error {
	var ns *host.NotShownError
	if errors.As(err, &ns) {
		r.warn(ns.Error())
		return nil
	}
	return err
}

// warn adds w to the result's warning, keeping one already there.
func (r *Result) warn(w string) {
	if r.Warning != "" && w != "" {
		r.Warning += "; " + w
	} else if w != "" {
		r.Warning = w
	}
}

// Open makes the worktree for the target in dir's repository, then focuses its space or creates one.
func Open(h host.Host, dir string, t core.Target, o Options, step func(string)) (Result, error) {
	if step == nil {
		step = func(string) {}
	}
	step("resolving " + t.Kind)
	w, err := core.Resolve(dir, t, o.Base, step)
	if err != nil {
		return Result{}, err
	}
	r := Result{Host: h.Name(), Path: w.Path, Branch: w.Branch, Main: w.Main}
	id, err := h.Find(w.Path)
	if err != nil {
		return r, err
	}
	if id != "" && o.Replace {
		step("closing the open space")
		if err := h.Close(id); err != nil {
			return r, err
		}
		id = ""
	}
	if id != "" {
		r.SpaceID = id
		r.ClaudeDir, _ = sandbox.ClaudeDirOf(w.Main, w.Path) // a config that can't be read leaves it out, not fails the focus
		if o.NoFocus {
			return r, nil
		}
		step("focusing the open space")
		return r, r.shown(h.Focus(id))
	}
	step("preparing the worktree")
	if err := core.Prepare(w); err != nil {
		return r, err
	}
	step("opening the space")
	sp, err := spec(w, o)
	if err != nil {
		return r, err
	}
	if sb, err := sandbox.Load(w.Main, w.Path); err != nil || sb != nil {
		step("starting the sandbox container")
		if err == nil {
			err = sandbox.Ensure(sb, w.Main, w.Path, o.AllowDirs)
		}
		if err != nil {
			return r, err
		}
		sp.Name = sandboxMark + sp.Name
		r.ClaudeDir = sandbox.ClaudeDir(sandbox.Name(w.Main, w.Path))
	}
	r.SpaceID, err = h.Create(sp)
	err = r.shown(err)
	r.Created = err == nil
	return r, err
}

// sandboxMark goes in front of a sandboxed space's name, so the terminal app shows which spaces run in a container.
// Hosts find spaces by folder, never by name, so the mark changes no lookup.
const sandboxMark = "🔒 "

// spec is the new space's layout: a shell (or the agent) first, then the repo's configured tabs. In a sandboxed
// worktree the agent and the tabs' commands run inside its container; shells stay on the host.
func spec(w core.Worktree, o Options) (host.Spec, error) {
	first := host.Tab{Name: "shell"}
	switch {
	case len(o.Agent) > 0:
		first.Name = filepath.Base(o.Agent[0])
	case strings.TrimSpace(o.Command) != "":
		first = host.Tab{Name: filepath.Base(strings.Fields(o.Command)[0]), Command: o.Command}
	}
	s := host.Spec{
		Name: filepath.Base(w.Path), Dir: w.Path,
		Tabs:  []host.Tab{first},
		Agent: o.Agent, Task: o.Task, NoFocus: o.NoFocus,
	}
	cfg, err := core.LoadConfig(w.Path)
	for _, t := range cfg.Tabs {
		s.Tabs = append(s.Tabs, host.Tab{Name: t.Name, Command: withMain(w.Main, t.Command)})
	}
	if err != nil {
		return s, err
	}
	if len(s.Agent) > 0 {
		sb, err := core.SandboxOf(w.Main, w.Path)
		if err != nil {
			return s, err
		}
		if err := core.SandboxIdentity(sb); err != nil { // before the container or space is made
			return s, err
		}
		if s.Agent, err = core.SandboxExec(w.Main, w.Path, s.Agent, true); err != nil {
			return s, err
		}
	}
	for i := range s.Tabs {
		if s.Tabs[i].Command != "" {
			if s.Tabs[i].Command, err = core.SandboxLine(w.Main, w.Path, s.Tabs[i].Command, true); err != nil {
				return s, err
			}
		}
	}
	return s, nil
}

// Find is the worktree for key (a branch, or a path inside the worktree) in dir's repository.
func Find(dir, key string) (core.Worktree, error) {
	return core.FindWorktree(core.ProjectRoot(dir), key)
}

// Remove removes the worktree for key (a branch, or a path inside the worktree) in dir's repository, then closes its
// space. force allows a dirty worktree, mode says what happens to its branch. The worktree goes first, so a refused
// removal (dirty) leaves the space as it was. A sandbox container of the space is deleted after the worktree, before
// the space closes.
func Remove(h host.Host, dir, key string, force bool, mode core.BranchMode) (Result, error) {
	w, err := Find(dir, key)
	if err != nil {
		return Result{}, err
	}
	return RemoveWorktree(h, w, force, mode)
}

// RemoveWorktree is Remove for a worktree already found.
func RemoveWorktree(h host.Host, w core.Worktree, force bool, mode core.BranchMode) (Result, error) {
	r := Result{Host: h.Name(), Path: w.Path, Branch: w.Branch, Main: w.Main}
	id, err := h.Find(w.Path)
	if err != nil {
		return r, err
	}
	r.Removed, err = DeleteWorktree(w, force, mode)
	if !r.Removed {
		return r, err
	}
	if id != "" {
		r.SpaceID = id
		if cerr := h.Close(id); cerr != nil {
			err = errors.Join(err, fmt.Errorf("space not closed: %w", cerr))
		} else {
			r.Closed = true
		}
		return r, err
	}
	return r, err
}

// DeleteWorktree removes the worktree w (see core.Remove), then its sandbox container; removed says whether the
// worktree went, and err after that is what went wrong with the container. A sandboxed worktree (one with a record,
// see core.GitRecord) goes only after its container is stopped (by name: its config may be gone) and its git files,
// which the container could write, are checked against the record, since wt follows them; without force a dirty one,
// or one whose index holds a submodule, is refused first, before anything stops. One that holds a submodule once the
// container is stopped goes with git, forced, not wt, which would run git in the submodule (see core.RemoveWithGit).
// Its container is then deleted by name. Its branch is deleted only when it is the one recorded when its space was
// first opened, git listed it as the worktree's branch, and the worktree's HEAD, read once the container is stopped,
// still points at it: the container can point HEAD at any branch. Otherwise BranchIfMerged keeps the branch, and BranchDelete refuses the removal.
func DeleteWorktree(w core.Worktree, force bool, mode core.BranchMode) (removed bool, err error) {
	rec, err := core.RecordFor(w.Path)
	if err != nil {
		return false, err
	}
	if rec == nil {
		sb, cfgErr := sandbox.Load(w.Main, w.Path) // now: the worktree, and its .pal link, are about to go
		if err := core.Remove(w, force, mode); err != nil {
			return false, err
		}
		if cfgErr != nil {
			return true, cfgErr
		}
		return true, sandbox.Remove(sb, w.Main, w.Path)
	}
	holdsSubmodule := func(sub string) error {
		return fmt.Errorf("%s holds submodule %s, whose changes pal can't check in a sandbox: remove it with --force (its submodules' uncommitted and unpushed work goes with it)",
			core.ShortPath(w.Path), sub)
	}
	if !force {
		if sub, err := core.Submodule(*rec); err != nil || sub != "" {
			if err == nil {
				err = holdsSubmodule(sub)
			}
			return false, err
		}
		out, err := core.Run(w.Path, "git", "status", "--porcelain")
		if err != nil {
			return false, err
		}
		if out != "" {
			return false, fmt.Errorf("worktree is dirty: %s has uncommitted or untracked files", core.ShortPath(w.Path))
		}
	}
	if err := sandbox.StopName(rec.Name); err != nil {
		return false, err
	}
	if err := core.CheckGitFiles(*rec); err != nil {
		return false, fmt.Errorf("%w (container %s stopped, worktree kept)", err, rec.Name)
	}
	// The container is stopped: HEAD can't move under this. wt reads the branch from it, so it counts also when the
	// worktree was listed detached.
	if head := core.HeadBranch(rec.GitDir); mode != core.BranchKeep && (w.Branch != "" || head != "") {
		if rec.Branch == "" || rec.Branch != w.Branch || head != rec.Branch || strings.HasPrefix(rec.Branch, "-") {
			if mode == core.BranchDelete {
				recorded := "no branch was recorded when its space was opened"
				if rec.Branch != "" {
					recorded = fmt.Sprintf("branch %q was recorded when its space was opened", rec.Branch)
				}
				now := "no branch"
				if head != "" {
					now = fmt.Sprintf("%q", head)
				}
				return false, fmt.Errorf("%s: %s, and its HEAD now points at %s: remove it with --keep-branch and delete the branch by hand if wanted (container %s stopped, worktree kept)",
					core.ShortPath(w.Path), recorded, now, rec.Name)
			}
			mode = core.BranchKeep // cleanup: a kept branch loses nothing
		}
	}
	sub, err := core.Submodule(*rec) // the container is stopped: what it holds now is what goes
	if err != nil {
		return false, fmt.Errorf("%w (container %s stopped, worktree kept)", err, rec.Name)
	}
	switch {
	case sub == "":
		err = core.Remove(w, force, mode)
	case !force:
		return false, fmt.Errorf("%w (container %s stopped, worktree kept)", holdsSubmodule(sub), rec.Name)
	default:
		err = core.RemoveWithGit(w, mode)
	}
	if err != nil {
		return false, fmt.Errorf("%w (container %s stopped, space left open)", err, rec.Name)
	}
	return true, sandbox.RemoveName(rec.Name)
}

// withMain prefixes a tab command with $PAL_MAIN, as run configurations get it.
func withMain(main, cmd string) string {
	if cmd == "" {
		return ""
	}
	return core.MainExports(main) + " && " + cmd
}
