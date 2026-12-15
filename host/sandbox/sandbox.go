// Package sandbox keeps a space's container, for a project whose config has [sandbox]: one Apple container per
// space, named after the repository and the worktree, made or started when the space opens, stopped when it closes
// and deleted with the worktree. Every call to the container CLI goes through kit.Call, so tests can fake it. A nil
// config is no sandbox: nothing runs.
package sandbox

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/ChrisMakrutzki/pal/core"
	"github.com/ChrisMakrutzki/pal/host/internal/kit"
)

// Fake replaces the container CLI, for a test, as kit.Fake does: respond answers each command line, and calls are
// the commands run. restore puts the real one back.
func Fake(respond func(cmd []string, stdin string) (string, error)) (calls *[]string, restore func()) {
	return kit.Fake(respond)
}

// Available says the container CLI is installed and its service is running: container system status succeeds.
func Available() bool {
	return kit.Call(nil, "", "container", "system", "status") == nil
}

// Load is the [sandbox] table of the main checkout's config, nil when it has none; a worktree's own .pal is not read
// for it. A config that can't be read is an error, not no sandbox (see core.SandboxOf).
func Load(main, worktree string) (*core.SandboxConfig, error) { return core.SandboxOf(main, worktree) }

// Name is the container of the space for worktree (see core.SandboxName).
func Name(main, worktree string) string { return core.SandboxName(main, worktree) }

// Validate checks c before anything runs: a known runtime, an image, and extra mounts that are existing absolute
// directories (after ~/) a --volume can name. The image and memory may not start with '-', which container would
// read as an option.
func Validate(c *core.SandboxConfig) error {
	if err := checkRuntime(c); err != nil {
		return err
	}
	switch {
	case strings.TrimSpace(c.Image) == "":
		return errors.New("sandbox: image is empty")
	case strings.HasPrefix(c.Image, "-"):
		return fmt.Errorf("sandbox: image %q starts with '-'", c.Image)
	case strings.HasPrefix(c.Memory, "-"):
		return fmt.Errorf("sandbox: memory %q starts with '-'", c.Memory)
	}
	for _, m := range c.Mounts {
		if _, err := mount(m); err != nil {
			return err
		}
	}
	return nil
}

func checkRuntime(c *core.SandboxConfig) error {
	if c.Runtime != "apple" {
		return fmt.Errorf("sandbox: unknown runtime %q (only \"apple\")", c.Runtime)
	}
	return nil
}

// mount is the extra mount m of the config as an absolute directory.
func mount(m string) (string, error) {
	p := core.ExpandHome(m)
	switch fi, err := os.Stat(p); {
	case !filepath.IsAbs(p):
		return "", fmt.Errorf("sandbox: mounts: %q is not an absolute path", m)
	case strings.ContainsAny(p, ":,"):
		return "", fmt.Errorf("sandbox: mounts: %q contains ':' or ','", m)
	case err != nil || !fi.IsDir():
		return "", fmt.Errorf("sandbox: mounts: %q is not a directory", m)
	}
	return filepath.Clean(p), nil
}

// Mount is a host folder the container sees at the same path, read-only or not.
type Mount struct {
	Path     string
	ReadOnly bool
}

