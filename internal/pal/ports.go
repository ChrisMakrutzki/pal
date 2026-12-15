package pal

import (
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/ChrisMakrutzki/pal/core"
	"github.com/ChrisMakrutzki/pal/host/sandbox"
	"github.com/ChrisMakrutzki/pal/run"
)

// PortState is a dev server: a process listening on a TCP port from inside a checkout, on the host or in a space's
// sandbox container (then PID is its pid in there).
type PortState struct {
	Port      int    `json:"port"`
	PID       int    `json:"pid"`
	Command   string `json:"command"`
	Worktree  string `json:"worktree"`
	Branch    string `json:"branch,omitempty"`
	Config    string `json:"config,omitempty"`    // the checkout's run configuration on that port, if any
	Address   string `json:"address,omitempty"`   // the sandbox container's address, "" on the host
	Container string `json:"container,omitempty"` // the sandbox container it runs in, "" on the host
}

// Addr is where p listens: <address>:<port> in a sandbox container, :<port> on the host.
func (p PortState) Addr() string { return p.Address + ":" + strconv.Itoa(p.Port) }

// listener is one LISTEN socket from lsof.
type listener struct {
	pid  int
	cmd  string
	port int
}

// listeners lists the processes listening on TCP ports, one entry per pid and port.
func listeners() ([]listener, error) {
	out, err := exec.Command("lsof", "-nP", "-iTCP", "-sTCP:LISTEN", "-Fpcn").Output()
	if err != nil && len(out) == 0 {
		return nil, nil // lsof exits 1 when nothing listens
	}
	seen := map[[2]int]bool{}
	var ls []listener
	var cur listener
	for _, line := range strings.Split(string(out), "\n") {
		if line == "" {
			continue
		}
		switch line[0] {
		case 'p':
			cur = listener{}
			cur.pid, _ = strconv.Atoi(line[1:])
		case 'c':
			cur.cmd = line[1:]
		case 'n':
			i := strings.LastIndex(line, ":")
			port, err := strconv.Atoi(line[i+1:])
			if i < 0 || err != nil || seen[[2]int{cur.pid, port}] {
				continue
			}
			seen[[2]int{cur.pid, port}] = true
			ls = append(ls, listener{cur.pid, cur.cmd, port})
		}
	}
	return ls, nil
}

// cwds maps each pid to its working directory.
func cwds(pids []int) map[int]string {
	m := map[int]string{}
	if len(pids) == 0 {
		return m
	}
	var list []string
	for _, p := range pids {
		list = append(list, strconv.Itoa(p))
	}
	out, _ := exec.Command("lsof", "-a", "-d", "cwd", "-Fpn", "-p", strings.Join(list, ",")).Output()
	pid := 0
	for _, line := range strings.Split(string(out), "\n") {
		switch {
		case strings.HasPrefix(line, "p"):
			pid, _ = strconv.Atoi(line[1:])
		case strings.HasPrefix(line, "n"):
			m[pid] = line[1:]
		}
	}
	return m
}

// boxListener is a listener in a space's sandbox container, with its pid in there.
type boxListener struct {
	container, ip, cmd, cwd string
	pid, port               int
}

// boxListeners are the listeners in the running containers of spaces; none when the container CLI is missing or
// fails, and none of a container that can't be looked into (stopped meanwhile).
func boxListeners() []boxListener {
	cs, err := sandbox.Spaces()
	if err != nil {
		return nil
	}
	var out []boxListener
	for _, c := range cs {
		s, err := sandbox.Look(c.Name)
		if err != nil {
			continue
		}
		for _, l := range s.Listeners {
			out = append(out, boxListener{c.Name, c.IP, s.Command(l.PID), s.Procs[l.PID].Cwd, l.PID, l.Port})
		}
	}
	return out
}

// apps maps each pid that runs from a macOS app bundle (IntelliJ, a browser) to true: those listen on ports too,
// but aren't dev servers.
func apps(pids []int) map[int]bool {
	m := map[int]bool{}
	if len(pids) == 0 {
		return m
	}
	var list []string
	for _, p := range pids {
		list = append(list, strconv.Itoa(p))
	}
	out, _ := exec.Command("ps", "-o", "pid=,comm=", "-p", strings.Join(list, ",")).Output()
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) >= 2 && strings.Contains(line, ".app/Contents/") {
			pid, _ := strconv.Atoi(f[0])
			m[pid] = true
		}
	}
	return m
}

