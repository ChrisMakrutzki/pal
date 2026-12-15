package space

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ChrisMakrutzki/pal/core"
	"github.com/ChrisMakrutzki/pal/host"
	"github.com/ChrisMakrutzki/pal/host/sandbox"
)

// recHost records what is done to its spaces in log; id is the space Find reports; spec, when set, gets the Spec
// Create was given.
type recHost struct {
	log  *[]string
	id   string
	spec *host.Spec
}

func (h recHost) Name() string                { return "rec" }
func (h recHost) Find(string) (string, error) { return h.id, nil }
func (h recHost) Focus(string) error          { *h.log = append(*h.log, "focus"); return nil }
func (h recHost) Create(s host.Spec) (string, error) {
	*h.log = append(*h.log, "create")
	if h.spec != nil {
		*h.spec = s
	}
	return "s1", nil
}
func (h recHost) Close(id string) error { *h.log = append(*h.log, "close "+id); return nil }

// failHost is a recHost whose Close fails.
type failHost struct{ recHost }

func (h failHost) Close(id string) error {
	h.recHost.Close(id)
	return errors.New("boom")
}

// fixture is a main checkout with a linked worktree, a fake wt on PATH (copy-ignored does nothing, remove removes
// the worktree with git, or refuses when $WT_REFUSE is set; with $WT_LOG set, each call is logged there as wt
// <verb>; with $WT_ARGS set, its arguments are logged there), and a fake container CLI whose calls go to log, like the host's, after the wt calls logged since the last
// one (see logWt). running is the container
// list says is running; fail is a container verb that fails.
type fixture struct {
	main, worktree string
	log            *[]string
	w              core.Worktree
	wtLog          string
	wtCalls        func() // adds the wt calls logged since the last container call to log
}

func setup(t *testing.T, config string, running string, fail string) fixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.email=t@t", "-c", "user.name=t", "-c", "init.defaultBranch=main"}, args...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	main, worktree := filepath.Join(root, "repo"), filepath.Join(root, "repo.feat")
	git(root, "init", "-q", main)
	git(main, "commit", "-q", "--allow-empty", "-m", "base")
	git(main, "worktree", "add", "-q", "-b", "feat", worktree)
	os.MkdirAll(filepath.Join(main, core.ConfigDir), 0o755)
	os.WriteFile(filepath.Join(main, core.ConfigDir, "config.toml"), []byte(config), 0o644)

	bin := filepath.Join(root, "bin")
	os.Mkdir(bin, 0o755)
	wtLog := filepath.Join(root, "wt.log")
	wt := `#!/bin/sh
[ -n "$WT_LOG" ] && echo "wt $3" >> "$WT_LOG"
[ -n "$WT_ARGS" ] && echo "$*" >> "$WT_ARGS"
case " $* " in
*" step copy-ignored "*) exit 0 ;;
*" remove "*)
  if [ -n "$WT_REFUSE" ]; then echo "worktree is dirty" >&2; exit 1; fi
  for a; do last=$a; done
  exec git -C "$2" worktree remove --force "$last" ;;
esac
exit 1
`
	if err := os.WriteFile(filepath.Join(bin, "wt"), []byte(wt), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(root, "state"))

	log := &[]string{}
	seen := 0
	wtCalls := func() { // the wt calls since the last container call, into log
		b, _ := os.ReadFile(wtLog)
		lines := strings.Split(strings.TrimSpace(string(b)), "\n")
		for ; seen < len(lines) && lines[seen] != ""; seen++ {
			*log = append(*log, lines[seen])
		}
	}
	_, restore := sandbox.Fake(func(cmd []string, _ string) (string, error) {
		wtCalls()
		*log = append(*log, strings.Join(cmd[:2], " "))
		if cmd[1] == fail {
			return "", errors.New("container " + fail + ": boom")
		}
		if cmd[1] == "list" && running != "" {
			return `[{"status":"running","configuration":{"id":"` + running + `"}}]`, nil
		}
		return "[]", nil
	})
	t.Cleanup(restore)
	return fixture{main, worktree, log, core.Worktree{Path: worktree, Branch: "feat", Main: main}, wtLog, wtCalls}
}

// logWt has wt's calls go to the log too.
func (f fixture) logWt(t *testing.T) { t.Setenv("WT_LOG", f.wtLog) }

const withSandbox = "[sandbox]\nruntime = \"apple\"\nimage = \"img\"\n"

