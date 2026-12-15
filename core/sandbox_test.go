package core

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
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

// The [sandbox] env values set now go to each exec through a new 0600 env file in the sandbox's state dir, never the
// argv: a container started earlier with other values or none runs the command with these.
func TestSandboxExecEnvFile(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("TERM", "screen")
	main, wt := t.TempDir(), t.TempDir()
	os.MkdirAll(filepath.Join(main, ConfigDir), 0o755)
	os.WriteFile(filepath.Join(main, ConfigDir, "config.toml"),
		[]byte("[sandbox]\nruntime = \"apple\"\nimage = \"img\"\nenv = [\"GIT_AUTHOR_NAME\", \"FOO\"]\n"), 0o644)
	t.Setenv("GIT_AUTHOR_NAME", "Jane Doe")
	t.Setenv("FOO", "") // restored after the test
	os.Unsetenv("FOO")
	name := SandboxName(main, wt)
	state := StatePath("pal", "sandboxes", name)
	argv := []string{"claude", "--model", "X"}

	exec := func() string {
		t.Helper()
		got, err := SandboxExec(main, wt, argv, true)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) < 7 || got[6] != "--env-file" {
			t.Fatalf("no --env-file: %q", got)
		}
		p := got[7]
		want := append([]string{"container", "exec", "-i", "-t", "-e", "TERM=screen", "--env-file", p, "--workdir", wt, name}, argv...)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("argv %q, want %q", got, want)
		}
		if strings.Contains(strings.Join(got, " "), "Jane") {
			t.Errorf("value on the argv: %q", got)
		}
		if !strings.HasPrefix(p, state+string(filepath.Separator)) || strings.HasPrefix(p, filepath.Join(state, "claude")+string(filepath.Separator)) {
			t.Errorf("env file %s not in %s or in its claude dir", p, state)
		}
		if strings.HasPrefix(filepath.Base(p), "pal-") {
			t.Errorf("env file %s starts with pal-", p)
		}
		fi, err := os.Stat(p)
		if err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("env file mode: %v %v", fi, err)
		}
		if b, _ := os.ReadFile(p); string(b) != "GIT_AUTHOR_NAME=Jane Doe\n" {
			t.Errorf("env file holds %q", b)
		}
		return p
	}
	p1 := exec()
	if fi, err := os.Stat(filepath.Dir(p1)); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("env dir mode: %v %v", fi, err)
	}
	if p2 := exec(); p2 == p1 {
		t.Errorf("two calls, one file %s", p1)
	}

	// an env file older than 24 h goes with the next write; a newer one stays
	old := time.Now().Add(-25 * time.Hour)
	os.Chtimes(p1, old, old)
	p3 := exec()
	if _, err := os.Stat(p1); !os.IsNotExist(err) {
		t.Errorf("old env file kept: %v", err)
	}
	if _, err := os.Stat(p3); err != nil {
		t.Error(err)
	}

	// SandboxLine carries it too
	if line, err := SandboxLine(main, wt, "npm test", false); err != nil || !strings.Contains(line, "'--env-file' ") || strings.Contains(line, "Jane") {
		t.Errorf("line: %q %v", line, err)
	}

	// a value with a line break: an error naming the variable, not its value
	t.Setenv("GIT_AUTHOR_NAME", "Jane\nDoe")
	if got, err := SandboxExec(main, wt, argv, true); err == nil || got != nil ||
		err.Error() != "sandbox: env GIT_AUTHOR_NAME has a line break, which an env file can't hold" {
		t.Errorf("line break: %q %v", got, err)
	}

	// none of env set: no file, the argv as without env
	os.Unsetenv("GIT_AUTHOR_NAME")
	want := append([]string{"container", "exec", "-i", "-t", "-e", "TERM=screen", "--workdir", wt, name}, argv...)
	if got, err := SandboxExec(main, wt, argv, true); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("none set: %q %v", got, err)
	}
}

func TestSandboxIdentity(t *testing.T) {
	for _, k := range SandboxIdentityNames {
		t.Setenv(k, "x")
	}
	all := &SandboxConfig{Env: append([]string{"FOO"}, SandboxIdentityNames...)}
	if err := SandboxIdentity(all); err != nil {
		t.Errorf("all set: %v", err)
	}
	if err := SandboxIdentity(nil); err != nil {
		t.Errorf("no sandbox: %v", err)
	}
	os.Unsetenv("GIT_AUTHOR_NAME")
	t.Setenv("GIT_COMMITTER_NAME", "")
	want := "sandbox: GIT_AUTHOR_NAME, GIT_COMMITTER_NAME are listed in [sandbox] env but not set: the agent would commit under another identity; set them in pal's environment and try again"
	if err := SandboxIdentity(all); err == nil || err.Error() != want {
		t.Errorf("two missing: %v", err)
	}
	want = "sandbox: GIT_AUTHOR_NAME is listed in [sandbox] env but not set: the agent would commit under another identity; set it in pal's environment and try again"
	if err := SandboxIdentity(&SandboxConfig{Env: []string{"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL"}}); err == nil || err.Error() != want {
		t.Errorf("one missing: %v", err)
	}
	// names env doesn't list aren't checked
	if err := SandboxIdentity(&SandboxConfig{Env: []string{"GIT_AUTHOR_EMAIL", "FOO"}}); err != nil {
		t.Errorf("not listed: %v", err)
	}
}
