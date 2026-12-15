package pal

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/ChrisMakrutzki/pal/core"
	"github.com/ChrisMakrutzki/pal/host"
	"github.com/ChrisMakrutzki/pal/host/sandbox"
)

// TestHelperListener is a host dev server for the tests below: it listens on a loopback port and prints it.
func TestHelperListener(t *testing.T) {
	if os.Getenv("PAL_HELPER_LISTEN") == "" {
		t.Skip("helper process")
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		os.Exit(2)
	}
	fmt.Println(l.Addr().(*net.TCPAddr).Port)
	for {
		if c, err := l.Accept(); err == nil {
			c.Close()
		}
	}
}

// hostServer starts TestHelperListener in dir and returns its port and process.
func hostServer(t *testing.T, dir string) (int, *os.Process) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=TestHelperListener")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "PAL_HELPER_LISTEN=1")
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	var port int
	if _, err := fmt.Fscan(out, &port); err != nil || port == 0 {
		t.Fatalf("helper port: %v", err)
	}
	return port, cmd.Process
}

// freePort is a port nothing on the host listens on.
func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// sandboxRepo is a repo with a sandboxed worktree whose run configuration "dev" (npm start) serves on port.
func sandboxRepo(t *testing.T, port int) (main, worktree string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	main, worktree = filepath.Join(root, "repo"), filepath.Join(root, "repo.feat")
	git(t, root, "init", "-q", main)
	git(t, main, "commit", "-q", "--allow-empty", "-m", "base")
	git(t, main, "worktree", "add", "-q", "-b", "feat", worktree)
	cfg := filepath.Join(main, core.ConfigDir, "config.toml")
	os.MkdirAll(filepath.Dir(cfg), 0o755)
	os.WriteFile(cfg, []byte(fmt.Sprintf("[sandbox]\nruntime = \"apple\"\nimage = \"img\"\n\n[[run]]\nname = \"dev\"\ncommand = \"npm start\"\nport = %d\n", port)), 0o644)
	return main, worktree
}

// box is a fake sandbox container: it runs at ip, and until it is interrupted node (pid 57, child of npm start)
// listens there on ports, from cwd.
type box struct {
	name, ip, cwd string
	ports         []int
	stopped       bool
}

func (b *box) snapshot() string {
	s := "P 40 1\nA 40 npm\x00start\x00\nC 40 " + b.cwd + "\nP 57 40\nA 57 node\x00server.js\x00\nC 57 " + b.cwd + "\n"
	if b.stopped {
		return s
	}
	for i, p := range b.ports {
		s = fmt.Sprintf("T 00000000:%04X 0A %d\n", p, 900+i) + s + fmt.Sprintf("S 57 %d\n", 900+i)
	}
	return s
}

// fakeBoxes fakes the container CLI with boxes (a stopped container and buildkit listed too); listErr fails
// container list.
func fakeBoxes(t *testing.T, listErr error, boxes ...*box) *[]string {
	t.Helper()
	calls, restore := sandbox.Fake(func(cmd []string, _ string) (string, error) {
		if cmd[1] == "list" {
			if listErr != nil {
				return "", listErr
			}
			l := []string{`{"configuration":{"id":"buildkit"},"status":{"state":"running","networks":[{"ipv4Address":"192.168.64.2/24"}]}}`,
				`{"configuration":{"id":"pal-repo-gone"},"status":{"state":"stopped","networks":[]}}`}
			for _, b := range boxes {
				l = append(l, `{"configuration":{"id":"`+b.name+`"},"status":{"state":"running","networks":[{"ipv4Address":"`+b.ip+`/24"}]}}`)
			}
			return "[" + strings.Join(l, ",") + "]", nil
		}
		for _, b := range boxes {
			if cmd[1] == "exec" && cmd[2] == b.name {
				if strings.HasPrefix(cmd[len(cmd)-1], "kill -INT ") {
					b.stopped = true
					return "", nil
				}
				return b.snapshot(), nil
			}
		}
		return "", fmt.Errorf("container %s: not found", strings.Join(cmd[1:3], " "))
	})
	t.Cleanup(restore)
	return calls
}

