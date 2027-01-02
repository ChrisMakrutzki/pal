package claude

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ChrisMakrutzki/pal/core"
)

// terminals is one terminal (t1) whose foreground is pid 77, or the foregrounds in fgs, recording the lines typed
// into it.
type terminals struct {
	typed []string
	fgs   []Foreground
}

func (*terminals) Name() string { return "Test" }

func (a *terminals) Foregrounds() ([]Foreground, error) {
	if a.fgs != nil {
		return a.fgs, nil
	}
	return []Foreground{{Terminal: "t1", PID: 77}}, nil
}

func (a *terminals) TypeLine(t, line string) error {
	a.typed = append(a.typed, t+": "+line)
	return nil
}

// A session id is typed into the terminal and globbed: Find lists only ids of ASCII letters, digits and '-'.
func TestFindRejectsUnsafeSessionIDs(t *testing.T) {
	setup := func(t *testing.T, id string) {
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
	rejected := []string{"a\x03b", "a\x15b", "a\rclaude", "a\nb", "a\x1bb", "a\x7fb", "a\x00b", "a b", "a'b", "a\"b",
		"a;b", "a$b", "*", "a?b", "a[b", "../x", "../../x", "a/b", "a\\b", "a.b", "a\u009bb", "aéb", ""}
	accepted := []string{"0b9c4d5e-1f2a-4b3c-8d7e-6f5a4b3c2d1e", "0B9C4D5E-1F2A-4B3C-8D7E-6F5A4B3C2D1E", "sid"}
	for _, id := range rejected {
		t.Run(fmt.Sprintf("%q", id), func(t *testing.T) {
			setup(t, id)
			if ins, err := Find(&terminals{}); err != nil || len(ins) != 0 {
				t.Errorf("Find: %+v %v", ins, err)
			}
		})
	}
	for _, id := range accepted {
		t.Run(fmt.Sprintf("%q", id), func(t *testing.T) {
			setup(t, id)
			if ins, err := Find(&terminals{}); err != nil || len(ins) != 1 || ins[0].SessionID != id {
				t.Errorf("Find: %+v %v", ins, err)
			}
		})
	}
}

// The restart line quotes claude's arguments, so the session id is one literal word, and leaves claude itself bare,
// so the user's alias for it still applies.
func TestRestartLineQuoted(t *testing.T) {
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
	if line := restartLine(Instance{PID: 1, SessionID: "sid"}, ""); line != "claude '--resume' 'sid'" {
		t.Errorf("sid: %q", line)
	}
	id := "a b;$(x)'c"
	line := restartLine(Instance{PID: 1, SessionID: id}, "")
	if want := "claude " + core.ShellJoin([]string{"--resume", id}); line != want {
		t.Errorf("%s:\n got %q\nwant %q", id, line, want)
	}
	if args := strings.TrimPrefix(line, "claude "); args == "--resume "+id {
		t.Errorf("arguments unquoted: %q", args)
	}
	if line := restartLine(Instance{PID: 1, SessionID: "none"}, ""); line != "claude" {
		t.Errorf("no transcript: %q", line)
	}
}

// With a role prompt file the restart line adds claude's flag for it, quoted like the rest.
func TestRestartLineRole(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	if err := os.MkdirAll(filepath.Join(dir, "projects", "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "projects", "x", "sid.jsonl"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"/s/wtspace/roles/rev-1a2b3c4d.md", "/my state/wtspace/roles/rev-1a2b3c4d.md"} {
		want := "claude " + core.ShellJoin([]string{"--resume", "sid", "--append-system-prompt-file", f})
		if line := restartLine(Instance{PID: 1, SessionID: "sid"}, f); line != want {
			t.Errorf("%s:\n got %q\nwant %q", f, line, want)
		}
		want = "claude " + core.ShellJoin([]string{"--append-system-prompt-file", f})
		if line := restartLine(Instance{PID: 1, SessionID: "none"}, f); line != want {
			t.Errorf("%s, no transcript:\n got %q\nwant %q", f, line, want)
		}
	}
	if line := restartLine(Instance{PID: 1, SessionID: "sid"}, "/f"); line != "claude '--resume' 'sid' '--append-system-prompt-file' '/f'" {
		t.Errorf("spelling: %q", line)
	}
}

// A claude's role is the name of pal's role prompt file on its command line, as ps prints it.
func TestRoleOf(t *testing.T) {
	for _, state := range []string{t.TempDir(), filepath.Join(t.TempDir(), "my state")} {
		t.Setenv("XDG_STATE_HOME", state)
		roles := filepath.Join(state, "wtspace", "roles")
		for cmd, want := range map[string]string{
			"claude --append-system-prompt-file " + roles + "/code-reviewer-1a2b3c4d.md":               "code-reviewer",
			"claude --resume x --append-system-prompt-file " + roles + "/rev-0123abcd.md --model opus": "rev",
			"claude --append-system-prompt-file " + roles + "/a-1a2b3c4d-1a2b3c4d.md":                  "a-1a2b3c4d",
			"claude --append-system-prompt-file " + roles + "/with space-1a2b3c4d.md":                  "with space",
			"claude":            "",
			"claude --resume x": "",
			"claude --append-system-prompt-file /tmp/mine.md":                      "",
			"claude --append-system-prompt-file /tmp/rev-1a2b3c4d.md":              "",
			"claude --append-system-prompt-file " + roles + "/rev-1A2B3C4D.md":     "",
			"claude --append-system-prompt-file " + roles + "/rev-1a2b3c4.md":      "",
			"claude --append-system-prompt-file " + roles + "/rev-1a2b3c4d.mdx":    "",
			"claude --append-system-prompt-file " + roles + "/sub/rev-1a2b3c4d.md": "",
		} {
			if got := roleOf(cmd); got != want {
				t.Errorf("%q: %q, want %q", cmd, got, want)
			}
		}
	}
}

// Decide restarts idle outdated instances, with force also idle current ones, and never busy ones.
func TestDecide(t *testing.T) {
	for _, c := range []struct {
		status, version string
		force           bool
		action, reason  string
	}{
		{"idle", "1.0.0", false, "restart", "outdated"},
		{"idle", "2.0.0", false, "", ""},
		{"busy", "1.0.0", false, "skip", "busy"},
		{"busy", "2.0.0", false, "", ""},
		{"idle", "1.0.0", true, "restart", "outdated"},
		{"idle", "2.0.0", true, "restart", "forced"},
		{"busy", "1.0.0", true, "skip", "busy"},
		{"busy", "2.0.0", true, "skip", "busy"},
	} {
		action, reason := Decide(Instance{Status: c.status, Version: c.version}, "2.0.0", c.force)
		if action != c.action || reason != c.reason {
			t.Errorf("%s %s force=%v: %q %q, want %q %q", c.status, c.version, c.force, action, reason, c.action, c.reason)
		}
	}
}

// fakeRun sets up claudes in terminals t<pid> with the given status and version, installed version 2.0.0, command
// lines without a role, and a restart that records the pids it restarts (and the role files in restartedRoles)
// instead of stopping them.
func fakeRun(t *testing.T, ins map[int][2]string) (*terminals, *[]int) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	if err := os.MkdirAll(filepath.Join(dir, "sessions"), 0o755); err != nil {
		t.Fatal(err)
	}
	app := &terminals{fgs: []Foreground{}}
	for pid := 1; pid <= 9; pid++ { // in pid order
		sv, ok := ins[pid]
		if !ok {
			continue
		}
		b, err := json.Marshal(map[string]any{"pid": pid, "sessionId": fmt.Sprintf("s%d", pid), "status": sv[0],
			"version": sv[1], "name": fmt.Sprintf("c%d", pid)})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "sessions", fmt.Sprintf("%d.json", pid)), b, 0o644); err != nil {
			t.Fatal(err)
		}
		app.fgs = append(app.fgs, Foreground{Terminal: fmt.Sprintf("t%d", pid), PID: pid})
	}
	var restarted []int
	restartedRoles = map[int]string{}
	oldVersion, oldRestart, oldCommandLine := installedVersion, restart, commandLine
	t.Cleanup(func() { installedVersion, restart, commandLine = oldVersion, oldRestart, oldCommandLine })
	installedVersion = func() (string, error) { return "2.0.0", nil }
	commandLine = func(int) string { return "claude" }
	restart = func(in Instance, roleFile string) error {
		restarted = append(restarted, in.PID)
		restartedRoles[in.PID] = roleFile
		return nil
	}
	return app, &restarted
}