// Mounts are the host folders the container sees, each at its own path, in order: a later one covers an earlier
// one. First, read-write, the worktree, allowDirs (the agent's --allow-dir folders, absolute) and the config's
// mounts, a folder inside one listed before it left out; none of them may lie inside the main checkout's .git or
// the shared .pal, and one that contains them must show them at the paths the read-only mounts cover (not through a
// symlink, firmlink or a name in another case). A main checkout without .pal gets an empty one first, and one that
// is not a folder or a link is an error when a read-write mount contains it. Then, read-only, the main checkout's
// .git, and the shared .pal (the resolved target of the main checkout's .pal) when the worktree's .pal links to it
// (a link a branch committed to somewhere else is left out) or a read-write mount contains it, at each path a
// read-write mount shows it: its resolved path, or, when the main checkout's .pal is a real folder, the main
// checkout's path as given (like .git). Last, for a linked worktree, read-write, the git data it writes: .git's
// objects, refs, logs (made, as a mount must exist), lfs when there is one, and the worktree's own git dir, which its
// .git file names. The task files' folder is not mounted: the host shell reads a brief before container exec runs.
func Mounts(c *core.SandboxConfig, main, worktree string, allowDirs []string) ([]Mount, error) {
	main, worktree = filepath.Clean(main), filepath.Clean(worktree)
	gitDir := filepath.Join(main, ".git")
	if fi, err := os.Lstat(gitDir); err != nil || !fi.IsDir() {
		return nil, fmt.Errorf("sandbox: %q is not a directory", gitDir)
	}
	mainPal := filepath.Join(main, core.ConfigDir)
	if _, err := os.Lstat(mainPal); errors.Is(err, os.ErrNotExist) {
		if err := os.Mkdir(mainPal, 0o755); err != nil {
			return nil, fmt.Errorf("sandbox: can't make %q: %w", mainPal, err)
		}
	}
	shared, palFound, palLink, palOther := "", false, false, false
	if fi, err := os.Lstat(mainPal); err == nil {
		palFound, palLink = true, fi.Mode()&os.ModeSymlink != 0
		palOther = !palLink && !fi.IsDir()
		if t, err := filepath.EvalSymlinks(mainPal); err == nil {
			if fi, err := os.Stat(t); err == nil && fi.IsDir() {
				shared = t
			}
		}
	}
	realMain, err := filepath.EvalSymlinks(main)
	if err != nil {
		return nil, err
	}
	// guarded are the read-only mounts: each its name, its resolved host path and the paths it may be shown at. A
	// read-write mount may not lie inside one, and one that contains it must show it at one of those paths, where a
	// read-only mount then covers it, not through an alias.
	type guard struct {
		name, real string
		views      []string
	}
	guarded := []guard{{gitDir, filepath.Join(realMain, ".git"), []string{gitDir}}}
	if shared != "" {
		views := []string{shared}
		if !palLink && mainPal != shared {
			views = append(views, mainPal)
		}
		guarded = append(guarded, guard{shared, shared, views})
	}

	extra := slices.Clone(allowDirs)
	for _, m := range c.Mounts {
		p, err := mount(m)
		if err != nil {
			return nil, err
		}
		extra = append(extra, p)
	}
	var rw []string
	mainCovered, shown := false, map[string]bool{}
	for _, p := range append([]string{worktree}, extra...) {
		p = filepath.Clean(p)
		real, err := filepath.EvalSymlinks(p)
		if err != nil {
			return nil, fmt.Errorf("sandbox: can't mount %q: %w", p, err)
		}
		fi, err := os.Stat(real)
		if err != nil {
			return nil, err
		}
		for _, d := range []string{gitDir, mainPal, shared} {
			if d != "" && inside(p, []string{d}) {
				return nil, fmt.Errorf("sandbox: can't mount %q read-write: it is inside %q", p, d)
			}
		}
		for _, g := range guarded {
			if gfi, err := os.Stat(g.real); err == nil {
				if _, ok := under(real, gfi); ok {
					return nil, fmt.Errorf("sandbox: can't mount %q read-write: it is inside %q", p, g.name)
				}
			}
			if rel, ok := under(g.real, fi); ok {
				view := filepath.Join(p, rel)
				if !slices.Contains(g.views, view) {
					return nil, fmt.Errorf("sandbox: can't mount %q read-write: it shows %q at %q, where no read-only mount covers it", p, g.name, view)
				}
				shown[view] = true
			}
		}
		if _, ok := under(realMain, fi); ok {
			mainCovered = true
		}
		if !inside(p, rw) {
			rw = append(rw, p)
		}
	}
	var out []Mount
	for _, p := range rw {
		out = append(out, Mount{Path: p})
	}

	if palFound && palLink && mainCovered {
		return nil, fmt.Errorf("sandbox: %q is a symlink inside a read-write mount: the container could change it", mainPal)
	}
	if palOther && mainCovered {
		return nil, fmt.Errorf("sandbox: %q is not a directory, inside a read-write mount: the container could replace it", mainPal)
	}
	out = append(out, Mount{Path: gitDir, ReadOnly: true})
	if shared != "" {
		if core.PalLinked(main, worktree) || shown[shared] {
			out = append(out, Mount{Path: shared, ReadOnly: true})
		}
		if mainPal != shared && shown[mainPal] {
			out = append(out, Mount{Path: mainPal, ReadOnly: true})
		}
	}

	if worktree != main {
		for _, d := range []string{"objects", "refs", "logs"} {
			p := filepath.Join(gitDir, d)
			if err := os.MkdirAll(p, 0o755); err != nil {
				return nil, err
			}
			out = append(out, Mount{Path: p})
		}
		if fi, err := os.Lstat(filepath.Join(gitDir, "lfs")); err == nil && fi.IsDir() {
			out = append(out, Mount{Path: filepath.Join(gitDir, "lfs")})
		}
		own, err := worktreeGitDir(gitDir, worktree)
		if err != nil {
			return nil, err
		}
		out = append(out, Mount{Path: own})
	}

	for _, m := range out {
		if strings.ContainsAny(m.Path, ":,") {
			return nil, fmt.Errorf("sandbox: can't mount %q: it contains ':' or ','", m.Path)
		}
	}
	return out, nil
}