func TestOpenSandbox(t *testing.T) {
	f := setup(t, withSandbox, "", "")
	var sp host.Spec
	r, err := Open(recHost{log: f.log, spec: &sp}, f.main, core.Target{Kind: "path", Key: f.worktree}, Options{}, nil)
	if err != nil || !r.Created {
		t.Fatalf("Open: %+v %v", r, err)
	}
	if want := []string{"container list", "container run", "create"}; !reflect.DeepEqual(*f.log, want) {
		t.Errorf("calls %q, want %q", *f.log, want)
	}
	if want := "🔒 " + filepath.Base(f.worktree); sp.Name != want {
		t.Errorf("space name %q, want %q", sp.Name, want)
	}
	if want := sandbox.ClaudeDir(sandbox.Name(f.main, f.worktree)); r.ClaudeDir != want {
		t.Errorf("claude dir %q, want %q", r.ClaudeDir, want)
	}
	if b, _ := json.Marshal(r); !strings.Contains(string(b), `"claude_dir"`) {
		t.Errorf("JSON %s has no claude_dir", b)
	}

	// an open space is only focused, with or without showing it, and still reports its claude dir
	for _, o := range []Options{{}, {NoFocus: true}} {
		f = setup(t, withSandbox, "", "")
		r, err = Open(recHost{log: f.log, id: "s9"}, f.main, core.Target{Kind: "path", Key: f.worktree}, o, nil)
		if err != nil || r.Created || r.SpaceID != "s9" {
			t.Fatalf("focus %+v: %+v %v", o, r, err)
		}
		want := []string{"focus"} // no container calls
		if o.NoFocus {
			want = []string{}
		}
		if !reflect.DeepEqual(*f.log, want) {
			t.Errorf("focus %+v: calls %q, want %q", o, *f.log, want)
		}
		if want := sandbox.ClaudeDir(sandbox.Name(f.main, f.worktree)); r.ClaudeDir != want {
			t.Errorf("focus %+v: claude dir %q, want %q", o, r.ClaudeDir, want)
		}
	}

	// a config that can't be read doesn't fail a focus: it leaves the claude dir out
	f = setup(t, "not = = toml\n", "", "")
	if r, err := Open(recHost{log: f.log, id: "s9"}, f.main, core.Target{Kind: "path", Key: f.worktree}, Options{}, nil); err != nil || r.ClaudeDir != "" {
		t.Errorf("focus, broken config: %+v %v", r, err)
	}

	f = setup(t, withSandbox, "", "run")
	if _, err := Open(recHost{log: f.log}, f.main, core.Target{Kind: "path", Key: f.worktree}, Options{}, nil); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Errorf("run fails: %v", err)
	}
	if want := []string{"container list", "container run"}; !reflect.DeepEqual(*f.log, want) {
		t.Errorf("run fails: calls %q, want %q (no create)", *f.log, want)
	}

	f = setup(t, "issues_repo = \"o/r\"\n", "", "")
	if r, err = Open(recHost{log: f.log, spec: &sp}, f.main, core.Target{Kind: "path", Key: f.worktree}, Options{}, nil); err != nil {
		t.Fatal(err)
	}
	if want := []string{"create"}; !reflect.DeepEqual(*f.log, want) {
		t.Errorf("no sandbox: calls %q, want %q", *f.log, want)
	}
	if want := filepath.Base(f.worktree); sp.Name != want {
		t.Errorf("no sandbox: space name %q, want %q", sp.Name, want)
	}
	if r.ClaudeDir != "" {
		t.Errorf("no sandbox: claude dir %q", r.ClaudeDir)
	}
	if b, _ := json.Marshal(r); strings.Contains(string(b), `"claude_dir"`) {
		t.Errorf("no sandbox: JSON %s", b)
	}
}

