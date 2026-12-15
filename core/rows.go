package core

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Row is one entry of the picker. Kind is "new", "pr", "issue", "branch", "worktree" or "project"; Key is the PR or
// issue number, the branch name, or the path (worktree, project).
type Row struct {
	Kind, Key, Title, Detail string
}

// Target is the row as a target for Resolve.
func (r Row) Target() string {
	switch r.Kind {
	case "project", "worktree":
		return r.Key
	}
	return r.Kind + ":" + r.Key
}

func (r Row) Text() string {
	return strings.ToLower(r.Kind + " " + r.Key + " " + r.Title + " " + r.Detail)
}

// LoadRows lists what a space can be made for in main's repository: open PRs, your assigned issues that no PR branch
// covers, and remote branches (those of a PR too). Without a usable origin or GitHub CLI it lists the local branches
// instead, and the warning says why. The caller adds the "new branch" row.
func LoadRows(main string) (rows []Row, warn string, err error) {
	if !IsRepo(main) {
		return nil, "", fmt.Errorf("not in a git repository: %s", main)
	}
	def := defaultBranch(main)
	slug, err := repoSlug(main)
	if err != nil {
		return branchRows(main, "refs/heads", def, nil), "no GitHub origin: local branches only", nil
	}
	cfg, _ := LoadConfig(main) // a broken config shows when it matters: in pal run start
	issuesRepo := cfg.IssuesRepo
	if issuesRepo == "" {
		issuesRepo = slug
	}

	type pr struct {
		Number      int
		Title       string
		HeadRefName string
		Author      struct{ Login string }
	}
	var (
		prs    []pr
		issues []struct {
			Number int
			Title  string
		}
		prErr error
		wg    sync.WaitGroup
	)
	wg.Add(3)
	go func() {
		defer wg.Done()
		prErr = gh(main, &prs, "pr", "list", "--repo", slug, "--limit", "100", "--json", "number,title,headRefName,author")
	}()
	go func() { // issues are a bonus: no access to the issues repo just means none are listed
		defer wg.Done()
		_ = gh(main, &issues, "issue", "list", "--repo", issuesRepo, "--assignee", "@me", "--limit", "100", "--json", "number,title")
	}()
	go func() {
		defer wg.Done()
		_, _ = Run(main, "git", "fetch", "-q", "--prune", "origin") // offline just leaves the branches as they were
	}()
	wg.Wait()
	if prErr != nil {
		return branchRows(main, "refs/heads", def, nil), "GitHub unavailable (" + cut(prErr.Error(), 60) + "): local branches only", nil
	}

	heads := map[string]int{} // PR number by branch
	for _, p := range prs {
		heads[p.HeadRefName] = p.Number
		rows = append(rows, Row{"pr", fmt.Sprint(p.Number), p.Title, fmt.Sprintf("[%s] @%s", p.HeadRefName, p.Author.Login)})
	}
	for _, i := range issues {
		covered := false // a PR branch ending in -#<n> covers its issue
		for _, p := range prs {
			covered = covered || strings.HasSuffix(p.HeadRefName, fmt.Sprintf("-#%d", i.Number))
		}
		if !covered {
			rows = append(rows, Row{"issue", fmt.Sprint(i.Number), i.Title, ""})
		}
	}
	return append(rows, branchRows(main, "refs/remotes/origin", def, heads)...), "", nil
}