// under reports whether the existing path x is the folder d or lies under it, comparing file identity (so a
// different case or a firmlink still matches), and the path of x below d.
func under(x string, d os.FileInfo) (rel string, ok bool) {
	for p := x; ; p = filepath.Dir(p) {
		if fi, err := os.Stat(p); err == nil && os.SameFile(fi, d) {
			rel, err := filepath.Rel(p, x)
			return rel, err == nil
		}
		if filepath.Dir(p) == p {
			return "", false
		}
	}
}

// worktreeGitDir is the git dir of the linked worktree, <gitDir>/worktrees/<id>, as its .git file names it. The file
// is read, not asked of git: the container can write it, and a host git command in the worktree would run config
// the container controls.
func worktreeGitDir(gitDir, worktree string) (string, error) {
	file := filepath.Join(worktree, ".git")
	fi, err := os.Lstat(file)
	if err != nil || !fi.Mode().IsRegular() {
		return "", fmt.Errorf("sandbox: %q is not a regular file", file)
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	p, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "gitdir: ")
	if !ok || p == "" {
		return "", fmt.Errorf("sandbox: %q names no gitdir", file)
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(worktree, p)
	}
	p = filepath.Clean(p)
	if filepath.Dir(p) != filepath.Join(gitDir, "worktrees") {
		return "", fmt.Errorf("sandbox: %q names git dir %q, not one in %q", file, p, filepath.Join(gitDir, "worktrees"))
	}
	if fi, err := os.Lstat(p); err != nil || !fi.IsDir() {
		return "", fmt.Errorf("sandbox: git dir %q is not a directory", p)
	}
	return p, nil
}

// inside reports whether p is one of dirs or lies under one of them.
func inside(p string, dirs []string) bool {
	for _, d := range dirs {
		if p == d || strings.HasPrefix(p, strings.TrimSuffix(d, "/")+"/") {
			return true
		}
	}
	return false
}

// Container is a container the CLI lists: its name, its state ("running", "stopped", …) and its IPv4 address
// without the prefix length ("" when it has none).
type Container struct {
	Name, State, IP string
}

// containerStatus is a container's status as the CLI lists it: an object (CLI 1.7.1: its state and networks), or
// the state alone as a string in older CLIs.
type containerStatus struct {
	State    string
	Networks []struct {
		IPv4 string `json:"ipv4Address"`
	}
}

func (st *containerStatus) UnmarshalJSON(b []byte) error {
	if err := json.Unmarshal(b, &st.State); err == nil {
		return nil
	}
	var o struct {
		State    string `json:"state"`
		Networks []struct {
			IPv4 string `json:"ipv4Address"`
		} `json:"networks"`
	}
	if err := json.Unmarshal(b, &o); err != nil {
		return err
	}
	st.State, st.Networks = o.State, o.Networks
	return nil
}

