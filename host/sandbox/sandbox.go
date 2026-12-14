// Package sandbox keeps a space's container, for a project whose config has [sandbox]: one Apple container per
// space, named after the repository and the worktree, made or started when the space opens, stopped when it closes
// and deleted with the worktree. Every call to the container CLI goes through kit.Call, so tests can fake it. A nil
// config is no sandbox: nothing runs.
package sandbox

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/ChrisMakrutzki/pal/core"
	"github.com/ChrisMakrutzki/pal/host/internal/kit"
)

// Fake replaces the container CLI, for a test, as kit.Fake does: respond answers each command line, and calls are
// the commands run. restore puts the real one back.
func Fake(respond func(cmd []string, stdin string) (string, error)) (calls *[]string, restore func()) {
	return kit.Fake(respond)
}

// Load is the [sandbox] table of the worktree's config (its own, else the main checkout's), nil when it has none or
// the config can't be read.
func Load(main, worktree string) (*core.SandboxConfig, error) {
	c, err := core.ReadConfig(core.ConfigFile(worktree, main))
	if err != nil {
		return nil, err
	}
	return c.Sandbox, nil
}

var nonName = regexp.MustCompile(`[^a-z0-9.-]+`)

// Name is the container of the space for worktree: pal-<repo>-<space>, from the base names of the main checkout and
// the worktree, lowercased, with every run of other characters than a-z, 0-9, '.' and '-' as one '-'.
func Name(main, worktree string) string {
	clean := func(s string) string { return nonName.ReplaceAllString(strings.ToLower(s), "-") }
	return "pal-" + clean(filepath.Base(main)) + "-" + clean(filepath.Base(worktree))
}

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
	case strings.Contains(p, ":"):
		return "", fmt.Errorf("sandbox: mounts: %q contains ':'", m)
	case err != nil || !fi.IsDir():
		return "", fmt.Errorf("sandbox: mounts: %q is not a directory", m)
	}
	return filepath.Clean(p), nil
}

// Mounts are the host folders the container sees, each at its own path: the worktree, the main checkout's .git (a
// linked worktree's .git file names it by absolute path), the main checkout's .pal when the worktree's .pal links to
// it (a link a branch committed to somewhere else is left out), allowDirs (the agent's
// --allow-dir folders, absolute), the task files' folder (made, as a mount must exist) and the config's mounts. A
// folder inside one listed before it is left out.
func Mounts(c *core.SandboxConfig, main, worktree string, allowDirs []string) ([]string, error) {
	paths := []string{worktree}
	if filepath.Clean(worktree) != filepath.Clean(main) {
		paths = append(paths, filepath.Join(main, ".git"))
	}
	link := filepath.Join(worktree, core.ConfigDir)
	if fi, err := os.Lstat(link); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		target, err1 := filepath.EvalSymlinks(link)
		shared, err2 := filepath.EvalSymlinks(filepath.Join(main, core.ConfigDir))
		if err1 == nil && err2 == nil && target == shared {
			paths = append(paths, target)
		}
	}
	paths = append(paths, allowDirs...)
	tasks := core.StatePath("wtspace", "tasks")
	if err := os.MkdirAll(tasks, 0o755); err != nil {
		return nil, err
	}
	paths = append(paths, tasks)
	for _, m := range c.Mounts {
		p, err := mount(m)
		if err != nil {
			return nil, err
		}
		paths = append(paths, p)
	}
	var out []string
	for _, p := range paths {
		p = filepath.Clean(p)
		if strings.Contains(p, ":") {
			return nil, fmt.Errorf("sandbox: can't mount %q: it contains ':'", p)
		}
		if !inside(p, out) {
			out = append(out, p)
		}
	}
	return out, nil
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

// status is the container's status ("running", "stopped", …), "" when there is none.
func status(name string) (string, error) {
	var list []struct {
		Status        string `json:"status"`
		Configuration struct {
			ID string `json:"id"`
		} `json:"configuration"`
	}
	if err := kit.Call(&list, "", "container", "list", "--all", "--format", "json"); err != nil {
		return "", err
	}
	for _, e := range list {
		if e.Configuration.ID == name {
			return e.Status, nil
		}
	}
	return "", nil
}

// Ensure has the space's container running, for a space about to open: made when there is none (from the config as
// it is now), started when it is stopped. An existing one is used as it is.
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
	st, err := status(name)
	switch {
	case err != nil:
		return err
	case st == "running":
		return nil
	case st != "":
		return kit.Call(nil, "", "container", "start", name)
	}
	args := []string{"run", "--detach", "--name", name}
	if c.CPUs > 0 {
		args = append(args, "--cpus", strconv.Itoa(c.CPUs))
	}
	if c.Memory != "" {
		args = append(args, "--memory", c.Memory)
	}
	var secrets, bare []string // old, new pairs for strings.NewReplacer: K=V first, then a value stderr may echo
	for _, k := range c.Env {
		if v, ok := os.LookupEnv(k); ok {
			args = append(args, "--env", k+"="+v)
			secrets = append(secrets, k+"="+v, k+"=…")
			if len(v) >= 8 { // shorter ones would garble the message more than they hide
				bare = append(bare, v, "…")
			}
		}
	}
	secrets = append(secrets, bare...)
	for _, m := range mounts {
		args = append(args, "--volume", m+":"+m)
	}
	args = append(args, c.Image, "sleep", "infinity")
	if err := kit.Call(nil, "", "container", args...); err != nil {
		return redact(err, secrets)
	}
	return nil
}

// redact is err without the env values it names (kit's error repeats the command line), each pair of secrets an
// old and new text: an error is printed and kept in logs.
func redact(err error, secrets []string) error {
	if len(secrets) == 0 {
		return err
	}
	return errors.New(strings.NewReplacer(secrets...).Replace(err.Error()))
}

// Stop stops the space's container when it runs, for a space that closes.
func Stop(c *core.SandboxConfig, main, worktree string) error {
	_, err := stop(c, main, worktree)
	return err
}

// Remove deletes the space's container (stopped first when it runs), for a worktree that is gone.
func Remove(c *core.SandboxConfig, main, worktree string) error {
	found, err := stop(c, main, worktree)
	if err != nil || !found {
		return err
	}
	return kit.Call(nil, "", "container", "delete", Name(main, worktree))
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
	name := Name(main, worktree)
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
