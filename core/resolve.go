package core

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Target is what a space is made for, parsed from the CLI or a picker row.
type Target struct {
	Kind string // "new", "pr", "issue", "branch" or "path"
	Key  string // the branch name, PR or issue number, or absolute path
	Repo string // owner/repo of the GitHub URL a PR or issue was read from, "" otherwise: where it belongs
}

var ghURL = regexp.MustCompile(`github\.com/([^/]+/[^/]+)/(pull|issues)/(\d+)`)

var ghRef = regexp.MustCompile(`^https?://github\.com/([^/]+/[^/]+)/(pull|issues)/(\d+)\b`)

// GitHubRef reads a GitHub PR or issue URL (and nothing else): its owner/repo, "pr" or "issue", and number.
func GitHubRef(s string) (repo, kind, num string, ok bool) {
	m := ghRef.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return "", "", "", false
	}
	kind = "pr"
	if m[2] == "issues" {
		kind = "issue"
	}
	return m[1], kind, m[3], true
}

// ParseTarget reads pr:123, issue:45, new:<branch>, branch:<branch>, a GitHub PR or issue URL, a directory, or a bare
// branch name.
func ParseTarget(s string) (Target, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return Target{}, fmt.Errorf("empty target")
	}
	if m := ghURL.FindStringSubmatch(s); m != nil {
		if m[2] == "pull" {
			return Target{"pr", m[3], m[1]}, nil
		}
		return Target{"issue", m[3], m[1]}, nil
	}
	if kind, key, ok := strings.Cut(s, ":"); ok {
		switch kind {
		case "pr", "issue":
			key = strings.TrimPrefix(key, "#")
			if _, err := fmt.Sscanf(key, "%d", new(int)); err != nil || key == "" {
				return Target{}, fmt.Errorf("%s: not a number: %q", kind, key)
			}
			return Target{Kind: kind, Key: key}, nil
		case "new", "branch":
			if key == "" {
				return Target{}, fmt.Errorf("%s: missing branch name", kind)
			}
			return Target{Kind: kind, Key: key}, nil
		}
	}
	if strings.HasPrefix(s, "/") || strings.HasPrefix(s, "~") || strings.HasPrefix(s, ".") {
		p, err := expand(s)
		if err != nil {
			return Target{}, err
		}
		if fi, err := os.Stat(p); err != nil || !fi.IsDir() {
			return Target{}, fmt.Errorf("not a directory: %s", s)
		}
		return Target{Kind: "path", Key: p}, nil
	}
	return Target{Kind: "branch", Key: s}, nil
}

func expand(p string) (string, error) {
	return filepath.Abs(ExpandHome(p))
}

// ExpandHome is p with a leading ~ as the home directory, for a path no shell has read.
func ExpandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return home + p[1:]
		}
	}
	return p
}

// CheckoutFor is the main checkout the target belongs in: main, unless it was read from the GitHub URL of another
// repository, which is then the project under ~/projects with that origin (for an issue also the one whose
// issues_repo it is).
func CheckoutFor(main string, t Target) (string, error) {
	if t.Repo == "" || owns(main, t) > 0 {
		return main, nil
	}
	var theirs []string // the projects that take their issues from it
	for _, p := range Projects() {
		switch owns(p, t) {
		case 2:
			return p, nil
		case 1:
			theirs = append(theirs, p)
		}
	}
	switch len(theirs) {
	case 0:
		return "", fmt.Errorf("no checkout of %s under %s", t.Repo, ShortPath(ProjectsRoot()))
	case 1:
		return theirs[0], nil
	}
	return "", fmt.Errorf("several projects take their issues from %s: say which with -C", t.Repo)
}

