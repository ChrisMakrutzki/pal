package core

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

var nonName = regexp.MustCompile(`[^a-z0-9.-]+`)

// SandboxName is the container of the space for worktree: pal-<repo>-<space>, from the base names of the main
// checkout and the worktree, lowercased, with every run of other characters than a-z, 0-9, '.' and '-' as one '-'.
func SandboxName(main, worktree string) string {
	clean := func(s string) string { return nonName.ReplaceAllString(strings.ToLower(s), "-") }
	return "pal-" + clean(filepath.Base(main)) + "-" + clean(filepath.Base(worktree))
}

// SandboxOf is the [sandbox] table of the main checkout's config, nil when it has none or there is no config. The
// worktree's own .pal (see OwnPal) is not read for it, so a container can't change it. A config that can't be read is
// an error, never no sandbox: it may hold a [sandbox] table, and running on the host what was meant for the container
// is worse than refusing. So is a worktree's own config with [sandbox] when the main checkout's has none.
func SandboxOf(main, worktree string) (*SandboxConfig, error) {
	_, c, err := mainConfig(main)
	if err == nil && c.Sandbox != nil {
		return c.Sandbox, nil
	}
	if err == nil && OwnPal(main, worktree) {
		_, err = ownConfig(worktree)
	}
	if err != nil {
		return nil, fmt.Errorf("can't tell whether the worktree is sandboxed: %w", err)
	}
	return nil, nil
}

// sandboxed reports whether the main checkout's config has [sandbox]; a config that can't be read is an error (see
// SandboxOf).
func sandboxed(main, worktree string) (bool, error) {
	sb, err := SandboxOf(main, worktree)
	return sb != nil, err
}

// SandboxExec is argv run inside the space's container when worktree is sandboxed: container exec -i -t -e
// TERM=<$TERM> [--env-file <path>] --workdir <worktree> <container> argv… (TERM xterm-256color when unset). tty false,
// for a command that runs detached without a terminal, leaves out -i -t. Not sandboxed, it is argv unchanged. A config
// that can't be read, or a worktree's own one with [sandbox], is an error (see SandboxOf). The terminal size needs
// nothing: -t sizes the container's PTY from the host's and follows its resizes.
//
// When [sandbox] lists env names, the values they have in pal's environment now go to the exec through a new env
// file (see SandboxEnvFile), so a container started earlier with other values or none runs it with these.
func SandboxExec(main, worktree string, argv []string, tty bool) ([]string, error) {
	sb, err := SandboxOf(main, worktree)
	if sb == nil {
		return argv, err
	}
	term := os.Getenv("TERM")
	if term == "" {
		term = "xterm-256color"
	}
	name := SandboxName(main, worktree)
	out := []string{"container", "exec"}
	if tty {
		out = append(out, "-i", "-t")
	}
	out = append(out, "-e", "TERM="+term)
	if len(sb.Env) > 0 {
		path, err := SandboxEnvFile(name, sb.Env)
		if err != nil {
			return nil, err
		}
		if path != "" {
			out = append(out, "--env-file", path)
		}
	}
	out = append(out, "--workdir", worktree, name)
	return append(out, argv...), nil
}

// SandboxEnvLines are the K=V lines (each ending in a newline) of the names in env that are set in pal's
// environment. A value with a line break is an error, which names the variable but never its value.
func SandboxEnvLines(env []string) ([]string, error) {
	var lines []string
	for _, k := range env {
		if v, ok := os.LookupEnv(k); ok {
			if strings.ContainsAny(v, "\n\r") { // an env file holds one raw K=V per line
				return nil, fmt.Errorf("sandbox: env %s has a line break, which an env file can't hold", k)
			}
			lines = append(lines, k+"="+v+"\n")
		}
	}
	return lines, nil
}

// sandboxEnvMaxAge is how long an exec's env file is kept: it can't be removed when SandboxExec returns, since the
// command line runs later, so each write removes the sandbox's older ones.
const sandboxEnvMaxAge = 24 * time.Hour

// SandboxEnvFile writes the SandboxEnvLines of env to a new 0600 file in the env dir of the sandbox name's state dir
// (dirs made 0700), which the container doesn't see, and returns its path; "" with no file when none of env is set.
// Each call gets its own file: a command line typed into a terminal runs later, and a shared one could be rewritten
// with other values first. The sandbox's env files older than sandboxEnvMaxAge are removed first. Neither the file's
// name nor the env dir starts with pal-, so sandbox.ExecOf doesn't take a word of the path for the container.
func SandboxEnvFile(name string, env []string) (string, error) {
	lines, err := SandboxEnvLines(env)
	if err != nil || len(lines) == 0 {
		return "", err
	}
	dir := StatePath("pal", "sandboxes", name, "env")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if old, err := os.ReadDir(dir); err == nil {
		for _, e := range old {
			if fi, err := e.Info(); err == nil && strings.HasPrefix(e.Name(), "env-") && time.Since(fi.ModTime()) > sandboxEnvMaxAge {
				os.Remove(filepath.Join(dir, e.Name()))
			}
		}
	}
	f, err := os.CreateTemp(dir, "env-") // 0600
	if err != nil {
		return "", err
	}
	_, err = f.WriteString(strings.Join(lines, ""))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// SandboxIdentityNames are the variables of git's identity: an agent in a sandbox commits as them.
var SandboxIdentityNames = []string{"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL"}

// SandboxIdentity is an error naming each of SandboxIdentityNames that c's env lists but pal's environment has unset
// or empty, for an agent about to start in the sandbox: without them it would commit under another identity (git
// refuses, and the agent may pick one itself), and a container started with older values keeps them. nil for no
// sandbox, and for the names env doesn't list.
func SandboxIdentity(c *SandboxConfig) error {
	if c == nil {
		return nil
	}
	var missing []string
	for _, k := range SandboxIdentityNames {
		if slices.Contains(c.Env, k) && os.Getenv(k) == "" {
			missing = append(missing, k)
		}
	}
	switch len(missing) {
	case 0:
		return nil
	case 1:
		return fmt.Errorf("sandbox: %s is listed in [sandbox] env but not set: the agent would commit under another identity; set it in pal's environment and try again", missing[0])
	}
	return fmt.Errorf("sandbox: %s are listed in [sandbox] env but not set: the agent would commit under another identity; set them in pal's environment and try again", strings.Join(missing, ", "))
}

// SandboxLine is the shell command line to type for line (a command line for sh) when worktree is sandboxed:
// SandboxExec of sh -c line, each word quoted. Not sandboxed, it is line unchanged. A config that can't be read, or a
// worktree's own one with [sandbox], is an error (see SandboxOf).
func SandboxLine(main, worktree, line string, tty bool) (string, error) {
	if ok, err := sandboxed(main, worktree); !ok {
		return line, err
	}
	words, err := SandboxExec(main, worktree, []string{"sh", "-c", line}, tty)
	return ShellJoin(words), err
}

// ShellJoin is words as a command line for sh: each quoted, joined by spaces.
func ShellJoin(words []string) string {
	quoted := make([]string, len(words))
	for i, w := range words {
		quoted[i] = ShellQuote(w)
	}
	return strings.Join(quoted, " ")
}
