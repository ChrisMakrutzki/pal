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
	if line := restartLine(Instance{PID: 1, SessionID: "sid"}); line != "claude '--resume' 'sid'" {
		t.Errorf("sid: %q", line)
	}
	id := "a b;$(x)'c"
	line := restartLine(Instance{PID: 1, SessionID: id})
	if want := "claude " + core.ShellJoin([]string{"--resume", id}); line != want {
		t.Errorf("%s:\n got %q\nwant %q", id, line, want)
	}
	if args := strings.TrimPrefix(line, "claude "); args == "--resume "+id {
		t.Errorf("arguments unquoted: %q", args)
	}
	if line := restartLine(Instance{PID: 1, SessionID: "none"}); line != "claude" {
		t.Errorf("no transcript: %q", line)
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

// fakeRun sets up claudes in terminals t<pid> with the given status and version, installed version 2.0.0, and a
// restart that records the pids it restarts instead of stopping them.
func fakeRun(t *testing.T, ins map[int][2]string) (*terminals, *[]int) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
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
	oldVersion, oldRestart := installedVersion, restart
	t.Cleanup(func() { installedVersion, restart = oldVersion, oldRestart })
	installedVersion = func() (string, error) { return "2.0.0", nil }
	restart = func(in Instance) error {
		restarted = append(restarted, in.PID)
		return nil
	}
	return app, &restarted
}

// With force, an idle claude on the installed version is restarted and a busy one is skipped.
func TestRestartIdleForced(t *testing.T) {
	app, restarted := fakeRun(t, map[int][2]string{1: {"idle", "2.0.0"}, 2: {"busy", "2.0.0"}, 3: {"idle", "1.0.0"}})
	r, err := RestartIdle(app, true)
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
	r, err := RestartIdle(app, false)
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
	restart = func(in Instance) error {
		if in.PID == 1 {
			return fmt.Errorf("boom")
		}
		*restarted = append(*restarted, in.PID)
		return nil
	}
	r, err := RestartIdle(app, false)
	if err != nil {
		t.Fatal(err)
	}
	if want := "claude 2.0.0 installed\n  restarted Test: c2 (outdated)\n  failed Test: c1: boom"; r.String() != want {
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