// containers are all the containers the CLI lists.
func containers() ([]Container, error) {
	var list []struct {
		Status        containerStatus `json:"status"`
		Configuration struct {
			ID string `json:"id"`
		} `json:"configuration"`
	}
	if err := kit.Call(&list, "", "container", "list", "--all", "--format", "json"); err != nil {
		return nil, err
	}
	var out []Container
	for _, e := range list {
		c := Container{Name: e.Configuration.ID, State: e.Status.State}
		if len(e.Status.Networks) > 0 {
			c.IP, _, _ = strings.Cut(e.Status.Networks[0].IPv4, "/")
		}
		out = append(out, c)
	}
	return out, nil
}

// status is the container's status ("running", "stopped", …), "" when there is none.
func status(name string) (string, error) {
	cs, err := containers()
	if err != nil {
		return "", err
	}
	for _, c := range cs {
		if c.Name == name {
			return c.State, nil
		}
	}
	return "", nil
}

// Address is the IPv4 address of the container name when it runs, "" when it doesn't (or there is none). A running
// container without an address is an error.
func Address(name string) (string, error) {
	cs, err := containers()
	if err != nil {
		return "", err
	}
	for _, c := range cs {
		if c.Name == name && c.State == "running" {
			if c.IP == "" {
				return "", fmt.Errorf("container %s runs without an IPv4 address", name)
			}
			return c.IP, nil
		}
	}
	return "", nil
}

// Spaces are the running containers of spaces (named pal-…) that have an address.
func Spaces() ([]Container, error) {
	cs, err := containers()
	if err != nil {
		return nil, err
	}
	var out []Container
	for _, c := range cs {
		if c.State == "running" && strings.HasPrefix(c.Name, "pal-") && c.IP != "" {
			out = append(out, c)
		}
	}
	return out, nil
}

// Listener is a TCP socket listening in a container: its port and the pid (in the container) that owns it.
type Listener struct {
	PID, Port int
}

// Proc is a process in a container: its parent, its arguments (joined by spaces) and its working directory (a host
// path, as mounts sit at their host paths).
type Proc struct {
	PPID int
	Args string
	Cwd  string
}

// Snapshot is what runs in a container: its listeners, one per pid and port, and every process by pid.
type Snapshot struct {
	Listeners []Listener
	Procs     map[int]Proc
}

// Command is the program pid runs: the base name of its first argument.
func (s Snapshot) Command(pid int) string {
	f := strings.Fields(s.Procs[pid].Args)
	if len(f) == 0 {
		return ""
	}
	return filepath.Base(f[0])
}

// snapshotScript prints what Look parses, from /proc alone (base images may lack ss and ps): "T <local address>
// <state> <inode>" per row of /proc/net/tcp and tcp6, then per process (but its own shell) "P <pid> <ppid>",
// "A <pid> <cmdline>" (NUL-separated), "C <pid> <cwd>" and "S <pid> <inode>" per socket it holds.
const snapshotScript = `for f in /proc/net/tcp /proc/net/tcp6; do
  [ -r "$f" ] && while read -r _ l _ s _ _ _ _ _ i _; do echo "T $l $s $i"; done < "$f"
done
for d in /proc/[0-9]*; do
  p=${d#/proc/}; pp=
  [ "$p" = $$ ] || [ ! -r "$d/status" ] && continue
  while read -r k v; do [ "$k" = PPid: ] && pp=$v && break; done < "$d/status"
  echo "P $p $pp"
  printf 'A %s ' "$p"; cat "$d/cmdline" 2>/dev/null; echo
  echo "C $p $(readlink "$d/cwd" 2>/dev/null)"
  for f in "$d"/fd/*; do
    l=$(readlink "$f" 2>/dev/null)
    case $l in socket:\[*) l=${l#socket:[}; echo "S $p ${l%]}";; esac
  done
done`

// Look is a snapshot of what runs in the container name: one container exec.
func Look(name string) (Snapshot, error) {
	out, err := kit.Output("", "container", "exec", name, "sh", "-c", snapshotScript)
	if err != nil {
		return Snapshot{}, err
	}
	return parseSnapshot(out), nil
}