// listPorts lists the dev servers running in this project's checkouts (main and worktrees), or with all in any
// checkout under ~/projects, by port (then address). Each listener's directory is resolved to its checkout, so only
// checkouts that run something are looked at. Servers in the running sandbox containers of spaces count too.
func listPorts(c *Ctx, all bool) ([]PortState, error) {
	ls, err := listeners()
	if err != nil {
		return nil, err
	}
	var pids []int
	for _, l := range ls {
		pids = append(pids, l.pid)
	}
	dirs, gui := cwds(pids), apps(pids)
	type place struct {
		worktree, branch string
		ok               bool
	}
	places := map[string]place{} // by directory
	root := core.ProjectsRoot()
	resolve := func(dir string) place {
		if p, ok := places[dir]; ok {
			return p
		}
		p := place{}
		if dir != "" && core.IsRepo(dir) {
			main := core.ProjectRoot(dir)
			if all && strings.HasPrefix(main, root+"/") || !all && main == c.Main {
				p.worktree, p.ok = run.WorktreeRoot(dir), true
				p.branch, _ = core.Run(p.worktree, "git", "branch", "--show-current")
			}
		}
		places[dir] = p
		return p
	}
	// config is the worktree's run configuration on port, if any; a host listener is none of a sandboxed worktree's,
	// as those run in its container
	config := func(worktree string, port int, onHost bool) string {
		if sb, err := run.Sandboxed(worktree); onHost && (sb || err != nil) {
			return ""
		}
		cfgs, err := run.Load(worktree)
		if err != nil {
			return ""
		}
		var on []run.Config
		for _, cfg := range cfgs {
			if run.PortIn(cfg, worktree) == port {
				on = append(on, cfg)
			}
		}
		switch {
		case len(on) == 1:
			return on[0].Name
		case len(on) > 1: // configs sharing a port (Staging, Prod): the one whose command runs
			for _, cfg := range on {
				if runs, _ := run.Running(cfgs, cfg, worktree); runs {
					return cfg.Name
				}
			}
		}
		return ""
	}
	out := []PortState{}
	for _, l := range ls {
		if gui[l.pid] {
			continue
		}
		p := resolve(dirs[l.pid])
		if !p.ok {
			continue
		}
		out = append(out, PortState{Port: l.port, PID: l.pid, Command: l.cmd, Worktree: p.worktree, Branch: p.branch,
			Config: config(p.worktree, l.port, true)})
	}
	for _, l := range boxListeners() {
		p := resolve(l.cwd)
		if !p.ok {
			continue
		}
		out = append(out, PortState{Port: l.port, PID: l.pid, Command: l.cmd, Worktree: p.worktree, Branch: p.branch,
			Config: config(p.worktree, l.port, false), Address: l.ip, Container: l.container})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Port < out[j].Port || out[i].Port == out[j].Port && out[i].Address < out[j].Address
	})
	return out, nil
}

// PortList is what port.list reports.
type PortList []PortState

