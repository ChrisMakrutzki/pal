package sandbox

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ChrisMakrutzki/pal/core"
)

func TestName(t *testing.T) {
	for _, tc := range []struct{ main, worktree, want string }{
		{"/x/pal", "/x/pal.feat_X", "pal-pal-pal.feat-x"},
		{"/x/pal", "/x/pal", "pal-pal-pal"},
		{"/x/My Repo", "/x/My Repo.fix #24!", "pal-my-repo-my-repo.fix-24-"},
	} {
		if got := Name(tc.main, tc.worktree); got != tc.want {
			t.Errorf("Name(%q, %q) = %q, want %q", tc.main, tc.worktree, got, tc.want)
		}
	}
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.email=t@t", "-c", "user.name=t", "-c", "init.defaultBranch=main"}, args...)...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// repo is a main checkout with a .pal folder and a linked worktree whose .pal links to it; root is free of symlinks
// (/var is /private/var on macOS), as git reports paths.
func repo(t *testing.T) (root, main, worktree string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	main, worktree = filepath.Join(root, "main"), filepath.Join(root, "main.feat")
	git(t, root, "init", "-q", main)
	git(t, main, "commit", "-q", "--allow-empty", "-m", "base")
	git(t, main, "worktree", "add", "-q", "-b", "feat", worktree)
	if err := os.Mkdir(filepath.Join(main, core.ConfigDir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(main, core.ConfigDir), filepath.Join(worktree, core.ConfigDir)); err != nil {
		t.Fatal(err)
	}
	return root, main, worktree
}

func rw(p string) Mount { return Mount{Path: p} }
func ro(p string) Mount { return Mount{Path: p, ReadOnly: true} }

func TestMounts(t *testing.T) {
	root, main, worktree := repo(t)
	home, state := filepath.Join(root, "home"), filepath.Join(root, "state")
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", state)
	notes, outside, in := filepath.Join(home, "notes"), filepath.Join(root, "data"), filepath.Join(worktree, "sub")
	for _, d := range []string{notes, outside, in} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	gitDir, pal := filepath.Join(main, ".git"), filepath.Join(main, core.ConfigDir)
	subs := []Mount{rw(filepath.Join(gitDir, "objects")), rw(filepath.Join(gitDir, "refs")), rw(filepath.Join(gitDir, "logs")),
		rw(filepath.Join(gitDir, "worktrees", "main.feat"))}
	c := &core.SandboxConfig{Runtime: "apple", Image: "img", Mounts: []string{"~/notes"}}
	got, err := Mounts(c, main, worktree, []string{in, outside})
	if err != nil {
		t.Fatal(err)
	}
	want := append([]Mount{rw(worktree), rw(outside), rw(notes), ro(gitDir), ro(pal)}, subs...)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Mounts:\n got %v\nwant %v", got, want)
	}
	if _, err := os.Stat(filepath.Join(state, "wtspace", "tasks")); !os.IsNotExist(err) {
		t.Errorf("tasks dir made: %v", err)
	}
	got, err = Mounts(&core.SandboxConfig{}, main, main, nil)
	if want := []Mount{rw(main), ro(gitDir), ro(pal)}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("main checkout: %v %v, want %v", got, err, want)
	}

	// an allow-dir that contains the main checkout comes before the read-only .git and .pal
	got, err = Mounts(&core.SandboxConfig{}, main, worktree, []string{root})
	if want := append([]Mount{rw(worktree), rw(root), ro(gitDir), ro(pal)}, subs...); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("allow-dir root: %v %v, want %v", got, err, want)
	}

	// .git/lfs is mounted when there is one
	lfs := filepath.Join(gitDir, "lfs")
	if err := os.Mkdir(lfs, 0o755); err != nil {
		t.Fatal(err)
	}
	got, err = Mounts(&core.SandboxConfig{}, main, worktree, nil)
	want = append([]Mount{rw(worktree), ro(gitDir), ro(pal)}, subs[:3]...)
	want = append(want, rw(lfs), subs[3])
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("lfs: %v %v, want %v", got, err, want)
	}
	os.Remove(lfs)

	comma := filepath.Join(root, "a,b")
	if err := os.Mkdir(comma, 0o755); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		allow  []string
		mounts []string
		want   string
	}{
		"allow-dir in .git": {allow: []string{filepath.Join(gitDir, "hooks")}, want: "inside"},
		"mount .pal":        {mounts: []string{pal}, want: "inside"},
		"comma allow-dir":   {allow: []string{comma}, want: comma},
		"comma mount":       {mounts: []string{comma}, want: comma},
		// the link shows the main checkout's .git at alias/main/.git, where the read-only mount doesn't reach
		"symlinked allow-dir": {allow: []string{alias}, want: filepath.Join(alias, "main", ".git")},
		"allow-dir via link":  {allow: []string{filepath.Join(alias, "main", ".git", "hooks")}, want: "inside"},
	} {
		_, err := Mounts(&core.SandboxConfig{Mounts: tc.mounts}, main, worktree, tc.allow)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", name, err, tc.want)
		}
	}

	// the worktree's .git file must name its own git dir in <main>/.git/worktrees
	file := filepath.Join(worktree, ".git")
	orig, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"main .git":   "gitdir: " + gitDir + "\n",
		"outside":     "gitdir: " + outside + "\n",
		"relative up": "gitdir: ../main/.git\n",
		"no gitdir":   "nothing\n",
	} {
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Mounts(&core.SandboxConfig{}, main, worktree, nil); err == nil || !strings.Contains(err.Error(), file) {
			t.Errorf(".git file %s: %v", name, err)
		}
	}
	if err := os.WriteFile(file, []byte("gitdir: ../main/.git/worktrees/main.feat\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Mounts(&core.SandboxConfig{}, main, worktree, nil); err != nil {
		t.Errorf("relative gitdir: %v", err)
	}
	os.Remove(file)
	if _, err := Mounts(&core.SandboxConfig{}, main, worktree, nil); err == nil || !strings.Contains(err.Error(), file) {
		t.Errorf(".git file missing: %v", err)
	}
	if err := os.WriteFile(file, orig, 0o644); err != nil {
		t.Fatal(err)
	}

	// a .pal a branch links elsewhere (here: home) is no mount
	link := filepath.Join(worktree, core.ConfigDir)
	os.Remove(link)
	os.Symlink(home, link)
	got, err = Mounts(&core.SandboxConfig{}, main, worktree, nil)
	if want := append([]Mount{rw(worktree), ro(gitDir)}, subs...); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf(".pal linked elsewhere: %v %v, want %v", got, err, want)
	}

	// a main checkout's .pal that is a link inside a read-write mount could be swapped
	if err := os.Rename(pal, filepath.Join(root, "shared")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "shared"), pal); err != nil {
		t.Fatal(err)
	}
	if _, err := Mounts(&core.SandboxConfig{}, main, main, nil); err == nil || !strings.Contains(err.Error(), pal) {
		t.Errorf("linked .pal in the main checkout: %v", err)
	}
	// so is a link that leads nowhere: the container could point it at a folder of its own
	os.Remove(pal)
	if err := os.Symlink(filepath.Join(root, "nowhere"), pal); err != nil {
		t.Fatal(err)
	}
	if _, err := Mounts(&core.SandboxConfig{}, main, main, nil); err == nil || !strings.Contains(err.Error(), pal) {
		t.Errorf("dangling .pal link in the main checkout: %v", err)
	}
}

