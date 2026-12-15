package core

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Worktrees asks git for the linked worktrees: the main checkout is left out, a detached one has no branch.
func TestWorktreesGit(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m, w, detached := filepath.Join(root, "m"), filepath.Join(root, "m.feat"), filepath.Join(root, "m.detached")
	for _, args := range [][]string{
		{"init", "-q", "-b", "main", m},
		{"-C", m, "commit", "-q", "--allow-empty", "-m", "base"},
		{"-C", m, "worktree", "add", "-q", "-b", "feat", w},
		{"-C", m, "worktree", "add", "-q", "--detach", detached},
	} {
		cmd := exec.Command("git", append([]string{"-c", "user.email=t@t", "-c", "user.name=t", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Dir(git)+string(os.PathListSeparator)+"/bin")
	if _, err := exec.LookPath("wt"); err == nil {
		t.Skip("wt is next to git")
	}
	ws, err := Worktrees(m)
	if err != nil {
		t.Fatal(err)
	}
	want := []Worktree{{detached, "", m}, {w, "feat", m}} // as git sorts them: by path
	if len(ws) != 2 || ws[0] != want[0] || ws[1] != want[1] {
		t.Errorf("Worktrees = %+v, want %+v", ws, want)
	}
}
