package core

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// gitRepo is a main checkout m with a linked worktree w on branch feat, whose git dir is g, and the marker file that
// a tampered git config would make: the paths of the fixtures below.
type gitRepo struct {
	m, w, g, marker string
}

func newGitRepo(t *testing.T) gitRepo {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := gitRepo{m: filepath.Join(root, "m"), w: filepath.Join(root, "m.feat"), marker: filepath.Join(root, "PWNED")}
	r.g = filepath.Join(r.m, ".git", "worktrees", "m.feat")
	for _, args := range [][]string{
		{"init", "-q", "-b", "main", r.m},
		{"-C", r.m, "commit", "-q", "--allow-empty", "-m", "base"},
		{"-C", r.m, "worktree", "add", "-q", "-b", "feat", r.w},
	} {
		gitT(t, root, args...)
	}
	return r
}

func gitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.email=t@t", "-c", "user.name=t", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// record writes the sandbox's record of the worktree, as sandbox.Ensure does.
func (r gitRepo) record(t *testing.T) {
	t.Helper()
	if err := WriteGitRecord(SandboxName(r.m, r.w), GitRecord{Main: r.m, Worktree: r.w, GitDir: r.g}); err != nil {
		t.Fatal(err)
	}
}

// evilCopy copies the main checkout's .git to dst, with a config whose core.fsmonitor makes the marker.
func (r gitRepo) evilCopy(t *testing.T, dst string) {
	t.Helper()
	if out, err := exec.Command("cp", "-R", filepath.Join(r.m, ".git"), dst).CombinedOutput(); err != nil {
		t.Fatalf("cp: %v\n%s", err, out)
	}
	gitT(t, r.m, "config", "--file", filepath.Join(dst, "config"), "core.fsmonitor", "touch "+r.marker+"; false")
}

// tamper changes the worktree's git files as code in its container could: kind is commondir (the git dir's commondir
// names a copy of .git in the worktree), gitdir (the worktree's .git file names a git dir in the worktree whose
// commondir names the copy), backptr (the git dir's gitdir names <w>/p/.git, a full copy of .git) or submodule (the
// index gets a gitlink sub, and <w>/sub is a repo whose config makes the marker).
func (r gitRepo) tamper(t *testing.T, kind string) {
	t.Helper()
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	switch kind {
	case "commondir":
		r.evilCopy(t, filepath.Join(r.w, "copy"))
		write(filepath.Join(r.g, "commondir"), filepath.Join(r.w, "copy")+"\n")
	case "gitdir":
		r.evilCopy(t, filepath.Join(r.w, "copy"))
		fake := filepath.Join(r.w, "fake")
		if out, err := exec.Command("cp", "-R", r.g, fake).CombinedOutput(); err != nil {
			t.Fatalf("cp: %v\n%s", err, out)
		}
		write(filepath.Join(fake, "commondir"), filepath.Join(r.w, "copy")+"\n")
		write(filepath.Join(r.w, ".git"), "gitdir: "+fake+"\n")
	case "backptr":
		if err := os.Mkdir(filepath.Join(r.w, "p"), 0o755); err != nil {
			t.Fatal(err)
		}
		r.evilCopy(t, filepath.Join(r.w, "p", ".git"))
		write(filepath.Join(r.g, "gitdir"), filepath.Join(r.w, "p", ".git")+"\n")
	case "submodule":
		sub := filepath.Join(r.w, "sub")
		gitT(t, r.w, "init", "-q", sub)
		gitT(t, sub, "commit", "-q", "--allow-empty", "-m", "sub")
		gitT(t, r.w, "update-index", "--add", "--cacheinfo", "160000,"+gitT(t, sub, "rev-parse", "HEAD")+",sub")
		gitT(t, sub, "config", "core.fsmonitor", "touch "+r.marker+"; false")
	default:
		t.Fatalf("no tampering %q", kind)
	}
}

// fired reports whether the marker was made, and removes it.
func (r gitRepo) fired() bool {
	_, err := os.Stat(r.marker)
	os.Remove(r.marker)
	return err == nil
}

// The tampered fixtures are real attacks: plain git in the worktree runs the container's config.
func TestTamperingFires(t *testing.T) {
	for _, kind := range []string{"commondir", "gitdir", "backptr", "submodule"} {
		t.Run(kind, func(t *testing.T) {
			r := newGitRepo(t)
			r.tamper(t, kind)
			dir := r.w
			if kind == "backptr" { // where a listing that follows the back-pointer runs git
				dir = filepath.Join(r.w, "p")
			}
			cmd := exec.Command("git", "status", "--porcelain")
			cmd.Dir = dir
			_ = cmd.Run()
			if !r.fired() {
				t.Fatal("plain git: no marker; the fixture is no attack")
			}
		})
	}
}

