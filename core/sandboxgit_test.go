package core

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// gitRepo is a main checkout m with a linked worktree w on branch feat, whose git dir is g, and the marker file that
// a tampered git config would make: the paths of the fixtures below.
type gitRepo struct {
	m, w, g, marker string
}

func newGitRepo(t testing.TB) gitRepo {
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

func gitT(t testing.TB, dir string, args ...string) string {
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
func (r gitRepo) record(t testing.TB) {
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
// commondir names the copy), backptr (the git dir's gitdir names <w>/p/.git, a full copy of .git) or submodule (a
// committed gitlink sub with a .gitmodules that asks git into it, and <w>/sub is a repo whose HEAD moved past the
// gitlink and whose config makes the marker).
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
		write(filepath.Join(r.w, ".gitmodules"), "[submodule \"sub\"]\n\tpath = sub\n\turl = ./sub\n\tignore = none\n\tfetchRecurseSubmodules = true\n")
		gitT(t, r.w, "add", ".gitmodules")
		gitT(t, r.w, "commit", "-q", "-m", "sub")
		gitT(t, sub, "commit", "-q", "--allow-empty", "-m", "moved") // the pointer moved
		gitT(t, sub, "config", "core.fsmonitor", "touch "+r.marker+"; false")
	default:
		t.Fatalf("no tampering %q", kind)
	}
}

// dirty commits a tracked file a.txt and changes it.
func (r gitRepo) dirty(t *testing.T) {
	t.Helper()
	write := func(data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(r.w, "a.txt"), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("a\n")
	gitT(t, r.w, "add", "a.txt")
	gitT(t, r.w, "commit", "-q", "-m", "a")
	write("b\n")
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
	// git that would look inside the submodule is run so it doesn't
	t.Run("submodule", func(t *testing.T) {
		r := newGitRepo(t)
		r.tamper(t, "submodule")
		if _, err := Run(r.w, "git", "status", "--porcelain"); err != nil || !r.fired() {
			t.Fatalf("without a record: %v, want the marker", err)
		}
		r.dirty(t)
		r.record(t)
		out, err := Run(r.w, "git", "status", "--porcelain")
		if err != nil || !strings.Contains(out, "M a.txt") || !strings.Contains(out, " M sub") {
			t.Errorf("status = %q %v, want a.txt and sub modified", out, err)
		}
		if r.fired() {
			t.Error("status: the submodule's config ran on the host")
		}
		gitT(t, r.w, "add", "sub") // the submodule's commit no longer moved: git would look inside it for changes
		gitT(t, r.w, "commit", "-q", "-m", "sub moved")
		if r.fired() {
			t.Fatal("git add or commit made the marker")
		}
		for _, args := range [][]string{
			{"status", "--porcelain"},
			{"diff", "HEAD"}, {"diff", "--name-only", "HEAD"}, {"diff", "--cached"},
			{"ls-files", "-co", "--exclude-standard"},
			{"log", "-1"}, {"show", "--format=", "--unified=0", "HEAD"}, {"rev-list", "--count", "HEAD"},
			{"cherry", "HEAD", "HEAD"}, {"merge-base", "HEAD", "HEAD"},
			{"rev-parse", "HEAD"}, {"branch", "--show-current"},
		} {
			if _, err := Run(r.w, "git", args...); err != nil {
				t.Errorf("git %v: %v", args, err)
			}
		}
		if w, _, ok := Locate(r.w); w != r.w || !ok {
			t.Errorf("Locate = %s %v", w, ok)
		}
		if r.fired() {
			t.Error("the submodule's config ran on the host")
		}
	})
}

// Pinned status and diff ignore what is inside submodules and fetch doesn't recurse into them: the command-line
// flags beat .gitmodules, which the container writes. Config that keeps git out of submodules comes through the
// environment, after what is there already.
func TestCommandSubmoduleArgs(t *testing.T) {
	r := newGitRepo(t)
	r.record(t)
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "user.name")
	t.Setenv("GIT_CONFIG_VALUE_0", "t")
	for _, tc := range []struct{ args, want []string }{
		{[]string{"status", "--porcelain"}, []string{"git", "status", "--ignore-submodules=dirty", "--porcelain"}},
		{[]string{"-c", "a=b", "diff", "HEAD"}, []string{"git", "-c", "a=b", "diff", "--ignore-submodules=dirty", "HEAD"}},
		{[]string{"fetch", "-q", "origin"}, []string{"git", "fetch", "--no-recurse-submodules", "-q", "origin"}},
		{[]string{"rev-parse", "HEAD"}, []string{"git", "rev-parse", "HEAD"}},
	} {
		cmd, err := Command(r.w, "git", tc.args...)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(cmd.Args, tc.want) {
			t.Errorf("args %q, want %q", cmd.Args, tc.want)
		}
		env := map[string]string{}
		for _, kv := range cmd.Env {
			k, v, _ := strings.Cut(kv, "=")
			env[k] = v // the last one counts
		}
		want := map[string]string{
			"GIT_CONFIG_COUNT": "7", "GIT_CONFIG_KEY_0": "user.name", "GIT_CONFIG_VALUE_0": "t",
			"GIT_CONFIG_KEY_1": "submodule.recurse", "GIT_CONFIG_VALUE_1": "false",
			"GIT_CONFIG_KEY_2": "diff.submodule", "GIT_CONFIG_VALUE_2": "short",
			"GIT_CONFIG_KEY_3": "status.submoduleSummary", "GIT_CONFIG_VALUE_3": "false",
			"GIT_CONFIG_KEY_4": "fetch.recurseSubmodules", "GIT_CONFIG_VALUE_4": "false",
			"GIT_CONFIG_KEY_5": "rebase.autoStash", "GIT_CONFIG_VALUE_5": "false",
			"GIT_CONFIG_KEY_6": "merge.autoStash", "GIT_CONFIG_VALUE_6": "false",
		}
		for k, v := range want {
			if env[k] != v {
				t.Errorf("git %v: %s=%q, want %q", tc.args, k, env[k], v)
			}
		}
	}
	cmd, err := Command(r.w, "gh", "pr", "view") // gh's git gets the config too
	if err != nil || !slices.Contains(cmd.Env, "GIT_CONFIG_KEY_1=submodule.recurse") {
		t.Errorf("gh: %v, env without the config", err)
	}
	for _, args := range [][]string{{"fetch", "-q"}, {"status", "--porcelain"}} { // unpinned: as given
		cmd, err := Command(r.m, "git", args...)
		if err != nil || !slices.Equal(cmd.Args, append([]string{"git"}, args...)) || cmd.Env != nil {
			t.Errorf("main: %q %v %v", cmd.Args, cmd.Env, err)
		}
	}
}

// Git that could run git in a submodule, or loosen what pal sets, is refused before it runs.
func TestCommandRefusesRecursing(t *testing.T) {
	r := newGitRepo(t)
	r.tamper(t, "submodule")
	gitT(t, r.w, "branch", "other")
	r.dirty(t)
	r.record(t)
	for _, args := range [][]string{
		{"pull"}, {"rebase", "--autostash", "main"}, {"merge", "--autostash", "main"},
		{"stash", "pop"}, {"stash", "apply"}, {"stash"}, {"stash", "push", "-q"}, {"stash", "-q"}, {"stash", "create"},
		{"describe", "--dirty"}, {"submodule", "status"}, {"checkout", "main"},
		{"ls-files", "--recurse-submodules"}, {"diff", "--submodule=diff"}, {"status", "--ignore-submodules=none"},
		{"status", "--no-ignore-submodules"}, {"status", "--ignore-sub=none"}, {"status", "--no-ignore-sub"},
		{"status", "--ignore-submodules=dirty", "--porcelain", "--no-ignore-submodules"},
		{"diff", "--sub=log"}, {"fetch", "--recurse=yes"}, {"fetch", "--recurse-submodules-default=yes"},
		{"rebase", "--auto", "main"},
		{"-C", "/tmp", "status"},
	} {
		_, err := Run(r.w, "git", args...)
		if name := args[0]; err == nil || !strings.Contains(err.Error(), "git "+name+" refused") {
			t.Errorf("git %v: %v, want refused naming %s", args, err, name)
		}
		if r.fired() {
			t.Errorf("git %v: the submodule's config ran on the host", args)
		}
	}
	for _, args := range [][]string{{"status", "--porcelain"}, {"diff", "--name-only", "--"}, {"status", "--ignored", "--porcelain"}} {
		if _, err := Run(r.w, "git", args...); err != nil {
			t.Errorf("git %v: %v", args, err)
		}
		if r.fired() {
			t.Errorf("git %v: the submodule's config ran on the host", args)
		}
	}
	gitT(t, r.w, "stash", "push", "-q")
	for _, args := range [][]string{{"stash", "list"}, {"stash", "show"}, {"stash", "pop", "-q"}} {
		if _, err := Run(r.w, "git", args...); err != nil {
			t.Errorf("git %v: %v", args, err)
		}
	}
	if r.fired() {
		t.Error("stash: the submodule's config ran on the host")
	}

	// control: git stash push diffs the worktree, which runs git status in a submodule whose commit didn't move
	gitT(t, r.w, "add", "sub")
	gitT(t, r.w, "commit", "-q", "-m", "moved")
	if r.fired() {
		t.Fatal("git add or commit made the marker")
	}
	cmd := exec.Command("git", "stash", "push", "-q")
	cmd.Dir = r.w
	_ = cmd.Run()
	if !r.fired() {
		t.Error("plain git stash push: no marker; refusing it guards nothing")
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
		{"submodule", ""}, // a submodule alone is no error
	} {
		t.Run(tc.kind, func(t *testing.T) {
			r := newGitRepo(t)
			rec := GitRecord{Main: r.m, Worktree: r.w, GitDir: r.g}
			if tc.kind != "" {
				r.tamper(t, tc.kind)
			}
			if tc.file == "" {
				if err := CheckGitFiles(rec); err != nil {
					t.Errorf("%v, want none", err)
				}
				return
			}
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

// Safety doesn't depend on the index: a submodule the container adds after the command was made is never looked into.
func TestCommandSubmoduleAddedLate(t *testing.T) {
	r := newGitRepo(t)
	r.record(t)
	var cmds []*exec.Cmd
	for _, args := range [][]string{{"status", "--porcelain"}, {"diff", "HEAD"}} {
		cmd, err := Command(r.w, "git", args...)
		if err != nil {
			t.Fatal(err)
		}
		cmds = append(cmds, cmd)
	}
	r.tamper(t, "submodule")
	r.dirty(t)
	for _, cmd := range cmds {
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("%v: %v\n%s", cmd.Args, err, out)
		}
		if r.fired() {
			t.Errorf("%v: the submodule's config ran on the host", cmd.Args)
		}
	}
	// control: the same git, unpinned, runs it
	cmd := exec.Command("git", "status", "--porcelain")
	cmd.Dir = r.w
	_ = cmd.Run()
	if !r.fired() {
		t.Fatal("plain git: no marker; the fixture is no attack")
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

// Run in a worktree, recorded (pinned) or not: what pinning costs per git call.
func benchmarkRun(b *testing.B, recorded bool) {
	r := newGitRepo(b)
	if recorded {
		r.record(b)
	}
	for b.Loop() {
		if _, err := Run(r.w, "git", "rev-parse", "HEAD"); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRunPinned(b *testing.B)   { benchmarkRun(b, true) }
func BenchmarkRunUnpinned(b *testing.B) { benchmarkRun(b, false) }
