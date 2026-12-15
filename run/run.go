// Package run starts and stops a project's run configurations (dev servers and the like): the [[run]] tables of
// .pal/config.toml (see core.Config).
//
// A configuration runs in its own tab, "run: <name>", in the space it is started from; starting it again reuses the
// tab. The tab shows its port once known, "run: <name> :<port>", where the app can rename tabs (Relabeler); finding the
// tab by its label ignores that suffix. Its port, when it has one, is freed first. Port is fixed and shared by all worktrees; port_file, relative to the
// worktree, holds the port the command picked for itself instead, so each worktree runs its own server.
package run

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/ChrisMakrutzki/pal/core"
	"github.com/ChrisMakrutzki/pal/host/sandbox"
)

type Config = core.RunConfig

// HasPort reports whether c has a port to stop it by.
func HasPort(c Config) bool { return c.Port > 0 || c.PortFile != "" }

// TabLabel is the tab c runs in: the label it is found by.
func TabLabel(c Config) string { return "run: " + c.Name }

// ShownLabel is what c's tab shows while it serves on port: its label with the port, or the label alone when port is 0.
func ShownLabel(c Config, port int) string {
	if port <= 0 {
		return TabLabel(c)
	}
	return TabLabel(c) + " :" + strconv.Itoa(port)
}

// IsTab reports whether a tab showing shown is the tab labelled label: the same, or label with a port (ShownLabel).
func IsTab(shown, label string) bool {
	rest, ok := strings.CutPrefix(shown, label+" :")
	if !ok {
		return shown == label
	}
	_, err := strconv.Atoi(rest)
	return err == nil
}

// Relabeler is terminals whose tabs can show another label than the one they are found by.
type Relabeler interface {
	// Relabel makes the tab labelled label (see IsTab) in the current space show shown.
	Relabel(label, shown string) error
}

// portWait is how long Start waits for a new port_file to be written, to show its port in the tab.
var portWait = 15 * time.Second

// showPort shows port in c's tab, if the terminals can rename tabs; it is cosmetic, so failing is ignored.
func showPort(t Terminals, c Config, port int) {
	if r, ok := t.(Relabeler); ok && port > 0 {
		_ = r.Relabel(TabLabel(c), ShownLabel(c, port))
	}
}

// PortIn is c's port in worktree dir, 0 when it has none or its port_file is not written yet.
func PortIn(c Config, dir string) int {
	if c.PortFile == "" {
		return c.Port
	}
	b, err := os.ReadFile(filepath.Join(dir, c.PortFile))
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	return n
}

// Terminals is what starting and stopping needs from the host: tabs of the current space by label, and the
// terminals of all spaces with the pid their programs descend from.
type Terminals interface {
	// RunInTab runs command in the tab labelled label in the current space, in dir: typed into the tab's shell,
	// creating the tab if it is missing, or with closeOnExit as the program of a new tab that closes when it ends.
	RunInTab(label, dir, command string, closeOnExit bool) error
	// Roots maps the root pid of each terminal (every program in it descends from it) to the terminal.
	Roots() (map[int]string, error)
	// Interrupt presses ctrl+c in the terminal.
	Interrupt(terminal string) error
	// Read is the text of the tab labelled label (for a run in worktree dir): screen and history, its last lines
	// at most (all when lines <= 0).
	Read(label, dir string, lines int) (string, error)
}

// Headless is terminals that may run a command detached, without a terminal and so without a TTY.
type Headless interface {
	Headless() bool
}

// HasTTY reports whether what t runs has a terminal: all but Headless terminals that say they run detached.
func HasTTY(t Terminals) bool {
	h, ok := t.(Headless)
	return !ok || !h.Headless()
}

// WorktreeRoot is the top of the worktree containing dir.
func WorktreeRoot(dir string) string {
	if out, err := core.Run(dir, "git", "rev-parse", "--show-toplevel"); err == nil {
		return out
	}
	return dir
}

// Load returns the run configurations of dir's project.
func Load(dir string) ([]Config, error) {
	cfg, err := core.LoadConfig(dir)
	return From(cfg), err
}

// From is the run configurations of a config: those with a name and a command.
func From(cfg core.Config) []Config {
	var cfgs []Config
	for _, c := range cfg.Run {
		if c.Name != "" && c.Command != "" {
			cfgs = append(cfgs, c)
		}
	}
	return cfgs
}

// Find is the configuration named name.
func Find(cfgs []Config, name string) (Config, error) {
	var names []string
	for _, c := range cfgs {
		if c.Name == name {
			return c, nil
		}
		names = append(names, c.Name)
	}
	if len(names) == 0 {
		return Config{}, fmt.Errorf("no run configurations: add [[run]] to .pal/config.toml")
	}
	return Config{}, fmt.Errorf("no run configuration %q (have: %s)", name, strings.Join(names, ", "))
}

