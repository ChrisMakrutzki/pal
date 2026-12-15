package pal

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ChrisMakrutzki/pal/core"
	"github.com/ChrisMakrutzki/pal/host"
)

// A worktree whose run configurations can't be read names why in Errors.
func TestStatusBrokenConfig(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	main := filepath.Join(root, "repo")
	git(t, root, "init", "-q", main)
	git(t, main, "commit", "-q", "--allow-empty", "-m", "base")
	os.MkdirAll(filepath.Join(main, core.ConfigDir), 0o755)
	os.WriteFile(filepath.Join(main, core.ConfigDir, "config.toml"), []byte("[[run]\n"), 0o644)
	st, err := GetStatus(NewCtx(host.None{}, main))
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Runs) != 0 || len(st.Errors) != 1 || !strings.HasPrefix(st.Errors[0], "runs: ") || !strings.Contains(st.Errors[0], "config.toml") {
		t.Errorf("runs %+v, errors %q; want one runs: error naming config.toml", st.Runs, st.Errors)
	}
}
