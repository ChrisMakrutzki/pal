package pal

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/ChrisMakrutzki/pal/core"
	"github.com/ChrisMakrutzki/pal/host"
	"github.com/ChrisMakrutzki/pal/host/sandbox"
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

func TestPRCovers(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	git(t, root, "init", "-q", repo)
	git(t, repo, "commit", "-q", "--allow-empty", "-m", "base")
	git(t, repo, "commit", "-q", "--allow-empty", "-m", "work")
	head := git(t, repo, "rev-parse", "HEAD")
	p := pr{Number: 7, State: "MERGED", HeadRefOid: head}
	if ok, reason := prCovers(repo, head, p); !ok || reason != "PR #7 merged" {
		t.Errorf("at the PR head: %v %q", ok, reason)
	}
	os.WriteFile(filepath.Join(repo, "x"), []byte("x"), 0o644)
	git(t, repo, "add", "x")
	git(t, repo, "commit", "-q", "-m", "after the merge")
	if ok, reason := prCovers(repo, git(t, repo, "rev-parse", "HEAD"), p); ok || !strings.Contains(reason, "commits were added") {
		t.Errorf("commit after the PR head: %v %q", ok, reason)
	}
}

func TestSpaceRemoveBothBranchFlags(t *testing.T) {
	root := t.TempDir()
	main, feat := filepath.Join(root, "main"), filepath.Join(root, "feat")
	git(t, root, "init", "-q", main)
	git(t, main, "commit", "-q", "--allow-empty", "-m", "base")
	git(t, main, "worktree", "add", "-q", "-b", "feat", feat)
	c := NewCtx(host.None{}, main)
	s := &Step{vals: Values{Named: map[string]string{"worktree": feat, "force": "false", "delete_branch": "true", "keep_branch": "true"}}}
	_, err := spaceRemove(c, s)
	if err == nil || !strings.Contains(err.Error(), "--delete-branch") || !strings.Contains(err.Error(), "--keep-branch") {
		t.Errorf("both branch flags: %v", err)
	}
	if _, err := os.Stat(feat); err != nil {
		t.Errorf("worktree removed: %v", err)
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

// A sandboxed worktree is busy by a busy record in its sandbox's Claude config dir whose claude is alive in the
// container; the host's records count as before.
func TestBusyAgentsSandboxed(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	main, wt := filepath.Join(root, "r"), filepath.Join(root, "r.s")
	git(t, root, "init", "-q", main)
	git(t, main, "commit", "-q", "--allow-empty", "-m", "base")
	git(t, main, "worktree", "add", "-q", "-b", "s", wt)
	write := func(path, data string) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(main, core.ConfigDir, "config.toml"), "[sandbox]\nruntime = \"apple\"\nimage = \"img\"\n")
	name := sandbox.Name(main, wt)
	rec := filepath.Join(sandbox.ClaudeDir(name), "sessions", "x.json")
	var alive bool
	calls, restore := sandbox.Fake(func(cmd []string, _ string) (string, error) {
		if !alive {
			return "", errors.New("container is not running")
		}
		return "", nil
	})
	defer restore()

	write(rec, `{"pid":12,"status":"busy","cwd":"`+wt+`/sub"}`)
	alive = true
	if busy := busyAgents(main, []string{wt}); !busy[wt] {
		t.Errorf("busy, alive: %v", busy)
	}
	if want := []string{"container exec " + name + " kill -0 12"}; !reflect.DeepEqual(*calls, want) {
		t.Errorf("calls %q, want %q", *calls, want)
	}
	alive = false
	if busy := busyAgents(main, []string{wt}); busy[wt] {
		t.Errorf("busy, container stopped: %v", busy)
	}
	*calls = nil
	write(rec, `{"pid":12,"status":"idle","cwd":"`+wt+`"}`)
	if busy := busyAgents(main, []string{wt}); busy[wt] || len(*calls) != 0 {
		t.Errorf("idle: %v, calls %q", busy, *calls)
	}

	plain := t.TempDir() // no [sandbox]: the host's record, as before
	write(filepath.Join(os.Getenv("CLAUDE_CONFIG_DIR"), "sessions", "1.json"),
		`{"pid":`+strconv.Itoa(os.Getpid())+`,"status":"busy","cwd":"`+plain+`"}`)
	if busy := busyAgents(plain, []string{plain}); !busy[plain] || len(*calls) != 0 {
		t.Errorf("host record: %v, calls %q", busy, *calls)
	}
}

// The host's records are read plainly, so a symlinked busy one counts; a sandbox's are read hardened, so a symlinked
// one is ignored and its claude is never asked after.
func TestBusyAgentsRecordLink(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	main, wt := filepath.Join(root, "r"), filepath.Join(root, "r.s")
	git(t, root, "init", "-q", main)
	git(t, main, "commit", "-q", "--allow-empty", "-m", "base")
	git(t, main, "worktree", "add", "-q", "-b", "s", wt)
	write := func(path, data string) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	link := func(target, path string) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
	}
	calls, restore := sandbox.Fake(func([]string, string) (string, error) { return "", nil })
	defer restore()

	plain := t.TempDir() // no [sandbox]: the host's record
	hostRec := filepath.Join(t.TempDir(), "host.json")
	write(hostRec, `{"pid":`+strconv.Itoa(os.Getpid())+`,"status":"busy","cwd":"`+plain+`"}`)
	link(hostRec, filepath.Join(os.Getenv("CLAUDE_CONFIG_DIR"), "sessions", "1.json"))
	if busy := busyAgents(plain, []string{plain}); !busy[plain] || len(*calls) != 0 {
		t.Errorf("host record through a link: %v, calls %q", busy, *calls)
	}

	write(filepath.Join(main, core.ConfigDir, "config.toml"), "[sandbox]\nruntime = \"apple\"\nimage = \"img\"\n")
	name := sandbox.Name(main, wt)
	sbRec := filepath.Join(t.TempDir(), "sb.json")
	write(sbRec, `{"pid":12,"status":"busy","cwd":"`+wt+`"}`)
	link(sbRec, filepath.Join(sandbox.ClaudeDir(name), "sessions", "x.json"))
	if busy := busyAgents(main, []string{wt}); busy[wt] || len(*calls) != 0 {
		t.Errorf("sandbox record through a link: %v, calls %q", busy, *calls)
	}
}