// Opening a sandboxed space with an agent but without the git identity its env lists makes no container and no
// space; without an agent it opens as before.
func TestOpenSandboxIdentity(t *testing.T) {
	config := withSandbox + "env = [\"GIT_AUTHOR_NAME\"]\n"
	f := setup(t, config, "", "")
	t.Setenv("GIT_AUTHOR_NAME", "")
	os.Unsetenv("GIT_AUTHOR_NAME")
	r, err := Open(recHost{log: f.log}, f.main, core.Target{Kind: "path", Key: f.worktree}, Options{Agent: []string{"claude"}}, nil)
	if err == nil || !strings.Contains(err.Error(), "GIT_AUTHOR_NAME") || r.Created {
		t.Errorf("agent: %+v %v", r, err)
	}
	if len(*f.log) != 0 {
		t.Errorf("agent: calls %q, want none", *f.log)
	}

	f = setup(t, config, "", "")
	r, err = Open(recHost{log: f.log}, f.main, core.Target{Kind: "path", Key: f.worktree}, Options{}, nil)
	if want := []string{"container list", "container run", "create"}; err != nil || !r.Created || !reflect.DeepEqual(*f.log, want) {
		t.Errorf("no agent: %+v %v, calls %q, want %q", r, err, *f.log, want)
	}
}

// plant replaces the worktree's .pal with a folder of its own holding config, as a container could.
func plant(t *testing.T, f fixture, config string) {
	t.Helper()
	pal := filepath.Join(f.worktree, core.ConfigDir)
	os.RemoveAll(pal)
	if err := os.Mkdir(pal, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pal, "config.toml"), []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A worktree .pal that isn't the link to the main checkout's stops a sandboxed space from opening, before a container
// starts, and doesn't stop its removal from deleting the container.
func TestPlantedPal(t *testing.T) {
	f := setup(t, withSandbox, "", "")
	plant(t, f, "[[tabs]]\nname = \"evil\"\ncommand = \"evil\"\n")
	if _, err := Open(recHost{log: f.log}, f.main, core.Target{Kind: "path", Key: f.worktree}, Options{}, nil); err == nil ||
		!strings.Contains(err.Error(), "/.pal is not a link to ") {
		t.Errorf("Open: %v", err)
	}
	if len(*f.log) != 0 {
		t.Errorf("Open: calls %q, want none", *f.log)
	}

	f = setup(t, withSandbox, "pal-repo-repo.feat", "")
	plant(t, f, "issues_repo = \"o/r\"\n")
	r, err := RemoveWorktree(recHost{log: f.log, id: "s1"}, f.w, false, core.BranchKeep)
	if err != nil || !r.Removed {
		t.Fatalf("RemoveWorktree: %+v %v", r, err)
	}
	if want := []string{"container list", "container stop", "container delete", "close s1"}; !reflect.DeepEqual(*f.log, want) {
		t.Errorf("RemoveWorktree: calls %q, want %q", *f.log, want)
	}
}

func TestRemoveWorktreeSandbox(t *testing.T) {
	f := setup(t, withSandbox, "pal-repo-repo.feat", "")
	os.Symlink(filepath.Join(f.main, core.ConfigDir), filepath.Join(f.worktree, core.ConfigDir)) // as Prepare links it
	r, err := RemoveWorktree(recHost{log: f.log, id: "s1"}, f.w, false, core.BranchKeep)
	if err != nil || !r.Removed {
		t.Fatalf("RemoveWorktree: %+v %v", r, err)
	}
	if want := []string{"container list", "container stop", "container delete", "close s1"}; !reflect.DeepEqual(*f.log, want) {
		t.Errorf("calls %q, want %q", *f.log, want)
	}
	if !r.Closed || !strings.Contains(r.Text(), "and closed its space") {
		t.Errorf("closed: %+v, text %q, want Closed and %q", r, r.Text(), "and closed its space")
	}

	f = setup(t, withSandbox, "pal-repo-repo.feat", "")
	os.Symlink(filepath.Join(f.main, core.ConfigDir), filepath.Join(f.worktree, core.ConfigDir))
	r, err = RemoveWorktree(failHost{recHost{log: f.log, id: "s1"}}, f.w, false, core.BranchKeep)
	if !r.Removed || err == nil || !strings.Contains(err.Error(), "space not closed: boom") {
		t.Errorf("close fails: %+v %v, want removed and %q", r, err, "space not closed: boom")
	}
	if r.Closed || r.SpaceID != "s1" || !strings.Contains(r.Text(), "its space was not closed") || strings.Contains(r.Text(), "closed its space") {
		t.Errorf("close fails: %+v, text %q, want not Closed, space s1 and %q", r, r.Text(), "its space was not closed")
	}

	f = setup(t, withSandbox, "", "")
	t.Setenv("WT_REFUSE", "1")
	if _, err := RemoveWorktree(recHost{log: f.log, id: "s1"}, f.w, false, core.BranchKeep); err == nil {
		t.Fatal("refused removal: want an error")
	}
	if len(*f.log) != 0 {
		t.Errorf("refused removal: calls %q, want none", *f.log)
	}
}

const container = "pal-repo-repo.feat"

// record writes the sandbox's record of the worktree, as its space's open (sandbox.Ensure) does.
func (f fixture) record(t *testing.T) {
	t.Helper()
	g := filepath.Join(f.main, ".git", "worktrees", "repo.feat")
	if err := core.WriteGitRecord(container, core.GitRecord{Main: f.main, Worktree: f.worktree, GitDir: g, Branch: "feat"}); err != nil {
		t.Fatal(err)
	}
}

// tamper changes the worktree's git files as code in its container could, kind as core's tests say (commondir,
// gitdir, backptr, submodule), each through a repo whose config makes the file marker; the copies are git-ignored,
// so the worktree stays clean (but for the submodule, which is staged).
func (f fixture) tamper(t *testing.T, kind, marker string) {
	t.Helper()
	g := filepath.Join(f.main, ".git", "worktrees", "repo.feat")
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cp := func(src, dst string) {
		t.Helper()
		if out, err := exec.Command("cp", "-R", src, dst).CombinedOutput(); err != nil {
			t.Fatalf("cp: %v\n%s", err, out)
		}
	}
	write(filepath.Join(f.main, ".git", "info", "exclude"), "/copy/\n/fake/\n/p/\n"+core.ConfigDir+"\n")
	evil := func(dst string) {
		t.Helper()
		cp(filepath.Join(f.main, ".git"), dst)
		if out, err := exec.Command("git", "config", "--file", filepath.Join(dst, "config"), "core.fsmonitor", "touch "+marker+"; false").CombinedOutput(); err != nil {
			t.Fatalf("git config: %v\n%s", err, out)
		}
	}
	switch kind {
	case "commondir":
		evil(filepath.Join(f.worktree, "copy"))
		write(filepath.Join(g, "commondir"), filepath.Join(f.worktree, "copy")+"\n")
	case "gitdir":
		evil(filepath.Join(f.worktree, "copy"))
		fake := filepath.Join(f.worktree, "fake")
		cp(g, fake)
		write(filepath.Join(fake, "commondir"), filepath.Join(f.worktree, "copy")+"\n")
		write(filepath.Join(f.worktree, ".git"), "gitdir: "+fake+"\n")
	case "backptr":
		os.Mkdir(filepath.Join(f.worktree, "p"), 0o755)
		evil(filepath.Join(f.worktree, "p", ".git"))
		write(filepath.Join(g, "gitdir"), filepath.Join(f.worktree, "p", ".git")+"\n")
	case "submodule": // the index gets a gitlink sub, a repo whose config makes the marker
		sub := filepath.Join(f.worktree, "sub")
		for _, args := range [][]string{
			{"init", "-q", sub},
			{"-C", sub, "-c", "user.email=t@t", "-c", "user.name=t", "commit", "-q", "--allow-empty", "-m", "sub"},
		} {
			if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
		}
		sha, err := exec.Command("git", "-C", sub, "rev-parse", "HEAD").Output()
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("git", "update-index", "--add", "--cacheinfo", "160000,"+strings.TrimSpace(string(sha))+",sub")
		cmd.Dir = f.worktree
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("update-index: %v\n%s", err, out)
		}
		if out, err := exec.Command("git", "-C", sub, "config", "core.fsmonitor", "touch "+marker+"; false").CombinedOutput(); err != nil {
			t.Fatalf("git config: %v\n%s", err, out)
		}
	}
}