// A main checkout reached through a symlinked ancestor shows its .git and .pal at the path as given, where the
// read-only mounts go.
func TestMountsSymlinkedMain(t *testing.T) {
	root, _, _ := repo(t)
	lnk := filepath.Join(root, "lnk")
	if err := os.Symlink(root, lnk); err != nil {
		t.Fatal(err)
	}
	m := filepath.Join(lnk, "main")
	got, err := Mounts(&core.SandboxConfig{}, m, m, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := []Mount{rw(m), ro(filepath.Join(m, ".git")), ro(filepath.Join(m, core.ConfigDir))}; !reflect.DeepEqual(got, want) {
		t.Errorf("Mounts = %v, want %v", got, want)
	}

	// an allow-dir through another alias shows .git and .pal where no read-only mount covers them
	alias := filepath.Join(root, "alias2")
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	if _, err := Mounts(&core.SandboxConfig{}, m, m, []string{alias}); err == nil || !strings.Contains(err.Error(), "where no read-only mount covers it") {
		t.Errorf("allow-dir through another alias: %v", err)
	}

	// a .pal link is still refused through the symlinked ancestor
	pal := filepath.Join(root, "main", core.ConfigDir)
	if err := os.Rename(pal, filepath.Join(root, "shared")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "shared"), pal); err != nil {
		t.Fatal(err)
	}
	if _, err := Mounts(&core.SandboxConfig{}, m, m, nil); err == nil || !strings.Contains(err.Error(), filepath.Join(m, core.ConfigDir)) {
		t.Errorf("linked .pal behind a symlinked ancestor: %v", err)
	}
}

// On a case-insensitive file system, .GIT is the main checkout's .git under another name.
func TestMountsCase(t *testing.T) {
	_, main, worktree := repo(t)
	upper := filepath.Join(main, ".GIT", "hooks")
	if _, err := os.Stat(upper); err != nil {
		t.Skip("case-sensitive file system")
	}
	if _, err := Mounts(&core.SandboxConfig{}, main, worktree, []string{upper}); err == nil || !strings.Contains(err.Error(), "inside") {
		t.Errorf("allow-dir .GIT/hooks: %v", err)
	}
}

// A main checkout without .pal gets an empty one, mounted read-only, so the container can't make one; a .pal that is a
// file is an error, as the container could replace it with a folder.
func TestMountsMissingPal(t *testing.T) {
	root, main, worktree := repo(t)
	gitDir, pal := filepath.Join(main, ".git"), filepath.Join(main, core.ConfigDir)
	empty := func(what string) {
		t.Helper()
		if entries, err := os.ReadDir(pal); err != nil || len(entries) != 0 {
			t.Errorf("%s: .pal %v %v, want an empty folder", what, entries, err)
		}
	}

	os.Remove(pal)
	got, err := Mounts(&core.SandboxConfig{}, main, main, nil)
	if want := []Mount{rw(main), ro(gitDir), ro(pal)}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("main checkout: %v %v, want %v", got, err, want)
	}
	empty("main checkout")

	os.Remove(pal)
	got, err = Mounts(&core.SandboxConfig{}, main, worktree, []string{root})
	want := []Mount{rw(worktree), rw(root), ro(gitDir), ro(pal), rw(filepath.Join(gitDir, "objects")), rw(filepath.Join(gitDir, "refs")),
		rw(filepath.Join(gitDir, "logs")), rw(filepath.Join(gitDir, "worktrees", "main.feat"))}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("allow-dir root: %v %v, want %v", got, err, want)
	}
	empty("allow-dir root")

	os.Remove(pal)
	if err := os.WriteFile(pal, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Mounts(&core.SandboxConfig{}, main, main, nil); err == nil || !strings.Contains(err.Error(), pal) {
		t.Errorf(".pal a file in the main checkout: %v", err)
	}
	if _, err := Mounts(&core.SandboxConfig{}, main, worktree, []string{root}); err == nil || !strings.Contains(err.Error(), pal) {
		t.Errorf(".pal a file, allow-dir root: %v", err)
	}
}

