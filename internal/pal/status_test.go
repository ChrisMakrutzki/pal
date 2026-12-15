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

// A sandboxed worktree whose run configurations can't be told about names why, once, in Errors; a stopped
// container or one that can be looked into adds no error.
func TestStatusSandboxErrors(t *testing.T) {
	port := freePort(t)
	main, worktree := sandboxRepo(t, port)
	name := sandbox.Name(main, worktree)
	status := func(what string) Status {
		t.Helper()
		st, err := GetStatus(NewCtx(host.None{}, worktree))
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		return st
	}
	runsError := func(what string, st Status, want string) {
		t.Helper()
		if len(st.Runs) != 0 || len(st.Errors) != 1 || !strings.HasPrefix(st.Errors[0], "runs: ") || !strings.Contains(st.Errors[0], want) {
			t.Errorf("%s: runs %+v, errors %q; want one runs: error with %q", what, st.Runs, st.Errors, want)
		}
	}

	fakeBoxes(t, errors.New("container list: boom"))
	st := status("list fails")
	runsError("list fails", st, "boom")
	if len(st.Errors) == 1 && (!strings.Contains(st.Text(), "unknown") || !strings.Contains(st.Text(), st.Errors[0])) {
		t.Errorf("list fails: text\n%s", st.Text())
	}

	bare := `[{"configuration":{"id":"` + name + `"},"status":{"state":"running","networks":[]}}]`
	_, restore := sandbox.Fake(func(cmd []string, _ string) (string, error) { return bare, nil })
	runsError("no address", status("no address"), name)
	restore()

	failingLook(t, name)
	runsError("look fails", status("look fails"), "boom")

	fakeBoxes(t, nil) // listed stopped, or not at all
	if st := status("stopped"); len(st.Errors) != 0 || len(st.Runs) != 0 {
		t.Errorf("stopped: runs %+v, errors %q", st.Runs, st.Errors)
	}

	fakeBoxes(t, nil, &box{name: name, ip: "192.168.64.3", cwd: worktree, ports: []int{port}})
	if st := status("running"); len(st.Errors) != 0 || len(st.Runs) != 1 || st.Runs[0].Name != "dev" {
		t.Errorf("running: runs %+v, errors %q", st.Runs, st.Errors)
	}

	os.WriteFile(filepath.Join(main, core.ConfigDir, "config.toml"), []byte("[sandbox\n"), 0o644)
	runsError("broken config", status("broken config"), "config.toml: toml: line 2")
}
