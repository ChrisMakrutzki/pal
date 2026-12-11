package pal

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ChrisMakrutzki/pal/host"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLoadUserAndProject(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	write(t, filepath.Join(cfg, "pal", "commands", "mine.toml"), `
[[commands]]
name = "pr review"
description = "review a PR"
steps = ["space.open pr:$pr --agent claude --task 'Review $pr'"]
[[commands.args]]
name = "pr"
complete = "pr"

[[commands]]
name = "broken"
steps = ["no.such.step"]

[[commands]]
name = "greet"
steps = ["sh echo user"]
`)
	dir := t.TempDir()
	write(t, filepath.Join(dir, ".pal", "config.toml"), `
[[commands]]
name = "greet"
description = "the project's"
steps = ["sh echo project"]

[[commands]]
name = "run"
steps = ["sh echo replaced"]
`)
	reg := Load(NewCtx(host.None{}, dir))

	c, _, err := reg.Match([]string{"pr", "review"})
	if err != nil || c.Source != "user" || c.Args[0].Complete != "pr" {
		t.Errorf("pr review: %+v %v", c, err)
	}
	if c, _, _ := reg.Match([]string{"greet"}); c == nil || c.Source != "project" {
		t.Errorf("greet: project should replace user: %+v", c)
	}
	if c, _, _ := reg.Match([]string{"run"}); c == nil || c.Source != "project" {
		t.Errorf("run: project should replace builtin: %+v", c)
	}
	if _, _, err := reg.Match([]string{"broken"}); err == nil {
		t.Error("broken command loaded")
	}
	if len(reg.Warnings) != 1 || !strings.Contains(reg.Warnings[0], "no.such.step") {
		t.Errorf("warnings: %q", reg.Warnings)
	}
}

func TestCheck(t *testing.T) {
	for name, c := range map[string]Command{
		"no name":         {Steps: []string{"sh true"}},
		"no steps":        {Name: "x"},
		"bad arg name":    {Name: "x", Steps: []string{"sh true"}, Args: []Arg{{Name: "a-b"}}},
		"duplicate arg":   {Name: "x", Steps: []string{"sh true"}, Args: []Arg{{Name: "a"}, {Name: "a"}}},
		"bool positional": {Name: "x", Steps: []string{"sh true"}, Args: []Arg{{Name: "a", Bool: true}}},
		"required after optional": {Name: "x", Steps: []string{"sh true"},
			Args: []Arg{{Name: "a", Optional: true}, {Name: "b"}}},
		"unterminated quote": {Name: "x", Steps: []string{`open.url "abc`}},
		"pal's own flag":     {Name: "x", Steps: []string{"sh true"}, Args: []Arg{{Name: "json", Flag: true, Bool: true}}},
		"repeat positional":  {Name: "x", Steps: []string{"sh true"}, Args: []Arg{{Name: "a", Repeat: true}}},
		"repeat switch":      {Name: "x", Steps: []string{"sh true"}, Args: []Arg{{Name: "a", Flag: true, Bool: true, Repeat: true}}},
	} {
		if check(c) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if err := check(Command{Name: "x", Steps: []string{"sh\necho multi-line", "set\tX echo y", `sh echo "open`}}); err != nil {
		t.Errorf("raw steps split at any whitespace, quotes left to sh: %v", err)
	}
	if err := check(Command{Name: "x", Steps: []string{"sh true"}, Args: []Arg{{Name: "a"}, {Name: "f", Flag: true, Bool: true}, {Name: "r", Flag: true, Repeat: true}}}); err != nil {
		t.Errorf("valid: %v", err)
	}
}

func TestOptionsCommand(t *testing.T) {
	c := NewCtx(host.None{}, t.TempDir())
	cands, err := Complete(c, Arg{Name: "x", OptionsCommand: `printf 'a\tfirst\nb\n\n'`})
	if err != nil || len(cands) != 2 || cands[0].Value != "a" || cands[0].Detail != "first" || cands[1].Value != "b" {
		t.Errorf("options_command: %+v %v", cands, err)
	}
}

