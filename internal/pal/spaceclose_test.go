package pal

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ChrisMakrutzki/pal/core"
	"github.com/ChrisMakrutzki/pal/host"
	"github.com/ChrisMakrutzki/pal/host/sandbox"
)

// closeHost records closing its space (id, "" for none) in log.
type closeHost struct {
	host.None
	log *[]string
	id  string
}

func (h closeHost) Find(string) (string, error) { return h.id, nil }
func (h closeHost) Close(id string) error       { *h.log = append(*h.log, "close "+id); return nil }

// space.close stops the worktree's sandbox container before closing its space, and also when no space is open.
func TestSpaceCloseSandbox(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	main, worktree := filepath.Join(root, "repo"), filepath.Join(root, "repo.feat")
	git(t, root, "init", "-q", main)
	git(t, main, "commit", "-q", "--allow-empty", "-m", "base")
	git(t, main, "worktree", "add", "-q", "-b", "feat", worktree)
	cfg := filepath.Join(main, core.ConfigDir, "config.toml")
	os.MkdirAll(filepath.Dir(cfg), 0o755)
	name := sandbox.Name(main, worktree)

	var log []string
	_, restore := sandbox.Fake(func(cmd []string, _ string) (string, error) {
		log = append(log, strings.Join(cmd, " "))
		if cmd[1] == "list" {
			return `[{"status":"running","configuration":{"id":"` + name + `"}}]`, nil
		}
		return "", nil
	})
	defer restore()

	list, stop := "container list --all --format json", "container stop pal-repo-repo.feat"
	for _, tc := range []struct {
		config, id string
		want       []string
	}{
		{"[sandbox]\nruntime = \"apple\"\nimage = \"img\"\n", "s1", []string{list, stop, "close s1"}},
		{"[sandbox]\nruntime = \"apple\"\nimage = \"img\"\n", "", []string{list, stop}},
		{"issues_repo = \"o/r\"\n", "s1", []string{"close s1"}},
	} {
		os.WriteFile(cfg, []byte(tc.config), 0o644)
		log = nil
		c := NewCtx(closeHost{log: &log, id: tc.id}, worktree)
		s := &Step{vals: Values{Named: map[string]string{}}, Vars: map[string]string{}}
		if _, err := spaceClose(c, s); err != nil || !reflect.DeepEqual(log, tc.want) {
			t.Errorf("%q, space %q: %q %v, want %q", tc.config, tc.id, log, err, tc.want)
		}
	}
}
