package pal

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"text/tabwriter"

	"github.com/ChrisMakrutzki/pal/core"
	"github.com/ChrisMakrutzki/pal/host/sandbox"
	"github.com/ChrisMakrutzki/pal/space"
)

// CleanupItem is one worktree as space.cleanup sees it.
type CleanupItem struct {
	Path    string `json:"path"`
	Branch  string `json:"branch"`
	Verdict string `json:"verdict"` // removed, kept, or (with --dry-run) removable
	Reason  string `json:"reason"`
}

// CleanupList is what space.cleanup reports.
type CleanupList []CleanupItem

func (l CleanupList) Text() string {
	if len(l) == 0 {
		return "no worktrees"
	}
	return table(func(w *tabwriter.Writer) {
		for _, it := range l {
			fmt.Fprintf(w, "%s\t%s\t%s\n", it.Verdict, it.Branch, it.Reason)
		}
	})
}

// pr is a pull request of a branch, as gh lists it.
type pr struct {
	Number      int    `json:"number"`
	State       string `json:"state"` // OPEN, CLOSED or MERGED
	HeadRefName string `json:"headRefName"`
	HeadRefOid  string `json:"headRefOid"`
}

// classify says whether w can go without losing anything, and why (not). Safe is clean, nothing that only exists
// here, and merged: contained in origin's default branch, or the head of a merged PR (a squash merge).
func classify(c *Ctx, w core.Worktree, def string, prs map[string]pr, busy map[string]string) (safe bool, reason string, merged *pr) {
	run := func(args ...string) (string, error) { return core.Run(w.Path, "git", args...) }
	switch {
	case busy[w.Path] != "":
		return false, busy[w.Path], nil
	case w.Branch == "":
		return false, "detached HEAD", nil
	}
	if out, err := run("status", "--porcelain"); err != nil || out != "" {
		return false, "uncommitted or untracked files", nil
	}
	head, _ := run("rev-parse", "HEAD")
	if isAncestor(w.Path, "HEAD", "origin/"+def) {
		return true, "merged into " + def, nil
	}
	p, ok := prs[w.Branch]
	switch {
	case ok && p.State == "MERGED":
		covered, reason := prCovers(w.Path, head, p)
		if !covered {
			return false, reason, nil
		}
		return true, reason, &p
	case ok && p.State == "OPEN":
		return false, fmt.Sprintf("PR #%d open", p.Number), nil
	}
	if n, err := run("rev-list", "--count", "@{upstream}..HEAD"); err == nil && n != "0" {
		return false, n + " unpushed commits", nil
	}
	return false, "no merged PR", nil
}

// prCovers says whether the merged PR p holds everything of head, the HEAD of the worktree at dir, and why (not): head
// is the PR's head, behind it (the PR got commits this copy lacks), or has its patches (the PR was rebased).
func prCovers(dir, head string, p pr) (bool, string) {
	switch {
	case p.HeadRefOid == head, isAncestor(dir, head, p.HeadRefOid):
		return true, fmt.Sprintf("PR #%d merged", p.Number)
	case samePatches(dir, p.HeadRefOid):
		return true, fmt.Sprintf("PR #%d merged (rebased)", p.Number)
	}
	return false, fmt.Sprintf("PR #%d merged, but commits were added since", p.Number)
}

// samePath compares directories after resolving symlinks (/var is /private/var on macOS).
func samePath(a, b string) bool {
	ra, err1 := filepath.EvalSymlinks(a)
	rb, err2 := filepath.EvalSymlinks(b)
	if err1 != nil || err2 != nil {
		return a == b
	}
	return ra == rb
}

