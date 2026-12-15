package pal

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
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
		safe, reason, _ := classify(c, tc.w, "main", prs, map[string]string{})
		if safe != tc.safe || !strings.Contains(reason, tc.reason) {
			t.Errorf("%s: safe %v %q, want %v %q", tc.w.Branch, safe, reason, tc.safe, tc.reason)
		}
	}
	if safe, reason, _ := classify(c, merged, "main", prs, map[string]string{merged.Path: "an agent is working in it"}); safe || !strings.Contains(reason, "agent") {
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
	if busy := busyAgents(main, []string{wt}); busy[wt] == "" {
		t.Errorf("busy, alive: %v", busy)
	}
	if want := []string{"container exec " + name + " kill -0 12"}; !reflect.DeepEqual(*calls, want) {
		t.Errorf("calls %q, want %q", *calls, want)
	}
	alive = false
	if busy := busyAgents(main, []string{wt}); busy[wt] != "" {
		t.Errorf("busy, container stopped: %v", busy)
	}
	*calls = nil
	write(rec, `{"pid":12,"status":"idle","cwd":"`+wt+`"}`)
	if busy := busyAgents(main, []string{wt}); busy[wt] != "" || len(*calls) != 0 {
		t.Errorf("idle: %v, calls %q", busy, *calls)
	}

	plain := t.TempDir() // no [sandbox]: the host's record, as before
	write(filepath.Join(os.Getenv("CLAUDE_CONFIG_DIR"), "sessions", "1.json"),
		`{"pid":`+strconv.Itoa(os.Getpid())+`,"status":"busy","cwd":"`+plain+`"}`)
	if busy := busyAgents(plain, []string{plain}); busy[plain] == "" || len(*calls) != 0 {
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
	if busy := busyAgents(plain, []string{plain}); busy[plain] == "" || len(*calls) != 0 {
		t.Errorf("host record through a link: %v, calls %q", busy, *calls)
	}

	write(filepath.Join(main, core.ConfigDir, "config.toml"), "[sandbox]\nruntime = \"apple\"\nimage = \"img\"\n")
	name := sandbox.Name(main, wt)
	sbRec := filepath.Join(t.TempDir(), "sb.json")
	write(sbRec, `{"pid":12,"status":"busy","cwd":"`+wt+`"}`)
	link(sbRec, filepath.Join(sandbox.ClaudeDir(name), "sessions", "x.json"))
	if busy := busyAgents(main, []string{wt}); busy[wt] != "" || len(*calls) != 0 {
		t.Errorf("sandbox record through a link: %v, calls %q", busy, *calls)
	}
}

// A worktree whose sandbox config can't be read is kept with the config error, without asking any container; one
// with a readable config without [sandbox] in the same call is not.
func TestBusyAgentsUnreadableConfig(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	main, wt, own := filepath.Join(root, "r"), filepath.Join(root, "r.s"), filepath.Join(root, "r.o")
	git(t, root, "init", "-q", main)
	git(t, main, "commit", "-q", "--allow-empty", "-m", "base")
	git(t, main, "worktree", "add", "-q", "-b", "s", wt)
	git(t, main, "worktree", "add", "-q", "-b", "o", own)
	write := func(path, data string) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// the broken config is the worktree's own: a main checkout's that can't be read keeps every worktree
	write(filepath.Join(main, core.ConfigDir, "config.toml"), "")
	write(filepath.Join(wt, core.ConfigDir, "config.toml"), "[sandbox\n")
	write(filepath.Join(own, core.ConfigDir, "config.toml"), "")
	calls, restore := sandbox.Fake(func([]string, string) (string, error) { return "", nil })
	defer restore()

	busy := busyAgents(main, []string{wt, own})
	if r := busy[wt]; !strings.Contains(r, "can't tell whether the worktree is sandboxed") || !strings.Contains(r, "config.toml") ||
		strings.Contains(r, "\n") {
		t.Errorf("unreadable config: %q, want the config error on one line", r)
	}
	if r := busy[own]; r != "" {
		t.Errorf("own readable config: %q, want not kept", r)
	}
	if len(*calls) != 0 {
		t.Errorf("calls %q, want none", *calls)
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

// space cleanup keeps a worktree it removed as removed when its space (or sandbox) is left behind, and says so on
// its row; a refused removal stays kept. Its own worktree, when sandboxed (with a record), goes as space removes
// one: its container is stopped before wt removes it.
func TestCleanupCloseFails(t *testing.T) {
	for _, tc := range []struct {
		name                          string
		own, refuse, sbFail, recorded bool
	}{
		{name: "another worktree"},
		{name: "own worktree", own: true},
		{name: "sandbox and space", sbFail: true},
		{name: "refused", refuse: true},
		{name: "own sandboxed worktree", own: true, recorded: true},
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
			order := filepath.Join(root, "order.log") // wt's calls and, for recorded, the container's, in order
			wt := `#!/bin/sh
echo "wt $3" >> '` + order + `'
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
			if tc.sbFail { // a running container that won't be deleted
				os.MkdirAll(filepath.Join(main, core.ConfigDir), 0o755)
				os.WriteFile(filepath.Join(main, core.ConfigDir, "config.toml"), []byte("[sandbox]\nruntime = \"apple\"\nimage = \"img\"\n"), 0o644)
				os.Symlink(filepath.Join(main, core.ConfigDir), filepath.Join(feat, core.ConfigDir)) // as Prepare links it
				os.WriteFile(filepath.Join(main, ".git", "info", "exclude"), []byte(core.ConfigDir+"\n"), 0o644)
				name := sandbox.Name(main, feat)
				_, restore := sandbox.Fake(func(cmd []string, _ string) (string, error) {
					switch cmd[1] {
					case "list":
						return `[{"status":"running","configuration":{"id":"` + name + `"}}]`, nil
					case "delete":
						return "", errors.New("container delete " + name + ": stuck")
					}
					return "", nil
				})
				defer restore()
			}
			if tc.recorded { // as its space's open writes it; no config needed
				name := sandbox.Name(main, feat)
				g := filepath.Join(main, ".git", "worktrees", "feat")
				if err := core.WriteGitRecord(name, core.GitRecord{Main: main, Worktree: feat, GitDir: g}); err != nil {
					t.Fatal(err)
				}
				_, restore := sandbox.Fake(func(cmd []string, _ string) (string, error) {
					f, err := os.OpenFile(order, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
					if err != nil {
						t.Fatal(err)
					}
					f.WriteString(strings.Join(cmd[:2], " ") + "\n")
					f.Close()
					if cmd[1] == "list" {
						return `[{"status":"running","configuration":{"id":"` + name + `"}}]`, nil
					}
					return "", nil
				})
				defer restore()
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
			if tc.sbFail && !strings.Contains(it.Reason, ": stuck; space not closed: boom") {
				t.Errorf("reason %q, want the container's and the space's failure", it.Reason)
			}
			if tc.recorded {
				b, _ := os.ReadFile(order)
				calls := strings.Split(strings.TrimSpace(string(b)), "\n")
				stop, rm, del := slices.Index(calls, "container stop"), slices.Index(calls, "wt remove"), slices.Index(calls, "container delete")
				if stop < 0 || rm < stop || del < rm {
					t.Errorf("calls %q, want container stop, wt remove, container delete in that order", calls)
				}
			}
		})
	}
}

// space cleanup keeps a merged, clean worktree whose sandbox config can't be read, with the config error, and
// removes nothing of it; with --dry-run it is kept too.
func TestCleanupUnreadableConfig(t *testing.T) {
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
*" list "*) echo '[{"branch":"main","worktree":{"path":"` + main + `"}},{"branch":"feat","worktree":{"path":"` + feat + `"}}]' ;;
*" remove "*)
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
	os.MkdirAll(filepath.Join(main, core.ConfigDir), 0o755)
	os.WriteFile(filepath.Join(main, core.ConfigDir, "config.toml"), []byte("[sandbox\n"), 0o644)
	os.Symlink(filepath.Join(main, core.ConfigDir), filepath.Join(feat, core.ConfigDir)) // as Prepare links it
	os.WriteFile(filepath.Join(main, ".git", "info", "exclude"), []byte(core.ConfigDir+"\n"), 0o644)
	calls, restore := sandbox.Fake(func([]string, string) (string, error) { return "", nil })
	defer restore()

	for _, listOnly := range []bool{true, false} {
		var log []string
		c := NewCtx(failCloseHost{log: &log, feat: feat}, main)
		c.Err = io.Discard
		list, err := cleanup(c, listOnly)
		if err != nil {
			t.Errorf("dry run %v: err %v, want none", listOnly, err)
		}
		if len(list) != 1 {
			t.Fatalf("dry run %v: list %+v, want one item", listOnly, list)
		}
		if it := list[0]; it.Verdict != "kept" || !strings.HasPrefix(it.Reason, "can't tell whether the worktree is sandboxed:") {
			t.Errorf("dry run %v: item %+v, want kept, can't tell whether the worktree is sandboxed", listOnly, it)
		}
		if _, err := os.Stat(feat); err != nil {
			t.Errorf("dry run %v: worktree gone: %v", listOnly, err)
		}
		if _, err := core.Run(main, "git", "rev-parse", "--verify", "-q", "refs/heads/feat"); err != nil {
			t.Errorf("dry run %v: branch gone: %v", listOnly, err)
		}
		if len(log) != 0 {
			t.Errorf("dry run %v: closes %q, want none", listOnly, log)
		}
	}
	if len(*calls) != 0 {
		t.Errorf("calls %q, want none", *calls)
	}
}
