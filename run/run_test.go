package run

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ChrisMakrutzki/pal/core"
	"github.com/ChrisMakrutzki/pal/host/sandbox"
)

// fakeTabs is one tab whose output grows with each read, after outputs[0] before the start.
type fakeTabs struct {
	outputs []string
	reads   int
	started bool
}

func (f *fakeTabs) RunInTab(label, dir, command string, closeOnExit bool) error {
	f.started = true
	return nil
}
func (f *fakeTabs) Roots() (map[int]string, error) { return map[int]string{}, nil }
func (f *fakeTabs) Interrupt(string) error         { return nil }
func (f *fakeTabs) Read(label, dir string, lines int) (string, error) {
	i := min(f.reads, len(f.outputs)-1)
	f.reads++
	return f.outputs[i], nil
}

func TestStartAndWait(t *testing.T) {
	cfg := Config{Name: "dev", Command: "true"}
	// the old run's output already says ready: only new output counts
	f := &fakeTabs{outputs: []string{"old\nready\n", "old\nready\nbuilding\n", "old\nready\nbuilding\nready\n"}}
	if err := StartAndWait(f, cfg, t.TempDir(), "ready", 10*time.Second); err != nil || !f.started || f.reads != 3 {
		t.Errorf("reused tab: err %v, reads %d", err, f.reads)
	}
	// a fresh tab (old text gone) counts from its start
	f = &fakeTabs{outputs: []string{"old ready", "ready"}}
	if err := StartAndWait(f, cfg, t.TempDir(), "ready", 10*time.Second); err != nil {
		t.Errorf("fresh tab: %v", err)
	}
	// the echoed command (wrapped by the terminal) holds the text, the output doesn't yet
	echo := Config{Name: "dev", Command: "echo booting; echo READY now"}
	echoed := "export X && echo booting; ech\no READY now\n$ export X && echo booting; echo REA\nDY now\n"
	f = &fakeTabs{outputs: []string{"", echoed + "booting\n", echoed + "booting\nREADY now\n"}}
	if err := StartAndWait(f, echo, t.TempDir(), "READY", 10*time.Second); err != nil || f.reads != 3 {
		t.Errorf("echoed command: err %v, reads %d (want the third read)", err, f.reads)
	}
	f = &fakeTabs{outputs: []string{"", "boom\n[exited 1: Enter closes this tab]"}}
	if err := StartAndWait(f, cfg, t.TempDir(), "ready", 10*time.Second); err == nil || !strings.Contains(err.Error(), "exited") {
		t.Errorf("exited: %v", err)
	}
	f = &fakeTabs{outputs: []string{"", "still building"}}
	if err := StartAndWait(f, cfg, t.TempDir(), "ready", time.Second); err == nil || !strings.Contains(err.Error(), "still building") {
		t.Errorf("timeout: %v", err)
	}
}

// TestHelperListener is the process TestStopPort stops: it listens on a loopback port and prints it.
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

func TestStopPort(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=TestHelperListener")
	cmd.Env = append(os.Environ(), "PAL_HELPER_LISTEN=1")
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	var port int
	if _, err := fmt.Fscan(out, &port); err != nil || port == 0 {
		t.Fatalf("helper port: %v", err)
	}
	if len(listening(port)) == 0 {
		t.Fatalf("nothing listens on %d", port)
	}
	if err := StopPort(&fakeTabs{outputs: []string{""}}, port); err != nil { // in no terminal: SIGINT
		t.Fatal(err)
	}
	if len(listening(port)) != 0 {
		t.Errorf("port %d still in use", port)
	}
}

func TestWaitFor(t *testing.T) {
	cfg := Config{Name: "dev", Command: "npm start"}
	// a reused tab: the last run (after its echo) hasn't said ready yet, the older one had
	f := &fakeTabs{outputs: []string{"$ npm start\nready\n^C\n$ npm start\nbuilding\n", "$ npm start\nready\n^C\n$ npm start\nbuilding\nready\n"}}
	if err := WaitFor(f, cfg, t.TempDir(), "ready", 10*time.Second); err != nil || f.reads != 2 {
		t.Errorf("reused tab: err %v reads %d", err, f.reads)
	}
	// a tab that is the server's own program (no echo): all of it counts
	f = &fakeTabs{outputs: []string{"compiling\nready on :4200\n"}}
	if err := WaitFor(f, cfg, t.TempDir(), "ready", 10*time.Second); err != nil || f.reads != 1 {
		t.Errorf("own tab: err %v reads %d", err, f.reads)
	}
	f = &fakeTabs{outputs: []string{"$ npm start\nerror\n[exited 1: Enter closes this tab]"}}
	if err := WaitFor(f, cfg, t.TempDir(), "ready", 10*time.Second); err == nil || !strings.Contains(err.Error(), "exited") {
		t.Errorf("exited: %v", err)
	}
}