// parseSnapshot reads snapshotScript's output; a line it doesn't know (an argument with a newline) is skipped.
func parseSnapshot(out string) Snapshot {
	s := Snapshot{Procs: map[int]Proc{}}
	ports := map[string]int{} // listening socket inode → port
	owners := map[string][]int{}
	for _, line := range strings.Split(out, "\n") {
		kind, rest, _ := strings.Cut(line, " ")
		id, val, _ := strings.Cut(rest, " ")
		switch kind {
		case "T":
			addr, inode, _ := strings.Cut(val, " ")
			_, hex, _ := strings.Cut(id, ":")
			port, err := strconv.ParseInt(hex, 16, 32)
			if addr == "0A" && err == nil && inode != "0" {
				ports[inode] = int(port)
			}
			continue
		case "P", "A", "C", "S":
		default:
			continue
		}
		pid, err := strconv.Atoi(id)
		if err != nil {
			continue
		}
		p := s.Procs[pid]
		switch kind {
		case "P":
			p.PPID, _ = strconv.Atoi(val)
		case "A":
			p.Args = strings.TrimSpace(strings.ReplaceAll(val, "\x00", " "))
		case "C":
			p.Cwd = val
		case "S":
			owners[val] = append(owners[val], pid)
		}
		s.Procs[pid] = p
	}
	seen := map[Listener]bool{}
	for inode, port := range ports {
		for _, pid := range owners[inode] {
			if l := (Listener{pid, port}); !seen[l] {
				seen[l] = true
				s.Listeners = append(s.Listeners, l)
			}
		}
	}
	sort.Slice(s.Listeners, func(i, j int) bool {
		a, b := s.Listeners[i], s.Listeners[j]
		return a.Port < b.Port || a.Port == b.Port && a.PID < b.PID
	})
	return s
}

// Interrupt sends SIGINT to pid in the container name, with the shell's kill (the image may have no /bin/kill).
func Interrupt(name string, pid int) error {
	return kit.Call(nil, "", "container", "exec", name, "sh", "-c", "kill -INT "+strconv.Itoa(pid))
}

// Ensure has the space's container running, for a space about to open: made when there is none (from the config as
// it is now), started when it is stopped. An existing one is used as it is. A container it makes gets its own Claude
// config dir (ClaudeDir, made 0700), mounted at the same path and named by CLAUDE_CONFIG_DIR; the host's is never
// mounted. The values of c.Env go to the container run through a 0600 temp file (--env-file), never the argv, and the
// file is removed when the call returns; a value with a line break is an error. Before the container is made, its
// Claude config dir gets a .claude.json marking Claude's onboarding done and the worktree trusted, so claude opens
// at its prompt; anything already at that path is left as it is.
//
// For a linked worktree it first writes the host's record of it (core.GitRecord: the main checkout, the worktree and
// its git dir), which pal's own git there follows instead of the git files the container can write, also when the
// container already runs. A record that names another git dir than the worktree's .git file does now is an error,
// and so is a main checkout with extensions.worktreeConfig on: nothing is made or started. For a main checkout it
// writes a record of the checkout instead (core.CheckoutRecordPath), which claude restart reads; it pins no git.
func Ensure(c *core.SandboxConfig, main, worktree string, allowDirs []string) error {
	if c == nil {
		return nil
	}
	if err := Validate(c); err != nil {
		return err
	}
	mounts, err := Mounts(c, main, worktree, allowDirs)
	if err != nil {
		return err
	}
	name := Name(main, worktree)
	state := sync.OnceValues(func() (string, error) { return status(name) }) // asked once, maybe by writeGitRecord
	if err := writeGitRecord(name, main, worktree, state); err != nil {
		return err
	}
	st, err := state()
	switch {
	case err != nil:
		return err
	case st == "running":
		return nil
	case st != "":
		return kit.Call(nil, "", "container", "start", name)
	}
	claudeDir := ClaudeDir(name)
	if err := os.MkdirAll(claudeDir, 0o700); err != nil { // it may come to hold credentials
		return err
	}
	if err := seedClaudeConfig(claudeDir, worktree); err != nil {
		return err
	}
	args := []string{"run", "--detach", "--name", name}
	if c.CPUs > 0 {
		args = append(args, "--cpus", strconv.Itoa(c.CPUs))
	}
	if c.Memory != "" {
		args = append(args, "--memory", c.Memory)
	}
	lines, err := core.SandboxEnvLines(c.Env)
	if err != nil {
		return err
	}
	var secrets, bare []string // secrets: old, new pairs for strings.NewReplacer: K=V first, then a value stderr may echo
	for _, l := range lines {
		kv := strings.TrimSuffix(l, "\n")
		k, v, _ := strings.Cut(kv, "=")
		secrets = append(secrets, kv, k+"=…")
		if len(v) >= 8 { // shorter ones would garble the message more than they hide
			bare = append(bare, v, "…")
		}
	}
	secrets = append(secrets, bare...)
	if len(lines) > 0 { // through a file, not the argv, which any local user can read with ps
		f, err := os.CreateTemp("", "pal-env-") // 0600
		if err != nil {
			return err
		}
		defer os.Remove(f.Name())
		_, err = f.WriteString(strings.Join(lines, ""))
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
		args = append(args, "--env-file", f.Name())
	}
	args = append(args, "--env", "CLAUDE_CONFIG_DIR="+claudeDir)
	for _, m := range mounts {
		if m.ReadOnly {
			args = append(args, "--mount", "type=bind,source="+m.Path+",target="+m.Path+",readonly")
		} else {
			args = append(args, "--volume", m.Path+":"+m.Path)
		}
	}
	args = append(args, "--volume", claudeDir+":"+claudeDir) // at the same path, so a record's paths mean the same here
	args = append(args, c.Image, "sleep", "infinity")
	if err := kit.Call(nil, "", "container", args...); err != nil {
		return redact(err, secrets)
	}
	return nil
}