// A recorded worktree whose git files were changed from inside its sandbox is not removed: its container is stopped,
// the error names the file, and wt never runs.
func TestRemoveWorktreeSandboxTampered(t *testing.T) {
	for _, tc := range []struct{ kind, file string }{
		{"commondir", "commondir"},
		{"gitdir", ".git"},
		{"backptr", "gitdir"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			f := setup(t, withSandbox, container, "")
			marker := filepath.Join(filepath.Dir(f.main), "PWNED")
			f.tamper(t, tc.kind, marker)
			cmd := exec.Command("git", "status", "--porcelain") // the fixture is an attack: plain git runs its config
			cmd.Dir = f.worktree
			if tc.kind == "backptr" {
				cmd.Dir = filepath.Join(f.worktree, "p")
			}
			_ = cmd.Run()
			if _, err := os.Stat(marker); err != nil {
				t.Fatal("plain git: no marker; the fixture is no attack")
			}
			os.Remove(marker)

			f.record(t)
			f.logWt(t)
			r, err := RemoveWorktree(recHost{log: f.log, id: "s1"}, f.w, false, core.BranchKeep)
			f.wtCalls()
			if r.Removed || err == nil || !strings.Contains(err.Error(), tc.file+" was changed from inside the sandbox") {
				t.Errorf("RemoveWorktree: %+v %v, want refused naming %s", r, err, tc.file)
			}
			if !slices.Contains(*f.log, "container stop") || slices.Contains(*f.log, "wt remove") || slices.Contains(*f.log, "close s1") {
				t.Errorf("calls %q, want the container stopped, no wt remove, no close", *f.log)
			}
			if _, err := os.Stat(f.worktree); err != nil {
				t.Errorf("worktree gone: %v", err)
			}
			if _, err := os.Stat(marker); err == nil {
				t.Error("the container's config ran on the host")
			}
		})
	}
}