// relabelTabs is a tab that can be renamed; its command writes port to the port file after a while, if port is set.
type relabelTabs struct {
	fakeTabs
	file  string
	port  string
	shown []string
}

func (f *relabelTabs) RunInTab(label, dir, command string, closeOnExit bool) error {
	if f.port != "" {
		go func() {
			time.Sleep(300 * time.Millisecond)
			_ = os.WriteFile(f.file, []byte(f.port+"\n"), 0o644)
		}()
	}
	return f.fakeTabs.RunInTab(label, dir, command, closeOnExit)
}

func (f *relabelTabs) Relabel(label, shown string) error {
	f.shown = append(f.shown, label+" -> "+shown)
	return nil
}

func TestStartShowsPort(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{Name: "Staging", Command: "true", PortFile: ".port"}
	// the first run writes the port file: Start waits for it
	f := &relabelTabs{file: dir + "/.port", port: "54321"}
	if err := Start(f, cfg, dir); err != nil || fmt.Sprint(f.shown) != "[run: Staging -> run: Staging :54321]" {
		t.Errorf("new port file: %v %q", err, f.shown)
	}
	// a later run keeps the port it wrote: shown at once
	f = &relabelTabs{}
	if err := Start(f, cfg, dir); err != nil || fmt.Sprint(f.shown) != "[run: Staging -> run: Staging :54321]" {
		t.Errorf("known port: %v %q", err, f.shown)
	}
	// a fixed port is shown as it is; no port, no rename
	f = &relabelTabs{}
	_ = Start(f, Config{Name: "api", Command: "true", Port: 54322}, dir)
	_ = Start(f, Config{Name: "watch", Command: "true"}, dir)
	if fmt.Sprint(f.shown) != "[run: api -> run: api :54322]" {
		t.Errorf("fixed port: %q", f.shown)
	}
	// a port file that never comes: the tab keeps its label
	defer func(w time.Duration) { portWait = w }(portWait)
	portWait = 500 * time.Millisecond
	f = &relabelTabs{}
	if err := Start(f, Config{Name: "x", Command: "true", PortFile: ".none"}, dir); err != nil || len(f.shown) != 0 {
		t.Errorf("no port file: %v %q", err, f.shown)
	}
}

func TestIsTab(t *testing.T) {
	for shown, want := range map[string]bool{
		"run: Staging": true, "run: Staging :4202": true,
		"run: Staging Prod": false, "run: Staging :x": false, "run: Stag": false, "run: Staging :": false,
	} {
		if IsTab(shown, "run: Staging") != want {
			t.Errorf("IsTab(%q) = %v", shown, !want)
		}
	}
}