// failingLook fakes the container CLI with container name running at 192.168.64.3, and every look inside it failing.
func failingLook(t *testing.T, name string) {
	t.Helper()
	_, restore := sandbox.Fake(func(cmd []string, _ string) (string, error) {
		if cmd[1] == "list" {
			return `[{"configuration":{"id":"` + name + `"},"status":{"state":"running","networks":[{"ipv4Address":"192.168.64.3/24"}]}}]`, nil
		}
		return "", fmt.Errorf("container exec %s: boom", name)
	})
	t.Cleanup(restore)
}

func kills(calls []string) []string {
	var out []string
	for _, c := range calls {
		if strings.Contains(c, " kill -INT ") {
			out = append(out, c)
		}
	}
	return out
}

func step(named map[string]string) *Step {
	return &Step{vals: Values{Named: named}, Vars: map[string]string{}}
}

func TestRunListSandbox(t *testing.T) {
	port := freePort(t)
	main, worktree := sandboxRepo(t, port)
	fakeBoxes(t, nil, &box{name: sandbox.Name(main, worktree), ip: "192.168.64.3", cwd: worktree, ports: []int{port}})
	res, err := runList(NewCtx(host.None{}, worktree), step(map[string]string{}))
	if err != nil {
		t.Fatal(err)
	}
	l := res.(RunList)
	if len(l) != 1 || !l[0].Running || l[0].Address != "192.168.64.3" || l[0].Port != port {
		t.Errorf("run list: %+v", l)
	}
	if want := fmt.Sprintf("192.168.64.3:%d", port); !strings.Contains(l.Text(), want) {
		t.Errorf("text %q, want %q", l.Text(), want)
	}

	// the container is stopped: not running, no address
	fakeBoxes(t, nil)
	res, _ = runList(NewCtx(host.None{}, worktree), step(map[string]string{}))
	if l := res.(RunList); l[0].Running || l[0].Address != "" {
		t.Errorf("stopped container: %+v", l)
	}

	// the container runs with an address, the look inside fails: an error
	failingLook(t, sandbox.Name(main, worktree))
	if res, err := runList(NewCtx(host.None{}, worktree), step(map[string]string{})); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Errorf("look fails: %+v %v", res, err)
	}
}

