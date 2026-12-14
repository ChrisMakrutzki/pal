package core

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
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
