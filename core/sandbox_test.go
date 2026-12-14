package core

import (
	"os"
	"path/filepath"
	"reflect"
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