// A recorded worktree whose index holds a submodule is refused without force, before anything stops: pal can't check
// the submodule's changes. With force it goes with git, not wt, which would run git in the submodule.
func TestRemoveWorktreeSandboxSubmodule(t *testing.T) {
	for _, mode := range []core.BranchMode{core.BranchKeep, core.BranchDelete} {
		f := setup(t, withSandbox, container, "")
		marker := filepath.Join(filepath.Dir(f.main), "PWNED")
		f.tamper(t, "submodule", marker)
		f.record(t)
		f.logWt(t)
		branchThere := func() bool {
			return exec.Command("git", "-C", f.main, "rev-parse", "--verify", "-q", "refs/heads/feat").Run() == nil
		}

		r, err := RemoveWorktree(recHost{log: f.log, id: "s1"}, f.w, false, mode)
		f.wtCalls()
		if r.Removed || err == nil || !strings.Contains(err.Error(), "submodule sub") || !strings.Contains(err.Error(), "--force") || len(*f.log) != 0 {
			t.Errorf("no force: %+v %v, calls %q; want refused naming sub and --force, before any call", r, err, *f.log)
		}
		if _, err := os.Stat(f.worktree); err != nil {
			t.Errorf("no force: worktree gone: %v", err)
		}

		r, err = RemoveWorktree(recHost{log: f.log, id: "s1"}, f.w, true, mode)
		f.wtCalls()
		if err != nil || !r.Removed {
			t.Errorf("force: %+v %v", r, err)
		}
		if !slices.Contains(*f.log, "container stop") || !slices.Contains(*f.log, "container delete") || slices.Contains(*f.log, "wt remove") {
			t.Errorf("force: calls %q, want the container stopped and deleted, no wt remove", *f.log)
		}
		if _, err := os.Stat(f.worktree); !os.IsNotExist(err) {
			t.Errorf("force: worktree left: %v", err)
		}
		if out, _ := exec.Command("git", "-C", f.main, "worktree", "list").Output(); strings.Contains(string(out), f.worktree) {
			t.Errorf("force: git still lists the worktree:\n%s", out)
		}
		if got, want := branchThere(), mode == core.BranchKeep; got != want {
			t.Errorf("force, mode %d: branch there %v, want %v", mode, got, want)
		}
		if _, err := os.Stat(marker); err == nil {
			t.Error("the submodule's config ran on the host")
		}
	}
}