func listening(port int) []int {
	out, _ := exec.Command("lsof", "-nP", "-t", fmt.Sprintf("-iTCP:%d", port), "-sTCP:LISTEN").Output()
	var pids []int
	for _, f := range strings.Fields(string(out)) {
		if n, err := strconv.Atoi(f); err == nil {
			pids = append(pids, n)
		}
	}
	return pids
}

// procs is where servers are looked for: the host's processes, or a snapshot of a sandbox container's.
type procs interface {
	listening(port int) []int
	cwdOf(pid int) string
	parentOf(pid int) int
	argsOf(pid int) string
}

type hostProcs struct{}

func (hostProcs) listening(port int) []int { return listening(port) }
func (hostProcs) cwdOf(pid int) string     { return cwdOf(pid) }
func (hostProcs) parentOf(pid int) int     { return parentOf(pid) }
func (hostProcs) argsOf(pid int) string {
	out, _ := exec.Command("ps", "-o", "args=", "-p", strconv.Itoa(pid)).Output()
	return string(out)
}

type boxProcs sandbox.Snapshot

func (b boxProcs) listening(port int) []int {
	var pids []int
	for _, l := range b.Listeners {
		if l.Port == port {
			pids = append(pids, l.PID)
		}
	}
	return pids
}
func (b boxProcs) cwdOf(pid int) string  { return b.Procs[pid].Cwd }
func (b boxProcs) parentOf(pid int) int  { return b.Procs[pid].PPID }
func (b boxProcs) argsOf(pid int) string { return b.Procs[pid].Args }

// boxOf is the sandbox container of worktree dir's space, "" when dir isn't sandboxed: then its servers run on the
// host. A config that can't be read is an error, not the host: it may be a sandboxed one.
func boxOf(dir string) (string, error) {
	main, worktree := core.ProjectRoot(dir), WorktreeRoot(dir)
	c, err := sandbox.Load(main, worktree)
	if err != nil || c == nil {
		return "", err
	}
	return sandbox.Name(main, worktree), nil
}

// Sandboxed reports whether worktree dir is sandboxed: its servers run in its container, not on the host.
func Sandboxed(dir string) (bool, error) {
	box, err := boxOf(dir)
	return box != "", err
}

// inBox is the address of the container name and a snapshot of what runs in it; nothing runs when it doesn't run.
func inBox(name string) (ip string, s sandbox.Snapshot, err error) {
	if ip, err = sandbox.Address(name); err != nil || ip == "" {
		return "", s, err
	}
	s, err = sandbox.Look(name)
	return ip, s, err
}

// look is where worktree dir's servers are looked for: its sandbox container, or the host.
func look(dir string) (procs, error) {
	box, err := boxOf(dir)
	if err != nil {
		return nil, err
	}
	if box == "" {
		return hostProcs{}, nil
	}
	_, s, err := inBox(box)
	return boxProcs(s), err
}

// Address is the address worktree dir's servers listen on when it is sandboxed and its container runs (they run in
// the container), "" otherwise. A running container without an address is an error.
func Address(dir string) (string, error) {
	box, err := boxOf(dir)
	if err != nil || box == "" {
		return "", err
	}
	return sandbox.Address(box)
}

// Listeners are the pids listening on c's port in worktree dir: on the host, or in its sandbox container when dir is
// sandboxed (pids there). A portFile port counts only when the listener runs in dir, since another worktree may have
// taken it over meanwhile.
func Listeners(c Config, dir string) []int {
	p, err := look(dir)
	if err != nil {
		return nil
	}
	return listenersIn(p, c, dir)
}

func listenersIn(p procs, c Config, dir string) []int {
	port := PortIn(c, dir)
	if port == 0 {
		return nil
	}
	pids := p.listening(port)
	if c.PortFile == "" {
		return pids
	}
	var own []int
	for _, pid := range pids {
		if cwd := p.cwdOf(pid); cwd == dir || strings.HasPrefix(cwd, dir+"/") {
			own = append(own, pid)
		}
	}
	return own
}

func cwdOf(pid int) string {
	out, _ := exec.Command("lsof", "-a", "-p", strconv.Itoa(pid), "-d", "cwd", "-Fn").Output()
	for _, l := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(l, "n") {
			return l[1:]
		}
	}
	return ""
}

func parentOf(pid int) int {
	out, _ := exec.Command("ps", "-o", "ppid=", "-p", strconv.Itoa(pid)).Output()
	n, _ := strconv.Atoi(strings.TrimSpace(string(out)))
	return n
}

