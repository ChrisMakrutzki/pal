package space

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ChrisMakrutzki/pal/core"
	"github.com/ChrisMakrutzki/pal/host"
	"github.com/ChrisMakrutzki/pal/host/sandbox"
)

// recHost records what is done to its spaces in log; id is the space Find reports.
type recHost struct {
	log *[]string
	id  string
}

func (h recHost) Name() string                { return "rec" }
func (h recHost) Find(string) (string, error) { return h.id, nil }
func (h recHost) Focus(string) error          { *h.log = append(*h.log, "focus"); return nil }
func (h recHost) Create(host.Spec) (string, error) {
	*h.log = append(*h.log, "create")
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
// the worktree with git, or refuses when $WT_REFUSE is set), and a fake container CLI whose calls go to log, like
// the host's. running is the container list says is running; fail is a container verb that fails.
type fixture struct {
	main, worktree string
	log            *[]string
	w              core.Worktree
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
	wt := `#!/bin/sh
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
	_, restore := sandbox.Fake(func(cmd []string, _ string) (string, error) {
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
	return fixture{main, worktree, log, core.Worktree{Path: worktree, Branch: "feat", Main: main}}
}

const withSandbox = "[sandbox]\nruntime = \"apple\"\nimage = \"img\"\n"

func TestOpenSandbox(t *testing.T) {
	f := setup(t, withSandbox, "", "")
	r, err := Open(recHost{log: f.log}, f.main, core.Target{Kind: "path", Key: f.worktree}, Options{}, nil)
	if err != nil || !r.Created {
		t.Fatalf("Open: %+v %v", r, err)
	}
	if want := []string{"container list", "container run", "create"}; !reflect.DeepEqual(*f.log, want) {
		t.Errorf("calls %q, want %q", *f.log, want)
	}

	f = setup(t, withSandbox, "", "run")
	if _, err := Open(recHost{log: f.log}, f.main, core.Target{Kind: "path", Key: f.worktree}, Options{}, nil); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Errorf("run fails: %v", err)
	}
	if want := []string{"container list", "container run"}; !reflect.DeepEqual(*f.log, want) {
		t.Errorf("run fails: calls %q, want %q (no create)", *f.log, want)
	}

	f = setup(t, "issues_repo = \"o/r\"\n", "", "")
	if _, err := Open(recHost{log: f.log}, f.main, core.Target{Kind: "path", Key: f.worktree}, Options{}, nil); err != nil {
		t.Fatal(err)
	}
	if want := []string{"create"}; !reflect.DeepEqual(*f.log, want) {
		t.Errorf("no sandbox: calls %q, want %q", *f.log, want)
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
