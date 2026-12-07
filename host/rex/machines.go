package rex

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/ChrisMakrutzki/pal/host"
	"github.com/ChrisMakrutzki/pal/host/internal/kit"
)

// onScript runs "$@" with its output and exit status in the folder $0, which it removes a minute later, when rex cp
// has fetched them (and the session has ended: the hangup doesn't stop the removal).
const onScript = `mkdir -p "$0" && "$@" >"$0/out" 2>"$0/err"; echo $? >"$0/status"; ` +
	`(trap '' HUP; sleep 60; rm -rf "$0") </dev/null >/dev/null 2>&1 &`

// onRoot is the folder on the other machine that holds onScript's folders.
var onRoot = "/tmp"

// RunOn runs argv on the Rex server machine names (a label from rex hosts, or an address), in a session of its own
// that it ends afterwards. Its output comes back as files through rex cp, as written: a terminal's screen would
// wrap long lines.
func (*Host) RunOn(machine string, argv []string) (host.Ran, error) {
	dir := fmt.Sprintf("%s/pal-on-%d-%d", onRoot, os.Getpid(), time.Now().UnixNano())
	var res struct {
		ID      string `json:"session_id"`
		Windows []struct {
			Blocks []string `json:"block_ids"`
		} `json:"initial_windows"`
	}
	args := append([]string{"-S", machine, "new", "pal --on", "--json", "--keep-open", "-c", "~", "--", "sh", "-c", onScript, dir}, argv...)
	if err := kit.Call(&res, "", "rex", args...); err != nil { // why, without the script
		return host.Ran{}, fmt.Errorf("%s: %s", machine, strings.TrimPrefix(err.Error(), "rex "+strings.Join(args, " ")+": "))
	}
	if res.ID == "" || len(res.Windows) == 0 || len(res.Windows[0].Blocks) == 0 {
		return host.Ran{}, fmt.Errorf("rex new: unexpected result")
	}
	defer kit.Call(nil, "", "rex", "-S", machine, "kill", res.ID)
	block := res.Windows[0].Blocks[0]
	_ = kit.Call(nil, "", "rex", "-S", machine, "wait", "-s", res.ID, block) // argv's status, which status holds

	local, err := os.MkdirTemp("", "pal-on-")
	if err != nil {
		return host.Ran{}, err
	}
	defer os.RemoveAll(local)
	if err := kit.Call(nil, "", "rex", "-S", machine, "cp", "-r", ":"+dir, local); err != nil {
		// the script didn't get to write its files: the screen says why
		if screen, _ := exec.Command("rex", "-S", machine, "capture", "-s", res.ID, "-b", block, "--trim", "--unwrap").Output(); len(strings.TrimSpace(string(screen))) > 0 {
			return host.Ran{}, fmt.Errorf("%s: %s", machine, strings.TrimSpace(string(screen)))
		}
		return host.Ran{}, err
	}
	got := filepath.Join(local, filepath.Base(dir))
	var r host.Ran
	r.Stdout, _ = os.ReadFile(filepath.Join(got, "out"))
	r.Stderr, _ = os.ReadFile(filepath.Join(got, "err"))
	st, _ := os.ReadFile(filepath.Join(got, "status"))
	if r.Code, err = strconv.Atoi(strings.TrimSpace(string(st))); err != nil {
		return host.Ran{}, fmt.Errorf("%s: no exit status from %s", machine, argv[0])
	}
	return r, nil
}