func TestRunPinnedInSandboxedWorktree(t *testing.T) {
	for _, kind := range []string{"commondir", "gitdir"} {
		t.Run(kind, func(t *testing.T) {
			r := newGitRepo(t)
			r.tamper(t, kind)
			if _, err := Run(r.w, "git", "status", "--porcelain"); err != nil || !r.fired() {
				t.Fatalf("without a record: %v, want the marker", err)
			}
			r.record(t)
			sub := filepath.Join(r.w, "dir")
			if err := os.Mkdir(sub, 0o755); err != nil {
				t.Fatal(err)
			}
			for _, dir := range []string{r.w, sub} {
				if _, err := Run(dir, "git", "status", "--porcelain"); err != nil {
					t.Errorf("status in %s: %v", dir, err)
				}
			}
			if w, m, ok := Locate(sub); w != r.w || m != r.m || !ok {
				t.Errorf("Locate = %s %s %v, want %s %s", w, m, ok, r.w, r.m)
			}
			if w, m, ok := Locate(r.w); w != r.w || m != r.m || !ok {
				t.Errorf("Locate = %s %s %v, want %s %s", w, m, ok, r.w, r.m)
			}
			if got := ProjectRoot(r.w); got != r.m {
				t.Errorf("ProjectRoot = %s, want %s", got, r.m)
			}
			if !IsRepo(r.w) {
				t.Error("IsRepo = false")
			}
			if got, err := Run(r.w, "git", "branch", "--show-current"); got != "feat" || err != nil {
				t.Errorf("branch = %q %v, want feat", got, err)
			}
			if r.fired() {
				t.Error("the container's config ran on the host")
			}
		})
	}
	// a submodule's git would run unpinned: git in the worktree is refused, naming the index
	t.Run("submodule", func(t *testing.T) {
		r := newGitRepo(t)
		r.tamper(t, "submodule")
		if _, err := Run(r.w, "git", "status", "--porcelain"); err != nil || !r.fired() {
			t.Fatalf("without a record: %v, want the marker", err)
		}
		r.record(t)
		index := filepath.Join(r.g, "index")
		for _, args := range [][]string{{"status", "--porcelain"}, {"diff"}, {"describe", "--dirty", "--always"}} {
			if _, err := Run(r.w, "git", args...); err == nil || !strings.Contains(err.Error(), index) {
				t.Errorf("git %v: %v, want refused naming %s", args, err, index)
			}
		}
		if _, _, ok := Locate(r.w); ok {
			t.Error("Locate ran git")
		}
		if r.fired() {
			t.Error("the submodule's config ran on the host")
		}
	})
}

// Pinned fetch and pull don't recurse into submodules: a submodule's fetchRecurseSubmodules in .gitmodules, which the
// container writes, would beat any config.
func TestCommandFetchNoSubmodules(t *testing.T) {
	r := newGitRepo(t)
	r.record(t)
	for _, verb := range []string{"fetch", "pull"} {
		cmd, done, err := Command(r.w, "git", verb, "-q", "origin")
		if err != nil {
			t.Fatal(err)
		}
		if want := []string{"git", "-c", "core.splitIndex=false", verb, "--no-recurse-submodules", "-q", "origin"}; strings.Join(cmd.Args, " ") != strings.Join(want, " ") {
			t.Errorf("args %q, want %q", cmd.Args, want)
		}
		done()
	}
	cmd, _, err := Command(r.m, "git", "fetch", "-q") // unpinned: as given
	if err != nil || strings.Join(cmd.Args, " ") != "git fetch -q" {
		t.Errorf("main: %q %v", cmd.Args, err)
	}
}

// Inherited GIT_DIR and friends don't take the pin's place.
func TestRunPinnedOverridesEnv(t *testing.T) {
	r := newGitRepo(t)
	r.tamper(t, "commondir")
	r.record(t)
	t.Setenv("GIT_COMMON_DIR", filepath.Join(r.w, "copy"))
	t.Setenv("GIT_DIR", r.g)
	if _, err := Run(r.w, "git", "status", "--porcelain"); err != nil || r.fired() {
		t.Errorf("status: %v, marker: want none", err)
	}
}

