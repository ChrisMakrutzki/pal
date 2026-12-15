package pal

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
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

// busyAgents reads the busy records in the host's Claude config dir, plainly: a symlinked one counts too.
func TestBusyAgents(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cfg := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", cfg)
	busyDir, idleDir, other := t.TempDir(), t.TempDir(), t.TempDir()
	write := func(path, data string) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	pid := strconv.Itoa(os.Getpid())
	rec := filepath.Join(t.TempDir(), "rec.json")
	write(rec, `{"pid":`+pid+`,"status":"busy","cwd":"`+busyDir+`/sub"}`)
	os.MkdirAll(filepath.Join(cfg, "sessions"), 0o755)
	if err := os.Symlink(rec, filepath.Join(cfg, "sessions", "1.json")); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(cfg, "sessions", "2.json"), `{"pid":`+pid+`,"status":"idle","cwd":"`+idleDir+`"}`)
	busy := busyAgents([]string{busyDir, idleDir, other})
	if want := map[string]bool{busyDir: true}; !reflect.DeepEqual(busy, want) {
		t.Errorf("busy %v, want %v", busy, want)
	}
}

// failCloseHost has a space for every worktree, and fails to close it; log records which spaces it was asked to
// close, and whether the worktree was already gone then.
type failCloseHost struct {
	host.None
	log  *[]string
	feat string
}

func (h failCloseHost) Find(string) (string, error) { return "s1", nil }
func (h failCloseHost) Close(id string) error {
	_, err := os.Stat(h.feat)
	*h.log = append(*h.log, "close "+id+", worktree gone: "+strconv.FormatBool(os.IsNotExist(err)))
	return errors.New("boom")
}

// space cleanup keeps a worktree it removed as removed when its space is left behind, and says so on its row; a
// refused removal stays kept.
func TestCleanupCloseFails(t *testing.T) {
	for _, tc := range []struct {
		name        string
		own, refuse bool
	}{
		{name: "another worktree"},
		{name: "own worktree", own: true},
		{name: "refused", refuse: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
			t.Setenv("XDG_STATE_HOME", t.TempDir())
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			origin, main, feat := filepath.Join(root, "origin.git"), filepath.Join(root, "main"), filepath.Join(root, "feat")
			git(t, root, "init", "-q", "--bare", origin)
			git(t, root, "clone", "-q", origin, main)
			git(t, main, "commit", "-q", "--allow-empty", "-m", "base")
			git(t, main, "push", "-q", "origin", "main")
			git(t, main, "worktree", "add", "-q", "-b", "feat", feat)

			bin := filepath.Join(root, "bin")
			os.Mkdir(bin, 0o755)
			wt := `#!/bin/sh
case " $* " in
*" remove "*)
  if [ -n "$WT_REFUSE" ]; then echo "worktree is dirty" >&2; exit 1; fi
  for a; do last=$a; done
  exec git -C "` + main + `" worktree remove --force "$last" ;;
*) exit 1 ;;
esac
`
			for name, script := range map[string]string{"wt": wt, "gh": "#!/bin/sh\nexit 1\n"} {
				if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			if tc.refuse {
				t.Setenv("WT_REFUSE", "1")
			}

			var log []string
			dir := main
			if tc.own {
				dir = feat
			}
			c := NewCtx(failCloseHost{log: &log, feat: feat}, dir)
			c.Err = io.Discard
			list, err := cleanup(c, false)
			if len(list) != 1 {
				t.Fatalf("list %+v, want one item", list)
			}
			it := list[0]
			_, statErr := os.Stat(feat)
			if tc.refuse {
				if it.Verdict != "kept" || !strings.HasPrefix(it.Reason, "removal refused:") || statErr != nil || err == nil {
					t.Errorf("%+v %v, worktree: %v; want kept, removal refused, worktree kept", it, err, statErr)
				}
				return
			}
			if it.Verdict != "removed" || !strings.Contains(it.Reason, "merged into main") || !strings.Contains(it.Reason, "; space not closed: boom") {
				t.Errorf("item %+v, want removed, merged into main; space not closed: boom", it)
			}
			if err == nil || !strings.Contains(err.Error(), "space not closed: boom") {
				t.Errorf("err %v, want space not closed: boom", err)
			}
			if !os.IsNotExist(statErr) {
				t.Errorf("worktree still there: %v", statErr)
			}
			if want := []string{"close s1, worktree gone: true"}; !reflect.DeepEqual(log, want) {
				t.Errorf("closes %q, want %q", log, want)
			}
			if text := list.Text(); strings.Count(strings.TrimSuffix(text, "\n"), "\n") != 0 {
				t.Errorf("row broken over lines:\n%s", text)
			}
		})
	}
}
