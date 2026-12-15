package claude

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ChrisMakrutzki/pal/core"
	"github.com/ChrisMakrutzki/pal/host/sandbox"
)

// terminals is one terminal (t1) whose foreground is pid 77, recording the lines typed into it.
type terminals struct{ typed []string }

func (*terminals) Name() string { return "Test" }

func (*terminals) Foregrounds() ([]Foreground, error) {
	return []Foreground{{Terminal: "t1", PID: 77}}, nil
}

func (a *terminals) TypeLine(t, line string) error {
	a.typed = append(a.typed, t+": "+line)
	return nil
}

// vmPID is the pid of the sandboxed claude in the VM: no host process (above any pid_max), so a stray host signal
// would fail.
const vmPID = 1 << 30

// sandboxed sets up a git repo whose config has [sandbox], a linked worktree, and terminal 77 running claude in its
// container through container exec, with a record (version 1.0.0, idle) and a transcript in the sandbox's Claude
// config dir, and the sandbox's record of the worktree. It returns the worktree, its main checkout and the container.
func sandboxed(t *testing.T) (worktree, main, name string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir()) // no host records
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("TERM", "xterm")
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	main, worktree = filepath.Join(root, "r"), filepath.Join(root, "r.s")
	for _, args := range [][]string{
		{"init", "-q", main},
		{"-C", main, "commit", "-q", "--allow-empty", "-m", "base"},
		{"-C", main, "worktree", "add", "-q", "-b", "s", worktree},
	} {
		cmd := exec.Command("git", append([]string{"-c", "user.email=t@t", "-c", "user.name=t", "-c", "init.defaultBranch=main"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write := func(path, data string) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(main, core.ConfigDir, "config.toml"), "[sandbox]\nruntime = \"apple\"\nimage = \"img\"\n")
	name = core.SandboxName(main, worktree)
	rec := core.GitRecord{Main: main, Worktree: worktree, GitDir: filepath.Join(main, ".git", "worktrees", "r.s")}
	if err := core.WriteGitRecord(name, rec); err != nil { // as its space's open does
		t.Fatal(err)
	}
	start := time.Now().Add(-time.Minute)
	write(filepath.Join(sandbox.ClaudeDir(name), "sessions", "x.json"), fmt.Sprintf(
		`{"pid":%d,"sessionId":"sid","status":"idle","version":"1.0.0","cwd":%q,"startedAt":%d}`,
		vmPID, worktree, start.Add(2*time.Second).UnixMilli()))
	write(filepath.Join(sandbox.ClaudeDir(name), "projects", "x", "sid.jsonl"), "{}\n")
	t.Cleanup(sandbox.FakeProcess(func(pid int) (string, time.Time, error) {
		if pid != 77 {
			return "", time.Time{}, errors.New("no such process")
		}
		return "container exec -i -t -e TERM=xterm --workdir " + worktree + " " + name + " claude", start, nil
	}))
	return worktree, main, name
}

// fakeContainer answers container exec: kill -TERM succeeds, kill -0 fails (the claude is gone), claude --version
// prints version, or fails when it is "".
func fakeContainer(t *testing.T, version string) *[]string {
	t.Helper()
	calls, restore := sandbox.Fake(func(cmd []string, _ string) (string, error) {
		switch {
		case cmd[len(cmd)-2] == "-0":
			return "", errors.New("no such process")
		case cmd[len(cmd)-2] == "-c" && version == "":
			return "", errors.New("container is not running")
		case cmd[len(cmd)-2] == "-c":
			return `"` + version + ` (Claude Code)"`, nil
		}
		return "", nil
	})
	t.Cleanup(restore)
	return calls
}

func TestFindRestartSandboxed(t *testing.T) {
	worktree, main, name := sandboxed(t)
	calls := fakeContainer(t, "")
	app := &terminals{}
	ins, err := Find(app)
	if err != nil || len(ins) != 1 || ins[0].Container != name || ins[0].PID != vmPID || ins[0].SessionID != "sid" ||
		ins[0].Terminal != "t1" {
		t.Fatalf("Find: %+v %v", ins, err)
	}
	if err := Restart(ins[0]); err != nil {
		t.Fatal(err)
	}
	pid := fmt.Sprint(vmPID)
	if want := []string{"container exec " + name + " kill -TERM " + pid, "container exec " + name + " kill -0 " + pid}; !reflect.DeepEqual(*calls, want) {
		t.Errorf("calls:\n got %q\nwant %q", *calls, want)
	}
	words, err := core.SandboxExec(main, worktree, []string{"claude", "--resume", "sid"}, true)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"t1: " + core.ShellJoin(words)}; !reflect.DeepEqual(app.typed, want) || !strings.Contains(want[0], "'container' 'exec' '-i' '-t'") {
		t.Errorf("typed:\n got %q\nwant %q", app.typed, want)
	}
}

func TestRestartOutdatedSandboxed(t *testing.T) {
	_, _, name := sandboxed(t)
	old := installed
	installed = func() (string, error) { return "2.0.0", nil }
	defer func() { installed = old }()

	app := &terminals{}
	calls := fakeContainer(t, "9.9.9")
	r, err := RestartOutdated(app)
	if err != nil || len(r.Restarted) != 1 || len(r.Failed) != 0 || len(app.typed) != 1 {
		t.Errorf("container on 9.9.9: %+v %v, typed %q", r, err, app.typed)
	}
	if len(*calls) == 0 || (*calls)[0] != `container exec `+name+` sh -c printf "\"%s\"" "$(claude --version)"` {
		t.Errorf("calls: %q", *calls)
	}

	app = &terminals{}
	fakeContainer(t, "1.0.0")
	if r, err := RestartOutdated(app); err != nil || len(r.Restarted)+len(r.Failed)+len(r.Skipped) != 0 || len(app.typed) != 0 {
		t.Errorf("container on the record's version: %+v %v", r, err)
	}

	app = &terminals{}
	fakeContainer(t, "")
	if r, err := RestartOutdated(app); err != nil || len(r.Failed) != 1 || !strings.Contains(r.Failed[0], "container is not running") || len(app.typed) != 0 {
		t.Errorf("container's claude unknown: %+v %v", r, err)
	}
}

// rewrite sets fields of the sandboxed record that sandboxed wrote, as code in the container could.
func rewrite(t *testing.T, name string, fields map[string]any) {
	t.Helper()
	path := filepath.Join(sandbox.ClaudeDir(name), "sessions", "x.json")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	r := map[string]any{}
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	for k, v := range fields {
		r[k] = v
	}
	if b, err = json.Marshal(r); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// The record is written in the container: it can't choose the instance's container (another, or none: the host),
// nor a session id that leaves the projects dir.
func TestFindSandboxedRecordCantNameAContainer(t *testing.T) {
	_, _, name := sandboxed(t)
	for _, c := range []string{"pal-other-x", ""} {
		rewrite(t, name, map[string]any{"container": c, "pid": 77})
		if ins, err := Find(&terminals{}); err != nil || len(ins) != 1 || ins[0].Container != name {
			t.Errorf("record naming container %q: %+v %v", c, ins, err)
		}
	}
	rewrite(t, name, map[string]any{"sessionId": "../../x"})
	if ins, err := Find(&terminals{}); err != nil || len(ins) != 0 {
		t.Errorf("session id with a /: %+v %v", ins, err)
	}
}

// A session id is typed into the terminal and globbed: Find lists only ids of ASCII letters, digits and '-', from host
// and sandbox records alike.
func TestFindRejectsUnsafeSessionIDs(t *testing.T) {
	host := func(t *testing.T, id string) {
		t.Setenv("HOME", t.TempDir())
		dir := t.TempDir()
		t.Setenv("CLAUDE_CONFIG_DIR", dir)
		b, err := json.Marshal(map[string]any{"pid": 77, "sessionId": id, "status": "idle", "version": "1.0.0"})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(dir, "sessions"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "sessions", "77.json"), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	inSandbox := func(t *testing.T, id string) {
		_, _, name := sandboxed(t)
		rewrite(t, name, map[string]any{"sessionId": id})
	}
	rejected := []string{"a\x03b", "a\x15b", "a\rclaude", "a\nb", "a\x1bb", "a\x7fb", "a\x00b", "a b", "a'b", "a\"b",
		"a;b", "a$b", "*", "a?b", "a[b", "../x", "../../x", "a/b", "a\\b", "a.b", "a\u009bb", "aéb", ""}
	accepted := []string{"0b9c4d5e-1f2a-4b3c-8d7e-6f5a4b3c2d1e", "0B9C4D5E-1F2A-4B3C-8D7E-6F5A4B3C2D1E", "sid"}
	for kind, setup := range map[string]func(*testing.T, string){"host": host, "sandbox": inSandbox} {
		for _, id := range rejected {
			t.Run(fmt.Sprintf("%s/%q", kind, id), func(t *testing.T) {
				setup(t, id)
				if ins, err := Find(&terminals{}); err != nil || len(ins) != 0 {
					t.Errorf("Find: %+v %v", ins, err)
				}
			})
		}
		for _, id := range accepted {
			t.Run(fmt.Sprintf("%s/%q", kind, id), func(t *testing.T) {
				setup(t, id)
				if ins, err := Find(&terminals{}); err != nil || len(ins) != 1 || ins[0].SessionID != id {
					t.Errorf("Find: %+v %v", ins, err)
				}
			})
		}
	}
}

// A record whose cwd is a worktree of another sandbox restarts nothing there, and stops nothing.
func TestRestartSandboxedInAnotherWorktree(t *testing.T) {
	_, main, name := sandboxed(t)
	rewrite(t, name, map[string]any{"cwd": main}) // the main checkout: sandbox pal-r-r, not pal-r-r.s
	calls := fakeContainer(t, "")
	app := &terminals{}
	ins, err := Find(app)
	if err != nil || len(ins) != 1 {
		t.Fatalf("Find: %+v %v", ins, err)
	}
	if err := Restart(ins[0]); err == nil || !strings.Contains(err.Error(), "no worktree of that sandbox") || len(app.typed) != 0 {
		t.Errorf("Restart: %v, typed %q", err, app.typed)
	}
	if len(*calls) != 0 {
		t.Errorf("calls %q, want none: nothing is stopped", *calls)
	}
}

// On the host the restart line quotes claude's arguments, so the session id is one literal word, and leaves claude
// itself bare, so the user's alias for it still applies.
func TestRestartLineHostQuoted(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	if err := os.MkdirAll(filepath.Join(dir, "projects", "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"sid", "a b;$(x)'c"} {
		if err := os.WriteFile(filepath.Join(dir, "projects", "x", id+".jsonl"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if line, err := restartLine(Instance{PID: 1, SessionID: "sid"}); err != nil || line != "claude '--resume' 'sid'" {
		t.Errorf("sid: %q %v", line, err)
	}
	id := "a b;$(x)'c"
	line, err := restartLine(Instance{PID: 1, SessionID: id})
	if want := "claude " + core.ShellJoin([]string{"--resume", id}); err != nil || line != want {
		t.Errorf("%s:\n got %q %v\nwant %q", id, line, err, want)
	}
	if args := strings.TrimPrefix(line, "claude "); args == "--resume "+id {
		t.Errorf("arguments unquoted: %q", args)
	}
	if line, err := restartLine(Instance{PID: 1, SessionID: "none"}); err != nil || line != "claude" {
		t.Errorf("no transcript: %q %v", line, err)
	}
}

// restartLine takes the worktree and main checkout from the sandbox's record, not from git in the cwd, whose .git
// file the container can rewrite.
func TestRestartSandboxedUsesRecord(t *testing.T) {
	worktree, main, name := sandboxed(t)
	sub := filepath.Join(worktree, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(worktree, ".git"), []byte("gitdir: /nowhere\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir()) // no git
	words, err := core.SandboxExec(main, worktree, []string{"claude"}, true)
	if err != nil {
		t.Fatal(err)
	}
	want := core.ShellJoin(words)
	for _, cwd := range []string{worktree, sub} {
		got, err := restartLine(Instance{PID: vmPID, Container: name, Cwd: cwd, SessionID: "none"})
		if err != nil || got != want {
			t.Errorf("cwd %s: %q %v, want %q", cwd, got, err, want)
		}
	}

	if _, err := restartLine(Instance{PID: vmPID, Container: name, Cwd: filepath.Dir(worktree)}); err == nil ||
		!strings.Contains(err.Error(), "no worktree of that sandbox") {
		t.Errorf("cwd outside the worktree: %v", err)
	}
	if err := os.Remove(core.GitRecordPath(name)); err != nil {
		t.Fatal(err)
	}
	if _, err := restartLine(Instance{PID: vmPID, Container: name, Cwd: worktree}); err == nil ||
		!strings.Contains(err.Error(), "reopen the space") {
		t.Errorf("no record: %v", err)
	}
}

// A space on a main checkout is restarted from its checkout record, in the recorded main, and no git runs in the
// cwd its container reported.
func TestRestartSandboxedMainCheckout(t *testing.T) {
	_, main, _ := sandboxed(t)
	name := core.SandboxName(main, main)
	if err := core.WriteCheckoutRecord(name, main); err != nil { // as its space's open does
		t.Fatal(err)
	}
	sub := filepath.Join(main, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir()) // no git
	words, err := core.SandboxExec(main, main, []string{"claude"}, true)
	if err != nil {
		t.Fatal(err)
	}
	want := core.ShellJoin(words)
	for _, cwd := range []string{main, sub} {
		got, err := restartLine(Instance{PID: vmPID, Container: name, Cwd: cwd, SessionID: "none"})
		if err != nil || got != want {
			t.Errorf("cwd %s: %q %v, want %q", cwd, got, err, want)
		}
	}

	if _, err := restartLine(Instance{PID: vmPID, Container: name, Cwd: filepath.Dir(main)}); err == nil ||
		!strings.Contains(err.Error(), "no worktree of that sandbox") {
		t.Errorf("cwd outside the main checkout: %v", err)
	}
	if err := os.WriteFile(core.CheckoutRecordPath(name), []byte(`{"main":""}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := restartLine(Instance{PID: vmPID, Container: name, Cwd: main}); err == nil ||
		!strings.Contains(err.Error(), core.CheckoutRecordPath(name)) {
		t.Errorf("bad record: %v", err)
	}
	if err := os.Remove(core.CheckoutRecordPath(name)); err != nil {
		t.Fatal(err)
	}
	if _, err := restartLine(Instance{PID: vmPID, Container: name, Cwd: main}); err == nil ||
		!strings.Contains(err.Error(), "reopen the space") {
		t.Errorf("no record: %v", err)
	}
}
