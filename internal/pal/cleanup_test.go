package pal

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ChrisMakrutzki/pal/core"
	"github.com/ChrisMakrutzki/pal/host"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.email=t@t", "-c", "user.name=t", "-c", "init.defaultBranch=main"}, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestClassify(t *testing.T) {
	root := t.TempDir()
	origin, main := filepath.Join(root, "origin.git"), filepath.Join(root, "main")
	git(t, root, "init", "-q", "--bare", origin)
	git(t, root, "clone", "-q", origin, main)
	git(t, main, "commit", "-q", "--allow-empty", "-m", "base")
	git(t, main, "push", "-q", "origin", "main")
	wt := func(branch string) core.Worktree {
		p := filepath.Join(root, branch)
		git(t, main, "worktree", "add", "-q", "-b", branch, p)
		return core.Worktree{Path: p, Branch: branch, Main: main}
	}
	merged, dirty, squashed, open, current := wt("merged"), wt("dirty"), wt("squashed"), wt("open"), wt("current")
	os.WriteFile(filepath.Join(dirty.Path, "x"), []byte("x"), 0o644)
	git(t, squashed.Path, "commit", "-q", "--allow-empty", "-m", "squashed work")
	git(t, open.Path, "commit", "-q", "--allow-empty", "-m", "open work")
	git(t, main, "fetch", "-q", "origin")
	prs := map[string]pr{
		"squashed": {Number: 7, State: "MERGED", HeadRefOid: git(t, squashed.Path, "rev-parse", "HEAD")},
		"open":     {Number: 8, State: "OPEN"},
	}
	c := NewCtx(host.None{}, current.Path)
	for _, tc := range []struct {
		w      core.Worktree
		safe   bool
		reason string
	}{
		{merged, true, "merged into main"},
		{dirty, false, "uncommitted"},
		{squashed, true, "PR #7 merged"},
		{open, false, "PR #8 open"},
		{current, true, "merged into main"}, // the one it runs in goes too
	} {
		safe, reason, _ := classify(c, tc.w, "main", prs, map[string]bool{})
		if safe != tc.safe || !strings.Contains(reason, tc.reason) {
			t.Errorf("%s: safe %v %q, want %v %q", tc.w.Branch, safe, reason, tc.safe, tc.reason)
		}
	}
	if safe, reason, _ := classify(c, merged, "main", prs, map[string]bool{merged.Path: true}); safe || !strings.Contains(reason, "agent") {
		t.Errorf("busy agent: %v %q", safe, reason)
	}
}

func TestPlaceLabel(t *testing.T) {
	for _, tc := range []struct {
		p    host.Place
		want string
	}{
		{host.Place{Space: "webapp", Tab: "run: Staging"}, "webapp / run: Staging"},
		{host.Place{Space: "myapp", Tab: "Window a459af8f", TabUnnamed: true, Name: "claude"}, "myapp / claude"},
		{host.Place{Space: "x", Tab: "1", Name: "logs"}, "x / 1 · logs"},
		{host.Place{Space: "web", Tab: "Window 1a2b", TabUnnamed: true, Name: "shell", Agent: "claude"}, "web / claude"},
	} {
		if got := placeLabel(tc.p); got != tc.want {
			t.Errorf("placeLabel(%+v) = %q, want %q", tc.p, got, tc.want)
		}
	}
}