// samePatches says whether every commit of HEAD that oid lacks has an equivalent change in oid: the PR was rebased
// (onto main, before merging) after this copy last pulled. oid is fetched from origin when it isn't here. Equivalent
// means the same changed lines per file: a rebase can shift a patch's context (a neighbouring line main changed),
// which git cherry's patch-id counts.
func samePatches(dir, oid string) bool {
	if _, err := core.Run(dir, "git", "cat-file", "-e", oid+"^{commit}"); err != nil {
		if _, err := core.Run(dir, "git", "fetch", "--quiet", "origin", oid); err != nil {
			return false
		}
	}
	out, err := core.Run(dir, "git", "cherry", oid, "HEAD")
	if err != nil {
		return false
	}
	var missing []string
	for _, l := range strings.Split(out, "\n") {
		if sha, ok := strings.CutPrefix(l, "+ "); ok {
			missing = append(missing, sha)
		}
	}
	if len(missing) == 0 {
		return true
	}
	theirs, err := core.Run(dir, "git", "rev-list", "HEAD.."+oid)
	if err != nil {
		return false
	}
	have := map[string]bool{}
	for _, sha := range strings.Fields(theirs) {
		if s, err := changedLines(dir, sha); err == nil {
			have[s] = true
		}
	}
	for _, sha := range missing {
		if s, err := changedLines(dir, sha); err != nil || !have[s] {
			return false
		}
	}
	return true
}

// changedLines is a commit's patch without context and hunk positions: its files and added and removed lines.
func changedLines(dir, sha string) (string, error) {
	out, err := core.Run(dir, "git", "show", "--format=", "--unified=0", "--no-color", sha)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "diff ") || strings.HasPrefix(l, "+") || strings.HasPrefix(l, "-") {
			b.WriteString(l)
			b.WriteByte('\n')
		}
	}
	return b.String(), nil
}

func isAncestor(dir, a, b string) bool {
	_, err := core.Run(dir, "git", "merge-base", "--is-ancestor", a, b)
	return err == nil
}

// busyAgents are the worktrees (and anything under them) with a claude at work in them: a busy record in the host's
// Claude config dir whose process is alive, and for a sandboxed worktree a busy record in its sandbox's whose process
// is alive in the container (asked through container exec, only for busy records; a stopped container has none).
// Each maps to why it must be kept. A worktree whose sandbox config can't be read is kept too, with the config error:
// whether a sandboxed claude works in it is unknown.
func busyAgents(main string, paths []string) map[string]string {
	const working = "an agent is working in it"
	out := map[string]string{}
	host, _ := filepath.Glob(filepath.Join(core.ClaudeDir(), "sessions", "*.json"))
	for _, s := range busyRecords(host, os.ReadFile) {
		if syscall.Kill(s.PID, 0) != nil {
			continue
		}
		for _, p := range paths {
			if under(s.Cwd, p) {
				out[p] = working
			}
		}
	}
	for _, p := range paths {
		c, err := sandbox.Load(main, p)
		if err != nil {
			if out[p] == "" {
				out[p] = oneLine(err)
			}
			continue
		}
		if c == nil {
			continue
		}
		name := sandbox.Name(main, p)
		for _, s := range busyRecords(sandbox.Sessions(name), sandbox.ReadRecord) {
			if under(s.Cwd, p) && sandbox.Alive(name, s.PID) {
				out[p] = working
			}
		}
	}
	return out
}

// under reports whether cwd is dir or lies under it.
func under(cwd, dir string) bool { return cwd == dir || strings.HasPrefix(cwd, dir+"/") }

// sessionRecord is what busyAgents reads of a claude's session record.
type sessionRecord struct {
	PID    int    `json:"pid"`
	Cwd    string `json:"cwd"`
	Status string `json:"status"`
}

// busyRecords are the busy ones of the session record files, each read with read: the host's plainly
// (os.ReadFile), a sandbox's as sandbox.ReadRecord does, since its container writes them.
func busyRecords(files []string, read func(string) ([]byte, error)) []sessionRecord {
	var out []sessionRecord
	for _, f := range files {
		b, err := read(f)
		if err != nil {
			continue
		}
		var s sessionRecord
		if json.Unmarshal(b, &s) == nil && s.Status == "busy" {
			out = append(out, s)
		}
	}
	return out
}