// fake answers container list with entries (id → status) and records the calls; fail makes the call with that verb
// fail.
func fake(t *testing.T, entries map[string]string, fail string) *[]string {
	t.Helper()
	calls, restore := Fake(func(cmd []string, _ string) (string, error) {
		if len(cmd) > 1 && cmd[1] == fail {
			return "", errors.New("container " + fail + ": boom")
		}
		if cmd[1] != "list" {
			return "", nil
		}
		var l []string
		for id, st := range entries {
			l = append(l, `{"status":"`+st+`","configuration":{"id":"`+id+`"}}`)
		}
		return "[" + strings.Join(l, ",") + "]", nil
	})
	t.Cleanup(restore)
	return calls
}

const list = "container list --all --format json"

func TestValidate(t *testing.T) {
	dir := t.TempDir()
	colon := filepath.Join(dir, "a:b")
	os.Mkdir(colon, 0o755)
	for name, tc := range map[string]struct {
		c    core.SandboxConfig
		want string
	}{
		"docker":         {core.SandboxConfig{Runtime: "docker", Image: "i"}, `sandbox: unknown runtime "docker" (only "apple")`},
		"no runtime":     {core.SandboxConfig{Image: "i"}, `sandbox: unknown runtime "" (only "apple")`},
		"no image":       {core.SandboxConfig{Runtime: "apple"}, "image"},
		"relative mount": {core.SandboxConfig{Runtime: "apple", Image: "i", Mounts: []string{"rel/dir"}}, "rel/dir"},
		"missing mount":  {core.SandboxConfig{Runtime: "apple", Image: "i", Mounts: []string{dir + "/nope"}}, dir + "/nope"},
		"colon mount":    {core.SandboxConfig{Runtime: "apple", Image: "i", Mounts: []string{colon}}, colon},
		"blank image":    {core.SandboxConfig{Runtime: "apple", Image: "  "}, "image"},
		"option image":   {core.SandboxConfig{Runtime: "apple", Image: "--volume=/:/host"}, "--volume=/:/host"},
		"option memory":  {core.SandboxConfig{Runtime: "apple", Image: "i", Memory: "--privileged"}, "--privileged"},
	} {
		calls := fake(t, nil, "")
		err := Ensure(&tc.c, "/x/main", dir, nil)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", name, err, tc.want)
		}
		if len(*calls) != 0 {
			t.Errorf("%s: calls %q, want none", name, *calls)
		}
	}
}

func TestEnsure(t *testing.T) {
	_, main, worktree := repo(t)
	state := t.TempDir()
	t.Setenv("XDG_STATE_HOME", state)
	const secret = "sk-sentinel=0123456789" // with a "=", to show the file holds it verbatim
	t.Setenv("PAL_TEST_SET", secret)
	os.Unsetenv("PAL_TEST_UNSET")
	name := Name(main, worktree)
	c := &core.SandboxConfig{Runtime: "apple", Image: "ubuntu:24.04", CPUs: 4, Memory: "8G",
		Env: []string{"PAL_TEST_SET", "PAL_TEST_UNSET"}}
	// ensure runs Ensure(c) with an unrelated container running, checking the env file while container run runs,
	// which fails with fail when it is set; path is the file's
	var path string
	ensure := func(fail string) (*[]string, error) {
		path = ""
		calls, restore := Fake(func(cmd []string, _ string) (string, error) {
			if cmd[1] != "run" {
				return `[{"status":"running","configuration":{"id":"other"}}]`, nil
			}
			for i, a := range cmd {
				if strings.Contains(a, secret) {
					t.Errorf("run argv holds the value: %q", a)
				}
				if a == "--env-file" && i+1 < len(cmd) {
					path = cmd[i+1]
				}
			}
			if fi, err := os.Stat(path); err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm() != 0o600 {
				t.Errorf("env file %q: %v %v, want a 0600 file", path, fi, err)
			}
			if b, err := os.ReadFile(path); err != nil || string(b) != "PAL_TEST_SET="+secret+"\n" {
				t.Errorf("env file: %q %v, want only PAL_TEST_SET", b, err)
			}
			if fail != "" {
				return "", errors.New(strings.Join(cmd, " ") + ": " + fail)
			}
			return "", nil
		})
		defer restore()
		err := Ensure(c, main, worktree, nil)
		if _, serr := os.Stat(path); path == "" || !errors.Is(serr, os.ErrNotExist) {
			t.Errorf("env file %q after the run: %v, want it gone", path, serr)
		}
		return calls, err
	}
	calls, err := ensure("")
	if err != nil {
		t.Fatal(err)
	}
	vol := func(p string) string { return "--volume " + p + ":" + p }
	rom := func(p string) string { return "--mount type=bind,source=" + p + ",target=" + p + ",readonly" }
	gitDir, pal := filepath.Join(main, ".git"), filepath.Join(main, core.ConfigDir)
	dir := filepath.Join(state, "pal", "sandboxes", name, "claude")
	run := "container run --detach --name " + name + " --cpus 4 --memory 8G --env-file " + path + " --env CLAUDE_CONFIG_DIR=" + dir + " " +
		strings.Join([]string{vol(worktree), rom(gitDir), rom(pal), vol(filepath.Join(gitDir, "objects")), vol(filepath.Join(gitDir, "refs")),
			vol(filepath.Join(gitDir, "logs")), vol(filepath.Join(gitDir, "worktrees", "main.feat")), vol(dir)}, " ") +
		" ubuntu:24.04 sleep infinity"
	if want := []string{list, run}; !reflect.DeepEqual(*calls, want) {
		t.Errorf("missing:\n got %q\nwant %q", *calls, want)
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() || fi.Mode().Perm() != 0o700 {
		t.Errorf("claude dir: %v %v, want a 0700 dir", fi, err)
	}

	bare := &core.SandboxConfig{Runtime: "apple", Image: "img"}
	calls = fake(t, nil, "")
	if err := Ensure(bare, main, main, nil); err != nil {
		t.Fatal(err)
	}
	mainDir := ClaudeDir(Name(main, main))
	if want := "container run --detach --name " + Name(main, main) + " --env CLAUDE_CONFIG_DIR=" + mainDir + " " + vol(main) + " " + rom(gitDir) + " " + rom(pal) + " " + vol(mainDir) + " img sleep infinity"; len(*calls) != 2 || (*calls)[1] != want {
		t.Errorf("no cpus, memory or env: %q, want %q", *calls, want)
	}

	for st, want := range map[string][]string{
		"stopped": {list, "container start " + name},
		"running": {list},
	} {
		calls = fake(t, map[string]string{name: st}, "")
		if err := Ensure(c, main, worktree, nil); err != nil || !reflect.DeepEqual(*calls, want) {
			t.Errorf("%s: %q %v, want %q", st, *calls, err, want)
		}
	}

	if _, err := ensure("boom"); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Errorf("run fails: %v", err)
	}

	// kit's error repeats the command line, and stderr may echo a value: neither shows the env values
	if _, err := ensure("bad token " + secret); err == nil || strings.Contains(err.Error(), secret) || !strings.Contains(err.Error(), "bad token") {
		t.Errorf("run fails with an env value: %v", err)
	}

	// a value with a line break can't be an env file's line: nothing runs, no file is left
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	const broken = "sk-line\nbreak-0123456789"
	t.Setenv("PAL_TEST_SET", broken)
	calls = fake(t, nil, "")
	if err := Ensure(c, main, worktree, nil); err == nil || !strings.Contains(err.Error(), "PAL_TEST_SET") || strings.Contains(err.Error(), "sk-line") || strings.Contains(err.Error(), "break-0123456789") {
		t.Errorf("line break: %v, want an error naming PAL_TEST_SET without its value", err)
	}
	if want := []string{list}; !reflect.DeepEqual(*calls, want) {
		t.Errorf("line break: calls %q, want %q", *calls, want)
	}
	if left, err := os.ReadDir(tmp); err != nil || len(left) != 0 {
		t.Errorf("line break: temp dir holds %v %v, want nothing", left, err)
	}

	if err := Ensure(nil, main, worktree, nil); err != nil {
		t.Errorf("no sandbox: %v", err)
	}
}