func (l PortList) Text() string {
	if len(l) == 0 {
		return "no dev servers running"
	}
	return table(func(w *tabwriter.Writer) {
		for _, p := range l {
			what := p.Command
			if p.Config != "" {
				what = p.Config + " (" + p.Command + ")"
			}
			pid := "pid " + strconv.Itoa(p.PID)
			if p.Container != "" {
				pid += " in " + p.Container
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", p.Addr(), core.ShortPath(p.Worktree), what, pid)
		}
	})
}

func portList(c *Ctx, s *Step) (any, error) {
	ps, err := listPorts(c, s.Bool("all"))
	return PortList(ps), err
}

// portStop stops what listens on a port on the host, or with <ip>:<port> in the sandbox container at that address.
func portStop(c *Ctx, s *Step) (any, error) {
	ip, num, _ := strings.Cut(s.Str("port"), ":")
	if num == "" {
		ip, num = "", ip
	}
	port, err := strconv.Atoi(num)
	if err != nil || port <= 0 {
		return nil, fmt.Errorf("port %q: a port number or <ip>:<port>", s.Str("port"))
	}
	addr := ip + ":" + strconv.Itoa(port)
	if ip != "" {
		for _, l := range boxListeners() {
			if l.ip == ip && l.port == port {
				c.progress("stopping what listens on " + addr + " in " + l.container)
				return map[string]string{"stopped": addr}, run.StopIn(l.container, ip, port)
			}
		}
		return nil, errors.New("nothing listens on " + addr)
	}
	if !portListened(port) {
		var in []string
		for _, l := range boxListeners() {
			if a := l.ip + addr; l.port == port && !slices.Contains(in, a) {
				in = append(in, a)
			}
		}
		if len(in) > 0 {
			sort.Strings(in)
			return nil, fmt.Errorf("nothing on the host listens on port %d; in sandboxes: %s", port, strings.Join(in, ", "))
		}
		return nil, errors.New("nothing listens on port " + strconv.Itoa(port))
	}
	c.progress(fmt.Sprintf("stopping what listens on :%d", port))
	return map[string]int{"stopped": port}, run.StopPort(c.terminals(), port)
}

func portListened(port int) bool {
	ls, _ := listeners()
	for _, l := range ls {
		if l.port == port {
			return true
		}
	}
	return false
}

// portCandidates are the dev servers as values for `port stop`.
func portCandidates(c *Ctx) ([]Candidate, error) {
	ps, err := listPorts(c, true)
	if err != nil {
		return nil, err
	}
	var out []Candidate
	for _, p := range ps {
		what := p.Command
		if p.Config != "" {
			what = p.Config + " (" + p.Command + ")"
		}
		label := filepath.Base(p.Worktree)
		if p.Branch != "" {
			label += " · " + p.Branch
		}
		value, detail := strconv.Itoa(p.Port), what+"  pid "+strconv.Itoa(p.PID)
		if p.Container != "" {
			value, detail = p.Addr(), detail+" in "+p.Container
		}
		out = append(out, Candidate{Value: value, Label: p.Addr() + "  " + label, Detail: detail, Kind: "port"})
	}
	return out, nil
}

// PortsStopped is what port.stop.all reports, and with --dry-run what it would stop.
type PortsStopped struct {
	Stopped []PortState `json:"stopped"`
	DryRun  bool        `json:"dry_run,omitempty"`
}

func (r PortsStopped) Text() string {
	if len(r.Stopped) == 0 {
		return "no dev servers running"
	}
	head := "stopped:"
	if r.DryRun {
		head = "would stop:"
	}
	return head + "\n" + PortList(r.Stopped).Text()
}

// portStopAll stops every dev server port.list shows (with --everywhere, in every checkout under ~/projects), all
// at once: one interrupt per process, however many ports it listens on. A server in a sandbox container is stopped
// inside it.
func portStopAll(c *Ctx, s *Step) (any, error) {
	ps, err := listPorts(c, s.Bool("everywhere"))
	if err != nil || len(ps) == 0 {
		return PortsStopped{Stopped: ps}, err
	}
	c.progress(fmt.Sprintf("stopping %d dev server(s)", len(ps)))
	type proc struct {
		container string // "" on the host
		pid       int
	}
	seen := map[proc]bool{}
	errs := make(chan error, len(ps))
	n := 0
	for _, p := range ps {
		if seen[proc{p.Container, p.PID}] {
			continue
		}
		seen[proc{p.Container, p.PID}] = true
		n++
		if p.Container != "" {
			go func(p PortState) { errs <- run.StopIn(p.Container, p.Address, p.Port) }(p)
			continue
		}
		go func(port int) { errs <- run.StopPort(c.terminals(), port) }(p.Port)
	}
	var all []error
	for range n {
		if err := <-errs; err != nil {
			all = append(all, err)
		}
	}
	return PortsStopped{Stopped: ps}, errors.Join(all...)
}

func portStopAllPreview(c *Ctx, s *Step) (any, error) {
	ps, err := listPorts(c, s.Bool("everywhere"))
	return PortsStopped{Stopped: ps, DryRun: true}, err
}