// owns says how t's repository is main's: 2 its origin, 1 the issues_repo of an issue, 0 not at all.
func owns(main string, t Target) int {
	if slug, err := repoSlug(main); err == nil && strings.EqualFold(slug, t.Repo) {
		return 2
	}
	if t.Kind == "issue" {
		if cfg, _ := LoadConfig(main); cfg.IssuesRepo != "" && strings.EqualFold(cfg.IssuesRepo, t.Repo) {
			return 1
		}
	}
	return 0
}

// Resolve makes the worktree for t, if it has none yet, in the repository containing dir (for a GitHub URL of
// another repository: in that one's checkout, see CheckoutFor), and returns it. A path target is taken as it is: a
// main checkout or an existing worktree. A new branch starts from base when it is not "" (see freshBase), else from
// the default branch; an existing branch with base is refused before anything is made, since it would not start
// from base. step reports progress.
func Resolve(dir string, t Target, base string, step func(string)) (Worktree, error) {
	if base != "" && (t.Kind == "pr" || t.Kind == "path") {
		return Worktree{}, fmt.Errorf("--base: only for a new branch")
	}
	if t.Kind == "path" {
		main := ProjectRoot(t.Key)
		branch, _ := Run(t.Key, "git", "branch", "--show-current")
		return Worktree{t.Key, branch, main}, nil
	}
	main, err := CheckoutFor(ProjectRoot(dir), t)
	if err != nil {
		return Worktree{}, err
	}
	if !IsRepo(main) {
		return Worktree{}, fmt.Errorf("not in a git repository: %s (use -C)", dir)
	}
	def := defaultBranch(main)
	step("creating the worktree")
	var branch string
	switch t.Kind {
	case "new":
		branch, err = newBranch(main, def, base, t.Key)
	case "pr":
		branch, err = prBranch(main, t.Key)
	case "issue":
		branch, err = issueBranch(main, def, base, t.Key, t.Repo)
	default:
		if !branchExists(main, t.Key) { // a name no branch has yet: a new branch
			branch, err = newBranch(main, def, base, t.Key)
			break
		}
		if base != "" {
			return Worktree{}, baseExists(base, t.Key)
		}
		branch = t.Key
		_, err = Run(main, "wt", "-C", main, "switch", branch, "--no-cd", "--no-hooks", "-y")
	}
	if err != nil {
		return Worktree{}, err
	}
	path, err := worktreePath(main, branch)
	if err != nil {
		return Worktree{}, err
	}
	if path == "" {
		return Worktree{}, fmt.Errorf("no worktree found for %s", branch)
	}
	return Worktree{path, branch, main}, nil
}

// baseExists refuses base for a branch that already exists: it would open as it is, not start from base.
func baseExists(base, branch string) error {
	return fmt.Errorf("--base %s: branch %s already exists (open it without --base, or remove it first)", base, branch)
}

// branchExists reports whether main's repository has branch, locally or on origin.
func branchExists(main, branch string) bool {
	for _, ref := range []string{"refs/heads/" + branch, "refs/remotes/origin/" + branch} {
		if _, err := Run(main, "git", "rev-parse", "--verify", "-q", ref); err == nil {
			return true
		}
	}
	return false
}

// worktreePath finds the worktree that has branch checked out, or "". The main checkout counts.
func worktreePath(main, branch string) (string, error) {
	if cur, _ := Run(main, "git", "branch", "--show-current"); cur == branch {
		return main, nil
	}
	ws, err := Worktrees(main)
	if err != nil {
		return "", err
	}
	for _, w := range ws {
		if w.Branch == branch {
			return w.Path, nil
		}
	}
	return "", nil
}

// FindWorktree finds main's worktree for a branch name or a path (anywhere inside the worktree).
func FindWorktree(main, key string) (Worktree, error) {
	ws, err := Worktrees(main)
	if err != nil {
		return Worktree{}, err
	}
	abs, _ := expand(key)
	if fi, err := os.Stat(abs); err == nil && fi.IsDir() {
		if top, err := Run(abs, "git", "rev-parse", "--show-toplevel"); err == nil {
			abs = top
		}
		if abs == main {
			return Worktree{}, fmt.Errorf("%s is the main checkout, not a worktree", ShortPath(main))
		}
	}
	for _, w := range ws {
		if w.Branch == key || w.Path == abs {
			return w, nil
		}
	}
	return Worktree{}, fmt.Errorf("no worktree for %s in %s", key, ShortPath(main))
}

