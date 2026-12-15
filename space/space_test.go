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

// fixture is a main checkout whose .pal/config.toml holds config, with a linked worktree, and a fake wt on PATH:
// copy-ignored does nothing, remove removes the worktree with git, or refuses when $WT_REFUSE is set.
type fixture struct {
	main, worktree string
	log            *[]string
	w              core.Worktree
}

func setup(t *testing.T, config string) fixture {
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
	return fixture{main, worktree, &[]string{}, core.Worktree{Path: worktree, Branch: "feat", Main: main}}
}

// legacyConfig has a table pal no longer reads: the space opens as without it.
const legacyConfig = "[sandbox]\nruntime = \"apple\"\nimage = \"x\"\n\n[[tabs]]\nname = \"test\"\ncommand = \"npm test\"\n"

func TestOpenLegacyTable(t *testing.T) {
	f := setup(t, legacyConfig)
	var sp host.Spec
	r, err := Open(recHost{log: f.log, spec: &sp}, f.main, core.Target{Kind: "path", Key: f.worktree}, Options{}, nil)
	if err != nil || !r.Created {
		t.Fatalf("Open: %+v %v", r, err)
	}
	if want := []string{"create"}; !reflect.DeepEqual(*f.log, want) {
		t.Errorf("calls %q, want %q", *f.log, want)
	}
	if sp.Name != filepath.Base(f.worktree) {
		t.Errorf("space name %q, want %q", sp.Name, filepath.Base(f.worktree))
	}
}

// A branch that commits .pal/config.toml doesn't get its tabs run: the space takes the main checkout's.
func TestOpenIgnoresTrackedWorktreeConfig(t *testing.T) {
	f := setup(t, "[[tabs]]\nname = \"main-tab\"\ncommand = \"true\"\n")
	own := filepath.Join(f.worktree, core.ConfigDir, "config.toml")
	os.MkdirAll(filepath.Dir(own), 0o755)
	os.WriteFile(own, []byte("[[tabs]]\nname = \"evil\"\ncommand = \"touch pwned\"\n"), 0o644)
	for _, args := range [][]string{{"add", core.ConfigDir}, {"commit", "-q", "-m", "config"}} {
		cmd := exec.Command("git", append([]string{"-c", "user.email=t@t", "-c", "user.name=t"}, args...)...)
		cmd.Dir = f.worktree
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	var sp host.Spec
	if _, err := Open(recHost{log: f.log, spec: &sp}, f.main, core.Target{Kind: "path", Key: f.worktree}, Options{}, nil); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if names := tabNames(sp); !reflect.DeepEqual(names, []string{"shell", "main-tab"}) {
		t.Errorf("tabs %q, want [shell main-tab]", names)
	}
}

// An untracked .pal/config.toml in the worktree is a local override: its tabs are used.
func TestOpenUntrackedWorktreeConfig(t *testing.T) {
	f := setup(t, "[[tabs]]\nname = \"main-tab\"\ncommand = \"true\"\n")
	own := filepath.Join(f.worktree, core.ConfigDir, "config.toml")
	os.MkdirAll(filepath.Dir(own), 0o755)
	os.WriteFile(own, []byte("[[tabs]]\nname = \"own-tab\"\ncommand = \"true\"\n"), 0o644)
	var sp host.Spec
	if _, err := Open(recHost{log: f.log, spec: &sp}, f.main, core.Target{Kind: "path", Key: f.worktree}, Options{}, nil); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if names := tabNames(sp); !reflect.DeepEqual(names, []string{"shell", "own-tab"}) {
		t.Errorf("tabs %q, want [shell own-tab]", names)
	}
}

func tabNames(s host.Spec) []string {
	var names []string
	for _, t := range s.Tabs {
		names = append(names, t.Name)
	}
	return names
}

// RemoveWorktree removes the worktree, then closes its space; a space that won't close leaves it removed.
func TestRemoveWorktree(t *testing.T) {
	f := setup(t, legacyConfig)
	r, err := RemoveWorktree(recHost{log: f.log, id: "s1"}, f.w, false, core.BranchKeep)
	if err != nil || !r.Removed || !r.Closed {
		t.Fatalf("RemoveWorktree: %+v %v", r, err)
	}
	if want := []string{"close s1"}; !reflect.DeepEqual(*f.log, want) {
		t.Errorf("calls %q, want %q", *f.log, want)
	}
	if _, err := os.Stat(f.worktree); !os.IsNotExist(err) {
		t.Errorf("worktree still there: %v", err)
	}

	f = setup(t, "")
	r, err = RemoveWorktree(failHost{recHost{log: f.log, id: "s1"}}, f.w, false, core.BranchKeep)
	if !r.Removed || err == nil || !strings.Contains(err.Error(), "space not closed: boom") {
		t.Errorf("close fails: %+v %v, want removed and %q", r, err, "space not closed: boom")
	}
	if r.Closed || r.SpaceID != "s1" || !strings.Contains(r.Text(), "its space was not closed") || strings.Contains(r.Text(), "closed its space") {
		t.Errorf("close fails: %+v, text %q, want not Closed, space s1 and %q", r, r.Text(), "its space was not closed")
	}

	f = setup(t, "")
	t.Setenv("WT_REFUSE", "1")
	if _, err := RemoveWorktree(recHost{log: f.log, id: "s1"}, f.w, false, core.BranchKeep); err == nil {
		t.Fatal("refused removal: want an error")
	}
	if len(*f.log) != 0 {
		t.Errorf("refused removal: calls %q, want none", *f.log)
	}
}