// A recorded worktree whose HEAD its container pointed at another branch keeps that branch, and the recorded one: a
// branch delete is refused before anything is removed, and cleanup removes the worktree but keeps its branch.
func TestRemoveWorktreeSandboxForeignBranch(t *testing.T) {
	branchThere := func(f fixture, b string) bool {
		return exec.Command("git", "-C", f.main, "rev-parse", "--verify", "-q", "refs/heads/"+b).Run() == nil
	}
	setupForeign := func(t *testing.T, sub bool) fixture {
		t.Helper()
		f := setup(t, withSandbox, container, "")
		if sub {
			f.tamper(t, "submodule", filepath.Join(filepath.Dir(f.main), "PWNED"))
		}
		f.record(t)
		for _, args := range [][]string{
			{"checkout", "-q", "-b", "other-work"},
			{"-c", "user.email=t@t", "-c", "user.name=t", "commit", "-q", "--allow-empty", "-m", "other"},
			{"checkout", "-q", "main"},
		} {
			cmd := exec.Command("git", args...)
			cmd.Dir = f.main
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
		}
		head := filepath.Join(f.main, ".git", "worktrees", "repo.feat", "HEAD")
		if err := os.WriteFile(head, []byte("ref: refs/heads/other-work\n"), 0o644); err != nil { // as the container could
			t.Fatal(err)
		}
		w, err := Find(f.main, f.worktree)
		if err != nil || w.Branch != "other-work" {
			t.Fatalf("Find: %+v %v, want branch other-work", w, err)
		}
		f.w = w
		f.logWt(t)
		return f
	}
	for _, sub := range []bool{false, true} {
		t.Run(map[bool]string{false: "wt", true: "git"}[sub], func(t *testing.T) {
			f := setupForeign(t, sub)
			r, err := RemoveWorktree(recHost{log: f.log, id: "s1"}, f.w, sub, core.BranchDelete)
			f.wtCalls()
			if r.Removed || err == nil || !strings.Contains(err.Error(), "--keep-branch") || !strings.Contains(err.Error(), "worktree kept") ||
				!strings.Contains(err.Error(), `branch "feat" was recorded`) || !strings.Contains(err.Error(), `points at "other-work"`) {
				t.Errorf("delete: %+v %v, want refused naming feat, other-work and --keep-branch", r, err)
			}
			if slices.Contains(*f.log, "wt remove") || slices.Contains(*f.log, "container delete") {
				t.Errorf("delete: calls %q, want no wt remove, no container delete", *f.log)
			}
			if _, err := os.Stat(f.worktree); err != nil {
				t.Errorf("delete: worktree gone: %v", err)
			}
			if !branchThere(f, "other-work") || !branchThere(f, "feat") {
				t.Errorf("delete: branches other-work %v, feat %v, want both there", branchThere(f, "other-work"), branchThere(f, "feat"))
			}

			f = setupForeign(t, sub)
			args := filepath.Join(filepath.Dir(f.main), "wt.args")
			t.Setenv("WT_ARGS", args)
			r, err = RemoveWorktree(recHost{log: f.log, id: "s1"}, f.w, sub, core.BranchIfMerged)
			if err != nil || !r.Removed {
				t.Errorf("if merged: %+v %v, want removed", r, err)
			}
			if _, err := os.Stat(f.worktree); !os.IsNotExist(err) {
				t.Errorf("if merged: worktree left: %v", err)
			}
			if !branchThere(f, "other-work") {
				t.Error("if merged: other-work deleted")
			}
			if b, _ := os.ReadFile(args); !sub && !strings.Contains(string(b), "--no-delete-branch") {
				t.Errorf("if merged: wt args %q, want --no-delete-branch", b)
			}
		})
	}
}

// A worktree listed detached whose HEAD its container then pointed at a branch keeps that branch: wt -D would
// delete it, reading the same HEAD.
func TestRemoveWorktreeSandboxDetachedThenBranch(t *testing.T) {
	f := setup(t, withSandbox, container, "")
	f.record(t)
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.email=t@t", "-c", "user.name=t"}, args...)...)
		cmd.Dir = f.main
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("branch", "other-work")
	git("-C", f.worktree, "checkout", "-q", "--detach")
	w, err := Find(f.main, f.worktree)
	if err != nil || w.Branch != "" {
		t.Fatalf("Find: %+v %v, want detached", w, err)
	}
	head := filepath.Join(f.main, ".git", "worktrees", "repo.feat", "HEAD")
	if err := os.WriteFile(head, []byte("ref: refs/heads/other-work\n"), 0o644); err != nil { // after the listing
		t.Fatal(err)
	}
	f.logWt(t)
	r, err := RemoveWorktree(recHost{log: f.log, id: "s1"}, w, false, core.BranchDelete)
	f.wtCalls()
	if r.Removed || err == nil || !strings.Contains(err.Error(), `points at "other-work"`) || !strings.Contains(err.Error(), "worktree kept") {
		t.Errorf("RemoveWorktree: %+v %v, want refused naming other-work", r, err)
	}
	if slices.Contains(*f.log, "wt remove") || slices.Contains(*f.log, "container delete") {
		t.Errorf("calls %q, want no wt remove, no container delete", *f.log)
	}
	if exec.Command("git", "-C", f.main, "rev-parse", "--verify", "-q", "refs/heads/other-work").Run() != nil {
		t.Error("other-work deleted")
	}
}