// newBranch branches off base (when not "", see freshBase) or else the default branch, or switches to the branch
// when it already exists, so asking twice lands in the same worktree (with base: refused, see baseExists).
func newBranch(main, def, base, branch string) (string, error) {
	if _, err := Run(main, "git", "rev-parse", "--verify", "-q", "refs/heads/"+branch); err == nil {
		if base != "" {
			return "", baseExists(base, branch)
		}
		_, err := Run(main, "wt", "-C", main, "switch", branch, "--no-cd", "--no-hooks", "-y")
		return branch, err
	}
	if base != "" {
		if err := freshBase(main, base); err != nil {
			return "", err
		}
		def = base
	} else if hasOrigin(main) { // best effort: offline, or without an origin, the branch starts from the local default branch
		_, _ = Run(main, "git", "fetch", "-q", "origin", def)
	}
	_, err := Run(main, "wt", "-C", main, "switch", "--create", branch, "--base", def, "--no-cd", "--no-hooks", "-y")
	return branch, err
}

// freshBase readies ref as the base of a new branch: a remote's branch (origin/main, upstream/release/1.2) is
// fetched first, and a failed fetch is an error, since the caller asked for a fresh base. Any other ref is taken as
// it is. Either way ref must name a commit.
func freshBase(main, ref string) error {
	if remote, rest, ok := strings.Cut(ref, "/"); ok && rest != "" && isRemote(main, remote) {
		if _, err := Run(main, "git", "fetch", "-q", remote, rest); err != nil {
			return fmt.Errorf("--base %s: %w", ref, err)
		}
	}
	if _, err := Run(main, "git", "rev-parse", "--verify", "-q", ref+"^{commit}"); err != nil {
		return fmt.Errorf("--base %s: no such ref", ref)
	}
	return nil
}

func prBranch(main, n string) (string, error) {
	var pr struct {
		HeadRefName       string
		IsCrossRepository bool
	}
	slug, err := repoSlug(main)
	if err != nil {
		return "", err
	}
	if err := gh(main, &pr, "pr", "view", n, "--repo", slug, "--json", "headRefName,isCrossRepository"); err != nil {
		return "", err
	}
	if pr.IsCrossRepository {
		return "", fmt.Errorf("PR %s comes from a fork", n)
	}
	_, err = Run(main, "wt", "-C", main, "switch", "pr:"+n, "--no-cd", "--no-hooks", "-y")
	return pr.HeadRefName, err
}

// issueBranch reuses an existing branch ending in -#<n> (with base: refused, see baseExists), else branches off base or the
// default branch (see newBranch). The issue is repo's (the one its URL named), else the project's issues_repo's, else
// the repository's own.
func issueBranch(main, def, base, n, repo string) (string, error) {
	out, _ := Run(main, "git", "branch", "--format=%(refname:short)")
	for _, b := range strings.Fields(out) {
		if strings.HasSuffix(b, "-#"+n) {
			if base != "" {
				return "", baseExists(base, b)
			}
			_, err := Run(main, "wt", "-C", main, "switch", b, "--no-cd", "--no-hooks", "-y")
			return b, err
		}
	}
	cfg, err := LoadConfig(main)
	if err != nil {
		return "", err
	}
	if repo == "" {
		repo = cfg.IssuesRepo
	}
	if repo == "" {
		var err error
		if repo, err = repoSlug(main); err != nil {
			return "", err
		}
	}
	var issue struct {
		Title  string
		Labels []struct{ Name string }
	}
	if err := gh(main, &issue, "issue", "view", n, "--repo", repo, "--json", "title,labels"); err != nil {
		return "", err
	}
	typ := "feature"
labels:
	for _, l := range issue.Labels {
		switch l.Name {
		case "bug":
			typ = "fix"
		case "techdebt", "tech":
			typ = "tech"
		case "housekeeping":
			typ = "housekeeping"
		default:
			continue
		}
		break labels
	}
	return newBranch(main, def, base, fmt.Sprintf("%s/%s-#%s", typ, slug(issue.Title, 30), n))
}