func TestRequiresHides(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir := t.TempDir() // no repository, no run configurations, no app
	write(t, filepath.Join(dir, ".pal", "config.toml"), `
[[commands]]
name = "pr review"
requires = ["github"]
steps = ["sh true"]

[[commands]]
name = "anywhere"
steps = ["sh true"]

[[commands]]
name = "typo"
requires = ["gihtub"]
steps = ["sh true"]
`)
	reg := Load(NewCtx(host.None{}, dir))
	names := map[string]bool{}
	for _, c := range reg.All() {
		names[c.Name] = true
	}
	for _, hidden := range []string{"pr review", "open github", "run", "runs", "space remove", "claude restart", "action"} {
		if names[hidden] {
			t.Errorf("%s listed without what it requires", hidden)
		}
	}
	for _, shown := range []string{"anywhere", "space open", "open finder", "claude update"} {
		if !names[shown] {
			t.Errorf("%s not listed", shown)
		}
	}
	var ue *UsageError
	if _, _, err := reg.Match([]string{"pr", "review"}); !errors.As(err, &ue) || !strings.Contains(err.Error(), "GitHub") {
		t.Errorf("running a hidden command: %v", err)
	}
	if got := reg.Next([]string{"open"}); slices.Contains(got, "github") {
		t.Errorf("Next(open) = %q", got)
	}
	if len(reg.Warnings) != 1 || !strings.Contains(reg.Warnings[0], "gihtub") {
		t.Errorf("warnings %q", reg.Warnings)
	}
}

func TestCheckCompleteKind(t *testing.T) {
	c := Command{Name: "x", Steps: []string{"sh true"}, Args: []Arg{{Name: "pr", Complete: "prs"}}}
	if err := check(c); err == nil || !strings.Contains(err.Error(), "unknown complete") {
		t.Errorf("complete = prs: %v", err)
	}
	c.Args[0].Complete = "pr"
	if err := check(c); err != nil {
		t.Errorf("complete = pr: %v", err)
	}
}

func TestCheckAction(t *testing.T) {
	ok := Action{Kind: "pr", Key: "ctrl+g", Name: "review", Command: "pr review $id"}
	if err := checkAction(ok); err != nil {
		t.Error(err)
	}
	if got := ok.Line("pr:12"); got != "pr review 12" {
		t.Errorf("line %q", got)
	}
	if got := (Action{Command: "space remove $value"}).Line("my branch"); got != "space remove 'my branch'" {
		t.Errorf("line %q", got)
	}
	for _, bad := range []Action{
		{Kind: "prs", Key: "ctrl+g", Name: "x", Command: "x"},
		{Kind: "pr", Key: "ctrl+u", Name: "x", Command: "x"}, // the prompt's own
		{Kind: "pr", Key: "g", Name: "x", Command: "x"},
		{Kind: "pr", Key: "ctrl+g", Command: "x"},
	} {
		if checkAction(bad) == nil {
			t.Errorf("%+v passed", bad)
		}
	}
}

func TestOn(t *testing.T) {
	args := []string{"agent", "--on", "box", "send", "--popup", "b1", "hi", "--", "--on", "x"}
	g, rest, err := SplitGlobals(args)
	if err != nil || g.On != "box" || !g.Popup || !slices.Equal(rest, []string{"agent", "send", "b1", "hi", "--", "--on", "x"}) {
		t.Errorf("%+v %q %v", g, rest, err)
	}
	if g, _, _ := SplitGlobals([]string{"--on=box", "agent", "list"}); g.On != "box" {
		t.Errorf("--on=: %+v", g)
	}
	// what pal on box runs: the same words, but for where to run them and the popup's wait
	if got := Forward(args); !slices.Equal(got, []string{"agent", "send", "b1", "hi", "--", "--on", "x"}) {
		t.Errorf("forward: %q", got)
	}
	if got := Forward([]string{"--on=box", "--json", "agent", "list"}); !slices.Equal(got, []string{"--json", "agent", "list"}) {
		t.Errorf("forward --on=: %q", got)
	}
	if err := check(Command{Name: "x", Steps: []string{"sh true"}, Args: []Arg{{Name: "on", Flag: true}}}); err == nil {
		t.Error("a command's --on passed")
	}
}
