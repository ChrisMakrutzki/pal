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

// A worktree's own .pal/config.toml comes first; without one, the main checkout's.
func TestConfigFileWorktree(t *testing.T) {
	dir := t.TempDir()
	main, wt := filepath.Join(dir, "main"), filepath.Join(dir, "wt")
	mainCfg, ownCfg := filepath.Join(main, ConfigDir, "config.toml"), filepath.Join(wt, ConfigDir, "config.toml")
	os.MkdirAll(wt, 0o755)
	if got := ConfigFile(wt, main); got != "" {
		t.Errorf("none: %q", got)
	}
	os.MkdirAll(filepath.Dir(mainCfg), 0o755)
	os.WriteFile(mainCfg, []byte("issues_repo = \"a/b\"\n"), 0o644)
	if got := ConfigFile(wt, main); got != mainCfg {
		t.Errorf("main only: %q, want %q", got, mainCfg)
	}
	os.MkdirAll(filepath.Dir(ownCfg), 0o755)
	os.WriteFile(ownCfg, []byte("issues_repo = \"o/r\"\n"), 0o644)
	if got := ConfigFile(wt, main); got != ownCfg {
		t.Errorf("own: %q, want %q", got, ownCfg)
	}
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
