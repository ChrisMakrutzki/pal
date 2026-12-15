package pal

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ChrisMakrutzki/pal/core"
)

// A config table pal no longer reads warns in the registry and, once per run, on stderr when a step that would have
// used it runs; the step does what it does without it.
func TestLegacyTableWarning(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir()) // no user commands
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	main := filepath.Join(root, "repo")
	git(t, root, "init", "-q", main)
	git(t, main, "commit", "-q", "--allow-empty", "-m", "base")
	cfg := filepath.Join(main, core.ConfigDir, "config.toml")
	os.MkdirAll(filepath.Dir(cfg), 0o755)
	os.WriteFile(cfg, []byte("[sandbox]\nimage = \"x\"\n\n[[run]]\nname = \"web\"\ncommand = \"npm start\"\n"), 0o644)
	text := core.ShortPath(cfg) + ": [sandbox] is no longer supported and is ignored: spaces, agents, run configurations and tab commands run on the host"

	f := &appFake{}
	c := NewCtx(f, main)
	var out, errb bytes.Buffer
	c.Out, c.Err = &out, &errb
	if w := Load(c).Warnings; !slices.Contains(w, text) {
		t.Errorf("Warnings %q, want %q", w, text)
	}
	for range 2 {
		if _, err := agentStart(c, &Step{vals: Values{Named: map[string]string{"agent": "claude --model X"}}}); err != nil {
			t.Fatal(err)
		}
	}
	want := core.ShellJoin([]string{"claude", "--model", "X"})
	if len(f.typed) != 2 || f.typed[0] != want || f.typed[1] != want || strings.Contains(f.typed[0], "container") {
		t.Errorf("typed %q, want %q twice", f.typed, want)
	}
	if got := errb.String(); got != "warning: "+text+"\n" {
		t.Errorf("stderr %q, want the warning once", got)
	}
	if out.Len() != 0 {
		t.Errorf("stdout %q, want nothing", out.String())
	}

	os.WriteFile(cfg, []byte("[[run]]\nname = \"web\"\ncommand = \"npm start\"\n"), 0o644)
	c = NewCtx(f, main)
	errb.Reset()
	c.Out, c.Err = &out, &errb
	if _, err := agentStart(c, &Step{vals: Values{Named: map[string]string{"agent": "claude"}}}); err != nil || errb.Len() != 0 {
		t.Errorf("without the table: stderr %q, %v", errb.String(), err)
	}
	if w := Load(c).Warnings; slices.ContainsFunc(w, func(s string) bool { return strings.Contains(s, "no longer supported") }) {
		t.Errorf("without the table: Warnings %q", w)
	}
}