// Prepare readies a fresh linked worktree: copies the ignored files worktrunk is told to copy, and links the repo's
// .pal so its config is shared instead of a copy that goes stale. A sandboxed worktree (one with a record) is not
// fresh, as its first open made the record, and wt must not run in it: it gets no copy.
func Prepare(w Worktree) error {
	if w.Path == w.Main {
		return nil
	}
	r, err := RecordFor(w.Path)
	if err != nil {
		return err
	}
	if r == nil {
		if _, err := Run(w.Path, "wt", "-C", w.Path, "step", "copy-ignored", "--require-include"); err != nil {
			return err
		}
	}
	shared := filepath.Join(w.Main, ConfigDir)
	if _, err := os.Stat(shared); err == nil {
		if _, err := os.Lstat(filepath.Join(w.Path, ConfigDir)); err != nil {
			_ = os.Symlink(shared, filepath.Join(w.Path, ConfigDir))
		}
	}
	return nil
}

// BranchMode says what Remove does with the worktree's branch.
type BranchMode int

const (
	BranchIfMerged BranchMode = iota // delete it when worktrunk sees it merged, else keep it
	BranchDelete                     // delete it, merged or not (wt -D)
	BranchKeep                       // keep it, merged or not (wt --no-delete-branch)
)

// Remove removes the worktree with worktrunk, which refuses a dirty worktree unless force; mode says what happens to
// its branch.
func Remove(w Worktree, force bool, mode BranchMode) error {
	if w.Path == w.Main {
		return fmt.Errorf("%s is the main checkout", ShortPath(w.Path))
	}
	_, err := Run(w.Main, "wt", removeArgs(w, force, mode)...)
	return err
}

// RemoveWithGit removes the worktree with git in the main checkout, forced, without wt (which runs git in its
// submodules) and its hooks; mode says what happens to its branch: BranchIfMerged deletes it with git branch -d,
// which keeps an unmerged one. A branch whose name starts with - is refused before anything is removed, unless it is
// kept.
func RemoveWithGit(w Worktree, mode BranchMode) error {
	if w.Path == w.Main {
		return fmt.Errorf("%s is the main checkout", ShortPath(w.Path))
	}
	if mode != BranchKeep && strings.HasPrefix(w.Branch, "-") {
		return fmt.Errorf("branch %q of %s starts with -: not deleting it (worktree kept)", w.Branch, ShortPath(w.Path))
	}
	if _, err := Run(w.Main, "git", "worktree", "remove", "--force", w.Path); err != nil {
		return err
	}
	if w.Branch == "" {
		return nil
	}
	switch mode {
	case BranchDelete:
		_, err := Run(w.Main, "git", "branch", "-D", "--", w.Branch)
		return err
	case BranchIfMerged:
		_, _ = Run(w.Main, "git", "branch", "-d", "--", w.Branch) // refused when not merged: kept
	}
	return nil
}

// removeArgs are the wt arguments that remove w.
func removeArgs(w Worktree, force bool, mode BranchMode) []string {
	args := []string{"-C", w.Main, "remove", "--foreground", "-y"}
	if force {
		args = append(args, "-f")
	}
	switch mode {
	case BranchDelete:
		args = append(args, "-D")
	case BranchKeep:
		args = append(args, "--no-delete-branch")
	}
	return append(args, w.Path)
}