// seedClaudeConfig writes dir's .claude.json with only Claude's onboarding marked done and worktree trusted, so
// claude skips its first-run screens; nothing comes from the host's Claude config. The container can write dir, so
// the file is made without following a link, and anything already at the path (a file Claude wrote, a link) is left
// alone.
func seedClaudeConfig(dir, worktree string) error {
	b, err := json.Marshal(map[string]any{
		"hasCompletedOnboarding": true,
		"projects":               map[string]any{filepath.Clean(worktree): map[string]bool{"hasTrustDialogAccepted": true}},
	})
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, ".claude.json"), os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(f.Name()) // a half-written file would be left alone next time
	}
	return err
}

// redact is err without the env values it names (kit's error repeats the command line), each pair of secrets an
// old and new text: an error is printed and kept in logs.
func redact(err error, secrets []string) error {
	if len(secrets) == 0 {
		return err
	}
	return errors.New(strings.NewReplacer(secrets...).Replace(err.Error()))
}

// writeGitRecord writes the host's record of the linked worktree for the sandbox name, after checking that one already there
// says the same (see Ensure). The worktree's branch is read from its HEAD only for the first record, and only when
// no container exists yet (state is the container's, see status); later records carry it over. A main checkout gets
// a record of the checkout instead (core.WriteCheckoutRecord).
func writeGitRecord(name, main, worktree string, state func() (string, error)) error {
	main, worktree = filepath.Clean(main), filepath.Clean(worktree)
	if worktree == main {
		return core.WriteCheckoutRecord(name, main)
	}
	if err := core.CheckWorktreeConfig(main); err != nil {
		return fmt.Errorf("sandbox: %w", err)
	}
	gitDir, err := worktreeGitDir(filepath.Join(main, ".git"), worktree)
	if err != nil {
		return err
	}
	r := core.GitRecord{Main: main, Worktree: worktree, GitDir: gitDir}
	old, err := core.ReadGitRecord(name)
	if err != nil {
		return err
	}
	if old != nil && (old.Main != r.Main || old.Worktree != r.Worktree || old.GitDir != r.GitDir) {
		return fmt.Errorf("sandbox: worktree %s: its .git file no longer names the git dir recorded when its sandbox was made (%s, now %s)",
			worktree, old.GitDir, gitDir)
	}
	if old != nil { // the container may have moved HEAD since: keep what was recorded
		r.Branch = old.Branch
	} else if st, err := state(); err != nil {
		return err
	} else if st == "" { // no container yet: its HEAD is the host's. One made before records were may have moved it.
		r.Branch = core.HeadBranch(gitDir)
	}
	return core.WriteGitRecord(name, r)
}