func TestEnsureSeedsClaudeConfig(t *testing.T) {
	_, main, worktree := repo(t)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	home := t.TempDir()
	t.Setenv("HOME", home)
	sentinel := `{"oauthAccount":{"emailAddress":"x@example.com"},"userID":"sentinel","projects":{"/other":{"hasTrustDialogAccepted":true}}}`
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(sentinel), 0o600); err != nil {
		t.Fatal(err)
	}
	hostDir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", hostDir)
	if err := os.WriteFile(filepath.Join(hostDir, ".claude.json"), []byte(sentinel), 0o600); err != nil {
		t.Fatal(err)
	}
	c := &core.SandboxConfig{Runtime: "apple", Image: "img"}
	for _, wt := range []string{worktree, main} {
		path := filepath.Join(ClaudeDir(Name(main, wt)), ".claude.json")
		var seen bool // the file is there when container run runs
		_, restore := Fake(func(cmd []string, _ string) (string, error) {
			if cmd[1] == "run" {
				_, err := os.Lstat(path)
				seen = err == nil
				return "", nil
			}
			return "[]", nil
		})
		err := Ensure(c, main, wt, nil)
		restore()
		if err != nil {
			t.Fatal(err)
		}
		if !seen {
			t.Errorf("%s: no .claude.json when container run runs", wt)
		}
		if fi, err := os.Lstat(path); err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm() != 0o600 {
			t.Errorf("%s: .claude.json %v %v, want a 0600 file", wt, fi, err)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var got map[string]any
		if err := json.Unmarshal(b, &got); err != nil {
			t.Fatal(err)
		}
		want := map[string]any{"hasCompletedOnboarding": true,
			"projects": map[string]any{filepath.Clean(wt): map[string]any{"hasTrustDialogAccepted": true}}}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: .claude.json %s, want %v", wt, b, want)
		}
	}
}