// Running reports whether c runs in worktree dir. Configurations may share a port (Staging and Prod both serving
// on the port in .dev-server-port), so a listener counts for the one of cfgs whose command its process or one of
// its ancestors runs, and for all of them when none does (started by hand some other way). In a sandboxed worktree
// it is an error when that can't be told: the config can't be read, or the running container can't be looked into.
func Running(cfgs []Config, c Config, dir string) (bool, error) {
	p, err := look(dir)
	if err != nil {
		return false, err
	}
	for _, pid := range listenersIn(p, c, dir) {
		if o := owner(p, cfgs, pid); o == nil || o.Name == c.Name {
			return true, nil
		}
	}
	return false, nil
}

// owner is the configuration whose command the nearest of pid and its ancestors runs; the longest command wins
// when several match, so "npm start" does not claim what "npm start -- --prod" runs.
func owner(ps procs, cfgs []Config, pid int) *Config {
	for p := pid; p > 1; p = ps.parentOf(p) {
		args := ps.argsOf(p)
		var best *Config
		for i, c := range cfgs {
			if strings.Contains(args, c.Command) && (best == nil || len(c.Command) > len(best.Command)) {
				best = &cfgs[i]
			}
		}
		if best != nil {
			return best
		}
	}
	return nil
}

// Stop interrupts what listens on c's port in worktree dir: ctrl+c in the terminal it runs in, SIGINT when it runs
// in none. It waits up to ten seconds for the port to be free. In a sandboxed worktree it stops what listens in the
// container, inside it (see StopIn); nothing runs there when the container doesn't.
func Stop(t Terminals, c Config, dir string) error {
	box, err := boxOf(dir)
	if err != nil {
		return err
	}
	if box != "" {
		if PortIn(c, dir) == 0 {
			return nil // no port to stop it by: nothing to look for
		}
		ip, s, err := inBox(box)
		if err != nil || ip == "" {
			return err
		}
		on := func(s sandbox.Snapshot) []int { return listenersIn(boxProcs(s), c, dir) }
		return stopInBox(box, ip, PortIn(c, dir), on(s), on)
	}
	pids := Listeners(c, dir)
	if len(pids) == 0 {
		return nil
	}
	if err := interrupt(t, pids); err != nil {
		return err
	}
	for i := 0; i < 20; i++ {
		if len(Listeners(c, dir)) == 0 {
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	return fmt.Errorf("port %d is still in use", PortIn(c, dir))
}

// StopPort interrupts whatever listens on port, wherever it runs (Stop's way: ctrl+c in its terminal, else SIGINT),
// and waits up to ten seconds for the port to be free.
func StopPort(t Terminals, port int) error {
	pids := listening(port)
	if len(pids) == 0 {
		return nil
	}
	if err := interrupt(t, pids); err != nil {
		return err
	}
	for i := 0; i < 20; i++ {
		if len(listening(port)) == 0 {
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	return fmt.Errorf("port %d is still in use", port)
}

// boxWait is how long stopping in a sandbox container waits for the port to be free.
var boxWait = 10 * time.Second

// StopIn interrupts what listens on port in the sandbox container name, whose address is ip: SIGINT inside it, as
// host pids and terminals don't map to its pids. The run tab is left alone; it closes when its server exits. It
// waits up to ten seconds for the port to be free.
func StopIn(name, ip string, port int) error {
	s, err := sandbox.Look(name)
	if err != nil {
		return err
	}
	on := func(s sandbox.Snapshot) []int { return boxProcs(s).listening(port) }
	return stopInBox(name, ip, port, on(s), on)
}

// stopInBox sends SIGINT to pids in the container name, then polls it until on finds no listener (or the container
// stopped), up to boxWait. Failing to look into a container that still runs is an error.
func stopInBox(name, ip string, port int, pids []int, on func(sandbox.Snapshot) []int) error {
	if len(pids) == 0 {
		return nil
	}
	for _, pid := range pids {
		if err := sandbox.Interrupt(name, pid); err != nil {
			return err
		}
	}
	for deadline := time.Now().Add(boxWait); ; time.Sleep(500 * time.Millisecond) {
		s, err := sandbox.Look(name)
		if err != nil {
			if ip, aerr := sandbox.Address(name); aerr == nil && ip == "" {
				return nil // stopped meanwhile: nothing listens
			}
			return err
		}
		if len(on(s)) == 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("port %s:%d is still in use", ip, port)
		}
	}
}

// interrupt presses ctrl+c in the terminal each pid runs in (found through its ancestors), and sends SIGINT to a
// pid that runs in none.
func interrupt(t Terminals, pids []int) error {
	roots, err := t.Roots()
	if err != nil {
		return err
	}
	for _, pid := range pids {
		stopped := false
		for p := pid; p > 1 && !stopped; p = parentOf(p) {
			if term, ok := roots[p]; ok {
				stopped = t.Interrupt(term) == nil
			}
		}
		if !stopped {
			_ = syscall.Kill(pid, syscall.SIGINT)
		}
	}
	return nil
}

// Start runs c in its tab, in worktree dir (inside its container when it is sandboxed), after freeing its port. A
// configuration with a port is a server: its tab closes when it stops. The tab shows the port: a port_file written by
// an earlier run holds the port the command keeps; without one, Start waits up to portWait for the command to write it.
func Start(t Terminals, c Config, dir string) error {
	if err := Stop(t, c, dir); err != nil {
		return err
	}
	port := PortIn(c, dir)
	main := core.ProjectRoot(dir)
	line, err := core.SandboxLine(main, dir, core.MainExports(main)+" && cd "+core.ShellQuote(dir)+" && "+c.Command, HasTTY(t))
	if err != nil {
		return err
	}
	if err := t.RunInTab(TabLabel(c), dir, line, HasPort(c)); err != nil {
		return err
	}
	if _, ok := t.(Relabeler); ok && port == 0 && c.PortFile != "" {
		for deadline := time.Now().Add(portWait); port == 0 && time.Now().Before(deadline); {
			time.Sleep(250 * time.Millisecond)
			port = PortIn(c, dir)
		}
	}
	showPort(t, c, port)
	return nil
}

// Logs is the output of c's tab in worktree dir, its last lines at most (all when lines <= 0).
func Logs(t Terminals, c Config, dir string, lines int) (string, error) {
	return t.Read(TabLabel(c), dir, lines)
}

// StartAndWait starts c like Start, then waits until its output shows text, up to timeout. Only output that is new
// since the start counts: a reused tab or an appended log still holds the last run's. A server that exits meanwhile
// (its tab says "[exited N") fails the wait at once. The command itself, echoed where it is typed into a shell or
// written to a log, doesn't count: every copy is cut out (a shell that starts late shows it twice: the terminal's
// echo of the typing, then its own prompt line), with the terminal's line wrapping undone.
func StartAndWait(t Terminals, c Config, dir, text string, timeout time.Duration) error {
	old, _ := t.Read(TabLabel(c), dir, 0)
	if err := Start(t, c, dir); err != nil {
		return err
	}
	deadline := time.Now().Add(timeout)
	for {
		out, err := t.Read(TabLabel(c), dir, 0)
		if err == nil {
			fresh := out
			if old != "" && strings.HasPrefix(out, old) {
				fresh = out[len(old):]
			}
			said := strings.ReplaceAll(strings.ReplaceAll(fresh, "\n", ""), c.Command, "")
			switch {
			case strings.Contains(said, text):
				showPort(t, c, PortIn(c, dir))
				return nil
			case strings.Contains(fresh, "[exited "):
				return fmt.Errorf("%s exited before printing %q:\n%s", c.Name, text, lastLines(fresh, 15))
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("no %q in %s's output after %s; its last lines:\n%s", text, c.Name, timeout, lastLines(out, 15))
		}
		time.Sleep(time.Second)
	}
}

func lastLines(s string, n int) string {
	l := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(l) > n {
		l = l[len(l)-n:]
	}
	return strings.Join(l, "\n")
}

// WaitFor waits until c's output in worktree dir shows text, up to timeout, for a run started earlier. Only this
// run's output counts: what follows the last echo of its command (a reused tab or an appended log still holds older
// runs'), or all of a tab that is the run's own program. A tab that says "[exited N" since fails it at once, and so
// does a run without a tab or log.
func WaitFor(t Terminals, c Config, dir, text string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		out, err := t.Read(TabLabel(c), dir, 0)
		if err != nil {
			return fmt.Errorf("%s: %v (start it first: pal run start %s)", c.Name, err, c.Name)
		}
		said := strings.ReplaceAll(out, "\n", "")
		if i := strings.LastIndex(said, c.Command); i >= 0 {
			said = said[i+len(c.Command):]
		}
		switch {
		case strings.Contains(said, text):
			showPort(t, c, PortIn(c, dir))
			return nil
		case strings.Contains(said, "[exited "):
			return fmt.Errorf("%s exited before printing %q:\n%s", c.Name, text, lastLines(out, 15))
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("no %q in %s's output after %s; its last lines:\n%s", text, c.Name, timeout, lastLines(out, 15))
		}
		time.Sleep(time.Second)
	}
}
