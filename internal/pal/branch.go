package pal

import (
	"errors"
	"fmt"
	"strings"

	"github.com/ChrisMakrutzki/pal/core"
)

// BranchResult is what branch.update reports.
type BranchResult struct {
	Branch string `json:"branch"`
	Onto   string `json:"onto"`   // e.g. origin/main
	Result string `json:"result"` // rebased, fast-forwarded or up to date
	Path   string `json:"path"`
}

func (r BranchResult) Text() string {
	switch r.Result {
	case "up to date":
		return r.Branch + " is up to date with " + r.Onto
	case "fast-forwarded":
		return r.Branch + " fast-forwarded to " + r.Onto
	}
	return r.Branch + " rebased onto " + r.Onto
}

func branchUpdate(c *Ctx, s *Step) (any, error) {
	dir, err := c.worktreePath(s.Str("worktree"))
	if err != nil {
		return nil, err
	}
	git := func(args ...string) (string, error) { return core.Run(dir, "git", args...) }
	branch, _ := git("branch", "--show-current")
	if branch == "" {
		return nil, errors.New("a detached HEAD (a rebase in progress?): check out a branch first")
	}
	c.progress("fetching origin")
	if _, err := git("fetch", "-q", "origin"); err != nil {
		return nil, fmt.Errorf("fetch: %v", err)
	}
	def := core.DefaultBranch(core.ProjectRoot(dir))
	onto := "origin/" + def
	if _, err := git("rev-parse", "--verify", "-q", onto); err != nil {
		return nil, fmt.Errorf("no %s to update from", onto)
	}
	before, _ := git("rev-parse", "HEAD")
	r := BranchResult{Branch: branch, Onto: onto, Path: dir}
	if branch == def {
		// like git pull: uncommitted changes stay, unless the update touches their files (then git refuses)
		if _, err := git("merge", "--ff-only", "-q", onto); err != nil {
			return nil, fmt.Errorf("%s can't fast-forward to %s: %v", branch, onto, err)
		}
		r.Result = "fast-forwarded"
	} else {
		c.progress("rebasing " + branch + " onto " + onto)
		// uncommitted changes are stashed for the rebase and put back after it, so they mustn't touch the files
		// the rebase brings in: putting them back would conflict
		if both := overlap(git, onto); len(both) > 0 {
			return nil, fmt.Errorf("uncommitted changes in files %s changed: %s; commit or stash them first", onto, strings.Join(both, ", "))
		}
		args := []string{"rebase", "--autostash", onto}
		if rec, err := core.RecordFor(dir); err != nil {
			return nil, err
		} else if rec != nil {
			// git stash, and so --autostash, diffs the worktree's submodules, which runs git in them under config the
			// container can write
			dirty, err := git("diff", "--name-only", "HEAD")
			if err != nil {
				return nil, err
			}
			if dirty != "" {
				return nil, fmt.Errorf("uncommitted changes in %s: commit them first; pal can't stash them in a sandboxed worktree, since git stash could run git in a submodule there", strings.ReplaceAll(dirty, "\n", ", "))
			}
			args = []string{"rebase", onto}
		}
		if _, err := git(args...); err != nil {
			_, _ = git("rebase", "--abort")
			return nil, fmt.Errorf("rebasing %s onto %s has conflicts; nothing was changed: rebase in a terminal to resolve them", branch, onto)
		}
		r.Result = "rebased"
	}
	if after, _ := git("rev-parse", "HEAD"); after == before {
		r.Result = "up to date"
	}
	return r, nil
}

// overlap lists the files with uncommitted changes that onto changed since the branch left it.
func overlap(git func(...string) (string, error), onto string) []string {
	dirty, _ := git("diff", "--name-only", "HEAD")
	if dirty == "" {
		return nil
	}
	theirs, _ := git("diff", "--name-only", "HEAD..."+onto)
	changed := map[string]bool{}
	for _, f := range strings.Split(theirs, "\n") {
		changed[f] = true
	}
	var both []string
	for _, f := range strings.Split(dirty, "\n") {
		if changed[f] {
			both = append(both, f)
		}
	}
	return both
}
