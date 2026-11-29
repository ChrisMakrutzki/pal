package pal

import (
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/ChrisMakrutzki/pal/core"
	"github.com/ChrisMakrutzki/pal/run"
)

// PortState is a dev server: a process listening on a TCP port from inside a checkout.
type PortState struct {
	Port     int    `json:"port"`
	PID      int    `json:"pid"`
	Command  string `json:"command"`
	Worktree string `json:"worktree"`
	Branch   string `json:"branch,omitempty"`
	Config   string `json:"config,omitempty"` // the checkout's run configuration on that port, if any
}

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
// checkout under ~/projects, by port. Each listener's directory is resolved to its checkout, so only checkouts that
// run something are looked at.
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
	out := []PortState{}
	for _, l := range ls {
		if gui[l.pid] {
			continue
		}
		p := resolve(dirs[l.pid])
		if !p.ok {
			continue
		}
		ps := PortState{Port: l.port, PID: l.pid, Command: l.cmd, Worktree: p.worktree, Branch: p.branch}
		if cfgs, err := run.Load(p.worktree); err == nil {
			var on []run.Config
			for _, cfg := range cfgs {
				if run.PortIn(cfg, p.worktree) == l.port {
					on = append(on, cfg)
				}
			}
			switch {
			case len(on) == 1:
				ps.Config = on[0].Name
			case len(on) > 1: // configs sharing a port (Staging, Prod): the one whose command runs
				for _, cfg := range on {
					if run.Running(cfgs, cfg, p.worktree) {
						ps.Config = cfg.Name
						break
					}
				}
			}
		}
		out = append(out, ps)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Port < out[j].Port })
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
			fmt.Fprintf(w, ":%d\t%s\t%s\tpid %d\n", p.Port, core.ShortPath(p.Worktree), what, p.PID)
		}
	})
}

func portList(c *Ctx, s *Step) (any, error) {
	ps, err := listPorts(c, s.Bool("all"))
	return PortList(ps), err
}

func portStop(c *Ctx, s *Step) (any, error) {
	port, err := strconv.Atoi(strings.TrimPrefix(s.Str("port"), ":"))
	if err != nil || port <= 0 {
		return nil, fmt.Errorf("port %q: a port number", s.Str("port"))
	}
	if !portListened(port) {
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
		out = append(out, Candidate{Value: strconv.Itoa(p.Port), Label: fmt.Sprintf(":%d  %s", p.Port, label),
			Detail: what + "  pid " + strconv.Itoa(p.PID), Kind: "port"})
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
// at once: one interrupt per process, however many ports it listens on.
func portStopAll(c *Ctx, s *Step) (any, error) {
	ps, err := listPorts(c, s.Bool("everywhere"))
	if err != nil || len(ps) == 0 {
		return PortsStopped{Stopped: ps}, err
	}
	c.progress(fmt.Sprintf("stopping %d dev server(s)", len(ps)))
	seen := map[int]bool{}
	errs := make(chan error, len(ps))
	n := 0
	for _, p := range ps {
		if seen[p.PID] {
			continue
		}
		seen[p.PID] = true
		n++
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