// restartedRoles are the role files fakeRun's restart was given, by pid.
var restartedRoles map[int]string

// noRoles is a role resolver for instances without a role: calling it fails the test.
func noRoles(t *testing.T) func(name, cwd string) (string, error) {
	return func(name, cwd string) (string, error) {
		t.Errorf("role %s resolved", name)
		return "", fmt.Errorf("no")
	}
}

// With force, an idle claude on the installed version is restarted and a busy one is skipped.
func TestRestartIdleForced(t *testing.T) {
	app, restarted := fakeRun(t, map[int][2]string{1: {"idle", "2.0.0"}, 2: {"busy", "2.0.0"}, 3: {"idle", "1.0.0"}})
	r, err := RestartIdle(app, true, noRoles(t))
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(*restarted) != "[1 3]" {
		t.Errorf("restarted %v", *restarted)
	}
	want := "claude 2.0.0 installed\n  restarted Test: c1 (forced)\n  restarted Test: c3 (outdated)\n  skipped Test: c2 (busy)"
	if r.String() != want {
		t.Errorf("report:\n%s\nwant:\n%s", r, want)
	}
}

// Without force, only idle outdated claudes are restarted; current ones are not listed.
func TestRestartIdleUnforced(t *testing.T) {
	app, restarted := fakeRun(t, map[int][2]string{1: {"idle", "2.0.0"}, 2: {"busy", "1.0.0"}, 3: {"idle", "1.0.0"},
		4: {"busy", "2.0.0"}})
	r, err := RestartIdle(app, false, noRoles(t))
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(*restarted) != "[3]" {
		t.Errorf("restarted %v", *restarted)
	}
	want := "claude 2.0.0 installed\n  restarted Test: c3 (outdated)\n  skipped Test: c2 (busy)"
	if r.String() != want {
		t.Errorf("report:\n%s\nwant:\n%s", r, want)
	}
}

