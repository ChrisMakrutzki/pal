package core

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestLoadConfig(t *testing.T) {
	dir := t.TempDir()
	if err := exec.Command("git", "-C", dir, "init", "-q").Run(); err != nil {
		t.Skip("no git")
	}
	if c, err := LoadConfig(dir); err != nil || len(c.Run) != 0 {
		t.Fatalf("missing config: %v %v", c, err)
	}
	_ = os.MkdirAll(filepath.Join(dir, ConfigDir), 0o755)
	f := filepath.Join(dir, ConfigDir, "config.toml")
	_ = os.WriteFile(f, []byte(`issues_repo = "o/r"
[[run]]
name = "web"
command = "npm start"
port_file = ".port"
[[actions]]
name = "x"
command = "y"
`), 0o644)
	c, err := LoadConfig(dir)
	if err != nil || c.IssuesRepo != "o/r" || len(c.Run) != 1 || c.Run[0].PortFile != ".port" {
		t.Fatalf("got %+v %v", c, err)
	}
	_ = os.WriteFile(f, []byte("[[run]\n"), 0o644)
	if _, err := LoadConfig(dir); err == nil {
		t.Fatal("broken config: want error")
	}
}

func TestConfigPathOnlyPal(t *testing.T) {
	dir := t.TempDir()
	legacy := filepath.Join(dir, ".wtspace", "config.toml")
	os.MkdirAll(filepath.Dir(legacy), 0o755)
	os.WriteFile(legacy, []byte("issues_repo = \"a/old\"\n"), 0o644)
	if got := ConfigPath(dir); got != "" {
		t.Fatalf(".wtspace is no longer read: %q", got)
	}
	current := filepath.Join(dir, ConfigDir, "config.toml")
	os.MkdirAll(filepath.Dir(current), 0o755)
	os.WriteFile(current, []byte("issues_repo = \"a/new\"\n"), 0o644)
	if c, err := LoadConfig(dir); err != nil || c.IssuesRepo != "a/new" {
		t.Errorf("LoadConfig: %+v %v", c, err)
	}
}

