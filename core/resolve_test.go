package core

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestRemoveArgs(t *testing.T) {
	w := Worktree{Path: "/p/feat", Main: "/p/main"}
	for _, tc := range []struct {
		force bool
		mode  BranchMode
		flags []string
	}{
		{false, BranchIfMerged, nil},
		{false, BranchDelete, []string{"-D"}},
		{false, BranchKeep, []string{"--no-delete-branch"}},
		{true, BranchIfMerged, []string{"-f"}},
		{true, BranchDelete, []string{"-f", "-D"}},
		{true, BranchKeep, []string{"-f", "--no-delete-branch"}},
	} {
		want := append(append([]string{"-C", "/p/main", "remove", "--foreground", "-y"}, tc.flags...), "/p/feat")
		if got := removeArgs(w, tc.force, tc.mode); !reflect.DeepEqual(got, want) {
			t.Errorf("removeArgs(force %v, mode %d) = %q, want %q", tc.force, tc.mode, got, want)
		}
	}
}

// RemoveWithGit refuses a branch that starts with -, before it removes anything, and deletes others after --.
func TestRemoveWithGitBranch(t *testing.T) {
	r := newGitRepo(t)
	err := RemoveWithGit(Worktree{Path: r.w, Branch: "-x", Main: r.m}, BranchDelete)
	if err == nil || !strings.Contains(err.Error(), "-x") {
		t.Errorf("branch -x: %v, want refused", err)
	}
	if out := gitT(t, r.m, "worktree", "list"); !strings.Contains(out, r.w) {
		t.Errorf("branch -x: worktree gone:\n%s", out)
	}

	if err := RemoveWithGit(Worktree{Path: r.w, Branch: "feat", Main: r.m}, BranchDelete); err != nil {
		t.Fatal(err)
	}
	if out := gitT(t, r.m, "worktree", "list"); strings.Contains(out, r.w) {
		t.Errorf("worktree still listed:\n%s", out)
	}
	if out := gitT(t, r.m, "branch", "--list", "feat"); out != "" {
		t.Errorf("branch feat left: %q", out)
	}
}