// sandboxed is a worktree of a repo whose config has [sandbox] and the given run tables; root is free of symlinks
// (/var is /private/var on macOS), as git reports paths.
func sandboxed(t *testing.T, runs string) (main, worktree string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	main, worktree = filepath.Join(root, "main"), filepath.Join(root, "main.feat")
	for _, args := range [][]string{
		{"init", "-q", main},
		{"-C", main, "commit", "-q", "--allow-empty", "-m", "base"},
		{"-C", main, "worktree", "add", "-q", "-b", "feat", worktree},
	} {
		cmd := exec.Command("git", append([]string{"-c", "user.email=t@t", "-c", "user.name=t", "-c", "init.defaultBranch=main"}, args...)...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	os.MkdirAll(filepath.Join(main, core.ConfigDir), 0o755)
	cfg := "[sandbox]\nruntime = \"apple\"\nimage = \"img\"\n" + runs
	if err := os.WriteFile(filepath.Join(main, core.ConfigDir, "config.toml"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	return main, worktree
}

// fakeBox fakes the container CLI: the container name runs at 192.168.64.3 when running is set, and each snapshot
// is the next of snaps (the last one repeats). It returns the calls.
func fakeBox(t *testing.T, name string, running bool, snaps ...string) *[]string {
	t.Helper()
	n := 0
	calls, restore := sandbox.Fake(func(cmd []string, _ string) (string, error) {
		switch {
		case cmd[1] == "list" && running:
			return `[{"configuration":{"id":"` + name + `"},"status":{"state":"running","networks":[{"ipv4Address":"192.168.64.3/24"}]}}]`, nil
		case cmd[1] == "list":
			return `[{"configuration":{"id":"` + name + `"},"status":{"state":"stopped","networks":[]}}]`, nil
		case cmd[1] == "exec" && strings.HasPrefix(cmd[len(cmd)-1], "kill "):
			return "", nil
		case cmd[1] == "exec":
			s := snaps[min(n, len(snaps)-1)]
			n++
			return s, nil
		}
		return "", fmt.Errorf("unexpected %q", cmd)
	})
	t.Cleanup(restore)
	return calls
}

// snap is a container snapshot: npm start (pid 40, in cwd) runs node (pid 57), which listens on port, if not 0.
func snap(port int, cwd, command string) string {
	s := "P 1 0\nA 1 sleep\x00infinity\x00\nC 1 /\n" +
		"P 40 1\nA 40 " + strings.ReplaceAll(command, " ", "\x00") + "\x00\nC 40 " + cwd + "\n" +
		"P 57 40\nA 57 node\x00server.js\x00\nC 57 " + cwd + "\n"
	if port > 0 {
		s = fmt.Sprintf("T 00000000:%04X 0A 900\nT 00000000000000000000000000000000:%04X 0A 901\n", port, port) + s + "S 57 900\nS 57 901\n"
	}
	return s
}

func TestRunningInSandbox(t *testing.T) {
	main, worktree := sandboxed(t, "")
	name := sandbox.Name(main, worktree)
	dev := Config{Name: "dev", Command: "npm start", Port: 4200}
	cfgs := []Config{dev}
	addr := func() string {
		a, err := Address(worktree)
		if err != nil {
			t.Errorf("Address: %v", err)
		}
		return a
	}
	fakeBox(t, name, true, snap(4200, worktree, "npm start"))
	if on, err := Running(cfgs, dev, worktree); !on || err != nil || addr() != "192.168.64.3" {
		t.Errorf("listener in the container: running %v, %v (address %q)", on, err, addr())
	}
	fakeBox(t, name, true, snap(4300, worktree, "npm start"))
	if on, err := Running(cfgs, dev, worktree); on || err != nil {
		t.Errorf("listener on another port: running %v, %v", on, err)
	}
	calls := fakeBox(t, name, false, snap(4200, worktree, "npm start"))
	if on, err := Running(cfgs, dev, worktree); on || err != nil || addr() != "" {
		t.Errorf("container stopped: running %v, %v", on, err)
	}
	for _, c := range *calls {
		if strings.Contains(c, " exec ") {
			t.Errorf("container stopped: looked inside: %q", c)
		}
	}

	// a port_file port counts only for a listener whose cwd is in the worktree
	os.WriteFile(filepath.Join(worktree, ".port"), []byte("4300\n"), 0o644)
	pf := Config{Name: "pf", Command: "npm start", PortFile: ".port"}
	fakeBox(t, name, true, snap(4300, worktree+"/web", "npm start"))
	if on, err := Running([]Config{pf}, pf, worktree); !on || err != nil {
		t.Errorf("port_file, cwd in the worktree: running %v, %v", on, err)
	}
	fakeBox(t, name, true, snap(4300, worktree+".other", "npm start"))
	if on, err := Running([]Config{pf}, pf, worktree); on || err != nil {
		t.Errorf("port_file, cwd in another worktree: running %v, %v", on, err)
	}

	// configs sharing a port: the one whose command an ancestor runs
	staging, prod := Config{Name: "Staging", Command: "npm start", Port: 4200}, Config{Name: "Prod", Command: "npm start -- --prod", Port: 4200}
	shared := []Config{staging, prod}
	fakeBox(t, name, true, snap(4200, worktree, "npm start -- --prod"))
	onProd, errProd := Running(shared, prod, worktree)
	onStaging, errStaging := Running(shared, staging, worktree)
	if !onProd || onStaging || errProd != nil || errStaging != nil {
		t.Errorf("shared port: Prod %v (%v), Staging %v (%v); want only Prod", onProd, errProd, onStaging, errStaging)
	}
}

// hostTabs fails the test when a host terminal is interrupted.
type hostTabs struct {
	fakeTabs
	t *testing.T
}

func (h *hostTabs) Interrupt(term string) error {
	h.t.Errorf("host Interrupt(%q)", term)
	return nil
}

func TestStopInSandbox(t *testing.T) {
	main, worktree := sandboxed(t, "")
	name := sandbox.Name(main, worktree)
	dev := Config{Name: "dev", Command: "npm start", Port: 4200}
	tabs := &hostTabs{t: t}
	on, off := snap(4200, worktree, "npm start"), snap(0, worktree, "npm start")
	calls := fakeBox(t, name, true, on, on, off)
	if err := Stop(tabs, dev, worktree); err != nil {
		t.Fatal(err)
	}
	list, look := "container list --all --format json", "container exec "+name+" sh -c "
	want := []string{list, look, "container exec " + name + " sh -c kill -INT 57", look, look}
	if len(*calls) != len(want) {
		t.Fatalf("calls %q, want %q", *calls, want)
	}
	for i, c := range *calls {
		if !strings.HasPrefix(c, want[i]) || want[i] == look && strings.Contains(c, "kill") {
			t.Errorf("call %d: %q, want %q…", i, c, want[i])
		}
	}

	// no port: nothing to look for, the container isn't asked
	calls = fakeBox(t, name, true, on)
	if err := Stop(tabs, Config{Name: "watch", Command: "npm run watch"}, worktree); err != nil || len(*calls) != 0 {
		t.Errorf("no port: %v %q", err, *calls)
	}

	// the container isn't running: nothing to stop
	calls = fakeBox(t, name, false, on)
	if err := Stop(tabs, dev, worktree); err != nil || len(*calls) != 1 {
		t.Errorf("container stopped: %v %q", err, *calls)
	}

	defer func(w time.Duration) { boxWait = w }(boxWait)
	boxWait = 600 * time.Millisecond
	fakeBox(t, name, true, on)
	if err := Stop(tabs, dev, worktree); err == nil || err.Error() != "port 192.168.64.3:4200 is still in use" {
		t.Errorf("never freed: %v", err)
	}
}

// A sandboxed worktree whose container can't be told about never falls back to the host: a config that can't be
// read, a running container without an address, a look inside that fails while it still runs.
func TestSandboxErrors(t *testing.T) {
	main, worktree := sandboxed(t, "")
	name := sandbox.Name(main, worktree)
	dev := Config{Name: "dev", Command: "npm start", Port: 4200}
	tabs := &hostTabs{t: t}

	bare := `[{"configuration":{"id":"` + name + `"},"status":{"state":"running","networks":[]}}]`
	_, restore := sandbox.Fake(func(cmd []string, _ string) (string, error) { return bare, nil })
	if _, err := Address(worktree); err == nil || !strings.Contains(err.Error(), name) {
		t.Errorf("no address: Address %v", err)
	}
	if err := Stop(tabs, dev, worktree); err == nil || !strings.Contains(err.Error(), name) {
		t.Errorf("no address: Stop %v", err)
	}
	if on, err := Running([]Config{dev}, dev, worktree); on || err == nil || !strings.Contains(err.Error(), name) {
		t.Errorf("no address: Running %v, %v", on, err)
	}
	restore()

	// running with an address, the look inside fails: not running, and the look's error
	_, restore = sandbox.Fake(func(cmd []string, _ string) (string, error) {
		if cmd[1] == "list" {
			return `[{"configuration":{"id":"` + name + `"},"status":{"state":"running","networks":[{"ipv4Address":"192.168.64.3/24"}]}}]`, nil
		}
		return "", fmt.Errorf("container exec %s: boom", name)
	})
	if on, err := Running([]Config{dev}, dev, worktree); on || err == nil || !strings.Contains(err.Error(), "boom") {
		t.Errorf("look fails: Running %v, %v", on, err)
	}
	restore()

	// the look after the interrupt fails: an error while the container runs, done once it stopped
	on := snap(4200, worktree, "npm start")
	for _, stopped := range []bool{false, true} {
		looks, killed := 0, false
		_, restore = sandbox.Fake(func(cmd []string, _ string) (string, error) {
			switch {
			case cmd[1] == "list" && killed && stopped:
				return `[{"configuration":{"id":"` + name + `"},"status":{"state":"stopped","networks":[]}}]`, nil
			case cmd[1] == "list":
				return `[{"configuration":{"id":"` + name + `"},"status":{"state":"running","networks":[{"ipv4Address":"192.168.64.3/24"}]}}]`, nil
			case strings.HasPrefix(cmd[len(cmd)-1], "kill "):
				killed = true
				return "", nil
			}
			if looks++; looks > 1 {
				return "", fmt.Errorf("container exec %s: boom", name)
			}
			return on, nil
		})
		err := Stop(tabs, dev, worktree)
		if stopped && err != nil || !stopped && (err == nil || !strings.Contains(err.Error(), "boom")) {
			t.Errorf("look fails, container stopped %v: %v", stopped, err)
		}
		restore()
	}

	// a config that can't be read: an error, not the host
	os.WriteFile(filepath.Join(main, core.ConfigDir, "config.toml"), []byte("[sandbox\n"), 0o644)
	calls, restore := sandbox.Fake(func(cmd []string, _ string) (string, error) { return "", nil })
	defer restore()
	if err := Stop(tabs, dev, worktree); err == nil {
		t.Errorf("broken config: Stop succeeded")
	}
	if _, err := Address(worktree); err == nil {
		t.Errorf("broken config: Address succeeded")
	}
	if on, err := Running([]Config{dev}, dev, worktree); on || err == nil {
		t.Errorf("broken config: Running %v, %v", on, err)
	}
	if Listeners(dev, worktree) != nil || len(*calls) != 0 {
		t.Errorf("broken config: listeners, or calls %q", *calls)
	}
}