// Stop stops the space's container when it runs, for a space that closes.
func Stop(c *core.SandboxConfig, main, worktree string) error {
	_, err := stop(c, main, worktree)
	return err
}

// Remove deletes the space's container (stopped first when it runs), for a worktree that is gone, then the sandbox's
// state dir (its Claude config dir with it). When the container can't be deleted, the dir stays.
func Remove(c *core.SandboxConfig, main, worktree string) error {
	if c == nil {
		return nil
	}
	if err := checkRuntime(c); err != nil {
		return err
	}
	return RemoveName(Name(main, worktree))
}

// RemoveName is Remove for the container name, without a config: for a sandboxed worktree that is gone, whose config
// may be missing or unreadable.
func RemoveName(name string) error {
	found, err := stopName(name)
	if err != nil {
		return err
	}
	if found {
		if err := kit.Call(nil, "", "container", "delete", name); err != nil {
			return err
		}
	}
	return os.RemoveAll(stateDir(name))
}

// stop stops the container when it runs; found says whether there is one. Only the runtime is checked: stopping
// needs nothing else of the config.
func stop(c *core.SandboxConfig, main, worktree string) (found bool, err error) {
	if c == nil {
		return false, nil
	}
	if err := checkRuntime(c); err != nil {
		return false, err
	}
	return stopName(Name(main, worktree))
}

// StopName stops the container name when it runs, without a config: for a sandboxed worktree about to be removed,
// whose config may be missing or unreadable. Stopping a stopped container, or none, does nothing.
func StopName(name string) error {
	_, err := stopName(name)
	return err
}

func stopName(name string) (found bool, err error) {
	st, err := status(name)
	if err != nil || st == "" {
		return false, err
	}
	if st == "running" {
		if err := kit.Call(nil, "", "container", "stop", name); err != nil {
			return true, err
		}
	}
	return true, nil
}

// stateDir is the sandbox's state dir on the host, for the container name.
func stateDir(name string) string { return core.StatePath("pal", "sandboxes", name) }

// ClaudeDir is the Claude config dir of the sandbox name (a container name, pal-<repo>-<space>), on the host and, at
// the same path, in the container: where its agents keep their session records and transcripts.
func ClaudeDir(name string) string { return filepath.Join(stateDir(name), "claude") }

// ClaudeDirOf is the ClaudeDir of the space for worktree when it is sandboxed, "" when it isn't. A config that can't
// be read is an error, as for Load.
func ClaudeDirOf(main, worktree string) (string, error) {
	c, err := Load(main, worktree)
	if c == nil || err != nil {
		return "", err
	}
	return ClaudeDir(Name(main, worktree)), nil
}

// Exec is what a host process runs through `container exec` in one of pal's sandboxes.
type Exec struct {
	Container string // pal-<repo>-<space>
	Agent     string // claude, codex, pi; "" for anything else (a run configuration's sh -c, …)
	Record    string // for claude: the path of its session record in ClaudeDir(Container)/sessions, "" when none yet
}

// process is the command line of the host process pid and when it started; a variable so tests can fake it.
var process = psProcess

// lstart is the layout of ps's lstart: local time, 24 characters.
const lstart = "Mon Jan _2 15:04:05 2006"

func psProcess(pid int) (string, time.Time, error) {
	cmd := exec.Command("ps", "-o", "lstart=", "-o", "command=", "-p", strconv.Itoa(pid))
	cmd.Env = append(os.Environ(), "LC_ALL=C") // lstart is in the locale's words otherwise
	out, err := cmd.Output()
	if err != nil {
		return "", time.Time{}, err
	}
	s := strings.TrimRight(string(out), "\n")
	if len(s) < len(lstart) {
		return "", time.Time{}, fmt.Errorf("ps %d: %q", pid, s)
	}
	start, err := time.ParseInLocation(lstart, s[:len(lstart)], time.Local)
	if err != nil {
		return "", time.Time{}, err
	}
	return strings.TrimSpace(s[len(lstart):]), start, nil
}