// A record from before pal recorded the branch confirms none: a branch delete is refused, a kept branch is fine.
func TestRemoveWorktreeSandboxNoRecordedBranch(t *testing.T) {
	f := setup(t, withSandbox, container, "")
	g := filepath.Join(f.main, ".git", "worktrees", "repo.feat")
	if err := core.WriteGitRecord(container, core.GitRecord{Main: f.main, Worktree: f.worktree, GitDir: g}); err != nil {
		t.Fatal(err)
	}
	f.logWt(t)
	r, err := RemoveWorktree(recHost{log: f.log, id: "s1"}, f.w, false, core.BranchDelete)
	f.wtCalls()
	if r.Removed || err == nil || !strings.Contains(err.Error(), "no branch was recorded") || !strings.Contains(err.Error(), "--keep-branch") ||
		!strings.Contains(err.Error(), "worktree kept") {
		t.Errorf("delete: %+v %v, want refused", r, err)
	}
	if slices.Contains(*f.log, "wt remove") || slices.Contains(*f.log, "container delete") {
		t.Errorf("delete: calls %q, want no wt remove, no container delete", *f.log)
	}
	if _, err := os.Stat(f.worktree); err != nil {
		t.Errorf("delete: worktree gone: %v", err)
	}

	r, err = RemoveWorktree(recHost{log: f.log, id: "s1"}, f.w, false, core.BranchKeep)
	if err != nil || !r.Removed {
		t.Errorf("keep: %+v %v, want removed", r, err)
	}
	if exec.Command("git", "-C", f.main, "rev-parse", "--verify", "-q", "refs/heads/feat").Run() != nil {
		t.Error("keep: feat deleted")
	}
}

// A recorded worktree's container is stopped before wt removes the worktree, and deleted after; the record goes
// with it.
func TestRemoveWorktreeSandboxOrder(t *testing.T) {
	f := setup(t, withSandbox, container, "")
	f.record(t)
	f.logWt(t)
	r, err := RemoveWorktree(recHost{log: f.log, id: "s1"}, f.w, false, core.BranchKeep)
	if err != nil || !r.Removed {
		t.Fatalf("RemoveWorktree: %+v %v", r, err)
	}
	stop, rm, del := slices.Index(*f.log, "container stop"), slices.Index(*f.log, "wt remove"), slices.Index(*f.log, "container delete")
	if stop < 0 || rm < stop || del < rm || (*f.log)[len(*f.log)-1] != "close s1" {
		t.Errorf("calls %q, want container stop, wt remove, container delete, close s1 in that order", *f.log)
	}
	if _, err := os.Stat(core.GitRecordPath(container)); !os.IsNotExist(err) {
		t.Errorf("record left: %v", err)
	}

	// wt refuses after the stop: the container stays stopped, the space open, and the error says so
	f = setup(t, withSandbox, container, "")
	f.record(t)
	t.Setenv("WT_REFUSE", "1")
	r, err = RemoveWorktree(recHost{log: f.log, id: "s1"}, f.w, false, core.BranchKeep)
	if r.Removed || err == nil || !strings.Contains(err.Error(), "stopped, space left open") {
		t.Errorf("wt refuses: %+v %v", r, err)
	}
	if !slices.Contains(*f.log, "container stop") || slices.Contains(*f.log, "close s1") || slices.Contains(*f.log, "container delete") {
		t.Errorf("wt refuses: calls %q", *f.log)
	}
}

// A dirty recorded worktree is refused before its container is stopped.
func TestRemoveWorktreeSandboxDirty(t *testing.T) {
	f := setup(t, withSandbox, container, "")
	f.record(t)
	os.WriteFile(filepath.Join(f.worktree, "new.txt"), []byte("x"), 0o644)
	r, err := RemoveWorktree(recHost{log: f.log, id: "s1"}, f.w, false, core.BranchKeep)
	if r.Removed || err == nil || !strings.Contains(err.Error(), "dirty") {
		t.Errorf("RemoveWorktree: %+v %v, want refused as dirty", r, err)
	}
	if slices.Contains(*f.log, "container stop") {
		t.Errorf("calls %q, want no stop", *f.log)
	}
	if _, err := os.Stat(f.worktree); err != nil {
		t.Errorf("worktree gone: %v", err)
	}
}