// A failed restart is listed with its error, and the others still run.
func TestRestartIdleFailed(t *testing.T) {
	app, restarted := fakeRun(t, map[int][2]string{1: {"idle", "1.0.0"}, 2: {"idle", "1.0.0"}})
	restart = func(in Instance, _ string) error {
		if in.PID == 1 {
			return fmt.Errorf("boom")
		}
		*restarted = append(*restarted, in.PID)
		return nil
	}
	r, err := RestartIdle(app, false, noRoles(t))
	if err != nil {
		t.Fatal(err)
	}
	if want := "claude 2.0.0 installed\n  restarted Test: c2 (outdated)\n  failed Test: c1: boom"; r.String() != want {
		t.Errorf("report:\n%s\nwant:\n%s", r, want)
	}
}

// An instance started with a role is restarted with the role's prompt file as the resolver gives it now, or without
// it when that fails, and its entry says which; busy ones with a role are not resolved.
func TestRestartIdleRole(t *testing.T) {
	app, restarted := fakeRun(t, map[int][2]string{1: {"idle", "2.0.0"}, 2: {"busy", "2.0.0"}, 3: {"idle", "1.0.0"},
		4: {"idle", "1.0.0"}, 5: {"idle", "1.0.0"}})
	roles := core.StatePath("wtspace", "roles")
	commandLine = func(pid int) string {
		switch pid {
		case 1, 2:
			return "claude --append-system-prompt-file " + roles + "/reviewer-1a2b3c4d.md"
		case 3:
			return "claude --resume s3 --append-system-prompt-file " + roles + "/gone-1a2b3c4d.md"
		case 5:
			return "claude --append-system-prompt-file " + roles + "/ctl-1a2b3c4d.md"
		}
		return "claude --resume s4"
	}
	var resolved []string
	r, err := RestartIdle(app, true, func(name, cwd string) (string, error) {
		resolved = append(resolved, name)
		switch name {
		case "reviewer":
			return "/state/reviewer-99999999.md", nil
		case "ctl":
			return "/state/c\x03tl-99999999.md", nil
		}
		return "", fmt.Errorf("no role %s: roles are in a and b", name)
	})
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(*restarted) != "[1 3 4 5]" || fmt.Sprint(resolved) != "[reviewer gone ctl]" {
		t.Errorf("restarted %v, resolved %v", *restarted, resolved)
	}
	if want := map[int]string{1: "/state/reviewer-99999999.md", 3: "", 4: "", 5: ""}; fmt.Sprint(restartedRoles) != fmt.Sprint(want) {
		t.Errorf("role files %v, want %v", restartedRoles, want)
	}
	want := "claude 2.0.0 installed" +
		"\n  restarted Test: c1 (forced; role reviewer)" +
		"\n  restarted Test: c3 (outdated; role gone dropped: no role gone: roles are in a and b)" +
		"\n  restarted Test: c4 (outdated)" +
		"\n  restarted Test: c5 (outdated; role ctl dropped: its prompt file's path \"/state/c\\x03tl-99999999.md\" has a control byte)" +
		"\n  skipped Test: c2 (busy)"
	if r.String() != want {
		t.Errorf("report:\n%s\nwant:\n%s", r, want)
	}
}

func TestReportString(t *testing.T) {
	if s := (Report{Version: "2.0.0"}).String(); s != "claude 2.0.0 installed; every claude running here is on it" {
		t.Errorf("empty: %q", s)
	}
	if s := (Report{Version: "2.0.0", Forced: true}).String(); s != "claude 2.0.0 installed; no claude running here" {
		t.Errorf("empty forced: %q", s)
	}
	r := Report{Version: "2.0.0", Forced: true, Restarted: []string{"a (forced)", "b (outdated)"}}
	if s := r.String(); s != "claude 2.0.0 installed\n  restarted a (forced)\n  restarted b (outdated)" {
		t.Errorf("restarted: %q", s)
	}
}
