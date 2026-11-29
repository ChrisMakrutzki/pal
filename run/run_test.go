package run

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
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
