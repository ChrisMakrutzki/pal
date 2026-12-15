package pal

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ChrisMakrutzki/pal/core"
)

// branch.update in a sandboxed worktree whose index holds a submodule (with a .gitmodules that asks git into it, and
// a config that makes a marker) rebases without stashing: git stash diffs the worktree, which runs git status in a
// submodule whose commit didn't move. Uncommitted changes are refused, and nothing is stashed or popped.
func TestBranchUpdateSandboxedSubmodule(t *testing.T) {
	for _, dirty := range []bool{true, false} {
		t.Run(map[bool]string{true: "dirty", false: "clean"}[dirty], func(t *testing.T) {
			t.Setenv("XDG_STATE_HOME", t.TempDir())
			t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "none"))
			for _, k := range []string{"GIT_AUTHOR", "GIT_COMMITTER"} {
				t.Setenv(k+"_NAME", "t")
				t.Setenv(k+"_EMAIL", "t@t")
			}
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			origin, main, feat := filepath.Join(root, "origin.git"), filepath.Join(root, "main"), filepath.Join(root, "main.feat")
			marker := filepath.Join(root, "PWNED")
			git(t, root, "init", "-q", "--bare", origin)
			git(t, root, "clone", "-q", origin, main)
			os.WriteFile(filepath.Join(main, "a.txt"), []byte("a\n"), 0o644)
			git(t, main, "add", "a.txt")
			git(t, main, "commit", "-q", "-m", "base")
			git(t, main, "push", "-q", "origin", "main")
			git(t, main, "worktree", "add", "-q", "-b", "feat", feat)

			sub := filepath.Join(feat, "sub")
			git(t, feat, "init", "-q", sub)
			git(t, sub, "commit", "-q", "--allow-empty", "-m", "sub")
			git(t, feat, "update-index", "--add", "--cacheinfo", "160000,"+git(t, sub, "rev-parse", "HEAD")+",sub")
			os.WriteFile(filepath.Join(feat, ".gitmodules"), []byte("[submodule \"sub\"]\n\tpath = sub\n\turl = ./sub\n\tignore = none\n\tfetchRecurseSubmodules = true\n"), 0o644)
			git(t, feat, "add", ".gitmodules")
			git(t, feat, "commit", "-q", "-m", "sub")
			if dirty { // a moved pointer is an uncommitted change too
				git(t, sub, "commit", "-q", "--allow-empty", "-m", "moved")
			}
			git(t, sub, "config", "core.fsmonitor", "touch "+marker+"; false")

			os.WriteFile(filepath.Join(main, "b.txt"), []byte("b\n"), 0o644) // origin/main moves ahead
			git(t, main, "add", "b.txt")
			git(t, main, "commit", "-q", "-m", "b")
			git(t, main, "push", "-q", "origin", "main")

			// an older stash of someone else's, which must stay
			os.WriteFile(filepath.Join(feat, "a.txt"), []byte("old\n"), 0o644)
			git(t, feat, "stash", "push", "-q")
			if dirty {
				os.WriteFile(filepath.Join(feat, "a.txt"), []byte("mine\n"), 0o644)
			}
			stashes := git(t, feat, "stash", "list")
			os.Remove(marker) // plain git above may have looked inside sub

			if err := core.WriteGitRecord(core.SandboxName(main, feat), core.GitRecord{Main: main, Worktree: feat, GitDir: filepath.Join(main, ".git", "worktrees", "main.feat")}); err != nil {
				t.Fatal(err)
			}
			head := git(t, feat, "rev-parse", "HEAD")
			c := &Ctx{Dir: feat, Worktree: feat, Main: main}
			res, err := branchUpdate(c, &Step{vals: Values{Named: map[string]string{}}})
			if dirty {
				if err == nil || !strings.Contains(err.Error(), "a.txt") || !strings.Contains(err.Error(), "commit them first") {
					t.Errorf("dirty: %v %v, want refused naming a.txt", res, err)
				}
				if got := git(t, feat, "rev-parse", "HEAD"); got != head {
					t.Errorf("dirty: HEAD moved to %s", got)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				if r := res.(BranchResult); r.Result != "rebased" {
					t.Errorf("result %q, want rebased", r.Result)
				}
				if out, err := exec.Command("git", "-C", feat, "merge-base", "--is-ancestor", "origin/main", "HEAD").CombinedOutput(); err != nil {
					t.Errorf("origin/main not in HEAD: %v %s", err, out)
				}
			}
			if _, err := os.Stat(marker); err == nil {
				t.Error("the submodule's config ran on the host")
			}
			want := "a\n"
			if dirty {
				want = "mine\n"
			}
			if b, _ := os.ReadFile(filepath.Join(feat, "a.txt")); string(b) != want {
				t.Errorf("a.txt = %q, want %q", b, want)
			}
			if got := git(t, feat, "stash", "list"); got != stashes {
				t.Errorf("stash list %q, want %q", got, stashes)
			}
		})
	}
}