// branchRows lists the newest branches under ref, minus the default branch; a branch with a PR (in prs) says so, as
// it shows as that PR too.
func branchRows(main, ref, def string, prs map[string]int) []Row {
	out, _ := Run(main, "git", "for-each-ref", "--sort=-committerdate", "--count=40",
		"--format=%(refname:short)%09%(committerdate:relative)%09%(authorname)", ref)
	var rows []Row
	for _, line := range strings.Split(out, "\n") {
		f := strings.Split(line, "\t")
		if len(f) < 3 {
			continue
		}
		b := strings.TrimPrefix(f[0], "origin/")
		if b == "HEAD" || b == def || b == "origin" {
			continue
		}
		detail := f[1] + ", " + f[2]
		if n := prs[b]; n > 0 {
			detail = fmt.Sprintf("PR #%d · %s", n, detail)
		}
		rows = append(rows, Row{"branch", b, "", detail})
	}
	return rows
}

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// Worktree is a linked worktree of a repository as `git worktree list` reports it.
type Worktree struct {
	Path, Branch, Main string
}

// Worktrees lists main's linked worktrees, without the main checkout; a detached one has Branch "". It asks git in
// main, which runs nothing inside the worktrees. A sandboxed worktree (one with a record) that git doesn't list at
// its path had its git dir's back-pointer redirected from inside the sandbox: that is an error, not a list.
func Worktrees(main string) ([]Worktree, error) {
	out, err := Run(main, "git", "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil, err
	}
	var ws []Worktree
	var cur *Worktree
	first, bare := true, false
	flush := func() {
		if cur != nil && !first && !bare && cur.Path != main {
			ws = append(ws, *cur)
		}
		if cur != nil {
			first = false
		}
		cur, bare = nil, false
	}
	for _, f := range strings.Split(out, "\x00") {
		switch {
		case f == "":
			flush()
		case strings.HasPrefix(f, "worktree "):
			flush()
			cur = &Worktree{Path: strings.TrimPrefix(f, "worktree "), Main: main}
		case cur == nil:
		case strings.HasPrefix(f, "branch refs/heads/"):
			cur.Branch = strings.TrimPrefix(f, "branch refs/heads/")
		case f == "bare":
			bare = true
		}
	}
	flush()

	rs, err := gitRecords()
	if err != nil {
		return nil, err
	}
	for _, r := range rs {
		if !sameDir(r.Main, main) {
			continue
		}
		if _, err := os.Lstat(r.Worktree); err != nil { // gone: nothing runs in it
			continue
		}
		listed := false
		for _, w := range ws {
			listed = listed || sameDir(w.Path, r.Worktree)
		}
		if !listed {
			return nil, fmt.Errorf("sandboxed worktree %s is not listed by git at its path: its git dir's gitdir was changed from inside the sandbox", r.Worktree)
		}
	}
	return ws, nil
}

// WorktreeRows lists main's linked worktrees; open reports whether a space shows one.
func WorktreeRows(main string, open func(path string) bool) ([]Row, error) {
	ws, err := Worktrees(main)
	if err != nil {
		return nil, err
	}
	var rows []Row
	for _, w := range ws {
		detail := ShortPath(w.Path)
		if open != nil && open(w.Path) {
			detail += ", open"
		}
		rows = append(rows, Row{"worktree", w.Path, w.Branch, detail})
	}
	return rows, nil
}

// ProjectRows lists the git main checkouts under ~/projects (linked worktrees have a .git file, so they are skipped),
// with their branch and whether a space shows them.
func ProjectRows(open func(path string) bool) []Row {
	var rows []Row
	for _, path := range Projects() {
		state, _ := Run(path, "git", "branch", "--show-current")
		if open != nil && open(path) {
			state += ", open"
		}
		rows = append(rows, Row{"project", path, filepath.Base(path), state})
	}
	return rows
}

// Projects are the git main checkouts under ~/projects.
func Projects() []string {
	root := ProjectsRoot()
	entries, _ := os.ReadDir(root)
	var out []string
	for _, e := range entries {
		path := filepath.Join(root, e.Name())
		if fi, err := os.Stat(filepath.Join(path, ".git")); err == nil && fi.IsDir() {
			out = append(out, path)
		}
	}
	return out
}

func ShortPath(p string) string {
	if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(p, home) {
		return "~" + strings.TrimPrefix(p, home)
	}
	return p
}