func TestRunRefusesWorktreeConfig(t *testing.T) {
	r := newGitRepo(t)
	other := filepath.Join(filepath.Dir(r.m), "m.other")
	gitT(t, r.m, "worktree", "add", "-q", "-b", "other", other)
	gitT(t, r.m, "config", "extensions.worktreeConfig", "true")
	if err := os.WriteFile(filepath.Join(r.g, "config.worktree"), []byte("[core]\n\tfsmonitor = touch "+r.marker+"; false\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(r.w, "git", "status", "--porcelain"); err != nil || !r.fired() {
		t.Fatalf("without a record: %v, want the marker", err)
	}
	r.record(t)
	if _, err := Run(r.w, "git", "status", "--porcelain"); err == nil || !strings.Contains(err.Error(), "extensions.worktreeConfig") {
		t.Errorf("recorded: %v, want an error naming extensions.worktreeConfig", err)
	}
	if r.fired() {
		t.Error("config.worktree ran on the host")
	}
	if got, err := Run(r.m, "git", "branch", "--show-current"); got != "main" || err != nil {
		t.Errorf("main checkout: %q %v", got, err)
	}
	if got, err := Run(other, "git", "branch", "--show-current"); got != "other" || err != nil {
		t.Errorf("unrecorded worktree: %q %v", got, err)
	}
	if err := CheckGitFiles(GitRecord{Main: r.m, Worktree: r.w, GitDir: r.g}); err == nil || !strings.Contains(err.Error(), "extensions.worktreeConfig") {
		t.Errorf("CheckGitFiles: %v", err)
	}
}

// fakeWt puts a wt on PATH that logs its arguments to the returned file.
func fakeWt(t *testing.T) string {
	t.Helper()
	bin := t.TempDir()
	log := filepath.Join(bin, "wt.log")
	script := "#!/bin/sh\necho \"$*\" >> '" + log + "'\n"
	if err := os.WriteFile(filepath.Join(bin, "wt"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return log
}

func TestRunRefusesWtInRecordedWorktree(t *testing.T) {
	r := newGitRepo(t)
	r.record(t)
	log := fakeWt(t)
	if _, err := Run(r.w, "wt", "-C", r.w, "list"); err == nil || !strings.Contains(err.Error(), "wt refused") {
		t.Errorf("wt in the worktree: %v, want refused", err)
	}
	if b, _ := os.ReadFile(log); len(b) != 0 {
		t.Errorf("wt ran: %s", b)
	}
	if _, err := Run(r.m, "wt", "list"); err != nil { // in the main checkout, as always
		t.Errorf("wt in main: %v", err)
	}
}

func TestRunUnreadableRecord(t *testing.T) {
	r := newGitRepo(t)
	path := GitRecordPath("pal-broken")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(r.w, "git", "status"); err == nil || !strings.Contains(err.Error(), path) {
		t.Errorf("Run: %v, want an error naming %s", err, path)
	}
	if _, err := Worktrees(r.m); err == nil || !strings.Contains(err.Error(), path) {
		t.Errorf("Worktrees: %v, want an error naming %s", err, path)
	}
}

func TestWorktreesGit(t *testing.T) {
	r := newGitRepo(t)
	detached := filepath.Join(filepath.Dir(r.m), "m.detached")
	gitT(t, r.m, "worktree", "add", "-q", "--detach", detached)
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Dir(git)+string(os.PathListSeparator)+"/bin")
	if _, err := exec.LookPath("wt"); err == nil {
		t.Skip("wt is next to git")
	}
	ws, err := Worktrees(r.m)
	if err != nil {
		t.Fatal(err)
	}
	want := []Worktree{{detached, "", r.m}, {r.w, "feat", r.m}} // as git sorts them: by path
	if len(ws) != 2 || ws[0] != want[0] || ws[1] != want[1] {
		t.Errorf("Worktrees = %+v, want %+v", ws, want)
	}

	r.tamper(t, "commondir")
	r.record(t)
	if ws, err := Worktrees(r.m); err != nil || len(ws) != 2 {
		t.Errorf("commondir: %+v %v", ws, err)
	}
	if r.fired() {
		t.Error("commondir: the container's config ran on the host")
	}
}

func TestWorktreesBackPointer(t *testing.T) {
	r := newGitRepo(t)
	r.tamper(t, "backptr")
	if ws, err := Worktrees(r.m); err != nil || len(ws) != 1 || ws[0].Path != filepath.Join(r.w, "p") {
		t.Errorf("without a record: %+v %v, want the copy listed", ws, err)
	}
	r.record(t)
	if _, err := Worktrees(r.m); err == nil || !strings.Contains(err.Error(), r.w) {
		t.Errorf("recorded: %v, want an error naming %s", err, r.w)
	}
	if r.fired() {
		t.Error("the container's config ran on the host")
	}
}

func TestPrepareSkipsCopyIgnoredWhenRecorded(t *testing.T) {
	r := newGitRepo(t)
	other := filepath.Join(filepath.Dir(r.m), "m.other")
	gitT(t, r.m, "worktree", "add", "-q", "-b", "other", other)
	r.record(t)
	log := fakeWt(t)
	for _, w := range []Worktree{{r.w, "feat", r.m}, {other, "other", r.m}} {
		if err := Prepare(w); err != nil {
			t.Errorf("Prepare(%s): %v", w.Path, err)
		}
	}
	b, _ := os.ReadFile(log)
	if got, want := strings.TrimSpace(string(b)), "-C "+other+" step copy-ignored --require-include"; got != want {
		t.Errorf("wt calls %q, want %q", got, want)
	}
}

func TestCheckGitFiles(t *testing.T) {
	for _, tc := range []struct{ kind, file string }{
		{"", ""},
		{"commondir", "commondir"},
		{"gitdir", ".git"},
		{"backptr", "gitdir"},
		{"submodule", "index"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			r := newGitRepo(t)
			rec := GitRecord{Main: r.m, Worktree: r.w, GitDir: r.g}
			if tc.kind == "" {
				if err := CheckGitFiles(rec); err != nil {
					t.Errorf("untampered: %v", err)
				}
				return
			}
			r.tamper(t, tc.kind)
			err := CheckGitFiles(rec)
			if err == nil || !strings.Contains(err.Error(), tc.file+" was changed from inside the sandbox") {
				t.Errorf("%v, want %s named", err, tc.file)
			}
		})
	}
}

// A record is 0600 whatever files an earlier run left behind.
func TestWriteGitRecordMode(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	path := GitRecordPath("pal-x-y")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{path, path + ".tmp"} {
		if err := os.WriteFile(f, []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := WriteGitRecord("pal-x-y", GitRecord{Main: "/m", Worktree: "/w", GitDir: "/m/.git/worktrees/w"}); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("record: %v %v, want 0600", fi, err)
	}
	if r, err := ReadGitRecord("pal-x-y"); err != nil || r == nil || r.Worktree != "/w" {
		t.Errorf("read back: %+v %v", r, err)
	}
}

// The container can swap the worktree's index at any time: git runs on the private copy that was checked, so a
// gitlink swapped in after the check is never read.
func TestCommandIndexSwappedAfterCheck(t *testing.T) {
	r := newGitRepo(t)
	index := filepath.Join(r.g, "index")
	clean, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	r.tamper(t, "submodule")
	evil, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(index, clean, 0o644); err != nil {
		t.Fatal(err)
	}
	r.record(t)
	rec := GitRecord{Main: r.m, Worktree: r.w, GitDir: r.g}
	for _, args := range [][]string{{"status", "--porcelain"}, {"diff"}} {
		cmd, done, err := Command(r.w, "git", args...)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(index, evil, 0o644); err != nil { // the swap, after the check
			t.Fatal(err)
		}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("git %v: %v\n%s", args, err, out)
		}
		if err := done(); err != nil {
			t.Errorf("done: %v", err)
		}
		if r.fired() {
			t.Errorf("git %v read the swapped index: the submodule's config ran on the host", args)
		}
		// control: pinned git on the git dir's own index runs it
		_ = pinned(rec, "", "git", args...).Run()
		if !r.fired() {
			t.Fatalf("git %v on the swapped index: no marker; the fixture is no attack", args)
		}
		if err := os.WriteFile(index, clean, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// A pinned command that changes the index (git add, merge, rebase) has its result written back; one that only reads
// it (status) leaves it as it was; and when the index changed while git ran, nothing is written and that's an error.
func TestCommandIndexWriteBack(t *testing.T) {
	r := newGitRepo(t)
	r.record(t)
	index := filepath.Join(r.g, "index")
	if err := os.WriteFile(filepath.Join(r.w, "f"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(index)
	if _, err := Run(r.w, "git", "status", "--porcelain"); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(index); !bytes.Equal(before, after) {
		t.Error("status rewrote the index")
	}
	if _, err := Run(r.w, "git", "add", "f"); err != nil {
		t.Fatal(err)
	}
	if got := gitT(t, r.w, "diff", "--cached", "--name-only"); got != "f" {
		t.Errorf("staged %q after git add, want f", got)
	}
	if _, err := os.Stat(index + ".lock"); !os.IsNotExist(err) {
		t.Errorf("index.lock left: %v", err)
	}

	cmd, done, err := Command(r.w, "git", "rm", "-q", "--cached", "f")
	if err != nil {
		t.Fatal(err)
	}
	gitT(t, r.w, "reset", "-q") // the container changes the index meanwhile
	changed, _ := os.ReadFile(index)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git rm: %v\n%s", err, out)
	}
	if err := done(); err == nil || !strings.Contains(err.Error(), index) {
		t.Errorf("done: %v, want an error naming %s", err, index)
	}
	if now, _ := os.ReadFile(index); !bytes.Equal(now, changed) {
		t.Error("the index was overwritten")
	}
}

// An index the container made a fifo or a symlink is refused, without blocking on it.
func TestCommandIndexNotAFile(t *testing.T) {
	r := newGitRepo(t)
	r.record(t)
	index := filepath.Join(r.g, "index")
	os.Remove(index)
	if err := syscall.Mkfifo(index, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(r.w, "git", "status"); err == nil || !strings.Contains(err.Error(), index) {
		t.Errorf("fifo: %v, want refused naming %s", err, index)
	}
	os.Remove(index)
	if err := os.Symlink(filepath.Join(r.m, ".git", "index"), index); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(r.w, "git", "status"); err == nil || !strings.Contains(err.Error(), index) {
		t.Errorf("symlink: %v, want refused naming %s", err, index)
	}
}

// A split index names a shared index in the git dir, which git reads anew and the container can swap: the copy is
// unsplit before it is checked, so a gitlink swapped into the shared index after the check is never read.
func TestCommandSplitIndexSwapped(t *testing.T) {
	r := newGitRepo(t)
	if err := os.WriteFile(filepath.Join(r.w, "a"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitT(t, r.w, "add", "a")
	gitT(t, r.w, "commit", "-q", "-m", "a")
	gitT(t, r.w, "update-index", "--split-index")
	shared, _ := filepath.Glob(filepath.Join(r.g, "sharedindex.*"))
	if len(shared) != 1 {
		t.Fatalf("shared indexes %q, want one", shared)
	}
	clean, err := os.ReadFile(shared[0])
	if err != nil {
		t.Fatal(err)
	}
	// the gitlink version of the shared index: a's entry and a gitlink sub, under the clean one's trailer
	sub := filepath.Join(r.w, "sub")
	gitT(t, r.w, "init", "-q", sub)
	gitT(t, sub, "commit", "-q", "--allow-empty", "-m", "sub")
	tmp := filepath.Join(t.TempDir(), "index")
	for _, args := range [][]string{
		{"read-tree", "HEAD"},
		{"update-index", "--add", "--cacheinfo", "160000," + gitT(t, sub, "rev-parse", "HEAD") + ",sub"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = r.w
		cmd.Env = append(os.Environ(), "GIT_INDEX_FILE="+tmp)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	b, err := os.ReadFile(tmp)
	if err != nil {
		t.Fatal(err)
	}
	evil := append(b[:len(b)-20:len(b)-20], clean[len(clean)-20:]...)
	gitT(t, sub, "config", "core.fsmonitor", "touch "+r.marker+"; false")
	swap := func(data []byte) {
		t.Helper()
		if err := os.WriteFile(shared[0], data, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// control: git on a copy of the split index reads the swapped shared index and runs the submodule's config
	rec := GitRecord{Main: r.m, Worktree: r.w, GitDir: r.g}
	splitCopy := filepath.Join(t.TempDir(), "index")
	split, _ := os.ReadFile(filepath.Join(r.g, "index"))
	os.WriteFile(splitCopy, split, 0o600)
	swap(evil)
	_ = pinned(rec, splitCopy, "git", "status", "--porcelain").Run()
	if !r.fired() {
		t.Fatal("split copy, swapped shared index: no marker; the fixture is no attack")
	}
	swap(clean)

	r.record(t)
	if got, err := Run(r.w, "git", "ls-files"); got != "a" || err != nil {
		t.Errorf("ls-files on the split index: %q %v, want a", got, err)
	}
	cmd, done, err := Command(r.w, "git", "status", "--porcelain")
	if err != nil {
		t.Fatal(err)
	}
	swap(evil) // after the check
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("status: %v\n%s", err, out)
	}
	if err := done(); err != nil {
		t.Errorf("done: %v", err)
	}
	if r.fired() {
		t.Error("git read the swapped shared index: the submodule's config ran on the host")
	}
	if now, _ := os.ReadFile(filepath.Join(r.g, "index")); !bytes.Equal(now, split) {
		t.Error("the index was rewritten by a read-only command")
	}
}
