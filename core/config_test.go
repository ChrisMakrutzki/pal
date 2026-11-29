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
