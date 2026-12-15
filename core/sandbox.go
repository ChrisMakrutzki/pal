package core

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var nonName = regexp.MustCompile(`[^a-z0-9.-]+`)

// SandboxName is the container of the space for worktree: pal-<repo>-<space>, from the base names of the main
// checkout and the worktree, lowercased, with every run of other characters than a-z, 0-9, '.' and '-' as one '-'.
func SandboxName(main, worktree string) string {
	clean := func(s string) string { return nonName.ReplaceAllString(strings.ToLower(s), "-") }
	return "pal-" + clean(filepath.Base(main)) + "-" + clean(filepath.Base(worktree))
}

// SandboxOf is the [sandbox] table of worktree's config (its own, else the main checkout's), nil when it has none or
// there is no config. A config that can't be read is an error, never no sandbox: it may hold a [sandbox] table, and
// running on the host what was meant for the container is worse than refusing.
func SandboxOf(main, worktree string) (*SandboxConfig, error) {
	c, err := ReadConfig(ConfigFile(worktree, main))
	if err != nil {
		return nil, fmt.Errorf("can't tell whether the worktree is sandboxed: %w", err)
	}
	return c.Sandbox, nil
}

// sandboxed reports whether worktree's config (its own, else the main checkout's) has [sandbox]; a config that can't
// be read is an error (see SandboxOf).
func sandboxed(main, worktree string) (bool, error) {
	sb, err := SandboxOf(main, worktree)
	return sb != nil, err
}

// SandboxExec is argv run inside the space's container when worktree is sandboxed: container exec -i -t -e
// TERM=<$TERM> --workdir <worktree> <container> argv… (TERM xterm-256color when unset). tty false, for a command that
// runs detached without a terminal, leaves out -i -t. Not sandboxed, it is argv unchanged. A config that can't be read
// is an error (see SandboxOf). The terminal size needs nothing: -t sizes the container's PTY from the host's and
// follows its resizes.
func SandboxExec(main, worktree string, argv []string, tty bool) ([]string, error) {
	if ok, err := sandboxed(main, worktree); !ok {
		return argv, err
	}
	term := os.Getenv("TERM")
	if term == "" {
		term = "xterm-256color"
	}
	out := []string{"container", "exec"}
	if tty {
		out = append(out, "-i", "-t")
	}
	out = append(out, "-e", "TERM="+term, "--workdir", worktree, SandboxName(main, worktree))
	return append(out, argv...), nil
}

// SandboxLine is the shell command line to type for line (a command line for sh) when worktree is sandboxed:
// SandboxExec of sh -c line, each word quoted. Not sandboxed, it is line unchanged. A config that can't be read is an
// error (see SandboxOf).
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
