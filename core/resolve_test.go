package core

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseTarget(t *testing.T) {
	home, _ := os.UserHomeDir()
	tests := []struct {
		in   string
		want Target
		bad  bool
	}{
		{"pr:123", Target{"pr", "123", ""}, false},
		{"pr:#123", Target{"pr", "123", ""}, false},
		{"issue:45", Target{"issue", "45", ""}, false},
		{"new:feature/x", Target{"new", "feature/x", ""}, false},
		{"branch:fix/y-#3", Target{"branch", "fix/y-#3", ""}, false},
		{"fix/y", Target{"branch", "fix/y", ""}, false},
		{"https://github.com/o/r/pull/77", Target{"pr", "77", "o/r"}, false},
		{"https://github.com/o/r/issues/8#issuecomment-1", Target{"issue", "8", "o/r"}, false},
		{"~", Target{"path", home, ""}, false},
		{"pr:abc", Target{}, true},
		{"new:", Target{}, true},
		{"", Target{}, true},
		{"/definitely/not/here", Target{}, true},
	}
	for _, tt := range tests {
		got, err := ParseTarget(tt.in)
		if (err != nil) != tt.bad || got != tt.want {
			t.Errorf("ParseTarget(%q) = %v, %v; want %v, bad=%v", tt.in, got, err, tt.want, tt.bad)
		}
	}
}

func TestSlug(t *testing.T) {
	if got := slug("Fix: the Login Bug!!", 30); got != "fix-the-login-bug" {
		t.Errorf("slug = %q", got)
	}
	if got := slug("a very long title that goes on and on", 10); got != "a-very-lon" {
		t.Errorf("slug cut = %q", got)
	}
}

func TestCheckoutFor(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	repo := func(name, origin, issuesRepo string) string {
		dir := filepath.Join(home, "projects", name)
		if err := os.MkdirAll(filepath.Join(dir, ConfigDir), 0o755); err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", origin}} {
			if _, err := Run(dir, "git", args...); err != nil {
				t.Fatal(err)
			}
		}
		if issuesRepo != "" {
			cfg := "issues_repo = \"" + issuesRepo + "\"\n"
			if err := os.WriteFile(filepath.Join(dir, ConfigDir, "config.toml"), []byte(cfg), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	app := repo("app", "git@github.com:acme/app.git", "acme/tracker")
	lib := repo("lib", "https://github.com/acme/lib", "")
	tests := []struct {
		from string
		t    Target
		want string // "" for an error
	}{
		{app, Target{Kind: "pr", Key: "1"}, app},                          // no URL: where it was asked
		{app, Target{Kind: "pr", Key: "1", Repo: "acme/app"}, app},        // its own
		{app, Target{Kind: "pr", Key: "1", Repo: "Acme/Lib"}, lib},        // another project's
		{lib, Target{Kind: "issue", Key: "2", Repo: "acme/tracker"}, app}, // the project that takes its issues there
		{lib, Target{Kind: "pr", Key: "2", Repo: "acme/tracker"}, ""},     // a PR is not an issue
		{home, Target{Kind: "pr", Key: "3", Repo: "acme/app"}, app},       // from outside any repository
		{app, Target{Kind: "pr", Key: "3", Repo: "acme/nowhere"}, ""},
	}
	for _, tt := range tests {
		got, err := CheckoutFor(tt.from, tt.t)
		if got != tt.want || (err == nil) != (tt.want != "") {
			t.Errorf("CheckoutFor(%s, %+v) = %q, %v; want %q", filepath.Base(tt.from), tt.t, got, err, tt.want)
		}
	}
}
