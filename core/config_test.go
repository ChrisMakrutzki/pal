package core

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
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

func TestSandboxConfig(t *testing.T) {
	f := filepath.Join(t.TempDir(), "config.toml")
	_ = os.WriteFile(f, []byte(`[sandbox]
runtime = "apple"
image = "ubuntu:24.04"
cpus = 4
memory = "8G"
env = ["ANTHROPIC_API_KEY", "GH_TOKEN"]
mounts = ["~/notes", "/opt/data"]
`), 0o644)
	c, err := ReadConfig(f)
	want := SandboxConfig{Runtime: "apple", Image: "ubuntu:24.04", CPUs: 4, Memory: "8G",
		Env: []string{"ANTHROPIC_API_KEY", "GH_TOKEN"}, Mounts: []string{"~/notes", "/opt/data"}}
	if err != nil || c.Sandbox == nil || !reflect.DeepEqual(*c.Sandbox, want) {
		t.Fatalf("got %+v %v", c.Sandbox, err)
	}
	_ = os.WriteFile(f, []byte("[sandbox]\n"), 0o644)
	if c, err := ReadConfig(f); err != nil || c.Sandbox == nil {
		t.Errorf("empty table: %+v %v, want an empty sandbox", c.Sandbox, err)
	}
	_ = os.WriteFile(f, []byte("issues_repo = \"o/r\"\n"), 0o644)
	if c, err := ReadConfig(f); err != nil || c.Sandbox != nil {
		t.Errorf("no table: %+v %v, want nil", c.Sandbox, err)
	}
}

func TestConfigPathOnlyPal(t *testing.T) {
	dir := t.TempDir()
	legacy := filepath.Join(dir, ".wtspace", "config.toml")
	os.MkdirAll(filepath.Dir(legacy), 0o755)
	os.WriteFile(legacy, []byte("issues_repo = \"a/old\"\n"), 0o644)
	if got, err := ConfigPath(dir); got != "" || err != nil {
		t.Fatalf(".wtspace is no longer read: %q %v", got, err)
	}
	current := filepath.Join(dir, ConfigDir, "config.toml")
	os.MkdirAll(filepath.Dir(current), 0o755)
	os.WriteFile(current, []byte("issues_repo = \"a/new\"\n"), 0o644)
	if c, err := LoadConfig(dir); err != nil || c.IssuesRepo != "a/new" {
		t.Errorf("LoadConfig: %+v %v", c, err)
	}
}

// A worktree's own .pal is read only when the main checkout's config has no [sandbox], and never for [sandbox].
func TestConfigFileWorktree(t *testing.T) {
	const sandboxed = "[sandbox]\nruntime = \"apple\"\nimage = \"img\"\n"
	write := func(f, s string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	type setup func(main, wt string)
	mainCfg := func(cfg string) setup {
		return func(main, _ string) { write(filepath.Join(main, ConfigDir, "config.toml"), cfg) }
	}
	ownCfg := func(cfg string) setup {
		return func(_, wt string) { write(filepath.Join(wt, ConfigDir, "config.toml"), cfg) }
	}
	linkTo := func(target func(main string) string) setup {
		return func(main, wt string) {
			if err := os.Symlink(target(main), filepath.Join(wt, ConfigDir)); err != nil {
				t.Fatal(err)
			}
		}
	}
	ownLink := func(target string) setup {
		return func(_, wt string) {
			os.Mkdir(filepath.Join(wt, ConfigDir), 0o755)
			if err := os.Symlink(target, filepath.Join(wt, ConfigDir, "config.toml")); err != nil {
				t.Fatal(err)
			}
		}
	}
	shared := linkTo(func(main string) string { return filepath.Join(main, ConfigDir) })
	elsewhere := func(main, wt string) {
		other := filepath.Join(filepath.Dir(wt), "other")
		write(filepath.Join(other, "config.toml"), "issues_repo = \"o/r\"\n")
		linkTo(func(string) string { return other })(main, wt)
	}
	for _, tc := range []struct {
		name  string
		setup []setup
		want  string // "main", "worktree" or "" for no file
		err   string // part of the error; "" for none
	}{
		{"sandboxed, linked", []setup{mainCfg(sandboxed), shared}, "main", ""},
		{"sandboxed, no .pal", []setup{mainCfg(sandboxed)}, "main", ""},
		{"sandboxed, own dir", []setup{mainCfg(sandboxed), ownCfg("issues_repo = \"o/r\"\n")}, "", "/.pal is not a link to "},
		{"sandboxed, link elsewhere", []setup{mainCfg(sandboxed), elsewhere}, "", "/.pal is not a link to "},
		{"not sandboxed, own config", []setup{mainCfg("issues_repo = \"a/b\"\n"), ownCfg("issues_repo = \"o/r\"\n")}, "worktree", ""},
		{"no main config, own config", []setup{ownCfg("issues_repo = \"o/r\"\n")}, "worktree", ""},
		{"own .pal without config", []setup{mainCfg("issues_repo = \"a/b\"\n"), func(_, wt string) { os.Mkdir(filepath.Join(wt, ConfigDir), 0o755) }}, "main", ""},
		{"not sandboxed, own [sandbox]", []setup{mainCfg("issues_repo = \"a/b\"\n"), ownCfg(sandboxed)}, "", "[sandbox] is read only from the main checkout"},
		{"not sandboxed, own broken", []setup{mainCfg("issues_repo = \"a/b\"\n"), ownCfg("not = = toml\n")}, "", "config.toml"},
		{"main broken", []setup{mainCfg("not = = toml\n"), ownCfg("issues_repo = \"o/r\"\n")}, "", "config.toml"},
		{"not sandboxed, own config loop", []setup{mainCfg("issues_repo = \"a/b\"\n"), ownLink("config.toml")}, "", "config.toml"},
		{"own .pal is a file", []setup{mainCfg("issues_repo = \"a/b\"\n"), func(_, wt string) { write(filepath.Join(wt, ConfigDir), "") }}, "main", ""},
		{"own config dangling link", []setup{mainCfg("issues_repo = \"a/b\"\n"), ownLink("missing.toml")}, "main", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			main, wt := filepath.Join(dir, "main"), filepath.Join(dir, "wt")
			os.Mkdir(main, 0o755)
			os.Mkdir(wt, 0o755)
			for _, s := range tc.setup {
				s(main, wt)
			}
			got, err := ConfigFile(wt, main)
			want := map[string]string{"main": filepath.Join(main, ConfigDir, "config.toml"),
				"worktree": filepath.Join(wt, ConfigDir, "config.toml")}[tc.want]
			if tc.err == "" && (err != nil || got != want) {
				t.Errorf("got %q %v, want %q", got, err, want)
			}
			if tc.err != "" && (err == nil || !strings.Contains(err.Error(), tc.err) || got != "") {
				t.Errorf("got %q %v, want an error with %q", got, err, tc.err)
			}
			if strings.Contains(tc.err, ".pal is not a link") && !strings.Contains(err.Error(), ShortPath(filepath.Join(wt, ConfigDir))) {
				t.Errorf("error doesn't name the worktree's .pal: %v", err)
			}
		})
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