func TestEnsureSeedLeavesExisting(t *testing.T) {
	_, main, worktree := repo(t)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	c := &core.SandboxConfig{Runtime: "apple", Image: "img"}
	name := Name(main, worktree)
	dir := ClaudeDir(name)
	path := filepath.Join(dir, ".claude.json")
	ran := func(calls *[]string) bool {
		return len(*calls) == 2 && strings.HasPrefix((*calls)[1], "container run ")
	}

	// a file Claude wrote before the container was removed
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	const old = `{"userID":"kept"}`
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	calls := fake(t, nil, "")
	if err := Ensure(c, main, worktree, nil); err != nil || !ran(calls) {
		t.Errorf("existing file: %q %v, want container run", *calls, err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != old {
		t.Errorf("existing file: %q %v, want it unchanged", b, err)
	}

	// a link to a file outside the dir, and a dangling one: neither followed
	outside := t.TempDir()
	target, dangling := filepath.Join(outside, "target"), filepath.Join(outside, "dangling")
	if err := os.WriteFile(target, []byte("known"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, to := range []string{target, dangling} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(to, path); err != nil {
			t.Fatal(err)
		}
		calls = fake(t, nil, "")
		if err := Ensure(c, main, worktree, nil); err != nil || !ran(calls) {
			t.Errorf("link to %s: %q %v, want container run", to, *calls, err)
		}
		if fi, err := os.Lstat(path); err != nil || fi.Mode()&os.ModeSymlink == 0 {
			t.Errorf("link to %s: %v %v, want still a link", to, fi, err)
		}
	}
	if b, err := os.ReadFile(target); err != nil || string(b) != "known" {
		t.Errorf("link target: %q %v, want it unchanged", b, err)
	}
	if _, err := os.Lstat(dangling); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("dangling target: %v, want it not made", err)
	}
}

func TestEnsureSeedsOnlyNew(t *testing.T) {
	_, main, worktree := repo(t)
	c := &core.SandboxConfig{Runtime: "apple", Image: "img"}
	name := Name(main, worktree)
	for _, st := range []string{"stopped", "running"} {
		t.Setenv("XDG_STATE_HOME", t.TempDir())
		dir := ClaudeDir(name)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		fake(t, map[string]string{name: st}, "")
		if err := Ensure(c, main, worktree, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Lstat(filepath.Join(dir, ".claude.json")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s: .claude.json %v, want none", st, err)
		}
	}
}

func TestEnsureSeedFails(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes an unwritable dir")
	}
	_, main, worktree := repo(t)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	dir := ClaudeDir(Name(main, worktree))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	calls := fake(t, nil, "")
	if err := Ensure(&core.SandboxConfig{Runtime: "apple", Image: "img"}, main, worktree, nil); err == nil {
		t.Error("unwritable claude dir: no error")
	}
	for _, call := range *calls {
		if strings.HasPrefix(call, "container run ") {
			t.Errorf("unwritable claude dir: %q, want no container run", *calls)
		}
	}
}

func TestStopRemove(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	c := &core.SandboxConfig{Runtime: "apple", Image: "img"}
	main, worktree := "/x/pal", "/x/pal.feat"
	name := Name(main, worktree)
	dir := ClaudeDir(name)
	mkdir := func() {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	gone := func() bool { _, err := os.Stat(filepath.Dir(dir)); return os.IsNotExist(err) }
	for _, tc := range []struct {
		status       string // "" for none
		stop, remove []string
	}{
		{"running", []string{list, "container stop " + name}, []string{list, "container stop " + name, "container delete " + name}},
		{"stopped", []string{list}, []string{list, "container delete " + name}},
		{"", []string{list}, []string{list}},
	} {
		entries := map[string]string{"pal-pal-other": "running"}
		if tc.status != "" {
			entries[name] = tc.status
		}
		mkdir()
		calls := fake(t, entries, "")
		if err := Stop(c, main, worktree); err != nil || !reflect.DeepEqual(*calls, tc.stop) {
			t.Errorf("Stop %q: %q %v, want %q", tc.status, *calls, err, tc.stop)
		}
		if gone() {
			t.Errorf("Stop %q: the state dir is gone", tc.status)
		}
		calls = fake(t, entries, "")
		if err := Remove(c, main, worktree); err != nil || !reflect.DeepEqual(*calls, tc.remove) {
			t.Errorf("Remove %q: %q %v, want %q", tc.status, *calls, err, tc.remove)
		}
		if !gone() {
			t.Errorf("Remove %q: the state dir is still there", tc.status)
		}
	}
	mkdir()
	fake(t, map[string]string{name: "stopped"}, "delete")
	if err := Remove(c, main, worktree); err == nil || gone() {
		t.Errorf("delete fails: %v, the state dir gone: %v", err, gone())
	}
	calls := fake(t, nil, "")
	if Stop(nil, main, worktree) != nil || Remove(nil, main, worktree) != nil || len(*calls) != 0 {
		t.Errorf("no sandbox: calls %q", *calls)
	}
}

// Available asks container system status, and only that: success is a running runtime, any error none.
func TestAvailable(t *testing.T) {
	var fail error
	calls, restore := Fake(func([]string, string) (string, error) { return "", fail })
	defer restore()
	if !Available() || !reflect.DeepEqual(*calls, []string{"container system status"}) {
		t.Errorf("succeeding: calls %q", *calls)
	}
	fail = errors.New("apiserver is not running")
	if Available() {
		t.Error("failing: available")
	}
}

// list171 is `container list --all --format json` as container CLI 1.7.1 prints it (trimmed): status is an object.
const list171 = `[
{"configuration":{"id":"buildkit","image":{"reference":"ghcr.io/apple/container-builder-shim/builder:0.13.3"}},"id":"buildkit",
 "status":{"networks":[{"hostname":"buildkit","ipv4Address":"192.168.64.2/24","ipv4Gateway":"192.168.64.1","network":"default"}],"state":"running"}},
{"configuration":{"id":"pal-pal-pal.feat"},"id":"pal-pal-pal.feat",
 "status":{"networks":[{"hostname":"pal-pal-pal.feat","ipv4Address":"192.168.64.3/24","network":"default"}],"state":"running"}},
{"configuration":{"id":"pal-pal-pal.old"},"id":"pal-pal-pal.old","status":{"networks":[],"state":"stopped"}},
{"configuration":{"id":"pal-pal-pal.bare"},"id":"pal-pal-pal.bare","status":{"networks":[],"state":"running"}}
]`

func fakeList(t *testing.T, out string) *[]string {
	t.Helper()
	calls, restore := Fake(func(cmd []string, _ string) (string, error) { return out, nil })
	t.Cleanup(restore)
	return calls
}

func TestAddress(t *testing.T) {
	fakeList(t, list171)
	for name, want := range map[string]string{"pal-pal-pal.feat": "192.168.64.3", "buildkit": "192.168.64.2", "pal-pal-pal.old": "", "pal-none": ""} {
		if got, err := Address(name); err != nil || got != want {
			t.Errorf("Address(%s) = %q %v, want %q", name, got, err, want)
		}
	}
	if _, err := Address("pal-pal-pal.bare"); err == nil || !strings.Contains(err.Error(), "pal-pal-pal.bare") {
		t.Errorf("running without an address: %v", err)
	}
	// the status lookup Ensure and Stop use reads the same shape
	calls := fakeList(t, list171)
	c := &core.SandboxConfig{Runtime: "apple", Image: "img"}
	if err := Stop(c, "/x/pal", "/x/pal.feat"); err != nil || !reflect.DeepEqual(*calls, []string{list, "container stop pal-pal-pal.feat"}) {
		t.Errorf("Stop with 1.7.1 status: %q %v", *calls, err)
	}
}

func TestSpaces(t *testing.T) {
	fakeList(t, list171)
	got, err := Spaces()
	if want := []Container{{"pal-pal-pal.feat", "running", "192.168.64.3"}}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("Spaces: %+v %v, want %+v", got, err, want)
	}
}

func TestInterrupt(t *testing.T) {
	calls := fakeList(t, "")
	if err := Interrupt("pal-pal-pal.feat", 57); err != nil {
		t.Fatal(err)
	}
	if want := []string{"container exec pal-pal-pal.feat sh -c kill -INT 57"}; !reflect.DeepEqual(*calls, want) {
		t.Errorf("calls %q, want %q", *calls, want)
	}
}

func TestLook(t *testing.T) {
	out := "T local_address st uid\n" +
		"T 00000000:1068 0A 111\n" + // :4200 on IPv4
		"T 00000000000000000000000000000000:1068 0A 112\n" + // and IPv6, same pid
		"T 0100007F:1F90 01 113\n" + // an established connection: no listener
		"T 0100007F:1F91 0A 114\n" + // :8081, its own pid
		"P 1 0\nA 1 sleep\x00infinity\x00\nC 1 /\n" +
		"P 40 1\nA 40 npm\x00start\x00\nC 40 /x/pal.feat\n" +
		"P 57 40\nA 57 /usr/bin/node\x00server.js\x00\nwith a newline\nC 57 /x/pal.feat/web\nS 57 111\nS 57 112\nS 57 113\n" +
		"P 60 1\nA 60 python3\x00-m\x00http.server\x00\nC 60 /tmp/my dir\nS 60 114\n"
	calls, restore := Fake(func(cmd []string, _ string) (string, error) { return out, nil })
	defer restore()
	s, err := Look("pal-pal-pal.feat")
	if err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 1 || !strings.HasPrefix((*calls)[0], "container exec pal-pal-pal.feat sh -c ") {
		t.Errorf("calls %q", *calls)
	}
	if want := []Listener{{57, 4200}, {60, 8081}}; !reflect.DeepEqual(s.Listeners, want) {
		t.Errorf("listeners %+v, want %+v", s.Listeners, want)
	}
	want := map[int]Proc{
		1:  {0, "sleep infinity", "/"},
		40: {1, "npm start", "/x/pal.feat"},
		57: {40, "/usr/bin/node server.js", "/x/pal.feat/web"},
		60: {1, "python3 -m http.server", "/tmp/my dir"},
	}
	if !reflect.DeepEqual(s.Procs, want) {
		t.Errorf("procs %+v, want %+v", s.Procs, want)
	}
	if s.Command(57) != "node" {
		t.Errorf("Command(57) = %q", s.Command(57))
	}
}

// writeRecord writes a session record of claude in the sandbox name, started at start.
func writeRecord(t *testing.T, name, file string, start time.Time) string {
	t.Helper()
	dir := filepath.Join(ClaudeDir(name), "sessions")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, file)
	b := []byte(`{"pid":12,"sessionId":"s","status":"idle","startedAt":` + strconv.FormatInt(start.UnixMilli(), 10) + `}`)
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestExecOf(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	calls := fake(t, nil, "")
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.Local)
	type proc struct {
		command string
		start   time.Time
	}
	procs := map[int]proc{}
	defer FakeProcess(func(pid int) (string, time.Time, error) {
		p, ok := procs[pid]
		if !ok {
			return "", time.Time{}, errors.New("no such process")
		}
		return p.command, p.start, nil
	})()
	const prefix = "container exec -i -t -e TERM=x --workdir /a b/c "
	set := func(pid int, command string, start time.Time) { procs[pid] = proc{command, start} }

	set(1, prefix+"pal-r-s claude --model X", t0)
	if _, ok := ExecOf(1); ok {
		t.Error("no state dir: ok")
	}
	if err := os.MkdirAll(ClaudeDir("pal-r-s"), 0o700); err != nil {
		t.Fatal(err)
	}
	if e, ok := ExecOf(1); !ok || e != (Exec{Container: "pal-r-s", Agent: "claude"}) {
		t.Errorf("no record: %+v %v", e, ok)
	}

	writeRecord(t, "pal-r-s", "stale.json", t0.Add(-time.Minute))
	first := writeRecord(t, "pal-r-s", "first.json", t0.Add(5*time.Second))
	second := writeRecord(t, "pal-r-s", "second.json", t0.Add(60*time.Second))
	if e, ok := ExecOf(1); !ok || e != (Exec{Container: "pal-r-s", Agent: "claude", Record: first}) {
		t.Errorf("the first claude: %+v %v, want %s", e, ok, first)
	}
	set(2, prefix+"pal-r-s claude", t0.Add(50*time.Second))
	if e, ok := ExecOf(2); !ok || e.Record != second {
		t.Errorf("a claude started later: %+v %v, want %s", e, ok, second)
	}
	set(3, prefix+"pal-r-s claude", t0.Add(2*time.Minute))
	if e, ok := ExecOf(3); !ok || e.Record != "" {
		t.Errorf("no record started after it: %+v %v", e, ok)
	}

	set(4, prefix+"pal-r-s sh -c 'npm run dev'", t0)
	if e, ok := ExecOf(4); !ok || e != (Exec{Container: "pal-r-s"}) {
		t.Errorf("sh -c: %+v %v", e, ok)
	}
	set(5, prefix+"pal-r-s codex", t0)
	if e, ok := ExecOf(5); !ok || e != (Exec{Container: "pal-r-s", Agent: "codex"}) {
		t.Errorf("codex: %+v %v", e, ok)
	}
	set(6, "zsh", t0)
	if _, ok := ExecOf(6); ok {
		t.Error("zsh: ok")
	}
	set(7, prefix+"pal-r-other claude", t0)
	if _, ok := ExecOf(7); ok {
		t.Error("a container with no state dir: ok")
	}
	if _, ok := ExecOf(99); ok {
		t.Error("no process: ok")
	}
	if _, ok := ExecOf(0); ok {
		t.Error("pid 0: ok")
	}
	if len(*calls) != 0 {
		t.Errorf("container calls: %q", *calls)
	}
}

// An exec's --env-file path, with spaces in it or not, never passes for the container: even a word of it that names
// another sandbox's state dir is skipped.
func TestExecOfEnvFile(t *testing.T) {
	for _, state := range []string{t.TempDir(), filepath.Join(t.TempDir(), "my pal-other dir")} {
		t.Setenv("XDG_STATE_HOME", state)
		for _, name := range []string{"pal-r-s", "pal-other"} {
			if err := os.MkdirAll(ClaudeDir(name), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.Local)
		first := writeRecord(t, "pal-r-s", "first.json", t0.Add(5*time.Second))
		envFile := filepath.Join(stateDir("pal-r-s"), "env", "env-123")
		command := "container exec -i -t -e TERM=x --env-file " + envFile + " --workdir /a b/c pal-r-s claude --model X"
		defer FakeProcess(func(pid int) (string, time.Time, error) { return command, t0, nil })()
		if e, ok := ExecOf(1); !ok || e != (Exec{Container: "pal-r-s", Agent: "claude", Record: first}) {
			t.Errorf("%s: %+v %v", command, e, ok)
		}
	}
}

func TestContainerHelpers(t *testing.T) {
	var fail error
	calls, restore := Fake(func(cmd []string, _ string) (string, error) {
		if fail != nil {
			return "", fail
		}
		if cmd[len(cmd)-2] == "-c" {
			return `"2.1.5 (Claude Code)"`, nil
		}
		return "", nil
	})
	defer restore()
	if v, err := ClaudeVersion("pal-r-s"); v != "2.1.5" || err != nil {
		t.Errorf("ClaudeVersion: %q %v", v, err)
	}
	if err := Signal("pal-r-s", 12, "TERM"); err != nil || !Alive("pal-r-s", 12) {
		t.Errorf("Signal: %v", err)
	}
	want := []string{
		`container exec pal-r-s sh -c printf "\"%s\"" "$(claude --version)"`,
		"container exec pal-r-s kill -TERM 12",
		"container exec pal-r-s kill -0 12",
	}
	if !reflect.DeepEqual(*calls, want) {
		t.Errorf("calls:\n got %q\nwant %q", *calls, want)
	}
	fail = errors.New("container is not running")
	if _, err := ClaudeVersion("pal-r-s"); err == nil || Alive("pal-r-s", 12) {
		t.Errorf("failing: %v", err)
	}
}

// psProcess reads this test's own process: its command line, and a start time that is not in the future.
func TestPsProcess(t *testing.T) {
	command, start, err := psProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(command, filepath.Base(os.Args[0])) {
		t.Errorf("command %q, want it to name %s", command, os.Args[0])
	}
	if since := time.Since(start); since < -time.Second || since > time.Hour {
		t.Errorf("start %v, %v ago", start, since)
	}
}

// A sessions dir the container made a link (to the host's records, say) has no records.
func TestSessionsLinked(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	elsewhere := t.TempDir()
	if err := os.WriteFile(filepath.Join(elsewhere, "1.json"), []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(ClaudeDir("pal-r-s"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(ClaudeDir("pal-r-s"), "sessions")); err != nil {
		t.Fatal(err)
	}
	if got := Sessions("pal-r-s"); len(got) != 0 {
		t.Errorf("linked sessions: %q", got)
	}
}

// Ensure records a linked worktree's git dir on the host, outside every mount, and refuses a worktree whose .git file
// names another one since, or a main checkout with extensions.worktreeConfig, before any container starts.
func TestEnsureRecordsGitDir(t *testing.T) {
	_, main, worktree := repo(t)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	c := &core.SandboxConfig{Runtime: "apple", Image: "img"}
	name := Name(main, worktree)
	gitDir := filepath.Join(main, ".git", "worktrees", "main.feat")
	fake(t, nil, "")
	if err := Ensure(c, main, worktree, nil); err != nil {
		t.Fatal(err)
	}
	path := core.GitRecordPath(name)
	fi, err := os.Stat(path)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("record: %v %v, want a 0600 file", fi, err)
	}
	r, err := core.ReadGitRecord(name)
	if err != nil || r == nil || r.Main != main || r.Worktree != worktree || r.GitDir != gitDir {
		t.Errorf("record %+v %v, want %s %s %s", r, err, main, worktree, gitDir)
	}
	mounts, err := Mounts(c, main, worktree, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range append(mounts, Mount{Path: ClaudeDir(name)}) {
		if core.Within(path, m.Path) {
			t.Errorf("record %s is inside mount %s", path, m.Path)
		}
	}

	// the container is running: the record is written all the same
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	fake(t, map[string]string{name: "running"}, "")
	if err := Ensure(c, main, worktree, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("running: no record: %v", err)
	}

	// the .git file now names another worktree's git dir
	other := filepath.Join(filepath.Dir(main), "main.other")
	git(t, main, "worktree", "add", "-q", "-b", "other", other)
	if err := os.WriteFile(filepath.Join(worktree, ".git"), []byte("gitdir: "+filepath.Join(main, ".git", "worktrees", "main.other")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, st := range []string{"", "stopped"} {
		entries := map[string]string{}
		if st != "" {
			entries[name] = st
		}
		calls := fake(t, entries, "")
		err := Ensure(c, main, worktree, nil)
		if err == nil || !strings.Contains(err.Error(), worktree) || !strings.Contains(err.Error(), "no longer names the git dir recorded") {
			t.Errorf("%q: %v, want refused", st, err)
		}
		if len(*calls) != 0 {
			t.Errorf("%q: calls %q, want none", st, *calls)
		}
	}
	if r, _ := core.ReadGitRecord(name); r == nil || r.GitDir != gitDir {
		t.Errorf("record changed: %+v", r)
	}

	fake(t, nil, "")
	if err := Remove(c, main, worktree); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("Remove left the record: %v", err)
	}
}

// The first record holds the worktree's branch, read from its HEAD; later ones carry it over, whatever HEAD says by
// then (the container can write it). A detached HEAD records none.
func TestEnsureRecordsBranch(t *testing.T) {
	_, main, worktree := repo(t)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	c := &core.SandboxConfig{Runtime: "apple", Image: "img"}
	name := Name(main, worktree)
	gitDir := filepath.Join(main, ".git", "worktrees", "main.feat")
	fake(t, nil, "")
	if err := Ensure(c, main, worktree, nil); err != nil {
		t.Fatal(err)
	}
	if r, err := core.ReadGitRecord(name); err != nil || r == nil || r.Branch != "feat" {
		t.Fatalf("first record %+v %v, want branch feat", r, err)
	}

	git(t, main, "branch", "other")
	if err := os.WriteFile(filepath.Join(gitDir, "HEAD"), []byte("ref: refs/heads/other\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fake(t, map[string]string{name: "stopped"}, "")
	if err := Ensure(c, main, worktree, nil); err != nil {
		t.Fatal(err)
	}
	if r, err := core.ReadGitRecord(name); err != nil || r == nil || r.Branch != "feat" {
		t.Errorf("record after HEAD moved %+v %v, want branch feat still", r, err)
	}

	_, main, worktree = repo(t)
	t.Setenv("XDG_STATE_HOME", t.TempDir()) // the container's name is the same as before
	name = Name(main, worktree)
	git(t, worktree, "checkout", "-q", "--detach")
	fake(t, nil, "")
	if err := Ensure(c, main, worktree, nil); err != nil {
		t.Fatal(err)
	}
	if r, err := core.ReadGitRecord(name); err != nil || r == nil || r.Branch != "" {
		t.Errorf("detached: record %+v %v, want no branch", r, err)
	}

	// a container made before records were, with none yet: its HEAD may be the container's, so no branch
	_, main, worktree = repo(t)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	name = Name(main, worktree)
	for _, st := range []string{"stopped", "running"} {
		os.Remove(core.GitRecordPath(name))
		fake(t, map[string]string{name: st}, "")
		if err := Ensure(c, main, worktree, nil); err != nil {
			t.Fatal(err)
		}
		if r, err := core.ReadGitRecord(name); err != nil || r == nil || r.Branch != "" {
			t.Errorf("container %s: record %+v %v, want no branch", st, r, err)
		}
	}
}

// A main checkout gets a record of the checkout, which is no git record: git there stays unpinned.
func TestEnsureRecordsMainCheckout(t *testing.T) {
	_, main, _ := repo(t)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	c := &core.SandboxConfig{Runtime: "apple", Image: "img"}
	name := Name(main, main)
	fake(t, nil, "")
	if err := Ensure(c, main, main, nil); err != nil {
		t.Fatal(err)
	}
	path := core.CheckoutRecordPath(name)
	fi, err := os.Stat(path)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("record: %v %v, want a 0600 file", fi, err)
	}
	if got, err := core.ReadCheckoutRecord(name); err != nil || got != main {
		t.Errorf("record %q %v, want %s", got, err, main)
	}
	mounts, err := Mounts(c, main, main, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range append(mounts, Mount{Path: ClaudeDir(name)}) {
		if core.Within(path, m.Path) {
			t.Errorf("record %s is inside mount %s", path, m.Path)
		}
	}

	// the container is running: the record is written all the same
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	fake(t, map[string]string{name: "running"}, "")
	if err := Ensure(c, main, main, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("running: no record: %v", err)
	}

	if r, err := core.ReadGitRecord(name); r != nil || err != nil {
		t.Errorf("git record %+v %v, want none", r, err)
	}
	if r, err := core.RecordFor(main); r != nil || err != nil {
		t.Errorf("RecordFor(main) %+v %v, want none", r, err)
	}
	if _, err := core.Worktrees(main); err != nil {
		t.Errorf("Worktrees: %v", err)
	}
}

func TestEnsureRefusesWorktreeConfig(t *testing.T) {
	_, main, worktree := repo(t)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	git(t, main, "config", "extensions.worktreeConfig", "true")
	calls := fake(t, nil, "")
	err := Ensure(&core.SandboxConfig{Runtime: "apple", Image: "img"}, main, worktree, nil)
	if err == nil || !strings.Contains(err.Error(), "extensions.worktreeConfig") {
		t.Errorf("Ensure: %v, want an error naming extensions.worktreeConfig", err)
	}
	if len(*calls) != 0 {
		t.Errorf("calls %q, want none", *calls)
	}
	if _, err := os.Stat(core.GitRecordPath(Name(main, worktree))); !os.IsNotExist(err) {
		t.Errorf("record written: %v", err)
	}
}