func TestListPortsSandbox(t *testing.T) {
	port := freePort(t)
	main, worktree := sandboxRepo(t, port)
	hostPort, _ := hostServer(t, worktree)
	name := sandbox.Name(main, worktree)
	os.Mkdir(worktree+"/web", 0o755)
	// a run configuration on the host server's port: in a sandboxed worktree it runs in the container, so the host
	// listener isn't it
	f, _ := os.OpenFile(filepath.Join(main, core.ConfigDir, "config.toml"), os.O_APPEND|os.O_WRONLY, 0)
	fmt.Fprintf(f, "\n[[run]]\nname = \"api\"\ncommand = \"go run .\"\nport = %d\n", hostPort)
	f.Close()
	fakeBoxes(t, nil,
		&box{name: name, ip: "192.168.64.3", cwd: worktree + "/web", ports: []int{port}},
		&box{name: "pal-other-x", ip: "192.168.64.4", cwd: "/elsewhere", ports: []int{port}}) // no checkout of this project
	c := NewCtx(host.None{}, worktree)
	ps, err := listPorts(c, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(ps) != 2 {
		t.Fatalf("ports %+v, want the host one and the container one", ps)
	}
	var h, b PortState
	for _, p := range ps {
		if p.Container == "" {
			h = p
		} else {
			b = p
		}
	}
	if h.Port != hostPort || h.Worktree != worktree || h.Address != "" || h.Config != "" {
		t.Errorf("host listener: %+v", h)
	}
	want := PortState{Port: port, PID: 57, Command: "node", Worktree: worktree, Branch: "feat", Config: "dev", Address: "192.168.64.3", Container: name}
	if b != want {
		t.Errorf("container listener:\n got %+v\nwant %+v", b, want)
	}
	text := PortList(ps).Text()
	if !strings.Contains(text, "192.168.64.3:"+strconv.Itoa(port)) || !strings.Contains(text, "pid 57 in "+name) || !strings.Contains(text, ":"+strconv.Itoa(hostPort)) {
		t.Errorf("text:\n%s", text)
	}

	// container missing: host listeners only, no error
	fakeBoxes(t, errors.New(`exec: "container": executable file not found in $PATH`))
	ps, err = listPorts(c, false)
	if err != nil || len(ps) != 1 || ps[0].Port != hostPort {
		t.Errorf("no container CLI: %+v %v", ps, err)
	}
}

func TestPortStopSandbox(t *testing.T) {
	port := freePort(t)
	main, worktree := sandboxRepo(t, port)
	name := sandbox.Name(main, worktree)
	b3 := &box{name: name, ip: "192.168.64.3", cwd: worktree, ports: []int{port}}
	b4 := &box{name: "pal-repo-repo.other", ip: "192.168.64.4", cwd: worktree, ports: []int{port}}
	calls := fakeBoxes(t, nil, b3, b4)
	c := NewCtx(host.None{}, worktree)
	p := strconv.Itoa(port)

	_, err := portStop(c, step(map[string]string{"port": p}))
	if want := "nothing on the host listens on port " + p + "; in sandboxes: 192.168.64.3:" + p + ", 192.168.64.4:" + p; err == nil || err.Error() != want {
		t.Errorf("bare port: %v, want %q", err, want)
	}
	if _, err := portStop(c, step(map[string]string{"port": "192.168.64.9:" + p})); err == nil || err.Error() != "nothing listens on 192.168.64.9:"+p {
		t.Errorf("unknown address: %v", err)
	}
	if len(kills(*calls)) != 0 {
		t.Errorf("stopped something: %q", kills(*calls))
	}

	if _, err := portStop(c, step(map[string]string{"port": "192.168.64.3:" + p})); err != nil {
		t.Fatal(err)
	}
	if want := []string{"container exec " + name + " sh -c kill -INT 57"}; fmt.Sprint(kills(*calls)) != fmt.Sprint(want) || b4.stopped {
		t.Errorf("kills %q, want %q (other stopped: %v)", kills(*calls), want, b4.stopped)
	}

	t.Setenv("PAL_PROJECTS", filepath.Dir(main)) // candidates are of every checkout under it
	cands, err := portCandidates(c)
	if err != nil || len(cands) != 1 || cands[0].Value != "192.168.64.4:"+p || cands[0].Label != "192.168.64.4:"+p+"  repo.feat · feat" {
		t.Errorf("candidates: %+v %v", cands, err)
	}
}

func TestPortStopAllSandbox(t *testing.T) {
	port := freePort(t)
	main, worktree := sandboxRepo(t, port)
	hostPort, _ := hostServer(t, worktree)
	name := sandbox.Name(main, worktree)
	b := &box{name: name, ip: "192.168.64.3", cwd: worktree, ports: []int{port, port + 1}} // one pid, two ports
	calls := fakeBoxes(t, nil, b)
	c := NewCtx(host.None{}, worktree)
	res, err := portStopAll(c, step(map[string]string{}))
	if err != nil {
		t.Fatal(err)
	}
	if n := len(res.(PortsStopped).Stopped); n != 3 {
		t.Errorf("stopped %d servers, want 3: %+v", n, res)
	}
	if want := []string{"container exec " + name + " sh -c kill -INT 57"}; fmt.Sprint(kills(*calls)) != fmt.Sprint(want) {
		t.Errorf("kills %q, want %q", kills(*calls), want)
	}
	if conn, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(hostPort)); err == nil {
		conn.Close()
		t.Errorf("host server on %d still listens", hostPort)
	}
}
