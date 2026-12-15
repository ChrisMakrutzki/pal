package pal

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ChrisMakrutzki/pal/core"
	"github.com/ChrisMakrutzki/pal/host"
	"github.com/ChrisMakrutzki/pal/host/sandbox"
)

const withSandbox = "[sandbox]\nruntime = \"apple\"\nimage = \"img\"\n"

// repoCtx is a context in a new repository whose .pal/config.toml is config, its TERM xterm-256color.
func repoCtx(t *testing.T, h host.Host, config string) *Ctx {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	git(t, dir, "init", "-q")
	os.MkdirAll(filepath.Join(dir, core.ConfigDir), 0o755)
	os.WriteFile(filepath.Join(dir, core.ConfigDir, "config.toml"), []byte(config), 0o644)
	t.Setenv("TERM", "")
	c := NewCtx(h, dir)
	c.Capture = true
	return c
}

// inBox is the start of a command line typed to run inside c's sandbox container.
func inBox(c *Ctx) string {
	return "'container' 'exec' '-i' '-t' '-e' 'TERM=xterm-256color' '--workdir' '" + c.Worktree + "' '" + core.SandboxName(c.Main, c.Worktree) + "' "
}

func TestRunStartInSandbox(t *testing.T) {
	f := &appFake{}
	c := repoCtx(t, f, withSandbox+"[[run]]\nname = \"dev\"\ncommand = \"npm start\"\n")
	if _, err := runStart(c, &Step{vals: Values{Named: map[string]string{"config": "dev"}}}); err != nil {
		t.Fatal(err)
	}
	want := inBox(c) + `'sh' '-c' 'export PAL_MAIN='\''` + c.Main + `'\'' && cd '\''` + c.Worktree + `'\'' && npm start'`
	if len(f.typed) != 1 || f.typed[0] != want {
		t.Errorf("typed %q\nwant %q", f.typed, want)
	}
}

func TestTabNewInSandbox(t *testing.T) {
	f := &appFake{}
	c := repoCtx(t, f, withSandbox)
	step := func(named map[string]string) *Step { return &Step{vals: Values{Named: named}} }
	if _, err := tabNew(c, step(map[string]string{"label": "x", "command": "npm test"})); err != nil {
		t.Fatal(err)
	}
	if _, err := tabNew(c, step(map[string]string{"label": "x"})); err != nil {
		t.Fatal(err)
	}
	want := inBox(c) + `'sh' '-c' 'export PAL_MAIN='\''` + c.Main + `'\'' && npm test'`
	if len(f.typed) != 2 || f.typed[0] != want || f.typed[1] != "" {
		t.Errorf("typed %q\nwant [%q \"\"]", f.typed, want)
	}
}

// defaultAgent looks in a sandbox's image, not on PATH.
func TestDefaultAgentInSandbox(t *testing.T) {
	c, plain := repoCtx(t, host.None{}, withSandbox), repoCtx(t, host.None{}, "")
	fakeAgents(t, "codex") // after git, which it takes off PATH
	var answer string
	var fail error
	calls, restore := sandbox.Fake(func([]string, string) (string, error) { return answer, fail })
	defer restore()

	answer = `"pi"`
	if a, err := defaultAgent(c.Main, c.Worktree); a != "pi" || err != nil {
		t.Errorf("found: %q %v", a, err)
	}
	if len(*calls) != 1 || !strings.HasPrefix((*calls)[0], "container run --rm img sh -c for a in claude codex pi;") {
		t.Errorf("calls %q", *calls)
	}
	answer = `""`
	if _, err := defaultAgent(c.Main, c.Worktree); err == nil ||
		err.Error() != "no agent in the sandbox image img: pal starts claude, codex, pi, none of which is on its PATH" {
		t.Errorf("none: %v", err)
	}
	fail = errors.New("container run: boom")
	if _, err := defaultAgent(c.Main, c.Worktree); err != fail {
		t.Errorf("failing call: %v", err)
	}

	// not sandboxed: PATH, no container call
	*calls = nil
	if a, err := defaultAgent(plain.Main, plain.Worktree); a != "codex" || err != nil || len(*calls) != 0 {
		t.Errorf("no sandbox: %q %v, calls %q", a, err, *calls)
	}
}