// HeadBranch names only a branch HEAD points at in a regular file, without control characters.
func TestHeadBranch(t *testing.T) {
	dir := t.TempDir()
	head := filepath.Join(dir, "HEAD")
	for _, tc := range []struct{ data, want string }{
		{"ref: refs/heads/feat\n", "feat"},
		{"ref: refs/heads/feat \t\n", "feat"},
		{"0123456789abcdef0123456789abcdef01234567\n", ""},
		{"ref: refs/tags/v1\n", ""},
		{"ref: refs/heads/a\x1b[2Jb\n", ""},
		{"ref: refs/heads/a\nb\n", ""},
	} {
		if err := os.WriteFile(head, []byte(tc.data), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := HeadBranch(dir); got != tc.want {
			t.Errorf("HEAD %q: %q, want %q", tc.data, got, tc.want)
		}
	}
	os.Remove(head)
	if got := HeadBranch(dir); got != "" {
		t.Errorf("no HEAD: %q", got)
	}
	other := filepath.Join(dir, "other")
	os.WriteFile(other, []byte("ref: refs/heads/feat\n"), 0o644)
	os.Symlink(other, head)
	if got := HeadBranch(dir); got != "" {
		t.Errorf("symlinked HEAD: %q, want none", got)
	}
}

func TestParseTarget(t *testing.T) {
	home, _ := os.UserHomeDir()
	tests := []struct {
		in   string
		want Target
		bad  bool
	}{
		{"pr:123", Target{"pr", "123", ""}, false},
		{"pr:#123", Target{"pr", "123", ""}, false},
		{"issue:45", Target{"issue", "45", ""}, false},
		{"new:feature/x", Target{"new", "feature/x", ""}, false},
		{"branch:fix/y-#3", Target{"branch", "fix/y-#3", ""}, false},
		{"fix/y", Target{"branch", "fix/y", ""}, false},
		{"https://github.com/o/r/pull/77", Target{"pr", "77", "o/r"}, false},
		{"https://github.com/o/r/issues/8#issuecomment-1", Target{"issue", "8", "o/r"}, false},
		{"~", Target{"path", home, ""}, false},
		{"pr:abc", Target{}, true},
		{"new:", Target{}, true},
		{"", Target{}, true},
		{"/definitely/not/here", Target{}, true},
	}
	for _, tt := range tests {
		got, err := ParseTarget(tt.in)
		if (err != nil) != tt.bad || got != tt.want {
			t.Errorf("ParseTarget(%q) = %v, %v; want %v, bad=%v", tt.in, got, err, tt.want, tt.bad)
		}
	}
}

func TestSlug(t *testing.T) {
	if got := slug("Fix: the Login Bug!!", 30); got != "fix-the-login-bug" {
		t.Errorf("slug = %q", got)
	}
	if got := slug("a very long title that goes on and on", 10); got != "a-very-lon" {
		t.Errorf("slug cut = %q", got)
	}
}

func TestCheckoutFor(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	repo := func(name, origin, issuesRepo string) string {
		dir := filepath.Join(home, "projects", name)
		if err := os.MkdirAll(filepath.Join(dir, ConfigDir), 0o755); err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", origin}} {
			if _, err := Run(dir, "git", args...); err != nil {
				t.Fatal(err)
			}
		}
		if issuesRepo != "" {
			cfg := "issues_repo = \"" + issuesRepo + "\"\n"
			if err := os.WriteFile(filepath.Join(dir, ConfigDir, "config.toml"), []byte(cfg), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	app := repo("app", "git@github.com:acme/app.git", "acme/tracker")
	lib := repo("lib", "https://github.com/acme/lib", "")
	tests := []struct {
		from string
		t    Target
		want string // "" for an error
	}{
		{app, Target{Kind: "pr", Key: "1"}, app},                          // no URL: where it was asked
		{app, Target{Kind: "pr", Key: "1", Repo: "acme/app"}, app},        // its own
		{app, Target{Kind: "pr", Key: "1", Repo: "Acme/Lib"}, lib},        // another project's
		{lib, Target{Kind: "issue", Key: "2", Repo: "acme/tracker"}, app}, // the project that takes its issues there
		{lib, Target{Kind: "pr", Key: "2", Repo: "acme/tracker"}, ""},     // a PR is not an issue
		{home, Target{Kind: "pr", Key: "3", Repo: "acme/app"}, app},       // from outside any repository
		{app, Target{Kind: "pr", Key: "3", Repo: "acme/nowhere"}, ""},
	}
	for _, tt := range tests {
		got, err := CheckoutFor(tt.from, tt.t)
		if got != tt.want || (err == nil) != (tt.want != "") {
			t.Errorf("CheckoutFor(%s, %+v) = %q, %v; want %q", filepath.Base(tt.from), tt.t, got, err, tt.want)
		}
	}
}

func TestFreshBase(t *testing.T) {
	root := t.TempDir()
	git := func(dir string, args ...string) string {
		t.Helper()
		out, err := Run(dir, "git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	origin, main, other := filepath.Join(root, "origin.git"), filepath.Join(root, "main"), filepath.Join(root, "other")
	git(root, "init", "-q", "--bare", "-b", "main", origin)
	git(root, "clone", "-q", origin, other)
	git(other, "commit", "-q", "--allow-empty", "-m", "one")
	git(other, "push", "-q", "origin", "HEAD:main")
	git(root, "clone", "-q", origin, main)
	git(other, "commit", "-q", "--allow-empty", "-m", "two")
	git(other, "push", "-q", "origin", "HEAD:main")
	tip := git(other, "rev-parse", "HEAD")
	old := git(main, "rev-parse", "refs/remotes/origin/main")
	if old == tip {
		t.Fatal("setup: origin/main already at the tip")
	}

	for _, ref := range []string{"main", old} { // local refs: no fetch
		if err := freshBase(main, ref); err != nil {
			t.Errorf("freshBase(%s): %v", ref, err)
		}
		if got := git(main, "rev-parse", "refs/remotes/origin/main"); got != old {
			t.Errorf("freshBase(%s) fetched: origin/main = %s", ref, got)
		}
	}
	if err := freshBase(main, "origin/main"); err != nil {
		t.Fatalf("freshBase(origin/main): %v", err)
	}
	if got := git(main, "rev-parse", "refs/remotes/origin/main"); got != tip {
		t.Errorf("origin/main = %s, want %s", got, tip)
	}
	for _, ref := range []string{"origin/nope", "nope"} {
		if err := freshBase(main, ref); err == nil || !strings.Contains(err.Error(), ref) {
			t.Errorf("freshBase(%s) = %v, want an error naming it", ref, err)
		}
	}
}

func TestResolveBaseOnlyForNewBranch(t *testing.T) {
	dir := t.TempDir()
	for _, tg := range []Target{{Kind: "pr", Key: "1"}, {Kind: "path", Key: dir}} {
		_, err := Resolve(dir, tg, "origin/main", func(string) {})
		if err == nil || !strings.Contains(err.Error(), "only for a new branch") {
			t.Errorf("Resolve(%v, base) = %v", tg, err)
		}
	}
}

// An existing branch with --base is refused before anything is made: it would open as it is, not start from base.
func TestResolveBaseRefusesAnExistingBranch(t *testing.T) {
	main := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		out, err := Run(main, "git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	git("init", "-q", "-b", "main")
	git("commit", "-q", "--allow-empty", "-m", "one")
	git("branch", "feature/old-#7")
	for _, tg := range []Target{{Kind: "branch", Key: "feature/old-#7"}, {Kind: "new", Key: "feature/old-#7"}, {Kind: "issue", Key: "7"}} {
		_, err := Resolve(main, tg, "main", func(string) {})
		if err == nil || !strings.Contains(err.Error(), "already exists") {
			t.Errorf("Resolve(%v, base) = %v, want already exists", tg, err)
		}
	}
	if got := git("worktree", "list", "--porcelain"); strings.Count(got, "worktree ") != 1 {
		t.Errorf("a worktree was made:\n%s", got)
	}
}
