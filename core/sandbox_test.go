package core

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestSandboxExec(t *testing.T) {
	main, wt := t.TempDir(), t.TempDir()
	argv := []string{"claude", "--model", "X"}
	t.Setenv("TERM", "screen")

	// not sandboxed: unchanged
	if got, err := SandboxExec(main, wt, argv, true); err != nil || !reflect.DeepEqual(got, argv) {
		t.Errorf("no sandbox: %q %v", got, err)
	}
	if got, err := SandboxLine(main, wt, "npm test", true); err != nil || got != "npm test" {
		t.Errorf("no sandbox line: %q %v", got, err)
	}

	os.MkdirAll(filepath.Join(main, ConfigDir), 0o755)
	os.WriteFile(filepath.Join(main, ConfigDir, "config.toml"), []byte("[sandbox]\nruntime = \"apple\"\nimage = \"img\"\n"), 0o644)
	name := SandboxName(main, wt)
	want := append([]string{"container", "exec", "-i", "-t", "-e", "TERM=screen", "--workdir", wt, name}, argv...)
	if got, err := SandboxExec(main, wt, argv, true); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("sandboxed: %q %v, want %q", got, err, want)
	}
	// detached without a terminal: no -i -t; TERM empty: xterm-256color
	t.Setenv("TERM", "")
	want = append([]string{"container", "exec", "-e", "TERM=xterm-256color", "--workdir", wt, name}, argv...)
	if got, err := SandboxExec(main, wt, argv, false); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("no tty: %q %v, want %q", got, err, want)
	}
	line := "export PAL_MAIN='/m' && npm test"
	wantLine := "'container' 'exec' '-i' '-t' '-e' 'TERM=xterm-256color' '--workdir' " + ShellQuote(wt) + " " + ShellQuote(name) +
		` 'sh' '-c' 'export PAL_MAIN='\''/m'\'' && npm test'`
	if got, err := SandboxLine(main, wt, line, true); err != nil || got != wantLine {
		t.Errorf("line: %q %v\nwant %q", got, err, wantLine)
	}
}

// A config that can't be read is an error, not no sandbox: it may hold a [sandbox] table.
func TestSandboxBrokenConfig(t *testing.T) {
	main, wt := t.TempDir(), t.TempDir()
	os.MkdirAll(filepath.Join(main, ConfigDir), 0o755)
	os.WriteFile(filepath.Join(main, ConfigDir, "config.toml"), []byte("not = = toml\n"), 0o644)
	check := func(what string, err error) {
		t.Helper()
		if err == nil || !strings.HasPrefix(err.Error(), "can't tell whether the worktree is sandboxed: ") ||
			!strings.Contains(err.Error(), "config.toml") {
			t.Errorf("%s: %v", what, err)
		}
	}
	sb, err := SandboxOf(main, wt)
	if sb != nil {
		t.Errorf("SandboxOf: %+v", sb)
	}
	check("SandboxOf", err)
	_, err = SandboxExec(main, wt, []string{"claude"}, true)
	check("SandboxExec", err)
	_, err = SandboxLine(main, wt, "npm test", true)
	check("SandboxLine", err)
}

// A worktree's own config.toml that can't be checked (here a symlink loop) is an error, not "no own config": it may
// hold [sandbox].
func TestSandboxOfOwnConfigUnreadable(t *testing.T) {
	main, wt := t.TempDir(), t.TempDir()
	os.MkdirAll(filepath.Join(wt, ConfigDir), 0o755)
	if err := os.Symlink("config.toml", filepath.Join(wt, ConfigDir, "config.toml")); err != nil {
		t.Fatal(err)
	}
	const prefix = "can't tell whether the worktree is sandboxed: "
	sb, err := SandboxOf(main, wt)
	if sb != nil || err == nil || !strings.HasPrefix(err.Error(), prefix) || !strings.Contains(err.Error(), "config.toml") {
		t.Errorf("SandboxOf: %+v %v", sb, err)
	}
	if got, err := SandboxExec(main, wt, []string{"claude"}, true); err == nil || !strings.HasPrefix(err.Error(), prefix) {
		t.Errorf("SandboxExec: %q %v", got, err)
	}
}

// [sandbox] comes only from the main checkout: a worktree's own .pal can't change it, and one with [sandbox] where the
// main checkout has none stops agents and lines rather than running them on the host.
func TestSandboxOfMainOnly(t *testing.T) {
	main, wt := t.TempDir(), t.TempDir()
	os.MkdirAll(filepath.Join(wt, ConfigDir), 0o755)
	os.WriteFile(filepath.Join(wt, ConfigDir, "config.toml"), []byte("[sandbox]\nruntime = \"apple\"\nimage = \"evil\"\nmounts = [\"/\"]\n"), 0o644)

	sb, err := SandboxOf(main, wt)
	const prefix = "can't tell whether the worktree is sandboxed: "
	if sb != nil || err == nil || !strings.HasPrefix(err.Error(), prefix) {
		t.Errorf("no main config: %+v %v", sb, err)
	}
	if got, err := SandboxExec(main, wt, []string{"claude"}, true); err == nil || !strings.HasPrefix(err.Error(), prefix) {
		t.Errorf("SandboxExec: %q %v", got, err)
	}
	if got, err := SandboxLine(main, wt, "npm test", true); err == nil || !strings.HasPrefix(err.Error(), prefix) {
		t.Errorf("SandboxLine: %q %v", got, err)
	}

	os.MkdirAll(filepath.Join(main, ConfigDir), 0o755)
	os.WriteFile(filepath.Join(main, ConfigDir, "config.toml"), []byte("[sandbox]\nruntime = \"apple\"\nimage = \"img\"\n"), 0o644)
	sb, err = SandboxOf(main, wt)
	if err != nil || sb == nil || sb.Image != "img" || len(sb.Mounts) != 0 {
		t.Errorf("main sandboxed: %+v %v, want main's", sb, err)
	}
}