// A linked worktree's own config counts only when git does not track it (nor .pal itself); a tracked one, or one git
// can't vouch for, falls back to the main checkout's.
func TestConfigFileWorktree(t *testing.T) {
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.email=t@t", "-c", "user.name=t", "-c", "commit.gpgsign=false", "-c", "init.defaultBranch=main"}, args...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write := func(f, s string) {
		t.Helper()
		os.MkdirAll(filepath.Dir(f), 0o755)
		if err := os.WriteFile(f, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// repo is a main checkout with a linked worktree on branch feat, and their config paths.
	repo := func() (main, wt, mainCfg, ownCfg string) {
		t.Helper()
		root, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		main, wt = filepath.Join(root, "repo"), filepath.Join(root, "repo.feat")
		git(root, "init", "-q", main)
		git(main, "commit", "-q", "--allow-empty", "-m", "base")
		git(main, "worktree", "add", "-q", "-b", "feat", wt)
		return main, wt, filepath.Join(main, ConfigDir, "config.toml"), filepath.Join(wt, ConfigDir, "config.toml")
	}

	main, wt, mainCfg, ownCfg := repo()
	if got := ConfigFile(wt, main); got != "" {
		t.Errorf("none: %q", got)
	}
	write(mainCfg, "issues_repo = \"a/b\"\n")
	if got := ConfigFile(wt, main); got != mainCfg {
		t.Errorf("main only: %q, want %q", got, mainCfg)
	}
	write(ownCfg, "issues_repo = \"o/r\"\n")
	if got := ConfigFile(wt, main); got != ownCfg {
		t.Errorf("untracked own: %q, want %q", got, ownCfg)
	}
	git(wt, "add", ConfigDir)
	if got := ConfigFile(wt, main); got != mainCfg {
		t.Errorf("staged own: %q, want %q", got, mainCfg)
	}
	git(wt, "commit", "-q", "-m", "config")
	if got := ConfigFile(wt, main); got != mainCfg {
		t.Errorf("committed own: %q, want %q", got, mainCfg)
	}
	os.Remove(mainCfg)
	if got := ConfigFile(wt, main); got != "" {
		t.Errorf("committed own, no main: %q, want none", got)
	}

	// .pal a committed symlink to a committed directory: ls-files names .pal, not .pal/config.toml.
	main, wt, mainCfg, ownCfg = repo()
	write(mainCfg, "issues_repo = \"a/b\"\n")
	write(filepath.Join(wt, "cfg", "config.toml"), "issues_repo = \"o/r\"\n")
	if err := os.Symlink("cfg", filepath.Join(wt, ConfigDir)); err != nil {
		t.Fatal(err)
	}
	git(wt, "add", "cfg", ConfigDir)
	git(wt, "commit", "-q", "-m", "config")
	if got := ConfigFile(wt, main); got != mainCfg {
		t.Errorf("committed .pal symlink: %q, want %q", got, mainCfg)
	}

	// .PAL committed on a case-insensitive file system, where .pal/config.toml reads it.
	main, wt, mainCfg, ownCfg = repo()
	write(mainCfg, "issues_repo = \"a/b\"\n")
	write(filepath.Join(wt, ".PAL", "config.toml"), "issues_repo = \"o/r\"\n")
	if _, err := os.Stat(ownCfg); err == nil {
		git(wt, "add", ".PAL")
		git(wt, "commit", "-q", "-m", "config")
		if got := ConfigFile(wt, main); got != mainCfg {
			t.Errorf("committed .PAL: %q, want %q", got, mainCfg)
		}
	} else {
		t.Log("case-sensitive file system: skipping the .PAL case")
	}

	// .pal an untracked symlink to the main checkout's, as Prepare makes it.
	main, wt, mainCfg, ownCfg = repo()
	write(mainCfg, "issues_repo = \"a/b\"\n")
	if err := os.Symlink(filepath.Join(main, ConfigDir), filepath.Join(wt, ConfigDir)); err != nil {
		t.Fatal(err)
	}
	if got := ConfigFile(wt, main); got != ownCfg {
		t.Errorf("linked .pal: %q, want %q", got, ownCfg)
	}
	if b, err := os.ReadFile(ownCfg); err != nil || string(b) != "issues_repo = \"a/b\"\n" {
		t.Errorf("linked .pal reads %q %v, want the main checkout's", b, err)
	}

	// The main checkout's own config counts even when tracked.
	main, _, mainCfg, _ = repo()
	write(mainCfg, "issues_repo = \"a/b\"\n")
	git(main, "add", ConfigDir)
	git(main, "commit", "-q", "-m", "config")
	if got := ConfigFile(main, main); got != mainCfg {
		t.Errorf("main checkout, tracked: %q, want %q", got, mainCfg)
	}

	// git fails in a worktree that isn't a repository: its config is not trusted.
	notRepo := t.TempDir()
	write(filepath.Join(notRepo, ConfigDir, "config.toml"), "issues_repo = \"o/r\"\n")
	if got := ConfigFile(notRepo, main); got != mainCfg {
		t.Errorf("git fails: %q, want %q", got, mainCfg)
	}
}

// In a bare or --separate-git-dir repository Locate makes a linked worktree its own main checkout; its config still
// counts only when git does not track it, and with no separate main checkout to fall back to, a tracked one gives none.
func TestConfigFileLinkedOwnMain(t *testing.T) {
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.email=t@t", "-c", "user.name=t", "-c", "commit.gpgsign=false", "-c", "init.defaultBranch=main"}, args...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write := func(f, s string) {
		t.Helper()
		os.MkdirAll(filepath.Dir(f), 0o755)
		if err := os.WriteFile(f, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	tempRoot := func() string {
		t.Helper()
		root, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return root
	}
	// bare is a bare repository repo.git with a linked worktree on branch feat.
	bare := func() (wt string) {
		t.Helper()
		root := tempRoot()
		src := filepath.Join(root, "src")
		git(root, "init", "-q", src)
		git(src, "commit", "-q", "--allow-empty", "-m", "base")
		git(root, "clone", "-q", "--bare", src, "repo.git")
		wt = filepath.Join(root, "repo.feat")
		git(filepath.Join(root, "repo.git"), "worktree", "add", "-q", "-b", "feat", wt)
		return wt
	}
	// separate is a repository whose git dir is repo.gitdir, its main worktree repo, and a linked worktree on feat.
	separate := func() (main, wt string) {
		t.Helper()
		root := tempRoot()
		main, wt = filepath.Join(root, "repo"), filepath.Join(root, "repo.feat")
		git(root, "init", "-q", "--separate-git-dir", filepath.Join(root, "repo.gitdir"), main)
		git(main, "commit", "-q", "--allow-empty", "-m", "base")
		git(main, "worktree", "add", "-q", "-b", "feat", wt)
		return main, wt
	}
	// check asserts the layout (wt is its own main checkout) and the config both ConfigFile and ConfigPath pick.
	check := func(name, wt, want string) {
		t.Helper()
		worktree, main, ok := Locate(wt)
		if !ok || worktree != wt || main != wt {
			t.Fatalf("%s: Locate(%q) = %q %q %v, want the worktree its own main checkout", name, wt, worktree, main, ok)
		}
		if got := ConfigFile(worktree, main); got != want {
			t.Errorf("%s: ConfigFile = %q, want %q", name, got, want)
		}
		if got := ConfigPath(wt); got != want {
			t.Errorf("%s: ConfigPath = %q, want %q", name, got, want)
		}
	}

	wt := bare()
	ownCfg := filepath.Join(wt, ConfigDir, "config.toml")
	check("bare, none", wt, "")
	write(ownCfg, "issues_repo = \"o/r\"\n")
	check("bare, untracked own", wt, ownCfg)
	git(wt, "add", ConfigDir)
	check("bare, staged own", wt, "")
	git(wt, "commit", "-q", "-m", "config")
	check("bare, committed own", wt, "")

	// .pal a committed symlink to a committed directory.
	wt = bare()
	write(filepath.Join(wt, "cfg", "config.toml"), "issues_repo = \"o/r\"\n")
	if err := os.Symlink("cfg", filepath.Join(wt, ConfigDir)); err != nil {
		t.Fatal(err)
	}
	git(wt, "add", "cfg", ConfigDir)
	git(wt, "commit", "-q", "-m", "config")
	check("bare, committed .pal symlink", wt, "")

	main, wt := separate()
	ownCfg = filepath.Join(wt, ConfigDir, "config.toml")
	mainCfg := filepath.Join(main, ConfigDir, "config.toml")
	check("separate, none", wt, "")
	write(ownCfg, "issues_repo = \"o/r\"\n")
	check("separate, untracked own", wt, ownCfg)
	write(mainCfg, "issues_repo = \"a/b\"\n")
	git(wt, "add", ConfigDir)
	check("separate, staged own", wt, "")
	git(wt, "commit", "-q", "-m", "config")
	check("separate, committed own", wt, "")

	// The main worktree's own config counts even when tracked.
	git(main, "add", ConfigDir)
	git(main, "commit", "-q", "-m", "config")
	check("separate, main worktree, tracked", main, mainCfg)
}

// A table pal no longer reads changes nothing: the config still reads, and IgnoredTables warns about it.
func TestConfigIgnoredTables(t *testing.T) {
	f := filepath.Join(t.TempDir(), "config.toml")
	os.WriteFile(f, []byte("[sandbox]\nimage = \"x\"\n\n[[run]]\nname = \"web\"\ncommand = \"npm start\"\nport = 4200\n"), 0o644)
	c, err := ReadConfig(f)
	if err != nil || len(c.Run) != 1 || c.Run[0] != (RunConfig{Name: "web", Command: "npm start", Port: 4200}) {
		t.Fatalf("ReadConfig: %+v %v", c, err)
	}
	want := ShortPath(f) + ": [sandbox] is no longer supported and is ignored: spaces, agents, run configurations and tab commands run on the host"
	if got := IgnoredTables(f); len(got) != 1 || got[0] != want {
		t.Errorf("IgnoredTables = %q, want %q", got, want)
	}
	os.WriteFile(f, []byte("[[run]]\nname = \"web\"\ncommand = \"npm start\"\n"), 0o644)
	if got := IgnoredTables(f); got != nil {
		t.Errorf("without the table: %q", got)
	}
	if got := IgnoredTables(""); got != nil {
		t.Errorf("no file: %q", got)
	}
}

func TestProjectsRoot(t *testing.T) {
	home, _ := os.UserHomeDir()
	for _, tc := range []struct{ env, want string }{
		{"", filepath.Join(home, "projects")},
		{"/srv/code", "/srv/code"},
		{"~/src", home + "/src"},
	} {
		t.Setenv("PAL_PROJECTS", tc.env)
		if got := ProjectsRoot(); got != tc.want {
			t.Errorf("PAL_PROJECTS=%q: ProjectsRoot() = %q, want %q", tc.env, got, tc.want)
		}
	}
}
