package rex

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeRex puts a rex on PATH that runs a new session's command here, at once, and copies with cp; it logs its
// command lines to the returned file.
func fakeRex(t *testing.T) string {
	dir := t.TempDir()
	log := filepath.Join(dir, "log")
	script := `#!/bin/sh
echo "$*" >>` + log + `
[ "$1" = -S ] && shift 2
case "$1" in
new) while [ "$1" != -- ]; do shift; done; shift; [ -z "$FAKE_REX_NO_SHELL" ] && "$@" >/dev/null 2>&1
  echo '{"session_id":"s1","initial_windows":[{"block_ids":["b1"]}]}' ;;
cp) cp -R "${3#:}" "$4" ;;
capture) echo "no shell here" ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "rex"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	old := onRoot
	onRoot = dir
	t.Cleanup(func() { onRoot = old })
	return log
}

func TestRunOnRelaysOutputAndStatus(t *testing.T) {
	log := fakeRex(t)
	long := strings.Repeat("x", 5000) // a terminal would wrap it
	r, err := (&Host{}).RunOn("box", []string{"sh", "-c", `echo '{"ok":false,"text":"` + long + `"}'; echo oops >&2; exit 3`})
	if err != nil {
		t.Fatal(err)
	}
	if string(r.Stdout) != `{"ok":false,"text":"`+long+`"}`+"\n" || string(r.Stderr) != "oops\n" || r.Code != 3 {
		t.Errorf("got %q %q %d", r.Stdout, r.Stderr, r.Code)
	}
	b, _ := os.ReadFile(log)
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 4 || !strings.HasPrefix(lines[0], "-S box new pal --on --json --keep-open -c ~ -- sh -c ") ||
		lines[1] != "-S box wait -s s1 b1" || !strings.HasPrefix(lines[2], "-S box cp -r :"+filepath.Dir(log)+"/pal-on-") || lines[3] != "-S box kill s1" {
		t.Errorf("ran:\n%s", b)
	}
}

// When the script never ran (no files to copy), the screen says why.
func TestRunOnReportsTheScreen(t *testing.T) {
	fakeRex(t)
	t.Setenv("FAKE_REX_NO_SHELL", "1")
	_, err := (&Host{}).RunOn("box", []string{"pal"})
	if err == nil || err.Error() != "box: no shell here" {
		t.Errorf("err %v", err)
	}
}