// spaceCleanup removes the main checkout's worktrees that are safe to remove, with their spaces and (squash-)merged
// branches, and says why it keeps the others. listOnly only classifies (--dry-run). The worktree it runs in goes
// last, and its space is closed after everything else is done: closing it may end this process.
func cleanup(c *Ctx, listOnly bool) (CleanupList, error) {
	ws, err := core.Worktrees(c.Main)
	if err != nil {
		return nil, err
	}
	if len(ws) == 0 {
		return CleanupList{}, nil
	}
	def := core.DefaultBranch(c.Main)
	c.progress("fetching origin/" + def)
	_, _ = core.Run(c.Main, "git", "fetch", "--quiet", "origin", def)
	prs := map[string]pr{}
	var list []pr
	if out, err := core.Run(c.Main, "gh", "pr", "list", "--state", "all", "--limit", "500", "--json",
		"number,state,headRefName,headRefOid"); err == nil && json.Unmarshal([]byte(out), &list) == nil {
		for _, p := range list {
			if old, ok := prs[p.HeadRefName]; !ok || p.State == "OPEN" || old.State != "OPEN" && p.Number > old.Number {
				prs[p.HeadRefName] = p // the open one, else the latest
			}
		}
	}
	var paths []string
	for _, w := range ws {
		paths = append(paths, w.Path)
	}
	busy := busyAgents(c.Main, paths)
	sort.SliceStable(ws, func(i, j int) bool { return !samePath(ws[i].Path, c.Worktree) && samePath(ws[j].Path, c.Worktree) })
	out := CleanupList{}
	var errs []string
	own := ""     // this worktree's space, closed at the end
	ownItem := -1 // this worktree's item in out, once removed
	for _, w := range ws {
		safe, reason, merged := classify(c, w, def, prs, busy)
		item := CleanupItem{Path: w.Path, Branch: w.Branch, Verdict: "kept", Reason: reason}
		switch {
		case !safe:
		case listOnly:
			item.Verdict = "removable"
		default:
			c.progress("removing " + core.ShortPath(w.Path))
			var err, after error // after: a failure once the worktree is gone (its container, its space)
			if samePath(w.Path, c.Worktree) {
				sb, cfgErr := sandbox.Load(w.Main, w.Path) // before the worktree, and its .pal link, go
				if own, err = c.Host.Find(w.Path); err == nil {
					err = core.Remove(w, false, core.BranchIfMerged)
				}
				if err == nil {
					c.CD = c.Main // the shell's directory is gone
					if after = cfgErr; after == nil {
						after = sandbox.Remove(sb, w.Main, w.Path)
					}
				} else {
					own = ""
				}
			} else if r, rerr := space.RemoveWorktree(c.Host, w, false, core.BranchIfMerged); r.Removed {
				after = rerr
			} else {
				err = rerr
			}
			if err != nil {
				item.Reason = "removal refused: " + err.Error()
				errs = append(errs, core.ShortPath(w.Path)+": "+err.Error())
				break
			}
			if after != nil {
				errs = append(errs, core.ShortPath(w.Path)+": "+after.Error())
			}
			item.Verdict = "removed"
			if merged != nil { // worktrunk keeps a squash-merged branch: the merged PR says it is in
				if _, err := core.Run(c.Main, "git", "rev-parse", "--verify", "-q", "refs/heads/"+w.Branch); err == nil {
					if _, err := core.Run(c.Main, "git", "branch", "-D", w.Branch); err == nil {
						item.Reason += ", branch deleted"
					}
				}
			}
			if after != nil { // the worktree is gone, but not all of it: say what was left on its row
				item.Reason += "; " + oneLine(after)
			}
			if samePath(w.Path, c.Worktree) {
				ownItem = len(out)
			}
		}
		out = append(out, item)
	}
	if !listOnly {
		_, _ = core.Run(c.Main, "git", "worktree", "prune")
	}
	if own != "" {
		if err := c.Host.Close(own); err != nil {
			err = fmt.Errorf("space not closed: %w", err)
			if ownItem >= 0 {
				out[ownItem].Reason += "; " + oneLine(err)
			}
			errs = append(errs, core.ShortPath(c.Worktree)+": "+err.Error())
		}
	}
	if len(errs) > 0 {
		return out, errors.New(strings.Join(errs, "; "))
	}
	return out, nil
}

// oneLine is err's text on one line, to fit a table row: errors.Join puts its errors on lines of their own.
func oneLine(err error) string { return strings.ReplaceAll(err.Error(), "\n", "; ") }