// FakeProcess replaces how ExecOf reads a host process (its command line and start time), for a test in any
// package. restore puts the real one back.
func FakeProcess(f func(pid int) (command string, start time.Time, err error)) (restore func()) {
	old := process
	process = f
	return func() { process = old }
}

// ExecOf says what the host process pid runs in a sandbox; ok is false when it is no `container exec` into one. The
// container is the first word after exec that names a sandbox state dir (a container name has no spaces, so a
// --workdir with spaces can't pass for one); the words of an --env-file path, up to --workdir, are skipped. No
// container call is made. A claude's record is the one in its sandbox's sessions that started first at or after the
// process (less 2 s for ps's second resolution and the VM's clock): each terminal's container exec starts just before
// its claude, so it never takes the record of an older claude.
func ExecOf(pid int) (e Exec, ok bool) {
	if pid <= 0 {
		return Exec{}, false
	}
	command, start, err := process(pid)
	if err != nil {
		return Exec{}, false
	}
	f := strings.Fields(command)
	if len(f) < 3 || filepath.Base(f[0]) != "container" || f[1] != "exec" {
		return Exec{}, false
	}
	i := 2
	for ; i < len(f); i++ {
		if f[i] == "--env-file" { // its path, maybe split at spaces, runs up to --workdir (see core.SandboxExec)
			for i+1 < len(f) && f[i+1] != "--workdir" {
				i++
			}
			continue
		}
		if !strings.HasPrefix(f[i], "pal-") || strings.Contains(f[i], "/") {
			continue // no container name (see core.SandboxName); without this, ".." would name an existing dir
		}
		if fi, err := os.Stat(stateDir(f[i])); err == nil && fi.IsDir() {
			break
		}
	}
	if i == len(f) {
		return Exec{}, false
	}
	e.Container = f[i]
	if i+1 < len(f) {
		if a := filepath.Base(f[i+1]); slices.Contains(kit.Agents, a) { // host.AgentOf(f[i+1], "")
			e.Agent = a
		}
	}
	if e.Agent == "claude" {
		e.Record = record(e.Container, start)
	}
	return e, true
}

// record is the session record in the sandbox name that started first at or after start less 2 s, "" when none.
func record(name string, start time.Time) string {
	from := start.Add(-2 * time.Second).UnixMilli()
	best, bestAt := "", int64(0)
	for _, f := range Sessions(name) {
		b, err := ReadRecord(f)
		if err != nil {
			continue
		}
		var r struct {
			StartedAt int64 `json:"startedAt"`
		}
		if json.Unmarshal(b, &r) != nil || r.StartedAt < from {
			continue
		}
		if best == "" || r.StartedAt < bestAt {
			best, bestAt = f, r.StartedAt
		}
	}
	return best
}

// Sessions are the session records in the Claude config dir of the sandbox name; none when its sessions dir is no
// real dir (the container could make it a link to the host's).
func Sessions(name string) []string {
	dir := filepath.Join(ClaudeDir(name), "sessions")
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
		return nil
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	return files
}

// ReadRecord reads a session record in a sandbox's Claude config dir, which its container writes: only a regular
// file, not through a symlink, of at most 64 KiB.
func ReadRecord(path string) ([]byte, error) { return kit.ReadRecord(path) }

// ClaudeVersion is the version of the claude installed in the container name, such as 2.1.323.
func ClaudeVersion(name string) (string, error) {
	var out string
	if err := kit.Call(&out, "", "container", "exec", name, "sh", "-c", `printf "\"%s\"" "$(claude --version)"`); err != nil {
		return "", err
	}
	f := strings.Fields(out)
	if len(f) == 0 {
		return "", fmt.Errorf("claude --version in %s: no output", name)
	}
	return f[0], nil
}

// Signal sends the signal sig (TERM, 0, …) to the process pid in the container name.
func Signal(name string, pid int, sig string) error {
	return kit.Call(nil, "", "container", "exec", name, "kill", "-"+sig, strconv.Itoa(pid))
}

// Alive says the process pid runs in the container name; a stopped or missing container has none.
func Alive(name string, pid int) bool { return Signal(name, pid, "0") == nil }