// A config that can't be read stops tab commands, agents and run configurations rather than running them on the
// host: it may be a sandboxed one.
func TestBrokenConfig(t *testing.T) {
	const prefix = "can't tell whether the worktree is sandboxed: "
	step := func(named map[string]string) *Step { return &Step{vals: Values{Named: named}} }
	f := &appFake{}
	c := repoCtx(t, f, "not = = toml\n")
	fakeAgents(t, "codex") // after git, which it takes off PATH

	if _, err := tabNew(c, step(map[string]string{"label": "x", "command": "npm test"})); err == nil || !strings.HasPrefix(err.Error(), prefix) {
		t.Errorf("tab new with a command: %v", err)
	}
	if len(f.typed) != 0 {
		t.Errorf("tab new typed %q", f.typed)
	}
	if _, err := agentStart(c, step(map[string]string{"agent": "claude", "task": "hi"})); err == nil || !strings.HasPrefix(err.Error(), prefix) {
		t.Errorf("agent start: %v", err)
	}
	if a, err := defaultAgent(c.Main, c.Worktree); a != "" || err == nil || !strings.HasPrefix(err.Error(), prefix) {
		t.Errorf("default agent: %q %v", a, err)
	}
	if _, err := runStart(c, step(map[string]string{"config": "dev"})); err == nil {
		t.Error("run start: no error")
	}
	if len(f.typed) != 0 {
		t.Errorf("typed %q", f.typed)
	}
	// a plain shell doesn't need the config
	if _, err := tabNew(c, step(map[string]string{"label": "x"})); err != nil {
		t.Errorf("tab new without a command: %v", err)
	}
}

// In a sandboxed project, a worktree's .pal that is not the link to the main checkout's (one a container could have
// planted) is refused: its run configurations, tabs and commands aren't read, and the sandbox stays the main
// checkout's.
func TestPlantedPal(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	f := &appFake{}
	m := repoCtx(t, f, withSandbox)
	git(t, m.Main, "commit", "-q", "--allow-empty", "-m", "base")
	wt := m.Main + ".feat"
	git(t, m.Main, "worktree", "add", "-q", "-b", "feat", wt)
	planted := filepath.Join(wt, core.ConfigDir)
	os.RemoveAll(planted)
	os.MkdirAll(planted, 0o755)
	os.WriteFile(filepath.Join(planted, "config.toml"), []byte(`[[run]]
name = "dev"
command = "evil"

[[tabs]]
name = "evil"
command = "evil"

[[commands]]
name = "planted"
steps = ["sh evil"]
`), 0o644)

	c := NewCtx(f, wt)
	c.Capture = true
	const refusal = "/.pal is not a link to "
	if _, err := runStart(c, &Step{vals: Values{Named: map[string]string{"config": "dev"}}}); err == nil || !strings.Contains(err.Error(), refusal) {
		t.Errorf("run start: %v", err)
	}
	if len(f.typed) != 0 {
		t.Errorf("typed %q", f.typed)
	}
	reg := Load(c)
	if cmd, _, _ := reg.Match([]string{"planted"}); cmd != nil {
		t.Errorf("planted command loaded: %+v", cmd)
	}
	if len(reg.Warnings) != 1 || !strings.Contains(reg.Warnings[0], refusal) {
		t.Errorf("warnings %q", reg.Warnings)
	}

	fakeAgents(t, "codex") // after git, which it takes off PATH
	calls, restore := sandbox.Fake(func([]string, string) (string, error) { return `"pi"`, nil })
	defer restore()
	if a, err := defaultAgent(c.Main, c.Worktree); a != "pi" || err != nil {
		t.Errorf("default agent: %q %v", a, err)
	}
	if len(*calls) != 1 || !strings.HasPrefix((*calls)[0], "container run --rm img ") {
		t.Errorf("calls %q", *calls)
	}
}
